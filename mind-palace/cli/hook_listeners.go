package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/config"
	"github.com/robbiebyrd/clued/mind-palace/hookguard"
	"github.com/robbiebyrd/clued/mind-palace/kind"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/daemonstart"
	"github.com/robbiebyrd/clued/mind-palace/session/exclusion"
	"github.com/robbiebyrd/clued/mind-palace/store"
	"github.com/robbiebyrd/clued/mind-palace/timescale"
)

// The timeouts of the synchronous listeners. For one Codex event they add up
// (the dispatcher runs them one after the other), with the repocall.RenewTimeout of
// the step before them, and must stay within codex.EntryTimeout;
// TestCodexSyncDeadlinesFitTheEntryTimeout checks it.
const (
	writeGuardTimeout    = 2 * time.Second
	peerGuardTimeout     = 1 * time.Second
	stopGuardTimeout     = 2 * time.Second
	statusReviewTimeout  = 3 * time.Second
	cloudSettingsTimeout = 500 * time.Millisecond // of which repocall gives the file system and the writes a part
	primeTimeout         = 4 * time.Second        // primeBudget and a second to render
	captureTimeout       = 10 * time.Second
	contextWarmTimeout   = 3 * time.Second
	daemonStartTimeout   = 15 * time.Second
	oldMarkersTimeout    = 10 * time.Second
	codexLongTimeout     = 80 * time.Second // codexLongBudget, and the wait for the session's lock before it
	statusReviewInterval = 30 * time.Minute
)

// hookRegistry lists the listeners `hook run` dispatches to, whatever the
// agent: what an agent cannot honour is dropped from the merged reply.
func (a *App) hookRegistry() *agenthook.Registry {
	r := &agenthook.Registry{}
	for _, l := range []agenthook.Listener{
		{
			Name: "write-guard", Mode: agenthook.Sync, Priority: 10, Timeout: writeGuardTimeout,
			Kinds:       []agenthook.Kind{agenthook.KindToolPre},
			ToolKinds:   []agenthook.ToolKind{agenthook.ToolFileWrite, agenthook.ToolFileEdit, agenthook.ToolShell},
			NativeTools: map[string][]string{"claude-code": {"EnterPlanMode", "ExitPlanMode"}},
			Handle:      a.listenWriteGuard,
		},
		{
			Name: "peer-guard", Mode: agenthook.Sync, Priority: 20, Timeout: peerGuardTimeout, SkipNoCapture: true,
			Kinds:     []agenthook.Kind{agenthook.KindToolPre},
			ToolKinds: []agenthook.ToolKind{agenthook.ToolFileWrite, agenthook.ToolFileEdit},
			Handle:    a.listenPeerGuard,
		},
		{
			Name: "stop-guard", Mode: agenthook.Sync, Priority: 10, Timeout: stopGuardTimeout, SkipNoCapture: true,
			Kinds:  []agenthook.Kind{agenthook.KindAgentStop},
			Handle: a.listenStopGuard,
		},
		{
			Name: "status-review", Mode: agenthook.Sync, Priority: 10, Timeout: statusReviewTimeout, SkipNoCapture: true,
			Kinds:  []agenthook.Kind{agenthook.KindSessionStart, agenthook.KindPromptSubmitted},
			Handle: a.listenStatusReview,
		},
		{
			// Before the report, which gets what is left of the agent's context.
			Name: "cloud-settings", Mode: agenthook.Sync, Priority: 15, Timeout: cloudSettingsTimeout, SkipNoCapture: true,
			Kinds:  []agenthook.Kind{agenthook.KindSessionStart, agenthook.KindPromptSubmitted},
			Handle: a.listenCloudSettings,
		},
		{
			Name: "prime", Mode: agenthook.Sync, Priority: 20, Timeout: primeTimeout, SkipNoCapture: true,
			Kinds: []agenthook.Kind{agenthook.KindSessionStart},
			// The report is collected while the status review runs.
			Prepare: a.preparePrime,
			Handle:  a.listenPrime,
		},
		{
			// Codex has no session-start script: its session start starts the
			// daemon, before the capture posts the event to it.
			Name: "daemon-start", Mode: agenthook.Background, Priority: -10, Timeout: daemonStartTimeout, SkipNoCapture: true,
			Agents:  []string{"codex"},
			Kinds:   []agenthook.Kind{agenthook.KindSessionStart},
			Observe: a.listenDaemonStart,
		},
		{
			Name: "capture", Mode: agenthook.Background, Priority: 0, Timeout: captureTimeout, SkipNoCapture: true,
			Observe: a.listenCapture,
		},
		{
			// A tool.post only warms when the tool can have changed files; that
			// is checked in the listener, since a registry match on tool kinds
			// would also hold back the events that carry no tool.
			Name: "context-warm", Mode: agenthook.Background, Priority: 10, Timeout: contextWarmTimeout, SkipNoCapture: true,
			Kinds: []agenthook.Kind{
				agenthook.KindSessionStart, agenthook.KindPromptSubmitted, agenthook.KindToolPost,
				agenthook.KindFileEdited, agenthook.KindAgentStop, agenthook.KindCwdChanged,
			},
			Observe: a.listenContextWarm,
		},
		{
			Name: "old-markers", Mode: agenthook.Background, Priority: 15, Timeout: oldMarkersTimeout, SkipNoCapture: true,
			Kinds:   []agenthook.Kind{agenthook.KindSessionStart},
			Observe: a.listenOldMarkers,
		},
		{
			// After all others: it can take a minute.
			Name: "codex-long-try", Mode: agenthook.Background, Priority: 20, Timeout: codexLongTimeout, SkipNoCapture: true,
			Agents:  []string{"codex"},
			Observe: a.listenCodexLongTry,
		},
	} {
		l.Timeout *= timescale.Factor
		if err := r.Add(l); err != nil {
			panic(err) // the list above is fixed: a mistake in it shows in every test
		}
	}
	return r
}

// checkWrite is the write guard's rule; a test replaces it.
var checkWrite = hookguard.CheckWrite

// writeGuardPanicReason is the denial a panicking write guard gives.
const writeGuardPanicReason = "clued's write guard failed (see hook.log), so the call is denied: it cannot be shown to stay clear of the plans and stories mind-palace manages."

// listenWriteGuard routes writes to plans and stories through mind-palace.
// A panic inside it denies the call rather than failing open as the
// dispatcher does for other listeners: the guard's only failure mode is a
// bug, and the call it was judging may be the one it exists to stop.
func (a *App) listenWriteGuard(_ context.Context, ev *agenthook.Event) (r agenthook.Response, err error) {
	defer func() {
		// The panic value is left out of the log: it may hold hook content.
		if recover() != nil {
			a.hookLogf("write-guard: panic (value withheld); the call is denied")
			r, err = agenthook.Response{Permission: agenthook.PermissionDeny, Reason: writeGuardPanicReason}, nil
		}
	}()
	call := hookguard.WriteCallFor(ev)
	verdict := checkWrite(call, a.guardDirs(call.Cwd))
	if verdict == nil {
		return agenthook.Response{}, nil
	}
	r = agenthook.Response{Context: verdict.Context}
	if verdict.Deny {
		r.Permission, r.Reason = agenthook.PermissionDeny, verdict.Reason
	}
	return r, nil
}

// guardDirs resolves the plans and stories directories the write guard
// protects: the configuration found from cwd (or --config), with the
// --plans-dir and --stories-dir flags on top, made absolute against cwd.
// When no configuration loads, the defaults under cwd apply.
func (a *App) guardDirs(cwd string) hookguard.Dirs {
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	cfg, err := config.LoadIn(cwd, a.configPath)
	if err != nil {
		a.hookLogf("write-guard: %v; guarding the default directories", err)
		cfg = config.Default()
	}
	plans, stories := cfg.Plans.Dir, cfg.Stories.Dir
	if a.plansDir != "" {
		plans = a.plansDir
	}
	if a.storiesDir != "" {
		stories = a.storiesDir
	}
	abs := func(p string) string {
		if p == "" || filepath.IsAbs(p) {
			return filepath.Clean(p)
		}
		return filepath.Join(cwd, p)
	}
	dirs := hookguard.Dirs{Plans: abs(plans), Stories: abs(stories)}
	// Whether the project is shared comes from the marker the last
	// mind-palace command left (clientcfg.Open), never from the server.
	for k, dir := range map[string]string{kind.Plan: dirs.Plans, kind.Story: dirs.Stories} {
		if info, ok := store.SharedRoot(a.besideConfig("local-edits"), dir); ok {
			if dirs.Shared == nil {
				dirs.Shared = map[string]string{}
			}
			dirs.Shared[k] = sharedName(info)
		}
	}
	return dirs
}

// listenStopGuard sends the assistant back to work when it stops on an
// ownership-dodging, deferring or permission-seeking phrase.
func (a *App) listenStopGuard(_ context.Context, ev *agenthook.Event) (agenthook.Response, error) {
	verdict := hookguard.CheckStop(hookguard.StopCall{
		Active: ev.StopActive, LastMessage: ev.LastMessage,
		TranscriptPath: ev.Session.TranscriptPath, Cwd: ev.Session.CWD,
	})
	if verdict == nil {
		return agenthook.Response{}, nil
	}
	return agenthook.Response{KeepGoing: true, KeepGoingReason: verdict.Reason}, nil
}

// listenCapture stores the event: on the local daemon (or its write-ahead
// log) in local mode, on the clued server with the transcript delta in
// remote mode. The body is the agent's own payload plus clued_agent; the
// store it goes through redacts it, and the projection (agent_event) is
// made there, outside the redactor. In a call that holds back (HoldsBack) it only goes
// into the write-ahead log, and no memory run starts.
func (a *App) listenCapture(ctx context.Context, ev *agenthook.Event) error {
	cfg := a.sessionConfig()
	var doc session.Doc
	if err := json.Unmarshal(ev.Raw, &doc); err != nil {
		return fmt.Errorf("parse hook input: %w", err)
	}
	if doc == nil {
		return errors.New("parse hook input: not a JSON object")
	}
	doc["clued_agent"] = ev.Agent
	// A session started with CLUED_MEMORY=off keeps out of memory: every
	// event says so, and the capture records it on the session.
	if os.Getenv(session.MemoryOffEnv) == "off" {
		doc["clued_memory"] = "off"
	}
	if cfg.Remote() && a.proc.HoldsBack() {
		lost := a.holdCapture(cfg, ev, doc)
		if lost == nil {
			return nil
		}
		if err := a.proc.NowhereToWait(ev, lost); err != nil {
			return err
		}
		cfg = a.sessionConfig()
	}
	if cfg.Remote() {
		// The memory run does not depend on the server taking the event.
		err := a.captureRemote(ctx, cfg, ev, doc)
		return errors.Join(err, startMemoryFor(cfg, ev))
	}
	return a.captureLocal(ctx, cfg, ev, doc)
}

// ensureDaemon is daemonstart.Ensure; tests replace it.
var ensureDaemon = daemonstart.Ensure

// listenDaemonStart starts the local daemon at a Codex session start when
// none answers, as hooks/session-start does for Claude Code
// (daemonstart.ForCodex says when).
func (a *App) listenDaemonStart(ctx context.Context, ev *agenthook.Event) error {
	o, ok := daemonstart.ForCodex(a.sessionConfig(), defaultConfigFolder(a.sess.configPath))
	if !ok {
		return nil
	}
	if _, err := ensureDaemon(ctx, o); err != nil {
		return fmt.Errorf("%s session=%s: %w", ev.NativeName, ev.Session.ID, err)
	}
	return nil
}

// listenOldMarkers removes the markers of excluded sessions that cannot come back, in
// remote mode; the daemon does it in local mode. What keeps one is no problem to log
// at each session start. It judges the markers by the list of excluded folders, so a call
// that may not know all of them leaves them alone (HoldsBack).
func (a *App) listenOldMarkers(ctx context.Context, _ *agenthook.Event) error {
	if a.proc.HoldsBack() {
		return nil
	}
	cfg := a.sessionConfig()
	if c := exclusion.NewCleaner(cfg, filepath.Dir(absPath(a.sess.configPath))); c != nil && cfg.Remote() {
		_, _ = c.Run(ctx)
	}
	return nil
}

// listenCodexLongTry gives a line of a Codex rollout that the capture had no time
// for a longer try, in remote mode (catchup.Codex.RunLong), unless the call holds its
// capture back.
func (a *App) listenCodexLongTry(ctx context.Context, ev *agenthook.Event) error {
	cfg := a.sessionConfig()
	if a.proc.HoldsBack() || !cfg.Remote() || !cfg.CodexCapture || cfg.CodexSessionsDir == "" {
		return nil
	}
	p := a.relayProblems()
	a.relayCodexLong(ctx, cfg, filepath.Dir(absPath(a.sess.configPath)), p)
	if msg := p.String(); msg != "" {
		return fmt.Errorf("%s session=%s: %s", ev.NativeName, ev.Session.ID, msg)
	}
	return nil
}

// startMemoryRun starts `session memory run` detached; tests replace it.
var startMemoryRun = func(args []string) error { return detachSelf(args, nil) }

// captureLocal posts the event to the daemon, which falls back to the
// write-ahead log it replays, and at a session's end or before a compaction
// starts the native memory run detached, so the hook never waits on an engine.
func (a *App) captureLocal(ctx context.Context, cfg session.Config, ev *agenthook.Event, doc session.Doc) error {
	// A Claude Code cloud container without a server runs no daemon, and a
	// WAL there would only fill a disk that is thrown away.
	if os.Getenv("CLAUDE_CODE_REMOTE") == "true" {
		return nil
	}
	if err := postToDaemon(ctx, cfg.DaemonEndpoint(), cfg.WalPath, doc); err != nil {
		return fmt.Errorf("%s session=%s: %w", ev.NativeName, ev.Session.ID, err)
	}
	return startMemoryFor(cfg, ev)
}

// startMemoryFor starts the native memory run a session's end (its note) or a
// compaction (its checkpoint) calls for, in either mode, unless the session
// (CLUED_MEMORY=off) or the engine (memory.engine, CLUED_MEMORY_ENGINE) is off.
func startMemoryFor(cfg session.Config, ev *agenthook.Event) error {
	if ev.Session.ID == "" || os.Getenv(session.MemoryOffEnv) == "off" || cfg.Memory.Engine == "off" {
		return nil
	}
	args := []string{"session", "memory", "run", "--session", ev.Session.ID}
	if ev.Session.CWD != "" { // whose settings apply; this process can run in another folder
		args = append(args, "--cwd", ev.Session.CWD)
	}
	switch ev.Kind {
	case agenthook.KindSessionEnd:
		return startMemoryRun(append(args, "--quiet", "--delay", "10s"))
	case agenthook.KindCompactPre:
		return startMemoryRun(append(args, "--quiet", "--checkpoint"))
	}
	return nil
}

// warmingTools are the tool kinds whose finished call may have changed
// files, and so the project's context.
var warmingTools = map[agenthook.ToolKind]bool{agenthook.ToolFileWrite: true, agenthook.ToolFileEdit: true, agenthook.ToolShell: true}

// listenContextWarm keeps the context cache of the event's project warm
// (remote mode; in local mode the daemon's own warming does it). A call that holds its
// capture back asks the server nothing, and git only once.
func (a *App) listenContextWarm(ctx context.Context, ev *agenthook.Event) error {
	if a.proc.HoldsBack() || !a.sessionConfig().Remote() {
		return nil
	}
	if ev.Kind == agenthook.KindToolPost && (ev.Tool == nil || !warmingTools[ev.Tool.Kind]) {
		return nil
	}
	p := a.relayProblems()
	a.relayWarm(ctx, ev, p)
	if msg := p.String(); msg != "" {
		return fmt.Errorf("%s session=%s: %s", ev.NativeName, ev.Session.ID, msg)
	}
	return nil
}
