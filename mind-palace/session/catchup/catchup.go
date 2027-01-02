// Package catchup pushes what the daemon's tailers would have pushed for one
// session, once: the transcript lines written since the previous run and the
// subagent lines and blobs whose files changed. It is what a short-lived hook
// relay runs in place of a resident tailer, with its progress kept in a state
// file and concurrent runs for the same session serialized by a lock file. Codex
// does it for the rollout files of Codex (codex.go).
package catchup

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
	"github.com/robbiebyrd/clued/mind-palace/session/linebatch"
	"github.com/robbiebyrd/clued/mind-palace/session/modeltrack"
	"github.com/robbiebyrd/clued/mind-palace/session/sidecar"
	"github.com/robbiebyrd/clued/mind-palace/session/statefile"
	"github.com/robbiebyrd/clued/mind-palace/session/tail"
	"github.com/robbiebyrd/clued/mind-palace/timescale"
)

// Paths locates one session's files. Transcript must be an absolute path
// under ProjectsDir; the session's artifact directory is
// <dir of Transcript>/<SessionID> and its file history
// <FileHistoryDir>/<SessionID>, as the daemon derives them. Host, when set,
// is stamped on every line as the daemon stamps it.
type Paths struct {
	SessionID      string
	AccountID      string
	Transcript     string
	ProjectsDir    string
	FileHistoryDir string
	Host           *session.HostInfo
	// StoreFor, when set, gives the store for the lines that were written in the folder
	// cwd, which each line of a transcript names, by the rules of tail.Router, and for the
	// files that the lines refer to, by those of tail.MirrorArtifactsWithProgress. All else
	// of the session goes to the store of Run.
	StoreFor tail.StoreFor
	// Over, when set, says why nothing more may go out in this run, or nil. It is asked
	// before the lines and the files are stored, since some need no StoreFor.
	Over func() error
	// Last says that the session's last hook runs this: no later run sends a file that waits
	// for a line to name it, so none waits longer (tail.Folders.Last).
	Last bool
	// Exclusion, when set, is asked before anything is sent.
	Exclusion *Exclusion
}

// Report says what one run did.
type Report struct {
	Skipped   bool // another run held the lock; nothing was pushed
	Lines     int  // transcript lines upserted
	Subagents int  // subagent lines upserted
	Blobs     int  // blobs upserted
	Refused   int  // blobs the store refused as too large, now recorded in the state
	TooLarge  int  // transcript and subagent lines too large to store, skipped
	Reset     bool // the transcript shrank below the saved offset, so it was re-read from the start
}

// lastWait is how long the last run of a session waits for another one that has the lock,
// and lockPoll how often it looks.
const (
	lastWait = 2 * time.Second * timescale.Factor
	lockPoll = 20 * time.Millisecond
)

// ErrOutsideProjects is returned when the transcript path is not an absolute
// path under ProjectsDir.
var ErrOutsideProjects = errors.New("transcript path is outside the projects directory")

// ErrBadSessionID is returned when the session id is not a single path
// element; it names the state and lock files.
var ErrBadSessionID = errors.New("session id is not a single path element")

// Run pushes the session's delta to the store and records how far it got in
// <stateDir>/<SessionID>.json. A run that finds <SessionID>.lock held by
// another run (younger than a minute) returns Report{Skipped: true} and nil;
// the next hook catches up. The last one of a session (Paths.Last) waits for it
// first, up to lastWait. A transcript that does not exist yet contributes
// nothing. When a store call fails or ctx ends, the state saved covers what
// succeeded, so the next run resumes from there, and the error is returned with
// the report. The state is also saved on the way: once the transcript is
// through, and as batches and files are stored, at most once per saveEvery.
// Blobs refused with session.ErrTooLarge are not an error: they are
// recorded in the state and retried only when their file changes. Nor are
// lines the store names as too large (session.LinesTooLarge): they are
// counted and passed, and not sent again.
//
// With p.Exclusion a session that was in an excluded folder sends nothing more:
// the error is codex.ErrExcluded, or ErrUntold while that cannot be told.
func Run(ctx context.Context, store session.Store, p Paths, stateDir string) (Report, error) {
	var rep Report
	sid := p.SessionID
	if !filepath.IsLocal(sid) || filepath.Base(sid) != sid {
		return rep, fmt.Errorf("%w: %q", ErrBadSessionID, sid)
	}
	// Clean resolves any ".." segments, so a prefix check against the
	// projects directory is enough to keep the path read inside it. The
	// prefix carries a trailing separator so a sibling "<root>-evil" is out.
	transcript := filepath.Clean(p.Transcript)
	root := filepath.Clean(p.ProjectsDir)
	if p.ProjectsDir == "" || !filepath.IsAbs(transcript) || !strings.HasPrefix(transcript, strings.TrimSuffix(root, string(filepath.Separator))+string(filepath.Separator)) {
		return rep, fmt.Errorf("%w: %q", ErrOutsideProjects, p.Transcript)
	}
	sessionDir := filepath.Join(filepath.Dir(transcript), sid)
	fileHistory := ""
	if p.FileHistoryDir != "" {
		fileHistory = filepath.Join(p.FileHistoryDir, sid)
	}

	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return rep, err
	}
	lock, held, err := statefile.Acquire(filepath.Join(stateDir, sid+".lock"))
	// The last hook often comes while the one before it still sends.
	for until := time.Now().Add(lastWait); p.Last && held && err == nil && ctx.Err() == nil && time.Now().Before(until); {
		time.Sleep(lockPoll)
		lock, held, err = statefile.Acquire(filepath.Join(stateDir, sid+".lock"))
	}
	if err != nil {
		return rep, err
	}
	defer lock.Release()
	if held {
		rep.Skipped = true
		return rep, nil
	}

	statePath := filepath.Join(stateDir, sid+".json")
	st, err := loadState(statePath)
	if err != nil {
		return rep, err
	}
	if st.Artifacts == nil {
		st.Artifacts = map[string]tail.FileStamp{}
	}
	if st.Refused == nil {
		st.Refused = map[string]bool{}
	}

	s := &saver{lock: lock, path: statePath, st: &st, last: time.Now()}
	if e := p.Exclusion; e != nil {
		// Again after the event's look, which was without the lock: the file goes on.
		_, err := e.look(ctx, sid, transcript)
		if !errors.Is(err, codex.ErrExcluded) {
			st.Looked = e.lookedAt(sid)
		}
		if err != nil {
			return rep, errors.Join(err, s.save())
		}
	}
	if p.Exclusion != nil || p.Over != nil {
		run := &p
		store = leaving{store, run}
		if stores := p.StoreFor; stores != nil {
			p.StoreFor = func(ctx context.Context, cwd string) (session.Store, error) {
				to, err := stores(ctx, cwd)
				if err != nil {
					return nil, err
				}
				return leaving{to, run}, nil
			}
		}
	}
	from := st.Offset
	route, err := pushTranscript(ctx, store, p, transcript, s, &rep)
	if err != nil {
		return rep, errors.Join(err, s.save())
	}
	if st.Offset != from {
		if err := s.save(); err != nil {
			return rep, err
		}
	}
	err = pushArtifacts(ctx, store, p, route, sessionDir, fileHistory, s, &rep)
	return rep, errors.Join(err, s.save())
}

// pushTranscript upserts the complete lines after the saved offset in
// batches, advancing the offset and seq after each batch so a failure keeps
// what was stored. Each line, and the model and the fields of the session that it
// names, goes to the store of its folder (Paths.StoreFor). It ends before a line that
// has none now. The router is the one that they went by.
func pushTranscript(ctx context.Context, store session.Store, p Paths, transcript string, s *saver, rep *Report) (*tail.Router, error) {
	st := s.st
	info, err := os.Stat(transcript)
	if errors.Is(err, os.ErrNotExist) {
		return tail.NewRouter(store, p.StoreFor, transcript, 0), nil
	}
	if err != nil {
		return nil, err
	}
	if info.Size() < st.Offset {
		st.Offset, st.Seq = 0, 0
		rep.Reset = true
	}
	lines, end, err := tail.ReadLines(transcript, st.Offset)
	if err != nil {
		return nil, err
	}
	route := tail.NewRouter(store, p.StoreFor, transcript, st.Offset)
	// Decoded part by part: a transcript can be long.
	for part := range slices.Chunk(lines, linebatch.MaxLines) {
		decoded := make([]session.TranscriptLine, len(part))
		for i, l := range part {
			decoded[i] = session.TranscriptLine{
				SessionID: p.SessionID, Seq: st.Seq + i, Line: tail.DecodeLine(l.Text), AccountID: p.AccountID, Host: p.Host,
			}
		}
		for len(decoded) > 0 {
			to, run, err := tail.Next(ctx, route, decoded)
			if err != nil {
				return nil, fmt.Errorf("a line of the transcript waits: %w", err)
			}
			decoded = decoded[len(run):]
			for _, batch := range linebatch.Split(run) {
				tooLarge, err := linebatch.Refused(to.UpsertTranscriptLines(ctx, batch))
				if err != nil {
					return nil, err
				}
				if !st.Moved {
					// Before they count as stored: no later run looks at them again, so what
					// cannot be told now is a move.
					moved, err := route.Moved(ctx)
					st.Moved = moved || err != nil
				}
				st.Seq += len(batch)
				st.Offset, part = part[len(batch)-1].End, part[len(batch):]
				rep.Lines += len(batch) - len(tooLarge)
				rep.TooLarge += len(tooLarge)
				if st.Model, err = modeltrack.Lines(ctx, to, p.AccountID, batch, st.Model); err != nil {
					return nil, err
				}
				meta := &sidecar.Tracker{Known: st.Meta}
				if err := meta.Lines(ctx, to, p.AccountID, p.SessionID, batch); err != nil {
					return nil, err
				}
				st.Meta = meta.Known
				s.saveDue()
			}
		}
	}
	if end > st.Offset {
		st.Offset = end // trailing blank lines
	}
	return route, nil
}

// pushArtifacts mirrors the changed artifact files. A blob the store refuses
// as too large is stamped and listed in Refused. Any other failure is
// returned and retried by the next run: a blob is left unstamped, and a
// subagent transcript keeps the stamp tail.MirrorArtifacts gave it at the
// last batch stored, so the next run sends only the lines not yet stored. What
// is done with a file goes into the state at once, for a run that ends before
// this returns.
func pushArtifacts(ctx context.Context, store session.Store, p Paths, route *tail.Router, sessionDir, fileHistory string, s *saver, rep *Report) error {
	st, before := s.st, s.st.Artifacts
	var folders *tail.Folders
	if p.StoreFor != nil {
		if st.Names == nil {
			st.Names = &tail.Names{}
		}
		folders = &tail.Folders{Stores: p.StoreFor, Main: route, Sent: st.Offset, Moved: &st.Moved, Last: p.Last, Names: st.Names, Kept: s.saveDue}
	}
	st.Artifacts = maps.Clone(before)
	seen, counts, merr := tail.MirrorArtifactsWithProgress(ctx, store, folders, p.AccountID, p.SessionID, sessionDir, fileHistory, p.Host, before, func(key string, stamp tail.FileStamp, refused bool) {
		st.Artifacts[key] = stamp
		if !refused {
			delete(st.Refused, key)
		} else if !st.Refused[key] {
			st.Refused[key] = true
			rep.Refused++
		}
		s.saveDue()
	})
	rep.Subagents += counts.Subagents
	rep.TooLarge += counts.TooLarge
	rep.Blobs += counts.Blobs
	var errs []error
	for _, fe := range tail.FileErrors(merr) {
		if errors.Is(fe.Err, session.ErrTooLarge) {
			seen[fe.Key] = fe.Stamp
			continue
		}
		errs = append(errs, fe)
	}
	// The end of the context, unless a write that it ended says so already.
	if end := ctx.Err(); end != nil && errors.Is(merr, end) && !errors.Is(errors.Join(errs...), end) {
		errs = append(errs, end)
	}
	for key := range st.Refused {
		if _, present := seen[key]; !present {
			delete(st.Refused, key) // gone, or changed and not stored yet
		}
	}
	st.Artifacts = seen
	return errors.Join(errs...)
}
