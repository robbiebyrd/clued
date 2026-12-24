// Package backfill loads existing transcripts into a session store: Claude
// Code's from the projects directory (Run), and Codex's rollout files
// (RunCodex).
package backfill

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/linebatch"
	"github.com/robbiebyrd/clued/mind-palace/session/modeltrack"
	"github.com/robbiebyrd/clued/mind-palace/session/sidecar"
)

const concurrency = 5

// GitInfo returns the git origin URL and branch of dir, or empty strings when unknown.
type GitInfo func(ctx context.Context, dir string) (origin, branch string)

// Stats counts the sessions found, without those left out, the transcript
// lines upserted, the sessions left out because the store does not take
// them, and the lines skipped because they are too large to store.
type Stats struct {
	Sessions, Lines, LeftOut, TooLarge int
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
// one warning names the first of them. Run returns an error only when ctx is
// cancelled. Every write is made under session.WithReplay: backfill replays
// history, so it publishes no events, however often it runs.
func Run(ctx context.Context, store session.Store, projectsDir, accountID string, git GitInfo, logger *slog.Logger) (Stats, error) {
	ctx = session.WithReplay(ctx)
	if logger == nil {
		logger = slog.Default()
	}
	transcripts := findTranscripts(projectsDir)

	var lines, tooLarge atomic.Int64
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
			stored, large, err := processSession(ctx, store, t, accountID, git)
			if errors.Is(err, errNotTaken) {
				leftOut[i] = true
				return
			}
			if err != nil {
				logger.Error("backfill error", "file", t.filePath, "error", err)
				return
			}
			lines.Add(int64(stored))
			tooLarge.Add(int64(large))
		}()
	}
	wg.Wait()

	stats := Stats{Lines: int(lines.Load()), TooLarge: int(tooLarge.Load())}
	first := ""
	for i, out := range leftOut {
		if !out {
			continue
		}
		if stats.LeftOut++; stats.LeftOut == 1 {
			first = transcripts[i].sessionID
		}
	}
	stats.Sessions = len(transcripts) - stats.LeftOut
	if stats.LeftOut > 0 {
		logger.Warn("backfill left out sessions that are excluded or stored under another account", "sessions", stats.LeftOut, "first_session_id", first)
	}
	logger.Info("backfill complete", "sessions", stats.Sessions, "lines", stats.Lines, "left_out", stats.LeftOut, "too_large", stats.TooLarge)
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

// processSession stores one session and returns how many of its lines are
// stored and how many are too large for that.
func processSession(ctx context.Context, store session.Store, t transcript, accountID string, git GitInfo) (stored, tooLarge int, err error) {
	info, err := os.Stat(t.filePath)
	if err != nil {
		return 0, 0, err
	}
	content, err := os.ReadFile(t.filePath)
	if err != nil {
		return 0, 0, err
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
		return 0, 0, err
	}
	known, err := store.GetSession(ctx, accountID, t.sessionID)
	if errors.Is(err, session.ErrNotFound) {
		// Without its session nothing else is stored: the lines would be a
		// part no one can read as a session.
		return 0, 0, errNotTaken
	}
	if err != nil {
		return 0, 0, err
	}
	if err := store.TouchSession(ctx, accountID, t.sessionID, last); err != nil {
		return 0, 0, err
	}
	if len(batch) == 0 {
		return 0, 0, nil
	}
	for _, part := range linebatch.Split(batch) {
		refused, err := linebatch.Refused(store.UpsertTranscriptLines(ctx, part))
		if err != nil {
			return 0, 0, err
		}
		tooLarge += len(refused)
	}
	// The whole transcript is replayed, so the model is tracked only for a
	// session whose model is not known yet; a later run would otherwise
	// record the session's switches again. An empty model is read again: a
	// live hook may have set it while the lines were stored.
	if model, _ := known.String("model"); model == "" {
		if known, err = store.GetSession(ctx, accountID, t.sessionID); err != nil {
			return 0, 0, err
		}
	}
	if model, _ := known.String("model"); model == "" {
		if _, err := modeltrack.Lines(ctx, store, accountID, batch, ""); err != nil {
			return 0, 0, err
		}
	}
	if err := (&sidecar.Tracker{}).Lines(ctx, store, accountID, t.sessionID, batch); err != nil {
		return 0, 0, err
	}
	return len(batch) - tooLarge, tooLarge, nil
}

// parseLine decodes a transcript line, keeping undecodable text as {"raw": line}.
func parseLine(raw string) any {
	var v any
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return map[string]any{"raw": raw}
	}
	return v
}
