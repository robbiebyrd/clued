package cli

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/collect/ctxsource"
	"github.com/robbiebyrd/clued/mind-palace/hookguard"
	"github.com/robbiebyrd/clued/mind-palace/remote"
	"github.com/robbiebyrd/clued/mind-palace/server/projects"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/query"
)

// peerGuardFiles is how many of each peer's edited paths the guard
// compares; the peers report shows ten, the guard needs them all.
const peerGuardFiles = 500

// listenPeerGuard warns, before a write or edit, about another live agent
// that edited the same file recently. It never denies.
func (a *App) listenPeerGuard(ctx context.Context, ev *agenthook.Event) (agenthook.Response, error) {
	if ev.Tool == nil {
		return agenthook.Response{}, nil
	}
	var paths []string
	for _, f := range ev.Tool.Files {
		switch f.Op {
		case agenthook.OpWrite, agenthook.OpEdit, agenthook.OpMove:
			if f.Path != "" {
				paths = append(paths, f.Path)
			}
		}
	}
	if len(paths) == 0 {
		return agenthook.Response{}, nil
	}
	call := hookguard.PeerCall{SessionID: ev.Session.ID, Cwd: ev.Session.CWD, Paths: paths}
	if ev.Subagent != nil {
		call.AgentID, call.AgentType = ev.Subagent.ID, ev.Subagent.Type
	}
	cfg := a.sessionConfig()
	if !cfg.PeerGuardEnabled() {
		return agenthook.Response{}, nil
	}
	home, _ := os.UserHomeDir()
	host, _ := os.Hostname()
	guard := &hookguard.PeerGuard{
		Dir:      filepath.Join(filepath.Dir(absPath(a.sess.configPath)), "peers"),
		Lookup:   peerLookup(cfg),
		Slug:     projects.Slug,
		Home:     home,
		Hostname: host,
		Budget:   peerGuardBudget(cfg),
		Window:   ctxsource.PeersWithin,
		Log:      func(m string) { a.hookLogf("%s", m) },
	}
	return agenthook.Response{Context: guard.CheckPeers(ctx, call)}, nil
}

// peerGuardBudget is the time allowed to refresh the snapshot of live
// agents: the remote budget when the session store is a clued server (the
// same signal that gives the prime report prime.RemoteStoreTimeout), else
// the local one.
func peerGuardBudget(cfg session.Config) time.Duration {
	if _, ok := remote.FromConfig(cfg); ok {
		return hookguard.PeerGuardRemoteBudget
	}
	return hookguard.PeerGuardBudget
}

// peerLookup lists the live agents of a git origin from the session store
// the config names (query.Service.Peers with no current session, so every
// main thread and subagent is listed and the guard drops the editing one).
func peerLookup(cfg session.Config) func(ctx context.Context, origin string) ([]hookguard.PeerAgent, error) {
	return func(ctx context.Context, origin string) ([]hookguard.PeerAgent, error) {
		st, err := openSessionStore(ctx, cfg)
		if err != nil {
			return nil, err
		}
		defer func() { _ = st.Close(context.Background()) }()
		svc := &query.Service{Store: st, AccountID: session.AccountIDFor(cfg)}
		r, err := svc.Peers(ctx, query.PeersArgs{GitOrigin: origin, Within: ctxsource.PeersWithin, FilesPerPeer: peerGuardFiles})
		if err != nil {
			return nil, err
		}
		out := make([]hookguard.PeerAgent, 0, len(r.Items))
		for _, p := range r.Items {
			out = append(out, hookguard.PeerAgent{
				SessionID: p.SessionID, AgentID: p.AgentID, AgentType: p.AgentType,
				Cwd: p.Cwd, Host: p.Host, LastSeen: p.LastSeen, Files: p.Files,
			})
		}
		return out, nil
	}
}
