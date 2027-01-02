package cli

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
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/collect/prime"
	"github.com/robbiebyrd/clued/mind-palace/remote"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
	"github.com/robbiebyrd/clued/mind-palace/session/catchup"
	"github.com/robbiebyrd/clued/mind-palace/session/codesync"
	"github.com/robbiebyrd/clued/mind-palace/session/exclusion"
	"github.com/robbiebyrd/clued/mind-palace/session/gitinfo"
	"github.com/robbiebyrd/clued/mind-palace/session/hostinfo"
	"github.com/robbiebyrd/clued/mind-palace/session/ingest"
	"github.com/robbiebyrd/clued/mind-palace/session/limits"
	"github.com/robbiebyrd/clued/mind-palace/session/links"
	"github.com/robbiebyrd/clued/mind-palace/session/otel"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
	"github.com/robbiebyrd/clued/mind-palace/session/remotesession"
	"github.com/robbiebyrd/clued/mind-palace/session/repocall"
	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
	"github.com/robbiebyrd/clued/mind-palace/session/wal"
	"github.com/robbiebyrd/clued/mind-palace/timescale"
)

// otelBudget bounds the trace export a SessionEnd capture runs.
const otelBudget = 3 * time.Second * timescale.Factor

// relayBudget bounds one remote capture end to end: the event insert, the
// catch-up and the WAL flush share it, and whatever is left when it ends is
// retried by the next hook.
const relayBudget = 5 * time.Second * timescale.Factor

// warmBudget caps the warming of the context cache.
const warmBudget = 2 * time.Second * timescale.Factor

// catchupDirName is the directory under the config directory that keeps the
// per-session catch-up state and lock files.
const catchupDirName = exclusion.DirName

// captureRemote is the remote-mode capture of one event: it stores the
// event on the clued server under the token's account, tracks its session,
// pushes the transcript lines and artifact files written since the previous
// hook (always, including Stop and SessionEnd) and replays the write-ahead
// log. For SessionEnd it then sends the session's trace, and with codeSync
// on it syncs the worktree's source files to the server's code store for
// the events that change them (SessionStart, SessionEnd, PostToolUse of
// Write, Edit, MultiEdit, NotebookEdit and Bash, FileChanged, Stop,
// SubagentStop, CwdChanged, WorktreeCreate, WorktreeRemove; for any agent:
// session.start, session.end, a tool.post that wrote, edited, deleted or
// moved a file or ran a shell command, file.edited, agent.stop,
// subagent.stop, cwd.changed, worktree.create, worktree.remove), last and with
// what is left of the budget, at most 3 s. Everything shares a 5 s budget.
// A problem is returned as one error (a failed insert is buffered in the
// WAL, a failed catch-up resumes from the same place next time, lines too
// large to store are counted and passed) and so is one line in hook.log; the
// event doc already carries clued_agent, which ingest records as the session's
// agent (relayAgentNote notes, once, a server that drops it). The catch-up's
// refusal of another agent's transcript outside the projects directory is no
// problem (expectedCatchupRefusal). With codexCapture on, an event of Codex
// sends the lines of Codex's rollout files instead (relayCodex).
func (a *App) captureRemote(parent context.Context, cfg session.Config, ev *agenthook.Event, event session.Doc) error {
	ctx, cancel := context.WithTimeout(parent, relayBudget)
	defer cancel()
	configDir := filepath.Dir(absPath(a.sess.configPath))
	name, sid := ev.NativeName, ev.Session.ID
	if !session.SafeID(sid) {
		return unsafeSession(ev)
	}
	defer a.closeSessionStore()
	store, err := a.sessionStore(ctx)
	if err != nil {
		return fmt.Errorf("%s session=%s: open remote store: %w", name, sid, err)
	}

	problems := a.relayProblems()
	svc, excluded := relayService(cfg, configDir, store, problems)
	a.storeByFolder(svc)
	svc.Session, svc.Folder = sid, callFolder(ev)
	host, accountID := svc.Host, svc.AccountID
	tr, err := svc.Handle(ctx, event)
	if err != nil && !errors.Is(err, codex.ErrExcluded) { // that is noted once
		problems.add(err.Error()) // ErrBuffered included: the event is safe, the outage is worth a line
	}
	a.relayAgentNote(ctx, cfg, configDir, ev, problems)
	if cfg.CodexCapture && cfg.CodexSessionsDir != "" && ev.Agent == session.AgentCodex {
		relayCodex(ctx, cfg, configDir, svc, event, problems)
	} else if tr.SessionID != "" && tr.TranscriptPath != "" && !errors.Is(err, catchup.ErrUntold) {
		paths := catchup.Paths{
			SessionID: tr.SessionID, AccountID: accountID, Transcript: tr.TranscriptPath,
			ProjectsDir: cfg.ProjectsDir, FileHistoryDir: cfg.FileHistoryDir, Host: &host,
			Exclusion: excluded, StoreFor: svc.StoreFor, Over: a.proc.NothingMore, Last: ev.Kind == agenthook.KindSessionEnd,
		}
		rep, err := catchup.Run(ctx, store, paths, filepath.Join(configDir, catchupDirName))
		// Such a line is passed for good, so this is the only word on it.
		problems.tooLarge(rep.TooLarge)
		if err != nil && !expectedCatchupRefusal(ev, err) && !errors.Is(err, codex.ErrExcluded) {
			problems.add("catch-up: " + err.Error())
		}
	}
	if err := svc.FlushWAL(ctx); err != nil {
		problems.add("WAL flush: " + err.Error())
	}
	// The session's trace goes out once its end and last lines are on the
	// server, or wait, unless something above found that it was in an excluded
	// folder.
	left := func() bool {
		if svc.MayStore == nil {
			return false
		}
		if errors.Is(svc.MayStore(ctx, wal.From(event, callFolder(ev))), codex.ErrExcluded) || excluded.Excluded(sid) {
			return true
		}
		// An event that names the folder itself waits when that cannot be kept, and
		// says it for one that names none.
		return ev.Agent == session.AgentCodex &&
			errors.Is(svc.MayStore(ctx, session.Doc{"session_id": sid, "clued_agent": ev.Agent}), codex.ErrExcluded)
	}
	if exp := otel.New(cfg); exp != nil && ev.Kind == agenthook.KindSessionEnd && tr.SessionID != "" && a.proc.NothingMore() == nil && !left() {
		otelCtx, cancel := context.WithTimeout(ctx, otelBudget)
		if _, err := exp.ExportSession(otelCtx, store, accountID, tr.SessionID); err != nil {
			problems.add("OpenTelemetry: " + err.Error())
		}
		cancel()
	}
	// Code sync runs last, with what is left of the budget; the cache
	// warming is its own listener (context-warm), after this one.
	if a.proc.NothingMore() == nil {
		a.relayCodeSync(ctx, cfg, configDir, ev, problems)
	}
	if msg := problems.String(); msg != "" {
		return fmt.Errorf("%s session=%s: %s", name, sid, msg)
	}
	return nil
}

// holdCapture is captureRemote in a call that holds back (HoldsBack): the event goes into
// the write-ahead log, and nothing else is done. beforeListeners has said why.
func (a *App) holdCapture(cfg session.Config, ev *agenthook.Event, event session.Doc) error {
	if !session.SafeID(ev.Session.ID) {
		return unsafeSession(ev)
	}
	svc := &ingest.Service{AccountID: session.AccountIDFor(cfg), Host: hostinfo.Read(), WALPath: cfg.WalPath,
		Session: ev.Session.ID, Folder: callFolder(ev)}
	if err := svc.Hold(event); err != nil {
		return fmt.Errorf("%s session=%s: the event is lost, it cannot be put into the write-ahead log: %w", ev.NativeName, ev.Session.ID, err)
	}
	return nil
}

// unsafeSession is the error for an event that is dropped. The server stores a hook
// event only under a session id that is a single path element (it names files on both
// sides). One that is not would be refused for good, and buffering it would replay that
// refusal on every hook.
func unsafeSession(ev *agenthook.Event) error {
	return fmt.Errorf("%s: session_id %q is not a single safe path element; event not stored", ev.NativeName, ev.Session.ID)
}

// callFolder is the folder of the event: the one it names, and else that in which the
// agent ran the hook. It is "" when that is not known either.
func callFolder(ev *agenthook.Event) string {
	if ev.Session.CWD != "" {
		return ev.Session.CWD
	}
	dir, _ := os.Getwd()
	return dir
}

// storeByFolder has what svc sends beside the hook's own event, the waiting events and
// the lines of the transcripts and of Codex's files, go out under the settings of its own
// repository. Without an identity of the server nothing is set for any.
func (a *App) storeByFolder(svc *ingest.Service) {
	if _, linked := reposettings.IdentityOf(a.sessionConfig()); linked {
		svc.StoreFor, svc.LinksFor, svc.Over = a.proc.StoreFor, a.proc.LinksFor, a.proc.NothingMore
	}
}

// relayService stores events on the clued server, or else in the write-ahead
// log. excluded is what its MayStore asks of sessions that are not Codex's, nil
// without excludePaths.
func relayService(cfg session.Config, configDir string, store session.Store, problems *problems) (svc *ingest.Service, excluded *catchup.Exclusion) {
	excluded = relayExclusion(cfg, configDir, store, problems)
	return &ingest.Service{
		Store:     store,
		AccountID: session.AccountIDFor(cfg),
		Host:      hostinfo.Read(),
		Git: func(ctx context.Context, dir string) (string, string) {
			return gitinfo.Origin(ctx, dir), gitinfo.Branch(ctx, dir)
		},
		Logger:  slog.New(problems),
		WALPath: cfg.WalPath,
		Timeout: relayBudget,
		Remote:  true,
		Links:   links.ScannerFor(cfg),

		MayStore: relayMayStore(cfg, configDir, excluded, problems),
	}, excluded
}

// codexBudget is the part of relayBudget that the catch-up of Codex may take,
// so that the WAL flush, the trace and the code sync have some left while a
// large rollout is sent.
const codexBudget = 3 * time.Second * timescale.Factor

// codexLookBudget is the part of relayBudget in which it has to be told whether
// an event's session was in an excluded folder.
var codexLookBudget = time.Second * timescale.Factor

// relayExclusion is what the hooks know of the sessions of Claude Code that were in
// an excluded folder, nil without excludePaths. store has the sessions' records; it
// can be nil for events that name their folder.
func relayExclusion(cfg session.Config, configDir string, store session.Store, problems *problems) *catchup.Exclusion {
	e := catchup.NewExclusion(cfg.ExcludePaths, cfg.ProjectsDir, filepath.Join(configDir, catchupDirName))
	if e == nil {
		return nil
	}
	e.Note = func(text string) { problems.add("catch-up: " + text) }
	e.Waiting = func(visit func(sessionID, cwd string)) { wal.Waiting(cfg.WalPath, visit) }
	if store != nil {
		e.Cwd = func(ctx context.Context, sessionID string) (string, error) {
			doc, err := store.GetSession(ctx, session.AccountIDFor(cfg), sessionID)
			if err != nil && !errors.Is(err, session.ErrNotFound) {
				return "", err
			}
			cwd, _ := doc.String("cwd")
			return cwd, nil
		}
	}
	return e
}

// relayMayStore is the ingest.Service.MayStore of a relay with excludePaths: no
// hook event of a session goes out once the session was in such a folder
// (catchup.Codex.MayStore, and catchup.Exclusion.MayStore for the others). One of
// which that cannot be told in time waits in the write-ahead log. With codexCapture
// off no rollout file is read for it.
func relayMayStore(cfg session.Config, configDir string, excluded *catchup.Exclusion, problems *problems) func(context.Context, session.Doc) error {
	c := relayCatchup(cfg, configDir, &ingest.Service{}, problems)
	if c.Excluded == nil || excluded == nil {
		return nil
	}
	if !cfg.CodexCapture {
		c.Root = ""
	}
	return func(ctx context.Context, event session.Doc) error {
		ctx, cancel := context.WithTimeout(ctx, codexLookBudget)
		defer cancel()
		rep, err := c.MayStore(ctx, event)
		problems.codex(rep)
		if err != nil {
			return err
		}
		return excluded.MayStore(ctx, event)
	}
}

// mayStore is relayMayStore for a command that has no hook.log.
func (a *App) mayStore(cfg session.Config, store session.Store) func(context.Context, session.Doc) error {
	configDir, problems := filepath.Dir(absPath(a.sess.configPath)), a.relayProblems()
	return relayMayStore(cfg, configDir, relayExclusion(cfg, configDir, store, problems), problems)
}

// sampleReserve is the time that a limits sample needs at least.
const sampleReserve = time.Second

// relayCodex sends the rollout lines that the server lacks (catchup.Codex):
// first those of the files the event names, then those of other files that
// changed. It never fails the hook.
func relayCodex(ctx context.Context, cfg session.Config, configDir string, svc *ingest.Service, event session.Doc, problems *problems) {
	var paths []string
	// An event inside a subagent names the subagent's file, and its last one
	// both files.
	for _, key := range []string{"transcript_path", "agent_transcript_path"} {
		if path, _ := event.String(key); path != "" {
			paths = append(paths, path)
		}
	}
	c := relayCatchup(cfg, configDir, svc, problems)
	c.Paths, c.Budget = paths, codexBudget
	problems.codex(c.Run(ctx))
}

// codexLongBudget is how long the long try of a line may take.
const codexLongBudget = time.Minute

// relayCodexLong gives a rollout line that relayCodex had no time for its long
// try, when one is due. It comes last, in the background, so no agent and no
// other work of the hook waits for it.
func (a *App) relayCodexLong(ctx context.Context, cfg session.Config, configDir string, problems *problems) {
	if !relayCatchup(cfg, configDir, &ingest.Service{}, problems).LongDue() {
		return
	}
	defer a.closeSessionStore()
	store, err := a.sessionStore(ctx)
	if err != nil {
		problems.add("open remote store: " + err.Error())
		return
	}
	svc, _ := relayService(cfg, configDir, store, problems)
	a.storeByFolder(svc)
	c := relayCatchup(cfg, configDir, svc, problems)
	c.Budget = codexLongBudget
	problems.codex(c.RunLong(remote.WithTimeout(ctx, codexLongBudget)))
}

// relayCatchup is the catch-up of Codex, without the files and the time.
func relayCatchup(cfg session.Config, configDir string, svc *ingest.Service, problems *problems) catchup.Codex {
	return catchup.Codex{
		Store: svc.Store, StoreFor: svc.StoreFor, AccountID: svc.AccountID, Host: &svc.Host, Git: svc.Git,
		Root:         codex.Root(cfg.CodexSessionsDir),
		ExcludePaths: cfg.ExcludePaths, Excluded: redact.FolderRule(cfg.ExcludePaths),
		Waiting: exclusion.NewCodexWaiting(func(visit func(line []byte)) { _ = wal.WaitingEvents(cfg.WalPath, visit) }, redact.FolderRule(cfg.ExcludePaths)),
		Sample: func(ctx context.Context, st session.Store, in limits.Input, at time.Time) {
			to := svc
			if st != svc.Store {
				to = &ingest.Service{
					Store: st, AccountID: svc.AccountID, Host: svc.Host, Git: svc.Git, Logger: svc.Logger,
					WALPath: svc.WALPath, Timeout: svc.Timeout, Remote: svc.Remote, MayStore: svc.MayStore,
				}
			}
			if err := relaySample(ctx, to, statusStateDir(cfg), in, at); err != nil {
				problems.add("limits sample: " + err.Error())
			}
		},
		Server: cfg.ServerURL, StateDir: filepath.Join(configDir, catchupDirName),
	}
}

// relaySample stores a limits sample that Codex wrote at the time at, when it
// is due, by the rules and the state file of `hook status`. The store says what
// the last one was when that file does not.
func relaySample(ctx context.Context, svc *ingest.Service, stateDir string, in limits.Input, at time.Time) error {
	if err := in.Validate(); err != nil {
		return err
	}
	// An insert that is cut off can be stored and buffered both, so one that
	// has little time is left out: the next token_count gives a sample.
	if end, ok := ctx.Deadline(); ok && time.Until(end) < sampleReserve {
		return nil
	}
	last := limits.LoadState(stateDir, in.SessionID)
	if last == nil {
		var err error
		if last, err = limits.LastStored(ctx, svc.Store, svc.AccountID, in.SessionID); err != nil {
			return err // the next token_count gives one
		}
	}
	if last != nil && !at.After(last.At) {
		return nil // that sample was made of this line or of a later one
	}
	now := time.Now()
	sample := in.Sample(now)
	if !limits.Due(last, sample) {
		return nil
	}
	if _, err := svc.Handle(ctx, in.Event(now)); errors.Is(err, codex.ErrExcluded) {
		return nil
	} else if err != nil && !errors.Is(err, ingest.ErrBuffered) {
		return err
	}
	return limits.SaveState(stateDir, in.SessionID, sample)
}

// relayAgentNote notes, once per config directory and server, that the
// server drops the agent of another agent's session (an older server keeps
// the rest of it, so the session is listed as Claude Code's until the
// server is upgraded and session migrate session-agents relabels it). It
// asks the server only for such an event and only until an answer is kept
// under the config directory (remotesession.CheckAgentOnce); a failed
// check says nothing and is asked again next time.
func (a *App) relayAgentNote(ctx context.Context, cfg session.Config, configDir string, ev *agenthook.Event, problems *problems) {
	if session.RecordedAgent(ev.Agent) == "" {
		return
	}
	c, err := remote.New(cfg)
	if err != nil {
		return // the store opened with the same config; nothing to add
	}
	if note, err := remotesession.CheckAgentOnce(ctx, c, configDir); err == nil && note != "" {
		problems.add(note)
	}
}

// expectedCatchupRefusal reports whether the catch-up's error is the
// refusal every event of an agent other than Claude Code gets while
// codexCapture is off: its transcript (a Codex rollout under
// ~/.codex/sessions) is not under the projects directory, so there is
// nothing to push and nothing to retry, and
// a line in hook.log per event would only bury real problems. The event
// itself is stored by then. Claude Code's transcript is always under the
// projects directory, so its refusal stays a problem.
func expectedCatchupRefusal(ev *agenthook.Event, err error) bool {
	return ev.Agent != session.AgentClaudeCode && errors.Is(err, catchup.ErrOutsideProjects)
}

// relayCodeSync syncs the worktree an event changed (plan 0010, "Triggers
// in hook run --background") within what is left of the relay's budget, capped at
// codesync.DefaultBudget. Its failures are problems of the run; it never
// fails the hook.
func (a *App) relayCodeSync(ctx context.Context, cfg session.Config, configDir string, ev *agenthook.Event, problems *problems) {
	if !cfg.CodeSyncEnabled() || session.NoCapture() {
		return
	}
	req, removeRoot, ok := codeSyncRequest(ev)
	if !ok {
		return
	}
	budget := codesync.DefaultBudget
	if deadline, has := ctx.Deadline(); has {
		left := time.Until(deadline)
		if left <= 0 {
			return // spent: the next event picks the work up
		}
		budget = min(budget, left)
	}
	req.Budget = budget
	req.Config = cfg
	req.StateDir = codesync.StateDir(configDir)
	req.Log = func(msg string) { problems.add("code sync: " + msg) }
	if removeRoot != "" {
		if err := codesync.Remove(ctx, req, removeRoot); err != nil {
			problems.add("code sync: remove worktree: " + err.Error())
		}
		return
	}
	rep, err := codesync.Run(ctx, req)
	for _, w := range rep.Warnings {
		problems.add("code sync: " + w)
	}
	if err != nil {
		problems.add("code sync: " + err.Error())
	}
}

// relayWarm keeps the context cache of the event's project warm within what
// is left of the relay's budget, capped at warmBudget. Its failures are
// problems of the run.
func (a *App) relayWarm(ctx context.Context, ev *agenthook.Event, problems *problems) {
	root, ok := agenthook.WarmRoot(ev)
	if !ok || ctx.Err() != nil {
		return // nothing to warm, or spent: the next event picks it up
	}
	root = filepath.Clean(root)
	if !filepath.IsAbs(root) {
		return
	}
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, warmBudget)
	defer cancel()
	// Plans and stories are never cached, so their store is not opened.
	collector, closeAll := a.primeCollector(ctx, root, prime.Options{NoDocs: true})
	defer closeAll()
	if err := collector.Warm(ctx); err != nil {
		problems.add("context warm: " + err.Error())
	}
}

// codeSyncRequest maps a decoded hook event to the code sync it triggers: the
// request, or the worktree root a worktree.remove drops; ok is false for an
// event that changes no file (a tool.error among them: nothing was written).
// The paths are as the agent wrote them; Run keeps only those inside the
// worktree root.
func codeSyncRequest(ev *agenthook.Event) (req codesync.Request, removeRoot string, ok bool) {
	if ev == nil {
		return req, "", false
	}
	req.SessionID, req.Cwd = ev.Session.ID, ev.Session.CWD
	switch ev.Kind {
	case agenthook.KindSessionStart:
		// A full reconcile when the ref changed or the last one is older
		// than 6 hours (Run decides), else the pending queue.
		req.Touch = codesync.TouchStart
	case agenthook.KindSessionEnd:
		req.Touch = codesync.TouchEnd
	case agenthook.KindToolPost:
		t := ev.Tool
		if t == nil {
			return req, "", false
		}
		for _, f := range t.Files {
			switch f.Op {
			case agenthook.OpWrite, agenthook.OpEdit, agenthook.OpDelete, agenthook.OpMove:
				if f.Path != "" {
					req.Paths = append(req.Paths, f.Path)
				}
				if f.Op == agenthook.OpMove && f.From != "" {
					req.Paths = append(req.Paths, f.From)
				}
			}
		}
		if t.Kind == agenthook.ToolShell || t.FilesIncomplete {
			// mv, rm, generators, checkouts, and the HEAD and upstream
			// check after a commit, push, pull, fetch or reset; and a patch
			// whose files could not all be read.
			req.Status = true
		}
		if len(req.Paths) == 0 && !req.Status {
			return req, "", false
		}
	case agenthook.KindFileEdited:
		if ev.Tool == nil {
			return req, "", false
		}
		for _, f := range ev.Tool.Files {
			if f.Path != "" {
				req.Paths = append(req.Paths, f.Path)
			}
		}
		if len(req.Paths) == 0 {
			return req, "", false
		}
	case agenthook.KindAgentStop, agenthook.KindSubagentStop:
		req.Status = true
	case agenthook.KindCwdChanged:
		// Session.CWD is the new directory.
		if ev.Session.CWD == "" {
			return req, "", false
		}
		req.Touch = codesync.TouchStart
	case agenthook.KindWorktreeCreate:
		// The new worktree has no state yet, so its first run (here, or at
		// the first event inside it) is a full reconcile.
		dir := worktreePath(ev)
		if dir == "" {
			return req, "", false
		}
		req.Cwd = dir
		req.Full = true
	case agenthook.KindWorktreeRemove:
		dir := worktreePath(ev)
		if dir == "" || !filepath.IsAbs(dir) {
			return req, "", false
		}
		return req, filepath.Clean(dir), true
	default:
		return req, "", false
	}
	return req, "", true
}

// worktreePath is the worktree_path of a worktree event's payload (no
// neutral field carries it).
func worktreePath(ev *agenthook.Event) string {
	var p struct {
		WorktreePath string `json:"worktree_path"`
	}
	_ = json.Unmarshal(ev.Raw, &p)
	return p.WorktreePath
}

// problems collects what went wrong in one relay run: the relay's own
// notes and, as a slog.Handler, the errors the ingest service logs for the
// session bookkeeping it does not return. Warnings are dropped, since the
// buffered insert they describe is reported through ErrBuffered.
type problems struct {
	mu    sync.Mutex
	notes []string
	// once gets what says that data waits for the settings of its repository, in place of
	// notes: as long as that lasts each hook finds it again.
	once func(note string)
}

// relayProblems is the problems of a hook.
func (a *App) relayProblems() *problems {
	return &problems{once: func(note string) { a.proc.Problem(errors.New(note)) }}
}

func (p *problems) add(note string) {
	if p.once != nil && strings.Contains(note, repocall.ErrUntold.Error()) {
		p.once(note)
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.notes = append(p.notes, note)
}

// codex notes what a catch-up of Codex reports.
func (p *problems) codex(rep catchup.CodexReport) {
	p.tooLarge(rep.TooLarge)
	for _, note := range rep.Notes {
		p.add("catch-up: " + note)
	}
}

// tooLarge notes the lines that were passed for good.
func (p *problems) tooLarge(n int) {
	switch {
	case n == 1:
		p.add("catch-up: 1 line too large to store, skipped")
	case n > 1:
		p.add(fmt.Sprintf("catch-up: %d lines too large to store, skipped", n))
	}
}

// String joins the notes with "; ", empty when nothing went wrong.
func (p *problems) String() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return strings.Join(p.notes, "; ")
}

func (p *problems) Enabled(_ context.Context, level slog.Level) bool { return level >= slog.LevelError }

func (p *problems) Handle(_ context.Context, r slog.Record) error {
	var b strings.Builder
	b.WriteString(r.Message)
	r.Attrs(func(attr slog.Attr) bool {
		fmt.Fprintf(&b, " %s=%v", attr.Key, attr.Value)
		return true
	})
	p.add(b.String())
	return nil
}

func (p *problems) WithAttrs([]slog.Attr) slog.Handler { return p }
func (p *problems) WithGroup(string) slog.Handler      { return p }
