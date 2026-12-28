package hookguard

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/collect/ctxsource"
	"github.com/robbiebyrd/clued/mind-palace/pathmatch"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/gitinfo"
	"github.com/robbiebyrd/clued/mind-palace/timescale"
)

// Peer guard defaults.
const (
	// PeerGuardBudget is the time the whole lookup may take in local mode:
	// past it the guard answers from a snapshot at most PeerSnapshotStaleMax
	// old, or says nothing, and leaves the snapshot as it was.
	PeerGuardBudget = 400 * time.Millisecond * timescale.Factor
	// PeerGuardRemoteBudget is the budget when the store is a clued server,
	// a round trip or two over the internet.
	PeerGuardRemoteBudget = 800 * time.Millisecond * timescale.Factor
	// PeerSnapshotStaleMax is how old a snapshot may be for the guard to
	// warn from it when a fresh lookup missed its budget or failed.
	PeerSnapshotStaleMax = 2 * time.Minute
	// PeerSnapshotMaxAge is how old a snapshot may be before the guard
	// asks the store again.
	PeerSnapshotMaxAge = 20 * time.Second
	// PeerWarnEvery is how often one agent is warned about one file.
	PeerWarnEvery = 10 * time.Minute
	// PeerWindow is how recently a peer must have edited the file.
	PeerWindow = 30 * time.Minute
)

// peerListed is how many matching agents the warning names; the rest are
// counted.
const peerListed = 3

// maxPeerFileBytes caps what the guard reads of a snapshot or state file.
const maxPeerFileBytes = 4 << 20

// PeerCall is what the peer guard reads of a call about to write files,
// in agent-neutral form. Inside a subagent AgentID and AgentType are set
// and SessionID is the parent's. Paths are the files the call writes or
// edits (a Codex patch may name several); a relative one is taken against
// Cwd.
type PeerCall struct {
	SessionID, AgentID, AgentType, Cwd string
	Paths                              []string
}

// PeerAgent is one live agent of a repository as the snapshot keeps it:
// a session's main thread (AgentID empty) or one of its subagents, with
// the paths it wrote or edited in the window (relative to its session's
// project path when under it, absolute otherwise).
type PeerAgent struct {
	SessionID string    `json:"session_id"`
	AgentID   string    `json:"agent_id,omitempty"`
	AgentType string    `json:"agent_type,omitempty"`
	Cwd       string    `json:"cwd,omitempty"`
	Host      string    `json:"host,omitempty"`
	LastSeen  time.Time `json:"last_seen"`
	Files     []string  `json:"files"`
}

// PeerSnapshot is <Dir>/<project slug>.json: the live agents of a git
// origin as the store listed them at TakenAt.
type PeerSnapshot struct {
	Origin  string      `json:"origin"`
	TakenAt time.Time   `json:"taken_at"`
	Agents  []PeerAgent `json:"agents"`
}

// PeerGuard warns an agent, before it writes or edits a file, that another
// live agent of the same repository edited the same file in the last
// Window. It never denies. Its state lives in Dir: one snapshot of the
// repository's agents per project, refreshed when older than MaxAge, and
// one record per project of the warnings given, so the same agent is told
// about the same file at most once per Every.
type PeerGuard struct {
	// Dir is the folder of the snapshots and warning records
	// (<config dir>/peers); it is created 0700 and its files are 0600.
	Dir string
	// Lookup lists the live agents of the git origin with the files each
	// edited in the window, every main thread and subagent included; the
	// guard drops the editing agent itself.
	Lookup func(ctx context.Context, origin string) ([]PeerAgent, error)
	// Slug names the files of an origin (server/projects.Slug); a slug
	// that is not a plain file name keeps the guard silent.
	Slug func(origin string) string
	// Origin returns the "origin" remote of the repository at dir; nil is
	// gitinfo.Origin.
	Origin func(ctx context.Context, dir string) string
	// Now is the clock; nil is time.Now.
	Now func() time.Time
	// Home is shown as "~" in the paths of the warning; Hostname is this
	// machine's, so only a peer on another host names its host.
	Home, Hostname string
	// Log gets one line when the guard stays silent for a reason worth
	// recording (a server without agent events); nil discards.
	Log func(string)
	// Budget, MaxAge, StaleMax, Every and Window default to
	// PeerGuardBudget, PeerSnapshotMaxAge, PeerSnapshotStaleMax,
	// PeerWarnEvery and PeerWindow when zero.
	Budget, MaxAge, StaleMax, Every, Window time.Duration
}

// CheckPeers returns the context warning about the other agents that
// edited the files a call is about to change, or "": for no path, a path
// outside a git worktree or a worktree without an origin, no matching
// peer, a warning already given to this agent for the file within Every,
// a lookup that fails or takes longer than Budget while the snapshot is
// missing or older than StaleMax, or a store whose server has no agent
// events (session.ErrAgentEventsUnsupported, logged to Log). A call with
// several paths gets one warning per file with a peer, joined by a blank
// line. The editing agent
// itself (same session and agent id; a main thread has none) is never its
// own peer; another subagent of the same session, or its main thread, is.
// What peers recorded reaches the warning only through ctxsource.SafeField:
// a peer path with a control or format character never matches, and the
// file is named by its local path in its worktree.
func (g *PeerGuard) CheckPeers(ctx context.Context, c PeerCall) string {
	if g.Lookup == nil || g.Slug == nil || g.Dir == "" || len(c.Paths) == 0 {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, g.budget())
	defer cancel()
	var out []string
	for _, p := range c.Paths {
		if w := g.checkPath(ctx, c, p); w != "" {
			out = append(out, w)
		}
	}
	return strings.Join(out, "\n\n")
}

func (g *PeerGuard) checkPath(ctx context.Context, in PeerCall, path string) string {
	target := peerTarget(in.Cwd, path)
	if target == "" {
		return ""
	}
	root := worktreeRoot(target)
	if root == "" {
		return ""
	}
	origin := g.origin(ctx, root)
	if origin == "" {
		return ""
	}
	slug := g.Slug(origin)
	if slug == "" || !filepath.IsLocal(slug) || strings.ContainsAny(slug, `/\`) || strings.HasPrefix(slug, ".") {
		return ""
	}
	rel, err := filepath.Rel(root, target)
	if err != nil || !filepath.IsLocal(rel) {
		return ""
	}
	rel = filepath.ToSlash(rel)

	now := g.now()
	key := warnKey(in.SessionID, in.AgentID, rel)
	warned := g.readWarned(slug)
	if at, ok := warned[key]; ok && now.Sub(at) < g.every() && !at.After(now) {
		return ""
	}

	agents, ok := g.agents(ctx, origin, slug, now)
	if !ok {
		return ""
	}
	matches := matchPeers(agents, in, []string{filepath.ToSlash(target), rel})
	if len(matches) == 0 {
		return ""
	}
	for k, at := range warned {
		if now.Sub(at) >= g.every() || at.After(now) {
			delete(warned, k)
		}
	}
	warned[key] = now
	if b, err := json.Marshal(warned); err == nil {
		_ = writePrivate(g.Dir, slug+".warned.json", b)
	}
	return g.warning(in, rel, matches, now)
}

// peerTarget is the absolute, cleaned path a call writes, or "". A
// relative path is taken against an absolute cwd.
func peerTarget(cwd, p string) string {
	if p == "" || ctxsource.HasControl(p) {
		return ""
	}
	if !filepath.IsAbs(p) {
		if !filepath.IsAbs(cwd) {
			return ""
		}
		p = filepath.Join(cwd, p)
	}
	return filepath.Clean(p)
}

// worktreeRoot is the nearest folder above target that holds a .git
// directory or file (a linked worktree's), or "" when there is none. It
// reads no file and runs no git, so it costs a few stat calls.
func worktreeRoot(target string) string {
	dir := filepath.Dir(filepath.Clean(target))
	for i := 0; i < 64; i++ {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
	return ""
}

// agents is the snapshot's agents, from the file when it is the origin's
// and younger than MaxAge, else from Lookup, which is then saved. A lookup
// that fails or outlasts ctx leaves the file as it was and falls back on
// it when it is the origin's and at most StaleMax old; otherwise agents
// returns false.
func (g *PeerGuard) agents(ctx context.Context, origin, slug string, now time.Time) ([]PeerAgent, bool) {
	snap, haveSnap := g.readSnapshot(slug)
	age := now.Sub(snap.TakenAt)
	haveSnap = haveSnap && snap.Origin == origin && age >= 0
	if haveSnap && age <= g.maxAge() {
		return snap.Agents, true
	}
	fallback := func() ([]PeerAgent, bool) {
		if haveSnap && age <= g.staleMax() {
			return snap.Agents, true
		}
		return nil, false
	}
	type result struct {
		agents []PeerAgent
		err    error
	}
	done := make(chan result, 1)
	go func() {
		a, err := g.Lookup(ctx, origin)
		done <- result{a, err}
	}()
	var r result
	select {
	case <-ctx.Done():
		return fallback()
	case r = <-done:
	}
	if errors.Is(r.err, session.ErrAgentEventsUnsupported) {
		// An older server cannot list peers: warn nothing, not even from a
		// recent snapshot, and save an empty one so the edits of the next
		// MaxAge do not ask it again.
		if g.Log != nil {
			g.Log("peer-guard: no peer warnings: " + r.err.Error())
		}
		g.save(slug, PeerSnapshot{Origin: origin, TakenAt: now, Agents: []PeerAgent{}})
		return nil, false
	}
	if r.err != nil || ctx.Err() != nil {
		return fallback()
	}
	if r.agents == nil {
		r.agents = []PeerAgent{}
	}
	g.save(slug, PeerSnapshot{Origin: origin, TakenAt: now, Agents: r.agents})
	return r.agents, true
}

// save writes the snapshot of slug; a failure leaves the old one.
func (g *PeerGuard) save(slug string, snap PeerSnapshot) {
	if b, err := json.Marshal(snap); err == nil {
		_ = writePrivate(g.Dir, slug+".json", b)
	}
}

// peerMatch is one other agent that edited the target.
type peerMatch struct {
	agent PeerAgent
}

// matchPeers lists the agents other than the editing one with a file that
// is pathmatch.Same as one of the target's names (its absolute path and
// its path in its worktree), the most recently seen first as the snapshot
// orders them. A recorded path with a control or format character is
// never a match.
func matchPeers(agents []PeerAgent, in PeerCall, names []string) []peerMatch {
	var out []peerMatch
	for _, a := range agents {
		if a.SessionID == in.SessionID && a.AgentID == in.AgentID {
			continue
		}
		for _, f := range a.Files {
			if !ctxsource.HasControl(f) && pathmatch.Any(f, names) {
				out = append(out, peerMatch{agent: a})
				break
			}
		}
	}
	return out
}

// warning is the additionalContext of a match. The file is named by its
// local path in its worktree, never by what a peer recorded; every peer
// field in it goes through ctxsource.SafeField.
func (g *PeerGuard) warning(in PeerCall, rel string, matches []peerMatch, now time.Time) string {
	var b strings.Builder
	file, _ := ctxsource.SafeField(rel, ctxsource.SafePathMax)
	fmt.Fprintf(&b, "clued peer-guard: %s was edited in the last %s by another agent working in this repository:\n", file, minutes(g.window()))
	for i, m := range matches {
		if i == peerListed {
			fmt.Fprintf(&b, "- and %d more\n", len(matches)-peerListed)
			break
		}
		fmt.Fprintf(&b, "- %s, active %s\n", g.describe(in, m.agent), ago(now, m.agent.LastSeen))
	}
	fmt.Fprintf(&b, "Read the file again before you change it and keep the other agent's changes; when you work in separate worktrees, expect a merge conflict in it. The edit is not blocked, and this warning is not repeated for this file for %s.", minutes(g.every()))
	return b.String()
}

// describe names the agent relative to the editing one: short ids, and
// its type, directory and host escaped and capped.
func (g *PeerGuard) describe(in PeerCall, a PeerAgent) string {
	var s string
	switch {
	case a.AgentID != "" && a.SessionID == in.SessionID:
		s = "subagent " + short(a.AgentID) + typed(a.AgentType) + " of this session"
	case a.AgentID != "":
		s = "subagent " + short(a.AgentID) + typed(a.AgentType) + " of session " + short(a.SessionID)
	case a.SessionID == in.SessionID:
		s = "this session's main thread"
	default:
		s = "session " + short(a.SessionID)
		if a.Cwd != "" {
			dir, _ := ctxsource.SafeField(g.display(a.Cwd), ctxsource.SafePathMax)
			s += " in " + dir
		}
	}
	if a.Host != "" && !strings.EqualFold(a.Host, g.Hostname) {
		host, _ := ctxsource.SafeField(a.Host, ctxsource.SafeNameMax)
		s += " on host " + host
	}
	return s
}

func typed(agentType string) string {
	if agentType == "" {
		return ""
	}
	t, _ := ctxsource.SafeField(agentType, ctxsource.SafeNameMax)
	return " (" + t + ")"
}

// short is the first eight characters of an id, escaped.
func short(id string) string {
	if r := []rune(id); len(r) > 8 {
		id = string(r[:8])
	}
	s, _ := ctxsource.SafeField(id, ctxsource.SafeNameMax)
	return s
}

// display shows an absolute path under Home as "~/…".
func (g *PeerGuard) display(p string) string {
	home := strings.TrimSuffix(filepath.ToSlash(g.Home), "/")
	p = filepath.ToSlash(p)
	if home != "" {
		if rest, ok := strings.CutPrefix(p, home+"/"); ok {
			return "~/" + rest
		}
	}
	return p
}

func ago(now, t time.Time) string {
	if t.IsZero() {
		return "recently"
	}
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d/time.Minute))
	default:
		return fmt.Sprintf("%dh ago", int(d/time.Hour))
	}
}

func minutes(d time.Duration) string {
	return fmt.Sprintf("%d minutes", int(d/time.Minute))
}

// warnKey identifies one agent and one file in the warning record without
// storing either.
func warnKey(sessionID, agentID, rel string) string {
	sum := sha256.Sum256([]byte(sessionID + "\x00" + agentID + "\x00" + strings.ToLower(rel)))
	return hex.EncodeToString(sum[:16])
}

func (g *PeerGuard) readSnapshot(slug string) (PeerSnapshot, bool) {
	var s PeerSnapshot
	b, ok := readPrivate(g.Dir, slug+".json")
	if !ok || json.Unmarshal(b, &s) != nil {
		return PeerSnapshot{}, false
	}
	return s, true
}

func (g *PeerGuard) readWarned(slug string) map[string]time.Time {
	m := map[string]time.Time{}
	if b, ok := readPrivate(g.Dir, slug+".warned.json"); ok {
		_ = json.Unmarshal(b, &m)
	}
	if m == nil {
		m = map[string]time.Time{}
	}
	return m
}

// readPrivate reads dir/name when it is a regular file (never through a
// symlink) of at most maxPeerFileBytes.
func readPrivate(dir, name string) ([]byte, bool) {
	if !filepath.IsLocal(name) || strings.ContainsAny(name, `/\`) {
		return nil, false
	}
	p := filepath.Join(dir, name)
	info, err := os.Lstat(p)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxPeerFileBytes {
		return nil, false
	}
	b, err := os.ReadFile(p)
	return b, err == nil
}

// writePrivate writes dir/name with mode 0600 through a temporary file
// renamed over it, in dir created (or tightened) to 0700. A dir that is a
// symlink or not a directory is refused.
func writePrivate(dir, name string, data []byte) error {
	if !filepath.IsLocal(name) || strings.ContainsAny(name, `/\`) {
		return errors.New("peer-guard: bad file name")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return &fs.PathError{Op: "write", Path: dir, Err: errors.New("not a directory")}
	}
	if info.Mode().Perm() != 0o700 {
		if err := os.Chmod(dir, 0o700); err != nil {
			return err
		}
	}
	f, err := os.CreateTemp(dir, "."+name+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() { _ = os.Remove(tmp) }()
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, name))
}

func (g *PeerGuard) origin(ctx context.Context, dir string) string {
	if g.Origin != nil {
		return g.Origin(ctx, dir)
	}
	return gitinfo.Origin(ctx, dir)
}

func (g *PeerGuard) now() time.Time {
	if g.Now != nil {
		return g.Now()
	}
	return time.Now()
}

func (g *PeerGuard) budget() time.Duration { return orDefault(g.Budget, PeerGuardBudget) }
func (g *PeerGuard) maxAge() time.Duration { return orDefault(g.MaxAge, PeerSnapshotMaxAge) }
func (g *PeerGuard) staleMax() time.Duration {
	return orDefault(g.StaleMax, PeerSnapshotStaleMax)
}
func (g *PeerGuard) every() time.Duration  { return orDefault(g.Every, PeerWarnEvery) }
func (g *PeerGuard) window() time.Duration { return orDefault(g.Window, PeerWindow) }
func orDefault(d, def time.Duration) time.Duration {
	if d <= 0 {
		return def
	}
	return d
}
