// Package backfill loads existing transcripts into a session store: Claude
// Code's from the projects directory (Run), and Codex's rollout files
// (RunCodex).
package backfill

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/linebatch"
	"github.com/robbiebyrd/clued/mind-palace/session/modeltrack"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
	"github.com/robbiebyrd/clued/mind-palace/session/sidecar"
	"github.com/robbiebyrd/clued/mind-palace/session/tail"
)

const concurrency = 5

// GitInfo returns the git origin URL and branch of dir, or empty strings when unknown.
type GitInfo func(ctx context.Context, dir string) (origin, branch string)

// Stats counts the sessions found, without those left out, the transcript
// lines upserted, the sessions left out because the store does not take
// them, the lines skipped because they are too large to store, the sessions
// left out because it cannot be told whether they were in an excluded folder, and
// the lines that are not stored because the settings store no content, which Lines
// leaves out.
type Stats struct {
	Sessions, Lines, LeftOut, TooLarge, Untold, ContentLeftOut int
}

// errNotTaken is processSession's for a session the store left out.
var errNotTaken = errors.New("the store did not take the session")

type transcript struct {
	projectPath, sessionID, filePath string
}

// Run upserts every session under projectsDir and its transcript lines, five
// sessions at a time. A nil git skips git lookup and a nil logger uses
// slog.Default(). An unreadable projectsDir yields empty Stats. A failing
// file is logged and skipped. A session the store does not take, because it
// is excluded or stored under another account, is left out whole and counted;
// one warning names the first of them. One was excluded when its transcript or that
// of a subagent names an excluded folder of the store's, or when one of known says
// so; what earlier runs stored of it stays. When that cannot be told, the session is
// left out of this run, with an error in the log. Run returns an error only when ctx is
// cancelled. Every write is made under session.WithReplay: backfill replays
// history, so it publishes no events, however often it runs.
func Run(ctx context.Context, store session.Store, projectsDir, accountID string, git GitInfo, logger *slog.Logger, known ...Known) (Stats, error) {
	return RunByFolder(ctx, store, nil, projectsDir, accountID, git, logger, known...)
}

// RunByFolder is Run with the store that stores gives for the folder of each line
// (tail.Router); a session's record goes to the store of its first. While stores has none
// for one of a session's folders nothing of the session is stored, and it counts as Untold.
// store judges the excluded folders, and everything goes to it when stores is nil.
func RunByFolder(ctx context.Context, store session.Store, stores tail.StoreFor, projectsDir, accountID string, git GitInfo, logger *slog.Logger, known ...Known) (Stats, error) {
	ctx = session.WithReplay(ctx)
	if logger == nil {
		logger = slog.Default()
	}
	transcripts := findTranscripts(projectsDir)

	gate := newGate(store, projectsDir, accountID, transcripts, known)

	var lines, tooLarge, untold, contentLeftOut atomic.Int64
	leftOut := make([]bool, len(transcripts))
	var wg sync.WaitGroup
	slots := make(chan struct{}, concurrency)
	for i, t := range transcripts {
		if ctx.Err() != nil {
			break
		}
		slots <- struct{}{}
		wg.Add(1)
		go func() {
			defer func() { <-slots; wg.Done() }()
			n, err := processSession(ctx, store, stores, gate, t, accountID, git)
			if errors.Is(err, errNotTaken) {
				leftOut[i] = true
				return
			}
			if errors.Is(err, errUntold) {
				untold.Add(1)
			}
			if err != nil {
				logger.Error("backfill error", "file", t.filePath, "error", err)
				return
			}
			lines.Add(int64(n.stored))
			tooLarge.Add(int64(n.tooLarge))
			contentLeftOut.Add(int64(n.contentLeftOut))
		}()
	}
	wg.Wait()

	stats := Stats{Lines: int(lines.Load()), TooLarge: int(tooLarge.Load()), Untold: int(untold.Load()), ContentLeftOut: int(contentLeftOut.Load())}
	first := ""
	for i, out := range leftOut {
		if !out {
			continue
		}
		if stats.LeftOut++; stats.LeftOut == 1 {
			first = transcripts[i].sessionID
		}
	}
	stats.Sessions = len(transcripts) - stats.LeftOut - stats.Untold
	if stats.LeftOut > 0 {
		logger.Warn("backfill left out sessions that are excluded or stored under another account", "sessions", stats.LeftOut, "first_session_id", first)
	}
	logger.Info("backfill complete", "sessions", stats.Sessions, "lines", stats.Lines, "left_out", stats.LeftOut, "too_large", stats.TooLarge, "untold", stats.Untold, "content_left_out", stats.ContentLeftOut)
	return stats, ctx.Err()
}

func findTranscripts(projectsDir string) []transcript {
	var found []transcript
	dirs, err := os.ReadDir(projectsDir)
	if err != nil {
		return nil
	}
	for _, dir := range dirs {
		if !dir.IsDir() {
			continue
		}
		dirPath := filepath.Join(projectsDir, dir.Name())
		files, err := os.ReadDir(dirPath)
		if err != nil {
			continue
		}
		for _, f := range files {
			if id, ok := strings.CutSuffix(f.Name(), ".jsonl"); ok {
				found = append(found, transcript{session.DecodeProjectPath(dir.Name()), id, filepath.Join(dirPath, f.Name())})
			}
		}
	}
	return found
}

// lineCounts is what became of the lines of a session: stored, too large for that, or
// left out since the settings store no content.
type lineCounts struct{ stored, tooLarge, contentLeftOut int }

// processSession stores one session.
func processSession(ctx context.Context, store session.Store, stores tail.StoreFor, gate *gate, t transcript, accountID string, git GitInfo) (n lineCounts, err error) {
	info, err := os.Stat(t.filePath)
	if err != nil {
		return lineCounts{}, gate.unread(err)
	}
	content, err := os.ReadFile(t.filePath)
	if err != nil {
		return lineCounts{}, gate.unread(err)
	}
	var batch []session.TranscriptLine
	for _, raw := range strings.Split(string(content), "\n") {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		batch = append(batch, session.TranscriptLine{
			SessionID: t.sessionID,
			Seq:       len(batch),
			Line:      parseLine(raw),
			AccountID: accountID,
		})
	}
	if err := gate.judge(ctx, t, batch); err != nil {
		return lineCounts{}, err
	}
	parts, err := split(ctx, store, stores, t.filePath, batch)
	if err != nil {
		return lineCounts{}, fmt.Errorf("%w: %w", errUntold, err)
	}
	store = parts[0].store
	// The session starts at its first line and was last seen at its last
	// (the file's modification time when no line is dated): a new session's
	// started_at is the LastSeen it is upserted with.
	first, last := session.TranscriptSpan(batch)
	if first.IsZero() {
		first, last = info.ModTime(), info.ModTime()
	}
	s := session.Session{
		SessionID:      t.sessionID,
		ProjectPath:    t.projectPath,
		TranscriptPath: t.filePath,
		AccountID:      accountID,
		LastSeen:       first,
	}
	if git != nil {
		s.GitOrigin, s.GitBranch = git(ctx, t.projectPath)
	}
	if err := store.UpsertSession(ctx, s); err != nil {
		return lineCounts{}, err
	}
	known, err := store.GetSession(ctx, accountID, t.sessionID)
	if errors.Is(err, session.ErrNotFound) {
		// Without its session nothing else is stored: the lines would be a
		// part no one can read as a session.
		return lineCounts{}, errNotTaken
	}
	if err != nil {
		return lineCounts{}, err
	}
	if err := store.TouchSession(ctx, accountID, t.sessionID, last); err != nil {
		return lineCounts{}, err
	}
	if len(batch) == 0 {
		return n, nil
	}
	for _, p := range parts {
		for _, part := range linebatch.Split(p.lines) {
			refused, err := linebatch.Refused(p.store.UpsertTranscriptLines(ctx, part))
			if err != nil {
				return lineCounts{}, err
			}
			n.tooLarge += len(refused)
			if took := len(part) - len(refused); redact.LeavesContentOut(p.store) {
				n.contentLeftOut += took
			} else {
				n.stored += took
			}
		}
	}
	// The whole transcript is replayed, so the model is tracked only for a
	// session whose model is not known yet; a later run would otherwise
	// record the session's switches again. An empty model is read again: a
	// live hook may have set it while the lines were stored.
	if model, _ := known.String("model"); model == "" {
		if known, err = store.GetSession(ctx, accountID, t.sessionID); err != nil {
			return lineCounts{}, err
		}
	}
	if model, _ := known.String("model"); model == "" {
		for _, p := range parts {
			if model, err = modeltrack.Lines(ctx, p.store, accountID, p.lines, model); err != nil {
				return lineCounts{}, err
			}
		}
	}
	meta := &sidecar.Tracker{}
	for _, p := range parts {
		if err := meta.Lines(ctx, p.store, accountID, t.sessionID, p.lines); err != nil {
			return lineCounts{}, err
		}
	}
	return n, nil
}

// part is lines of a transcript that follow each other and go to one store.
type part struct {
	store session.Store
	lines []session.TranscriptLine
}

// split gives the lines of the transcript at path by their stores, at least one part. A
// transcript that names no folder goes to the store for that.
func split(ctx context.Context, store session.Store, stores tail.StoreFor, path string, lines []session.TranscriptLine) ([]part, error) {
	if stores == nil {
		return []part{{store, lines}}, nil
	}
	var parts []part
	for route := tail.NewRouter(nil, stores, path, 0); len(lines) > 0; {
		to, run, err := tail.Next(ctx, route, lines)
		if err != nil {
			return nil, err
		}
		parts, lines = append(parts, part{to, run}), lines[len(run):]
	}
	if len(parts) == 0 {
		parts = []part{{}}
	}
	if parts[0].store == nil { // then no line names one
		to, err := stores(ctx, "")
		if err != nil {
			return nil, err
		}
		parts[0].store = to
	}
	return parts, nil
}

// parseLine decodes a transcript line, keeping undecodable text as {"raw": line}.
func parseLine(raw string) any {
	var v any
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return map[string]any{"raw": raw}
	}
	return v
}
