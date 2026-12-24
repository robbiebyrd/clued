package backfill

import (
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
)

// CodexStats is the report of RunCodex.
type CodexStats struct {
	// Files is the rollout files found, and Sessions the sessions they belong
	// to, without those left out.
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
	// Unfinished is the files without a whole first line.
	Unfinished int `json:"unfinished,omitempty"`
	// Compressed is the .jsonl.zst files, which are not read.
	Compressed int `json:"compressed"`
	// Stopped is the files that are not stored, or not to their end, and why.
	Stopped []daemonsock.CodexStopped `json:"stopped"`
}

// Changing is the reason for a file that changed at each try. The others are
// those of package codex.
const Changing = "changing"

// codexTries is how often a file is tried that another process stores at the
// same moment.
const codexTries = 3

// RunCodex stores every rollout file under c.Root, in the order of the times
// in their names, with the rules of package codex. c has all but Stored and
// Past, which RunCodex sets. A nil logger uses slog.Default().
//
// A file that cannot be stored is named in Stopped and the others go on; a
// failure of the file system or the store is logged too. RunCodex returns an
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

	var err error
	if r.files, err = c.Root.List(); err == nil {
		r.stats.Compressed, err = c.Root.Compressed()
	}
	if err != nil {
		return r.stats, fmt.Errorf("the Codex sessions folder cannot be read: %w", err)
	}
	slices.SortFunc(r.files, func(a, b codex.File) int {
		return cmp.Or(cmp.Compare(filepath.Base(a.Rel), filepath.Base(b.Rel)), cmp.Compare(a.Rel, b.Rel))
	})
	for _, f := range r.files {
		if ctx.Err() != nil {
			break
		}
		_, _ = r.End(ctx, f.Rel) // counted there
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
	files []codex.File
	ends  map[string]codexEnd // the files that were stored, or tried
	// sessions is false for one that is left out.
	sessions map[string]bool
	firstOut string
	// models is the model last seen of each session that had none, and nil
	// for one that had.
	models map[string]*string
}

// codexEnd is what End returned for a file.
type codexEnd struct {
	seq int
	err error
}

// Files is a part of codex.Others: the files are listed once in a run.
func (r *codexRun) Files() ([]codex.File, error) { return r.files, nil }

// End is a part of codex.Others. It stores each file once.
func (r *codexRun) End(ctx context.Context, rel string) (int, error) {
	if e, done := r.ends[rel]; done {
		return e.seq, e.err
	}
	f := codex.NewRollout(rel)
	err := r.pull(ctx, f)
	if ctx.Err() != nil {
		return 0, ctx.Err()
	}
	if err == nil {
		r.keepModel(ctx, f)
	}
	r.count(f, err)
	r.ends[rel] = codexEnd{f.FirstSeq + f.Lines, err}
	return f.FirstSeq + f.Lines, err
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
	reason := ""
	var stopped *codex.Stopped
	switch {
	case err == nil:
		return
	case errors.Is(err, codex.ErrUnfinished):
		r.stats.Unfinished++
		return
	case errors.Is(err, codex.ErrExcluded), errors.Is(err, errNotTaken):
		r.sessions[f.SessionID] = false
		r.firstOut = cmp.Or(r.firstOut, f.SessionID)
		return
	case errors.As(err, &stopped):
		reason = stopped.Reason
	case errors.Is(err, codex.ErrWait):
		reason = Changing
	default:
		reason = codex.Failure(err)
		r.log.Error("backfill error", "file", f.Rel, "error", err)
	}
	thread := f.ThreadID
	if thread == "" {
		thread, _ = codex.ThreadOf(filepath.Base(f.Rel))
	}
	r.stats.Stopped = append(r.stats.Stopped, daemonsock.CodexStopped{SessionID: f.SessionID, ThreadID: thread, File: f.Rel, Reason: reason})
}

// stored counts a batch that is in the store, and records the models its lines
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
	if f.Subagent {
		r.stats.SubagentLines += n
		return
	}
	r.stats.Lines += n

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
	if last := r.models[f.SessionID]; f.Subagent || f.Model == "" || last != nil && *last != "" {
		return
	}
	d, err := r.Store.GetSession(ctx, r.AccountID, f.SessionID)
	if err != nil {
		r.modelFailed(ctx, f, err)
		return
	}
	model, _ := d.String("model")
	if set, _ := d["model_changed_at"].(time.Time); model == f.Model || model != "" && !f.LastAt.After(set) {
		return
	}
	_, err = modeltrack.Observe(ctx, r.Store, r.AccountID, f.SessionID, f.Model, -1, f.LastAt, modeltrack.SourceTranscript)
	r.modelFailed(ctx, f, err)
}

// modelFailed logs that a session's model could not be recorded. Its lines are
// stored all the same.
func (r *codexRun) modelFailed(ctx context.Context, f *codex.Rollout, err error) {
	if err != nil && ctx.Err() == nil {
		r.log.Error("record session model failed", "session_id", f.SessionID, "error", err)
	}
}
