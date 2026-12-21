package query

import (
	"context"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/livestate"
)

const (
	// defaultPeersWithin is how recent a peer's session and edits must be.
	defaultPeersWithin = 30 * time.Minute
	// peerSessionLimit bounds the live sessions Peers asks for.
	peerSessionLimit = 20
	// peerEventScan bounds the file events Peers reads.
	peerEventScan = maxLimit
	// filesPerPeer bounds Peer.Files unless PeersArgs.FilesPerPeer is set.
	filesPerPeer = 10
)

// PeersArgs name the repository whose live agents Peers lists: its git
// origin, the asking session (Self), whose main thread is left out but
// whose subagents are kept, and how recent a peer must be (30 minutes when
// zero). FilesPerPeer caps Peer.Files (ten when zero or negative); the
// peer-guard hook raises it, since it matches the file being edited
// against every path a peer edited, not only the newest ten.
type PeersArgs struct {
	GitOrigin, Self string
	Within          time.Duration
	FilesPerPeer    int
}

// Peer is one live agent of the repository: a session's main thread
// (AgentID empty) or one of its subagents. StartedOn is the session's
// recorded branch (the one it started on), Host its host name, LiveState
// its live state and LastSeen the session's last_seen for a main thread
// or the subagent's newest event in the window. Files are the paths it
// wrote or edited in the window, newest first, at most ten (or
// PeersArgs.FilesPerPeer), relative to
// the session's project path when under it and absolute otherwise; Edited
// counts every such path.
type Peer struct {
	SessionID, AgentID, AgentType, Cwd, ProjectPath, StartedOn, LiveState string
	Agent                                                                 string // the session's agent, claude-code when none is stored
	LastSeen                                                              time.Time
	Host                                                                  string
	Files                                                                 []string
	Edited                                                                int
}

// PeersResult is the peers, the one seen most recently first, and every
// path Self's main thread wrote or edited in the window (same path rule,
// newest first, not capped), for the overlap.
type PeersResult struct {
	Items     []Peer
	SelfFiles []string
}

// peerGroup collects one agent's edits.
type peerGroup struct {
	sessionID, agentID, agentType string
	newest                        time.Time
	files                         []string
	seen                          map[string]bool
}

// Peers returns the live agents of the git origin other than Self's main
// thread, in two store calls: the account's sessions of the origin that are
// working or waiting and were seen within the window (at most twenty), then
// the newest 500 file events of those sessions and Self. Events older than
// the window are dropped and only writes and edits count (a file-tracker
// write or edit, or a measured PostToolUse); reads, globs and listings
// never do. A subagent is a peer when it edited something; a main thread
// when it edited something or its session is working. No origin returns
// none without a store call.
func (s *Service) Peers(ctx context.Context, args PeersArgs) (PeersResult, error) {
	out := PeersResult{Items: []Peer{}, SelfFiles: []string{}}
	if args.GitOrigin == "" {
		return out, nil
	}
	within := args.Within
	if within <= 0 {
		within = defaultPeersWithin
	}
	perPeer := args.FilesPerPeer
	if perPeer <= 0 {
		perPeer = filesPerPeer
	}
	from := s.now().Add(-within)
	found, err := s.Store.FindSessions(ctx, session.SessionQuery{
		AccountID:    s.AccountID,
		GitOriginRe:  "^" + regexp.QuoteMeta(args.GitOrigin) + "$",
		LiveStates:   []string{livestate.Working, livestate.Waiting},
		LastSeenFrom: from,
		Limit:        peerSessionLimit,
	})
	if err != nil {
		return out, err
	}
	sessions := map[string]session.Doc{}
	ids := []string{}
	for _, d := range found {
		id, _ := d.String("session_id")
		sessions[id] = d
		ids = append(ids, id)
	}
	if args.Self != "" && sessions[args.Self] == nil {
		ids = append(ids, args.Self)
	}
	if len(ids) == 0 {
		return out, nil
	}
	events, err := s.Store.FileEvents(ctx, session.FileQuery{AccountID: s.AccountID, SessionIDs: ids, Limit: peerEventScan})
	if err != nil {
		return out, err
	}

	groups := map[string]*peerGroup{}
	order := []string{}
	for _, ev := range events {
		at, _ := ev["created_at"].(time.Time)
		if at.Before(from) {
			continue
		}
		sid, _ := ev.String("session_id")
		agent, _ := ev.String("agent_id")
		key := sid + "\x00" + agent
		g := groups[key]
		if g == nil {
			g = &peerGroup{sessionID: sid, agentID: agent, seen: map[string]bool{}}
			groups[key] = g
			order = append(order, key)
		}
		if typ, ok := ev.String("agent_type"); ok && g.agentType == "" {
			g.agentType = typ
		}
		if at.After(g.newest) {
			g.newest = at
		}
		p := editedPath(ev)
		if p == "" {
			continue
		}
		project, _ := sessions[sid].String("project_path")
		p = peerPath(p, project)
		if !g.seen[p] {
			g.seen[p] = true
			g.files = append(g.files, p) // events come newest first
		}
	}

	// Main threads of live sessions come first so a working one with no
	// event is still listed; then every subagent group.
	for _, id := range ids {
		if id == args.Self {
			if g := groups[id+"\x00"]; g != nil {
				out.SelfFiles = append(out.SelfFiles, g.files...)
			}
			continue
		}
		d := sessions[id]
		g := groups[id+"\x00"]
		state, _ := d.String("live_state")
		if (g == nil || len(g.files) == 0) && state != livestate.Working {
			continue
		}
		if g == nil {
			g = &peerGroup{sessionID: id}
		}
		lastSeen, _ := d["last_seen"].(time.Time)
		out.Items = append(out.Items, newPeer(g, d, lastSeen, perPeer))
	}
	for _, key := range order {
		g := groups[key]
		if g.agentID == "" || len(g.files) == 0 {
			continue
		}
		out.Items = append(out.Items, newPeer(g, sessions[g.sessionID], g.newest, perPeer))
	}
	sort.SliceStable(out.Items, func(i, j int) bool { return out.Items[i].LastSeen.After(out.Items[j].LastSeen) })
	return out, nil
}

// newPeer is the peer of one group, with its session's fields (d may be
// nil for Self when Self is not itself live), keeping at most n files.
func newPeer(g *peerGroup, d session.Doc, lastSeen time.Time, n int) Peer {
	p := Peer{SessionID: g.sessionID, AgentID: g.agentID, AgentType: g.agentType, LastSeen: lastSeen,
		Files: capped(g.files, n), Edited: len(g.files)}
	p.Cwd, _ = d.String("cwd")
	p.ProjectPath, _ = d.String("project_path")
	p.StartedOn, _ = d.String("git_branch")
	p.LiveState, _ = d.String("live_state")
	agent, _ := d.String("agent")
	p.Agent = session.Session{Agent: agent}.AgentName()
	p.Host, _ = d.Map("host").String("hostname")
	return p
}

// editedPath is the path a file event wrote or edited, "" for any other
// operation: a file-tracker write or edit, or a PostToolUse measured by
// edit-diff-stats.
func editedPath(ev session.Doc) string {
	e := ev.Map("enrichments")
	if tracked := e.Map("file-tracker"); tracked != nil {
		if op, _ := tracked.String("operation"); op != "write" && op != "edit" {
			return ""
		}
		p, _ := tracked.String("file_path")
		return p
	}
	if e.Map("edit-diff-stats") != nil {
		if name, _ := ev.String("hook_event_name"); name == "PostToolUse" {
			p, _ := ev.ToolInput().String("file_path")
			return p
		}
	}
	return ""
}

// peerPath makes p relative to the project path when it is under it and
// leaves it absolute otherwise (a subagent's worktree, another clone), so
// a path-segment suffix match still pairs it with the same file elsewhere.
func peerPath(p, project string) string {
	p = path.Clean(p)
	if project == "" {
		return p
	}
	project = path.Clean(project)
	if rel, ok := strings.CutPrefix(p, strings.TrimSuffix(project, "/")+"/"); ok && rel != "" {
		return rel
	}
	return p
}

// capped returns at most n of files, never nil.
func capped(files []string, n int) []string {
	out := make([]string, 0, min(len(files), n))
	return append(out, files[:min(len(files), n)]...)
}
