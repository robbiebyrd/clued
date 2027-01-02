package backfill

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"path/filepath"
	"slices"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock"
	"github.com/robbiebyrd/clued/mind-palace/session/modeltrack"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
	"github.com/robbiebyrd/clued/mind-palace/session/tail"
)

// CodexStats is the report of RunCodex.
type CodexStats struct {
	// Files is the rollout files found, and Sessions the sessions they belong
	// to, without those left out and those of files that were not tried.
	Files    int `json:"files"`
	Sessions int `json:"sessions"`
	// Lines and SubagentLines are what this run wrote, without the lines too
	// large to store.
	Lines         int `json:"lines"`
	SubagentLines int `json:"subagent_lines"`
	// LeftOut is the sessions that are excluded or stored under another
	// account.
	LeftOut  int `json:"left_out"`
	TooLarge int `json:"too_large,omitempty"`
	// ContentLeftOut is the lines that are not stored because the settings store no
	// content. Lines and SubagentLines leave them out.
	ContentLeftOut redact.ContentLeftOut `json:"content_left_out,omitempty,omitzero"` // session.JSONTimes reads omitempty
	// Unfinished is the files without a whole first line.
	Unfinished int `json:"unfinished,omitempty"`
	// Compressed is the .jsonl.zst files, which are not read.
	Compressed int `json:"compressed"`
	// NotTried is the files that were left when the store did not answer.
	NotTried int `json:"not_tried,omitempty"`
	// Stopped is the files that are not stored, or not to their end, and why,
	// and the folders that cannot be read.
	Stopped []daemonsock.CodexStopped `json:"stopped"`
}

// Changing is the reason for a file that changed at each try. The others are
// those of package codex.
const Changing = "changing"

// codexTries is how often a file is tried that another process stores at the
// same moment.
const codexTries = 3

// codexSlack is for a file's time, which can be a little before the write.
const codexSlack = 100 * time.Millisecond

// storeErrors is after how many store errors in a row RunCodex asks whether the
// store still answers.
const storeErrors = 5

// RunCodex stores every rollout file under c.Root, in the order of the times
// in their names, with the rules of package codex. c has all but Stored and
// Past, which RunCodex sets. A nil logger uses slog.Default().
//
// A file that cannot be stored is named in Stopped and the others go on; a
// failure of the file system or the store is logged too. When the store does
// not answer at all, the files that are left are not tried. RunCodex returns an
// error only when the folder cannot be listed or ctx is cancelled. Lines that
// are stored already are not written again, so a run beside the daemon, or
// after one that was cut off, adds what is missing.
//
// It replays history: it publishes no event (session.WithReplay), sets no
// live state, records no limits samples, and dates a session by its last line,
// not by its file, which can be a copy made today.
func RunCodex(ctx context.Context, c *codex.Capture, logger *slog.Logger) (CodexStats, error) {
	ctx = session.WithReplay(ctx)
	if logger == nil {
		logger = slog.Default()
	}
	r := &codexRun{Capture: c, log: logger, stats: CodexStats{Stopped: []daemonsock.CodexStopped{}},
		ends: map[string]codexEnd{}, sessions: map[string]bool{}, models: map[string]*string{}}
	c.Past = true
	c.Stored = func(f *codex.Rollout, b codex.Batch) { r.stored(ctx, f, b) }

	listed := time.Now()
	all, err := c.Root.ListAll()
	if err != nil {
		return r.stats, fmt.Errorf("the Codex sessions folder cannot be read: %w", err)
	}
	r.all, r.now, r.listed, r.stats.Compressed = all, all, listed, len(all.Compressed)
	for _, u := range all.Unread {
		r.failed(codex.NewRollout(u.Rel), codex.Unreadable, u.Err)
	}
	slices.SortFunc(r.all.Files, func(a, b codex.File) int {
		return cmp.Or(cmp.Compare(filepath.Base(a.Rel), filepath.Base(b.Rel)), cmp.Compare(a.Rel, b.Rel))
	})
	for i, f := range r.all.Files {
		if ctx.Err() != nil {
			break
		}
		_, _ = r.End(ctx, f.Rel) // counted there
		if r.storeErrors < storeErrors {
			continue
		}
		r.storeErrors = 0
		if err := session.Answers(ctx, r.Store, r.AccountID); err != nil {
			r.notTried(ctx, r.all.Files[i+1:], err)
			break
		}
	}
	for _, kept := range r.sessions {
		if kept {
			r.stats.Sessions++
		} else {
			r.stats.LeftOut++
		}
	}
	if r.stats.LeftOut > 0 {
		logger.Warn("backfill left out sessions that are excluded or stored under another account", "sessions", r.stats.LeftOut, "first_session_id", r.firstOut)
	}
	return r.stats, ctx.Err()
}

// codexRun is one RunCodex. It is the codex.Others of its Capture.
type codexRun struct {
	*codex.Capture
	log   *slog.Logger
	stats CodexStats
	all   codex.Listing // the root at the start, its files by name
	// now is the root as it was listed last, at the time listed.
	now    codex.Listing
	listed time.Time
	ends   map[string]codexEnd // the files that were stored, or tried
	// sessions is false for one that is left out.
	sessions map[string]bool
	firstOut string
	// models is the model last seen of each session that had none, and nil
	// for one that had.
	models map[string]*string
	// storeErrors is the store errors since a file was stored.
	storeErrors int
}

// codexEnd is what End returned for a file.
type codexEnd struct {
	seq int
	err error
}

// Files is a part of codex.Others. The files are listed once in a run, and again
// for one that changed since.
func (r *codexRun) Files(changed time.Time) (codex.Listing, error) {
	if r.now.Gone || !changed.Before(r.listed.Add(-codexSlack)) {
		at := time.Now()
		all, err := r.Root.ListAll()
		if err != nil {
			return all, err
		}
		r.now, r.listed = all, at
	}
	return r.now, nil
}

// End is a part of codex.Others. It stores each file once.
func (r *codexRun) End(ctx context.Context, rel string) (int, error) {
	if e, done := r.ends[rel]; done {
		return e.seq, e.err
	}
	f := codex.NewRollout(rel)
	own := r.Store
	err := r.inFolder(ctx, f)
	defer func() { r.Store = own }()
	if err == nil {
		err = r.pull(ctx, f)
	}
	if ctx.Err() != nil {
		return 0, ctx.Err()
	}
	if err == nil {
		r.keepModel(ctx, f)
	}
	r.count(f, err)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, err // it can be back when the next file of its thread needs it
	}
	r.ends[rel] = codexEnd{f.FirstSeq + f.Lines, err}
	return f.FirstSeq + f.Lines, err
}

// inFolder makes Store that of the folder in which the file's session began, since Pull
// begins with the session's record. What the first line lacks is left to Pull to report.
func (r *codexRun) inFolder(ctx context.Context, f *codex.Rollout) error {
	if r.StoreFor == nil {
		return nil
	}
	m, err := r.Root.Meta(f.Rel)
	if err != nil {
		return nil
	}
	to, err := r.StoreFor(ctx, m.Cwd)
	if err != nil {
		f.Meta = m // the report names the session
		return err
	}
	r.Store = to
	return nil
}

// pull stores the file. The daemon can store files of the same session at the
// same time: when it has written its list of files over this one's, or more
// lines than the file had here, the file is tried again.
func (r *codexRun) pull(ctx context.Context, f *codex.Rollout) error {
	for try := 1; ; try++ {
		err := r.Pull(ctx, f, r)
		var stopped *codex.Stopped
		again := errors.Is(err, codex.ErrWait)
		if errors.As(err, &stopped) && stopped.Reason == codex.NotTaken {
			_, err := r.Store.GetSession(ctx, r.AccountID, f.SessionID)
			if errors.Is(err, session.ErrNotFound) {
				return errNotTaken
			}
			again = err == nil
		}
		if !again || try == codexTries {
			return err
		}
	}
}

// count adds a file to the report.
func (r *codexRun) count(f *codex.Rollout, err error) {
	if errors.Is(err, fs.ErrNotExist) {
		return // it went away since the folder was listed
	}
	r.stats.Files++
	if _, known := r.sessions[f.SessionID]; !known && f.SessionID != "" {
		r.sessions[f.SessionID] = true
	}
	var stopped *codex.Stopped
	switch {
	case err == nil:
		r.storeErrors = 0
	case errors.Is(err, codex.ErrUnfinished):
		r.stats.Unfinished++
	case errors.Is(err, codex.ErrExcluded), errors.Is(err, errNotTaken):
		r.sessions[f.SessionID] = false
		r.firstOut = cmp.Or(r.firstOut, f.SessionID)
	case errors.As(err, &stopped):
		r.stop(f, stopped.Reason)
	case errors.Is(err, codex.ErrWait):
		r.stop(f, Changing)
	default:
		reason := codex.Failure(err)
		if reason == codex.StoreError {
			r.storeErrors++
		}
		r.failed(f, reason, err)
	}
}

// notTried counts the files that are left when the store does not answer.
func (r *codexRun) notTried(ctx context.Context, left []codex.File, err error) {
	if ctx.Err() != nil {
		return
	}
	for _, f := range left {
		if _, tried := r.ends[f.Rel]; !tried {
			r.stats.NotTried++
		}
	}
	r.stats.Files += r.stats.NotTried
	r.log.Error("the store does not answer; run the backfill again for the files that are left", "not_tried", r.stats.NotTried, "error", err)
}

// failed adds a file or a folder to Stopped, and logs the error.
func (r *codexRun) failed(f *codex.Rollout, reason string, err error) {
	r.log.Error("backfill error", "file", f.Rel, "error", err)
	r.stop(f, reason)
}

// stop adds a file to Stopped.
func (r *codexRun) stop(f *codex.Rollout, reason string) {
	thread := f.ThreadID
	if thread == "" {
		thread, _ = codex.ThreadOf(filepath.Base(f.Rel))
	}
	r.stats.Stopped = append(r.stats.Stopped, daemonsock.CodexStopped{SessionID: f.SessionID, ThreadID: thread, File: f.Rel, Reason: reason})
}

// stored counts a batch that the store took, and records the models its lines
// name for a session that had none: each switch is an event. It is not done for
// a session with a model, whose switches the hooks or the daemon record.
func (r *codexRun) stored(ctx context.Context, f *codex.Rollout, b codex.Batch) {
	n := 0
	for _, l := range b.Lines {
		if !slices.Contains(b.TooLarge, f.FirstSeq+l.N) {
			n++
		}
	}
	r.stats.TooLarge += len(b.TooLarge)
	lines, subagentLines := &r.stats.Lines, &r.stats.SubagentLines
	if redact.LeavesContentOut(r.Store) { // that of the batch
		lines, subagentLines = &r.stats.ContentLeftOut.Lines, &r.stats.ContentLeftOut.SubagentLines
	}
	if f.Subagent {
		*subagentLines += n
		return
	}
	*lines += n

	last, known := r.models[f.SessionID]
	if !known {
		d, err := r.Store.GetSession(ctx, r.AccountID, f.SessionID)
		if err != nil {
			r.modelFailed(ctx, f, err)
			return
		}
		if model, _ := d.String("model"); model == "" {
			last = &model
		}
		r.models[f.SessionID] = last
	}
	if last != nil {
		model, err := modeltrack.Lines(ctx, r.Store, r.AccountID, b.Transcript, *last)
		*last = model
		r.modelFailed(ctx, f, err)
	}
}

// keepModel sets the model that the file ends with, when stored has not done
// it and no newer one is known: the session had one, or a run was cut off
// between the lines and their model.
func (r *codexRun) keepModel(ctx context.Context, f *codex.Rollout) {
	if last := r.models[f.SessionID]; f.Subagent || last != nil && *last != "" {
		return
	}
	d, err := r.Store.GetSession(ctx, r.AccountID, f.SessionID)
	if err != nil {
		r.modelFailed(ctx, f, err)
		return
	}
	known, _ := d.String("model")
	set, _ := d["model_changed_at"].(time.Time)
	model, at, err := r.lastModel(f, set)
	if err == nil && known == "" {
		at = cmp.Or(at, f.LastAt) // for lines without a time
	}
	if err == nil && model != known && !at.IsZero() {
		_, err = modeltrack.Observe(ctx, r.Store, r.AccountID, f.SessionID, model, -1, at, modeltrack.SourceTranscript)
	}
	r.modelFailed(ctx, f, err)
}

// lastModel is the model that the file ends with, by the rule of
// modeltrack.Lines. at is the time of the first line later than since that
// names it, with no other model after that line; zero when there is none.
func (r *codexRun) lastModel(f *codex.Rollout, since time.Time) (model string, at time.Time, err error) {
	err = r.Root.EachLine(f.Rel, f.Offset, func(n int, text []byte) {
		if !bytes.Contains(text, []byte(`"model"`)) { // to decode only a few
			return
		}
		named, when := modeltrack.Named(session.TranscriptLine{SessionID: f.SessionID, Agent: session.AgentCodex, Seq: f.FirstSeq + n, Line: tail.DecodeLine(string(text))})
		if named == "" {
			return
		}
		if named != model {
			model, at = named, time.Time{}
		}
		if at.IsZero() && when.After(since) {
			at = when
		}
	})
	return model, at, err
}

// modelFailed logs that a session's model could not be recorded. Its lines are
// stored all the same.
func (r *codexRun) modelFailed(ctx context.Context, f *codex.Rollout, err error) {
	if err != nil && ctx.Err() == nil {
		r.log.Error("record session model failed", "session_id", f.SessionID, "error", err)
	}
}
