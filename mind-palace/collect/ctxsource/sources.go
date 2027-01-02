package ctxsource

import (
	"context"
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/collect"
	"github.com/robbiebyrd/clued/mind-palace/collect/ctxcache"
	"github.com/robbiebyrd/clued/mind-palace/collect/ctxdata"
	"github.com/robbiebyrd/clued/mind-palace/collect/envprobe"
	"github.com/robbiebyrd/clued/mind-palace/collect/fingerprint"
	"github.com/robbiebyrd/clued/mind-palace/collect/ghprobe"
	"github.com/robbiebyrd/clued/mind-palace/collect/gitprobe"
	"github.com/robbiebyrd/clued/mind-palace/server/projects"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock"
)

const (
	baseLogCount  = 15
	headLogCount  = 10
	buildMaxAge   = 10 * time.Minute
	cluedMaxAge   = 30 * time.Second
	sessionMaxAge = 10 * time.Second
	memoryMaxAge  = 5 * time.Minute

	// prSentinel is what the report prints for the pull request when gh
	// fails.
	prSentinel = "unavailable"
)

// KeyDoc is a document the FILES section inlines, with its line cap.
type KeyDoc struct {
	Name     string
	MaxLines int
}

// KeyDocs are the documents the FILES section inlines, with their line caps.
var KeyDocs = []KeyDoc{
	{"README.md", 80},
	{"SPEC.md", 120},
	{"CHANGELOG.md", 30},
	{"AGENTS.md", 60},
	{"CLAUDE.md", 60},
}

var (
	planGlob  = []string{"docs/plans/*.md"}
	storyGlob = []string{"docs/stories/*.md"}
)

// New builds the registry for deps and options.
func New(d Deps, o Options) Registry {
	if abs, err := filepath.Abs(d.Root); err == nil {
		d.Root = abs
	}
	return Registry{
		envSource(d),
		cluedSource(d),
		filesSource(d),
		gitSource(d),
		worktreeSource(d),
		prSource(d),
		storiesSource(d, o),
		plansSource(d, o),
		sessionSource(d, o),
		memorySource(d, o),
		buildSource(d),
		changesSource(d, o),
		touchesSource(d, o),
		verifySource(d, o),
		budgetSource(d, o),
		peersSource(d, o),
		impactSource(d, o),
		linksSource(d, o),
		cloudSource(d),
	}
}

// fresh marks v as collected and returns it.
func fresh(v ctxdata.Value) ctxdata.Value {
	v.Info().State = ctxdata.Fresh
	return v
}

// disabled marks v, which holds no data, as switched off and says what the
// report prints in its place.
func disabled(v ctxdata.Value, sentinel string) ctxdata.Value {
	m := v.Info()
	m.State = ctxdata.Disabled
	m.Sentinel = sentinel
	return v
}

// fallbackSentinel is the Sentinel of a source whose failure prints the
// fallback of the report section that shows it.
func fallbackSentinel(section string) func(error) string {
	return func(error) string { return collect.Fallback(section, nil) }
}

// storeSentinel is the Sentinel of a store lookup: the cause when the user
// can act on it, the section's fallback when the render budget ended or the
// lookup panicked.
func storeSentinel(section string) func(error) string {
	return func(err error) string {
		if errors.Is(err, ErrBudget) || errors.Is(err, ErrPanic) {
			return collect.Fallback(section, nil)
		}
		return StoreFailure(err)
	}
}

func envSource(d Deps) Source {
	return Source{
		Name: "env", Field: "Env",
		Rule: Rule{Always: true},
		New:  func() ctxdata.Value { return &ctxdata.Env{} },
		Collect: func(ctx context.Context) (ctxdata.Value, error) {
			e := &ctxdata.Env{
				Cwd:         collect.DisplayPath(d.Root),
				ProjectPath: session.EncodeProjectPath(filepath.ToSlash(d.Root)),
			}
			if d.AccountID != nil {
				e.HasAccount, e.AccountID = true, d.AccountID()
			}
			if d.Host != nil {
				e.HasHost, e.Host = true, HostLine(d.Host())
			}
			return fresh(e), nil
		},
		Sentinel: fallbackSentinel("ENV"),
	}
}

func cluedSource(d Deps) Source {
	return Source{
		Name: "clued", Field: "Clued", Warm: true,
		Rule: Rule{MaxAge: cluedMaxAge, Fingerprint: func(context.Context) (string, bool) {
			return fingerprint.Files(d.ConfigPath)
		}},
		New: func() ctxdata.Value { return &ctxdata.Clued{} },
		Collect: func(ctx context.Context) (ctxdata.Value, error) {
			c := &ctxdata.Clued{
				ConfigPath:        d.ConfigPath,
				DisabledEnrichers: d.DisabledEnrichers,
				EnabledEnrichers:  d.EnabledEnrichers,
			}
			if d.CodexHooks != nil {
				c.CodexHooks, c.CodexNext = d.CodexHooks()
			}
			switch {
			case d.Server != nil:
				c.Mode, c.ServerURL, c.Health = "server", d.Server.BaseURL(), "unreachable"
				if p, ok := ServerPrincipal(ctx, d.Server); ok {
					c.Health, c.Account, c.Token = "healthy", p.AccountID, p.Name
				}
			case d.DaemonPort > 0:
				c.Mode, c.DaemonPort, c.Health = "daemon", d.DaemonPort, "not running"
				if DaemonHealthy(ctx, daemonsock.Endpoint{Socket: d.DaemonSocket, Port: d.DaemonPort}) {
					c.Health = "healthy"
				}
			default:
				c.Mode = "none"
			}
			return fresh(c), nil
		},
		Sentinel: fallbackSentinel("CLUED"),
	}
}

func filesSource(d Deps) Source {
	return Source{
		Name: "files", Field: "Files", Warm: true,
		Rule: Rule{Fingerprint: func(context.Context) (string, bool) {
			paths := make([]string, 0, len(KeyDocs)+2)
			for _, k := range KeyDocs {
				paths = append(paths, filepath.Join(d.Root, k.Name))
			}
			paths = append(paths, filepath.Join(d.Root, "docs", "plans"), filepath.Join(d.Root, "docs", "stories"))
			return fingerprint.Files(paths...)
		}},
		New: func() ctxdata.Value { return &ctxdata.Files{} },
		Collect: func(ctx context.Context) (ctxdata.Value, error) {
			if d.FS == nil {
				return disabled(&ctxdata.Files{}, collect.Fallback("FILES", nil)), nil
			}
			f := &ctxdata.Files{}
			for _, k := range KeyDocs {
				item := ctxdata.File{Name: k.Name}
				if d.FS.FileExists(k.Name) == collect.Yes {
					item.Exists = true
					item.Lines = collect.ParseLimit(d.FS.CountLines(k.Name))
					item.Head = d.FS.FileHead(k.Name, k.MaxLines)
					if more := item.Lines - k.MaxLines; more > 0 {
						item.More = more
					}
				}
				f.Items = append(f.Items, *fresh(&item).(*ctxdata.File))
			}
			f.PlanFiles, _ = strconv.Atoi(d.FS.CountFiles(planGlob))
			f.StoryFiles, _ = strconv.Atoi(d.FS.CountFiles(storyGlob))
			return fresh(f), nil
		},
		Sentinel: fallbackSentinel("FILES"),
	}
}

func gitSource(d Deps) Source {
	return Source{
		Name: "git", Field: "Git", Warm: true,
		Rule: Rule{Fingerprint: func(context.Context) (string, bool) { return fingerprint.Git(d.Root) }},
		New:  func() ctxdata.Value { return &ctxdata.Git{} },
		Collect: func(ctx context.Context) (ctxdata.Value, error) {
			notRepo := func() (ctxdata.Value, error) { return disabled(&ctxdata.Git{}, collect.NotGitRepo), nil }
			if d.Git == nil {
				return notRepo()
			}
			// The repository vanishing mid-collection is "not a repo" in
			// every step; any other failure is the source's.
			fail := func(err error) (ctxdata.Value, error) {
				if errors.Is(err, gitprobe.ErrNotRepo) {
					return notRepo()
				}
				return nil, err
			}
			g := &ctxdata.Git{}
			// HEAD and the default branch are fully qualified, so a tag
			// that bears the branch's name cannot change the answer.
			head, err := d.Git.Commits(ctx, "HEAD", headLogCount)
			if err != nil {
				return fail(err)
			}
			g.HeadLog = head
			// No origin and a detached HEAD are answers; a failure to read
			// them is not, so it fails the source rather than cache "".
			if g.Origin, err = d.Git.OriginURL(ctx); err != nil {
				return fail(err)
			}
			if g.Branch, err = d.Git.CurrentBranch(ctx); err != nil {
				return fail(err)
			}
			if g.DefaultBranch, err = d.Git.DefaultBranchName(ctx); err != nil {
				return fail(err)
			}
			if g.DefaultBranch != "" {
				// The base is the remote-tracking default branch, which a
				// lagging local branch cannot inflate into a phantom diff,
				// else the local one; with neither there is no log and no
				// diff. A failure to check either, a timeout included, is
				// an error: nothing may cache an empty answer for it.
				var ref string
				if ref, g.BaseRef, err = baseRef(ctx, d.Git, g.DefaultBranch); err != nil {
					return fail(err)
				}
				if ref != "" {
					if g.BaseLog, err = d.Git.Commits(ctx, ref, baseLogCount); err != nil {
						return fail(err)
					}
					if g.DiffStat, err = d.Git.DiffStatAgainst(ctx, ref); err != nil {
						return fail(err)
					}
				}
			}
			return fresh(g), nil
		},
		Sentinel: fallbackSentinel("BRANCH"),
	}
}

// baseRef is the ref the base log and diff read for the default branch
// name, full and short: refs/remotes/origin/<name> when it exists, else
// refs/heads/<name>, else none ("", "").
func baseRef(ctx context.Context, git *gitprobe.Probe, name string) (string, string, error) {
	for _, b := range []struct{ ref, short string }{
		{"refs/remotes/origin/" + name, "origin/" + name},
		{"refs/heads/" + name, name},
	} {
		ok, err := git.HasRef(ctx, b.ref)
		if err != nil {
			return "", "", err
		}
		if ok {
			return b.ref, b.short, nil
		}
	}
	return "", "", nil
}

func worktreeSource(d Deps) Source {
	return Source{
		Name: "worktree", Field: "Worktree",
		Rule: Rule{Always: true},
		New:  func() ctxdata.Value { return &ctxdata.Worktree{} },
		Collect: func(ctx context.Context) (ctxdata.Value, error) {
			if d.Git == nil {
				return disabled(&ctxdata.Worktree{}, collect.NotGitRepo), nil
			}
			changed, err := d.Git.Changed(ctx)
			if errors.Is(err, gitprobe.ErrNotRepo) {
				return disabled(&ctxdata.Worktree{}, collect.NotGitRepo), nil
			}
			if err != nil {
				return nil, err
			}
			return fresh(&ctxdata.Worktree{Clean: len(changed) == 0, Changed: changed}), nil
		},
		Sentinel: fallbackSentinel("BRANCH"),
	}
}

func prSource(d Deps) Source {
	return Source{
		Name: "pr", Field: "PR",
		Rule: Rule{Always: true},
		New:  func() ctxdata.Value { return &ctxdata.PR{} },
		Collect: func(ctx context.Context) (ctxdata.Value, error) {
			// No gh, a detached HEAD and no repository print no line at
			// all, as the report always did.
			if d.GH == nil || d.Git == nil {
				return disabled(&ctxdata.PR{}, ""), nil
			}
			// gh is the slowest part of the report, so the two git reads it
			// waits for run side by side.
			owner := make(chan string, 1)
			go func() { owner <- originOwner(d.Git.Origin(ctx)) }()
			branch, err := d.Git.CurrentBranch(ctx)
			if errors.Is(err, gitprobe.ErrNotRepo) {
				return disabled(&ctxdata.PR{}, ""), nil
			}
			if err != nil {
				return nil, err
			}
			if branch == "" {
				return disabled(&ctxdata.PR{}, ""), nil
			}
			pr, err := d.GH.BranchPR(ctx, branch, <-owner)
			switch {
			case errors.Is(err, ghprobe.ErrNotSetUp):
				return disabled(&ctxdata.PR{}, collect.None), nil
			case err != nil:
				return nil, err
			case pr == nil:
				pr = &ctxdata.PR{}
			}
			return fresh(pr), nil
		},
		// A pull request that could not be read, in time or at all, is
		// "pr: unavailable": the branch it belongs to is still known.
		Sentinel: func(error) string { return prSentinel },
	}
}

// originOwner is the owner in an origin URL (github.com/<owner>/repo), or ""
// when the URL names none (a local path has no host name with a dot).
func originOwner(origin string) string {
	parts := strings.Split(projects.Slug(origin), "__")
	if len(parts) < 3 || !strings.Contains(parts[0], ".") {
		return ""
	}
	return parts[1]
}

func storiesSource(d Deps, o Options) Source {
	return Source{
		Name: "stories", Field: "Stories",
		Rule: Rule{Always: true},
		New:  func() ctxdata.Value { return &ctxdata.Stories{} },
		Collect: func(ctx context.Context) (ctxdata.Value, error) {
			if d.Docs == nil || o.NoDocs {
				return disabled(&ctxdata.Stories{}, collect.NoPlansDir), nil
			}
			items, err := d.Docs.ActiveStories(ctx)
			if errors.Is(err, ErrNoDocs) {
				return disabled(&ctxdata.Stories{}, collect.NoPlansDir), nil
			}
			if err != nil {
				return nil, err
			}
			return fresh(&ctxdata.Stories{Items: items}), nil
		},
		Sentinel: fallbackSentinel("STORIES"),
	}
}

func plansSource(d Deps, o Options) Source {
	return Source{
		Name: "plans", Field: "Plans",
		Rule: Rule{Always: true},
		New:  func() ctxdata.Value { return &ctxdata.Plans{} },
		Collect: func(ctx context.Context) (ctxdata.Value, error) {
			if d.Docs == nil || o.NoDocs {
				return disabled(&ctxdata.Plans{}, collect.NoPlansDir), nil
			}
			items, err := d.Docs.ActivePlans(ctx)
			if errors.Is(err, ErrNoDocs) {
				return disabled(&ctxdata.Plans{}, collect.NoPlansDir), nil
			}
			if err != nil {
				return nil, err
			}
			p := &ctxdata.Plans{Items: items}
			if len(items) > 0 {
				p.TopID = items[0].ID
				// A plan whose content cannot be read still lists.
				if content, err := d.Docs.PlanContent(ctx, p.TopID); err == nil {
					p.TopContent = content
				}
			}
			return fresh(p), nil
		},
		Sentinel: fallbackSentinel("PLANS"),
	}
}

func sessionSource(d Deps, o Options) Source {
	return Source{
		Name: "session", Field: "Session",
		Rule: Rule{MaxAge: sessionMaxAge, Fingerprint: func(context.Context) (string, bool) {
			return fingerprint.Join(strconv.FormatBool(o.NoStore || d.Sessions == nil), d.ServerURL, d.account(),
				ctxcache.StampSum(d.ConfigDir, "session")), true
		}},
		Timeout: d.storeTimeout(),
		New:     func() ctxdata.Value { return &ctxdata.Session{} },
		Collect: func(ctx context.Context) (ctxdata.Value, error) {
			if d.Sessions == nil || o.NoStore {
				return disabled(&ctxdata.Session{}, collect.StoreDisabled), nil
			}
			snap, err := d.Sessions.Current(ctx, filepath.ToSlash(d.Root))
			if err != nil {
				return nil, err
			}
			s := &ctxdata.Session{}
			if snap != nil {
				s.Found, s.SessionSnapshot = true, *snap
				s.CommandsNote = safeNote(s.CommandsNote)
			}
			return fresh(s), nil
		},
		Sentinel: storeSentinel("SESSION"),
	}
}

func memorySource(d Deps, o Options) Source {
	return Source{
		Name: "memory", Field: "Memory", Warm: true,
		Rule: Rule{MaxAge: memoryMaxAge, Fingerprint: func(context.Context) (string, bool) {
			return fingerprint.Join(
				strconv.FormatBool(o.NoStore || d.Memory == nil),
				strconv.FormatBool(o.Compact),
				strconv.Itoa(d.memoryBudget()),
				d.ServerURL,
				d.account(),
				ctxcache.StampSum(d.ConfigDir, "memory"),
			), true
		}},
		Timeout: d.storeTimeout(),
		New:     func() ctxdata.Value { return &ctxdata.Memory{} },
		Collect: func(ctx context.Context) (ctxdata.Value, error) {
			if d.Memory == nil || o.NoStore {
				return disabled(&ctxdata.Memory{}, collect.StoreDisabled), nil
			}
			notes, err := d.Memory.Bundle(ctx, filepath.ToSlash(d.Root), d.memoryBudget(), o.Compact)
			if err != nil {
				return nil, err
			}
			return fresh(&ctxdata.Memory{Items: notes}), nil
		},
		Sentinel: storeSentinel("MEMORY"),
	}
}

func buildSource(d Deps) Source {
	return Source{
		Name: "build", Field: "Build", Warm: true,
		Rule: Rule{MaxAge: buildMaxAge, Fingerprint: func(context.Context) (string, bool) {
			// The root markers and mise.toml, present or not, plus every
			// marker present one level down: adding api/go.mod changes it.
			var paths []string
			seen := map[string]bool{}
			for _, m := range append(envprobe.BuildMarkers(), "mise.toml") {
				p := filepath.Join(d.Root, m)
				paths, seen[p] = append(paths, p), true
			}
			for _, p := range (envprobe.Probe{Root: d.Root}).BuildMarkerPaths() {
				if !seen[p] {
					paths = append(paths, p)
				}
			}
			return fingerprint.Files(paths...)
		}},
		New: func() ctxdata.Value { return &ctxdata.Build{} },
		Collect: func(ctx context.Context) (ctxdata.Value, error) {
			if d.Env == nil {
				return disabled(&ctxdata.Build{}, collect.NoBuildTool), nil
			}
			return fresh(&ctxdata.Build{Text: d.Env.DetectBuildTool(ctx)}), nil
		},
		Sentinel: fallbackSentinel("BUILD"),
	}
}
