package cli

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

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

func (a *App) hookPeerGuardCmd() *cobra.Command {
	var budget time.Duration
	cmd := &cobra.Command{
		Use:   "peer-guard",
		Short: "PreToolUse hook: warn before an edit to a file another live agent edited",
		Long: `Reads a PreToolUse hook input (Write, Edit, MultiEdit or NotebookEdit) on
stdin. When another live agent of the same repository (another session of
its git origin, a subagent of any of them, or this session's main thread
or another of its subagents) edited the same file in the last 30 minutes,
it prints
{"hookSpecificOutput":{"hookEventName":"PreToolUse","additionalContext":...}}
naming them. It never denies and always exits 0. The live agents are kept
in <config dir>/peers/<project slug>.json and read again from the session
store (the local MongoDB, or the clued server in remote mode) when that
snapshot is older than 20 seconds, within --budget (400ms in local mode,
800ms in remote mode); past it, or when the store fails, the warning comes
from the snapshot kept if it is at most 2 minutes old, else nothing is
printed, and the snapshot is left as it was. An agent is warned about a file at most
once in 10 minutes. Nothing is printed when peerGuard is false in the clued
config or CLUED_PEER_GUARD is off.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			defer func() { _ = recover() }() // a hook never fails the edit
			raw, _ := io.ReadAll(a.Stdin)
			var in hookguard.PeerInput
			if json.Unmarshal(raw, &in) != nil {
				return nil
			}
			if a.sess.configPath == "" {
				a.sess.configPath = session.DefaultConfigPath()
			}
			cfg := a.sessionConfig()
			if !cfg.PeerGuardEnabled() {
				return nil
			}
			home, _ := os.UserHomeDir()
			host, _ := os.Hostname()
			guard := &hookguard.PeerGuard{
				Dir:      filepath.Join(filepath.Dir(absPath(a.sess.configPath)), "peers"),
				Lookup:   peerLookup(cfg),
				Slug:     projects.Slug,
				Home:     home,
				Hostname: host,
				Budget:   peerGuardBudget(cfg, budget),
				Window:   ctxsource.PeersWithin,
			}
			decision := guard.CheckPeers(cmd.Context(), in)
			if decision == nil {
				return nil
			}
			return json.NewEncoder(a.Stdout).Encode(decision)
		},
	}
	cmd.Flags().DurationVar(&budget, "budget", 0, "time allowed to refresh the snapshot of live agents (default 400ms, 800ms in remote mode)")
	return cmd
}

// peerGuardBudget is the --budget given, else the remote budget when the
// session store is a clued server (the same signal that gives `hook prime`
// prime.RemoteStoreTimeout: remote.FromConfig), else the local one.
func peerGuardBudget(cfg session.Config, flag time.Duration) time.Duration {
	if flag > 0 {
		return flag
	}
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
