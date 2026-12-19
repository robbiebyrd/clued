package ctxsource

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/collect"
	"github.com/robbiebyrd/clued/mind-palace/collect/ctxdata"
)

// PeersWithin is how recently an agent must have been seen, and must have
// edited, to be a peer.
const PeersWithin = 30 * time.Minute

// peersSource is the other agents working in the repository now: the live
// sessions of its git origin, in any worktree or clone, and the subagents
// of any of them, each with the files it edited in the last PeersWithin
// and the ones of those this agent edited too or `git status` reports
// changed here. It is collected on every render, as live states change by
// the minute, and it is not warmed.
func peersSource(d Deps, o Options) Source {
	return Source{
		Name: "peers", Field: "Peers",
		Rule:    Rule{Always: true},
		Timeout: d.storeTimeout(),
		New:     func() ctxdata.Value { return &ctxdata.Peers{} },
		Collect: func(ctx context.Context) (ctxdata.Value, error) {
			if d.Peers == nil || o.NoStore {
				return disabled(&ctxdata.Peers{}, collect.StoreDisabled), nil
			}
			set, err := d.Peers.Peers(ctx, filepath.ToSlash(d.Root), d.sessionID(), PeersWithin)
			if err != nil {
				return nil, err
			}
			out := &ctxdata.Peers{Items: []ctxdata.Peer{}, Within: int(PeersWithin / time.Minute), SelfUnknown: set.Self == ""}
			if len(set.Items) == 0 {
				return fresh(out), nil
			}
			// The worktree's changes are an addition to the overlap, not
			// the source's answer: without them the overlap is the current
			// session's edits alone.
			var changed []string
			if d.Git != nil {
				changed, _ = d.Git.Changed(ctx)
			}
			home := d.home()
			local := ""
			if d.Host != nil {
				local = d.Host().Hostname
			}
			for _, p := range set.Items {
				p.Overlap = displayPaths(overlap(p.Files, set.SelfFiles, changed), home)
				p.Files = displayPaths(p.Files, home)
				p.Dir = displayPath(p.Cwd, home)
				if p.Host != "" && strings.EqualFold(p.Host, local) {
					p.Host = ""
				}
				out.Items = append(out.Items, p)
			}
			return fresh(out), nil
		},
		Sentinel: storeSentinel("PEERS"),
	}
}

// overlap is the peer's files that one of selfFiles or changed names too,
// in the peer's order and without repeats. Two paths name the same file
// when they are equal or one ends in "/" and the other, compared without
// case: a path relative to one worktree's project path pairs with the same
// file relative to another's, or with its absolute path in another
// worktree. A suffix must cover whole path segments, so "b.go" does not
// match "ab.go".
func overlap(peerFiles, selfFiles, changed []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, f := range peerFiles {
		if seen[f] {
			continue
		}
		for _, mine := range [][]string{selfFiles, changed} {
			if anySamePath(f, mine) {
				seen[f] = true
				out = append(out, f)
				break
			}
		}
	}
	return out
}

func anySamePath(p string, paths []string) bool {
	for _, q := range paths {
		if samePath(p, q) {
			return true
		}
	}
	return false
}

// samePath reports whether a and b name the same file by path-segment
// suffix (see overlap).
func samePath(a, b string) bool {
	a, b = cleanSlash(a), cleanSlash(b)
	if a == "" || b == "" {
		return false
	}
	if len(a) < len(b) {
		a, b = b, a
	}
	if strings.EqualFold(a, b) {
		return true
	}
	return hasSuffixFold(a, "/"+b)
}

// cleanSlash is p with forward slashes, cleaned, without a trailing "/"
// (git status names an untracked directory "dir/"); "" stays "".
func cleanSlash(p string) string {
	if p == "" {
		return ""
	}
	return path.Clean(filepath.ToSlash(p))
}

func hasSuffixFold(s, suffix string) bool {
	return len(s) >= len(suffix) && strings.EqualFold(s[len(s)-len(suffix):], suffix)
}

// home is the home directory paths are shown under as "~": Deps.Home, else
// the user's.
func (d Deps) home() string {
	if d.Home != "" {
		return d.Home
	}
	h, _ := os.UserHomeDir()
	return h
}

// displayPath shows an absolute path under home as "~/…"; any other path
// is returned with forward slashes.
func displayPath(p, home string) string {
	p = filepath.ToSlash(p)
	home = strings.TrimSuffix(filepath.ToSlash(home), "/")
	if home == "" {
		return p
	}
	if p == home {
		return "~"
	}
	if rest, ok := strings.CutPrefix(p, home+"/"); ok {
		return "~/" + rest
	}
	return p
}

func displayPaths(ps []string, home string) []string {
	out := make([]string, 0, len(ps))
	for _, p := range ps {
		out = append(out, displayPath(p, home))
	}
	return out
}
