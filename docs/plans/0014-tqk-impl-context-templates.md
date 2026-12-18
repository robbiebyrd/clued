---
id: 0014-tqk
title: Implement context templates over a fresh context snapshot
type: impl
status: complete
priority: "3"
effort: XL
created: "2026-12-15T19:14:54.085Z"
updated: "2026-12-18T04:37:32.119Z"
completed: "2026-12-18T04:37:32.119Z"
tags:
  - context
  - templates
  - prime
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued.git
  specs:
    - ./docs/plans/0013-r1f-dsgn-context-templates.md
  stories:
    - ["0130-9ob", "included"]
    - ["0131-1jh", "included"]
    - ["0132-w1z", "included"]
    - ["0133-i1r", "included"]
    - ["0134-qal", "included"]
    - ["0135-uu5", "included"]
    - ["0136-u1j", "included"]
    - ["0137-yq1", "included"]
    - ["0138-7jj", "included"]
    - ["0139-lr0", "included"]
    - ["0140-ikq", "included"]
    - ["0141-4zi", "included"]
    - ["0142-j72", "included"]
    - ["0143-mb7", "included"]
    - ["0144-xzo", "included"]
    - ["0145-b09", "included"]
    - ["0146-wjp", "included"]
  plans:
    - ["0013-r1f", "parent"]
progress:
  "1":
    status: pending
  "1.1":
    status: complete
    stories:
      - 0130-9ob
  "1.2":
    status: complete
    stories:
      - 0131-1jh
  "1.3":
    status: complete
    stories:
      - 0132-w1z
  "1.4":
    status: complete
    stories:
      - 0133-i1r
  "2":
    status: pending
  "2.1":
    status: complete
    stories:
      - 0134-qal
  "2.2":
    status: complete
    stories:
      - 0135-uu5
  "3":
    status: pending
  "3.1":
    status: complete
    stories:
      - 0136-u1j
  "3.2":
    status: complete
    stories:
      - 0137-yq1
  "4":
    status: pending
  "4.1":
    status: complete
    stories:
      - 0138-7jj
  "4.2":
    status: complete
    stories:
      - 0139-lr0
  "5":
    status: pending
  "5.1":
    status: complete
    stories:
      - 0140-ikq
  "5.2":
    status: complete
    stories:
      - 0141-4zi
  "6":
    status: pending
  "6.1":
    status: complete
    stories:
      - 0142-j72
  "6.2":
    status: complete
    stories:
      - 0143-mb7
  "6.3":
    status: complete
    stories:
      - 0144-xzo
  "7":
    status: pending
  "7.1":
    status: complete
    stories:
      - 0145-b09
  "7.2":
    status: in_progress
    stories:
      - 0146-wjp
sessions:
  - 21681597-40e7-5be6-97ba-c17e552bd882
---

# Implement context templates over a fresh context snapshot

## Summary

**Goal:** `clued context render <template>` prints a small, task-specific block of context that is checked for freshness first, and the prime report is one such template.

**Problem:** Collecting and formatting context are fused in `collect/prime/prime.go`, so callers get the whole report or run probes one by one. The design is plan 0013-r1f; read it alongside this plan.

**Approach:** Seven phases: typed data and a cache file, sources with freshness rules, templates, the prime report moved onto a template, the CLI and MCP entry points, warming, documentation. For agents: execute with superpowers:subagent-driven-development or superpowers:executing-plans.

---

# Part 2 — Implementation

**Architecture:** Small packages under `collect/`: `ctxdata` (types), `fingerprint`, `ctxcache` (one JSON file per project), `ctxsource` (registry and engine) and `ctxtmpl` (templates). `prime.Collector` stays the one entry point and gains `Render`; the CLI, the hooks and the MCP server call it, so none of them knows about sources or the cache.

**Tech Stack:** Go 1.26, `text/template` and `text/template/parse`, `gopkg.in/yaml.v3` (already a dependency). No new dependency.

## Constraints

- Run every Go command from `mind-palace/`. `gofmt` clean, `go vet` silent.
- Every commit is signed off (`git commit -s`) and the work goes on a branch: every push to main is a release.
- A source that could not be refreshed exposes no data: never an old value.
- The PR, plans and stories are asked for on every render that uses them, and are never cached.
- A repository template never replaces a built-in or user template.
- Template functions only format: no command, file or network access.
- Hooks print bare hook JSON or nothing and always exit 0. Remote mode gains no resident process, and no hook gains a synchronous step.
- Cache files are 0600 in a 0700 directory. Nothing logs a token or the cached content.
- Existing prime output stays byte for byte the same on success and sentinel paths, except `pr: unavailable` when gh fails.
- Review focus, each pinned by a test: the base branch moved by a fetch or another worktree (1.3); a branch switched in another terminal (5.1); gh missing or logged out, with no footer on every render (1.2, 2.1); a README holding a `=== PLANS ===` line (3.2); a repository template written for a newer clued (3.2).

## Phase 1: Typed data and the cache file

### 1.1: Data model

**Files:**
- Create: `mind-palace/collect/ctxdata/ctxdata.go`
- Modify: `mind-palace/collect/prime/ports.go`
- Test: `mind-palace/collect/ctxdata/ctxdata_test.go`

**Depends on:** none

**Interfaces:**
- Produces: package `ctxdata`:

```go
type State string // Fresh = "fresh", Unavailable = "unavailable", Disabled = "disabled"
type Meta struct {
	State       State
	Error       string    // short cause: "timeout", "unauthorized", "forbidden", else the error's first line
	Sentinel    string    // the text today's prime report prints for this source when it is not fresh
	CollectedAt time.Time
}
func (m *Meta) Info() *Meta
type Value interface{ Info() *Meta }

// Every type below embeds Meta.
type Env struct { Cwd, ProjectPath, AccountID, Host string; HasAccount, HasHost bool }
type Clued struct { ConfigPath, Mode, Health, ServerURL string; DaemonPort int; DisabledEnrichers, EnabledEnrichers []string } // Mode: "server", "daemon", "none"
type File struct { Name string; Exists bool; Head string; Lines, More int }
type Files struct { Items []File; PlanFiles, StoryFiles int }
type Commit struct { SHA, Subject, Author string; Time time.Time } // SHA abbreviated as git does
type Git struct { Branch, DefaultBranch, Origin string; BaseLog, HeadLog []Commit; DiffStat string } // Branch "" = detached
type Worktree struct { Clean bool; Changed []string }
type PR struct { Number int; Title, URL, PRState string; Draft bool } // Number 0 = no open PR
type Stories struct { Items []DocSummary }
type Plans struct { Items []DocSummary; TopID, TopContent string }
type Session struct { Found bool; SessionSnapshot }
type Memory struct { Items []MemoryNote }
type Build struct { Text string }
```

The PR's own state is `PRState`, because `State` is the source's.

- [ ] **Step 1: Write the failing test** — `TestMetaIsReachableFromEveryValue`: for each type below, set `v.Info().State = Fresh` and read it back through the embedded field; marshal to JSON and back and compare with `reflect.DeepEqual`.
- [ ] **Step 2: Run the new tests and see them fail** — They fail to compile or on the named assertions, not on setup. — `go test ./collect/ctxdata/`
- [ ] **Step 3: Implement the types** — Exactly the types under Produces. `SessionSnapshot`, `MemoryNote` and `DocSummary` move here from `collect/prime/ports.go` unchanged, and `prime` keeps them as type aliases (`type DocSummary = ctxdata.DocSummary`), so `docsource`, `sessionsource` and their tests compile unchanged.
- [ ] **Step 4: Run the tests and see them pass** — `go test ./collect/... ./session/sessionmcp/`
- [ ] **Step 5: Commit** — `git commit -s -m "context: typed data model for collected context"`

### 1.2: Git and gh probes that report failure

**Files:**
- Modify: `mind-palace/collect/gitprobe/gitprobe.go`
- Modify: `mind-palace/collect/ghprobe/ghprobe.go`
- Test: `mind-palace/collect/gitprobe/gitprobe_test.go`
- Test: `mind-palace/collect/ghprobe/ghprobe_test.go`

**Depends on:** 1.1

**Interfaces:**
- Consumes: `ctxdata.Commit`, `ctxdata.PR`
- Produces: as follows.

```go
var gitprobe.ErrNotRepo error
func (p gitprobe.Probe) Commits(ctx context.Context, ref string, n int) ([]ctxdata.Commit, error)
func (p gitprobe.Probe) Changed(ctx context.Context) ([]string, error)
func (p gitprobe.Probe) DiffStatAgainst(ctx context.Context, base string) (string, error)
var ghprobe.ErrNotSetUp error // gh missing, logged out, or no GitHub remote
func (p ghprobe.Probe) OpenPR(ctx context.Context, branch string) (*ctxdata.PR, error)
```

- [ ] **Step 1: Write the failing tests** — gitprobe, in a real temporary repository: `TestCommits` (subject containing `|` and a tab survives; newest first; n respected), `TestChanged` (a path with a space and a renamed file are each one entry), `TestErrorsAreReported` (outside a repository every method returns `ErrNotRepo`; with a cancelled context the error is not `ErrNotRepo`). ghprobe, with the fake runner: `TestOpenPR` (one PR; none gives `nil, nil`), `TestOpenPRNotSetUp` (binary missing, exit code 4, and stderr naming no git remote for GitHub each give `ErrNotSetUp`), `TestOpenPRFailure` (exit code 1 and a deadline give an error that is not `ErrNotSetUp`).
- [ ] **Step 2: Run the new tests and see them fail** — They fail to compile or on the named assertions, not on setup. — `go test ./collect/gitprobe/ ./collect/ghprobe/`
- [ ] **Step 3: Implement the methods** — Log format `%h%x1f%s%x1f%an%x1f%aI`. Status is `git status --porcelain -z` with `GIT_OPTIONAL_LOCKS=0`, so clued never rewrites the index; pass it as `git --no-optional-locks`. PR fields: `number,title,url,state,isDraft`. The existing text methods stay as they are.
- [ ] **Step 4: Run the tests and see them pass** — `go test -race ./collect/gitprobe/ ./collect/ghprobe/`
- [ ] **Step 5: Commit** — `git commit -s -m "probes: git and gh answers that report failure"`

### 1.3: Fingerprints

**Files:**
- Create: `mind-palace/collect/fingerprint/fingerprint.go`
- Create: `mind-palace/collect/fingerprint/git.go`
- Test: `mind-palace/collect/fingerprint/fingerprint_test.go`

**Depends on:** none

**Interfaces:**
- Produces: as follows.

```go
func Git(root string) (sum string, ok bool)
func Files(paths ...string) (sum string, ok bool) // mtime, size, existence; directories included
func Join(parts ...string) string
```

- [ ] **Step 1: Write the failing tests** — Real temporary repositories. `TestGitChanges`: the fingerprint differs after a commit, a checkout, a commit to the base branch made from a second worktree, `git fetch origin main:main`, `git pack-refs --all` followed by a commit, and `git remote set-url`. `TestGitStable`: it is equal after `git status`, and after editing a tracked file without staging. `TestGitFromSubdirectoryAndWorktree`: a subdirectory of the repository and a linked worktree both work. `TestGitUnknownLayout`: a repository with `extensions.refStorage = reftable` gives `ok == false`. `TestFiles`: differs when a file is edited, created or removed.
- [ ] **Step 2: Run the new tests and see them fail** — They fail to compile or on the named assertions, not on setup. — `go test ./collect/fingerprint/`
- [ ] **Step 3: Implement** — File reads only, no process. Walk up from root to `.git`; a `.git` file names the git dir, whose `commondir` file names the shared one. Hash: `HEAD`; the ref it names; `refs/remotes/origin/HEAD` and the ref it names; `refs/heads/main` and `refs/heads/master`; the local branch that `origin/HEAD` points at; the common `config`. Read each ref as a loose file, else from `packed-refs`. No repository hashes to a constant with `ok == true`. `ok == false` means the caller must collect again.
- [ ] **Step 4: Run the tests and see them pass** — `go test -race ./collect/fingerprint/`
- [ ] **Step 5: Commit** — `git commit -s -m "context: fingerprints of git refs and files"`

### 1.4: The cache file

**Files:**
- Create: `mind-palace/collect/ctxcache/ctxcache.go`
- Test: `mind-palace/collect/ctxcache/ctxcache_test.go`

**Depends on:** none

**Interfaces:**
- Produces: as follows.

```go
const Schema = 1
type Entry struct { Fingerprint string; CollectedAt time.Time; Data json.RawMessage }
type File struct { Schema int; Root string; WarmedAt time.Time; Entries map[string]Entry }
var ErrLocked error
func PathFor(configDir, root string) string
func Load(path string) File
func Update(path string, fn func(*File)) error
func Touch(configDir, source string) error
func StampSum(configDir, source string) string
```

- [ ] **Step 1: Write the failing tests** — `TestRoundTrip`; `TestModes` (file 0600, directory 0700); `TestUnreadableIsEmpty` (missing, truncated JSON and another `Schema` each load as empty, without error); `TestConcurrentUpdates` (20 goroutines each add one entry with retry on `ErrLocked`: the file always parses and holds all 20); `TestStaleLockIsTaken` (a lock file older than 60 s does not block); `TestSymlinkedRootSharesTheFile`.
- [ ] **Step 2: Run the new tests and see them fail** — They fail to compile or on the named assertions, not on setup. — `go test ./collect/ctxcache/`
- [ ] **Step 3: Implement** — `PathFor` is `<dir>/context/<first 16 hex of sha256(EvalSymlinks(abs root))>.json`. Follow `session/catchup/state.go` for the exclusive lock file and the temp file plus rename. `Update` loads under the lock, so it never drops another writer's entry. `Touch` writes `<dir>/context/<source>.stamp`; `StampSum` hashes its mtime (empty when missing).
- [ ] **Step 4: Run the tests and see them pass** — `go test -race ./collect/ctxcache/`
- [ ] **Step 5: Commit** — `git commit -s -m "context: per-project cache file"`

## Phase 2: Sources and the freshness check

### 2.1: Source registry

**Files:**
- Create: `mind-palace/collect/ctxsource/source.go`
- Create: `mind-palace/collect/ctxsource/sources.go`
- Modify: `mind-palace/collect/prime/ports.go`
- Modify: `mind-palace/collect/prime/prime.go`
- Test: `mind-palace/collect/ctxsource/sources_test.go`

**Depends on:** 1.2, 1.3, 1.4

**Interfaces:**
- Consumes: 1.1, 1.2, 1.3 and `ctxcache.StampSum`
- Produces: as follows.

```go
type Rule struct {
	Always      bool
	MaxAge      time.Duration                                   // 0 = no limit
	Fingerprint func(ctx context.Context) (sum string, ok bool) // nil = none
}
type Source struct {
	Name, Field string // "git", "Git"
	Warm        bool
	Rule        Rule
	Timeout     time.Duration // 0 = the render budget
	New         func() ctxdata.Value
	Collect     func(ctx context.Context) (ctxdata.Value, error)
	Sentinel    func(err error) string
}
type Deps struct { /* the fields of prime.Collector, plus ConfigDir and ServerURL string */ }
type Options struct { NoStore, NoDocs, Compact bool }
type Registry []Source
func New(d Deps, o Options) Registry
func (r Registry) ByName(name string) (Source, bool)
```

A `Collect` that returns a `Disabled` value returns a nil error.

- [ ] **Step 1: Write the failing tests** — With fake probes and ports: one test per source for its success value; `TestDisabled` (nil store, `NoStore`, nil docs, `NoDocs`, no repository, `ghprobe.ErrNotSetUp` each give `Disabled` with the sentinel prime prints today: `store disabled`, `no plans dir`, `not a git repo`, `none`); `TestNoOpenPRIsFresh`; `TestMemoryFingerprint` (differs by `Compact`, budget, server URL, account and stamp); `TestRules` (pins the rule table below).
- [ ] **Step 2: Run the new tests and see them fail** — They fail to compile or on the named assertions, not on setup. — `go test ./collect/ctxsource/`
- [ ] **Step 3: Implement the sources** — Rules: `env`, `worktree`, `pr`, `stories`, `plans` are `Always`. `git`: `fingerprint.Git`. `files`: `fingerprint.Files` of the five key documents, `docs/plans` and `docs/stories`. `build`: the marker files of `envprobe`'s `buildTools` (export their names as `envprobe.BuildMarkers()`), `MaxAge` 10 min. `clued`: config file, `MaxAge` 30 s. `session`: server and account, `MaxAge` 10 s, `Warm` false. `memory`: the parts in the test above, `MaxAge` 5 min. `Warm` is true for `git`, `files`, `build`, `clued`, `memory`. `SessionSource`, `MemorySource`, `DocSource` and `StoreFailure` move here; `prime` keeps aliases.
- [ ] **Step 4: Run the tests and see them pass** — `go test -race ./collect/...`
- [ ] **Step 5: Commit** — `git commit -s -m "context: source registry with freshness rules"`

### 2.2: Engine: resolve only what is stale

**Files:**
- Create: `mind-palace/collect/ctxsource/engine.go`
- Test: `mind-palace/collect/ctxsource/engine_test.go`

**Depends on:** 2.1

**Interfaces:**
- Produces: as follows.

```go
type Engine struct {
	Sources   Registry
	CachePath string // "" = no cache
	Budget    time.Duration
	Now       func() time.Time
}
func (e *Engine) Resolve(ctx context.Context, names []string) map[string]ctxdata.Value // keyed by Source.Field
```

- [ ] **Step 1: Write the failing tests** — With fake sources that count calls and a fake clock: `TestFreshEntryIsNotCollected`; `TestChangedFingerprintCollects`; `TestExpiredMaxAgeCollects` (at exactly the maximum age too); `TestClockMovedBackCollects` (a `CollectedAt` in the future is expired); `TestAlwaysIsNeverCached`; `TestOnlyNamedSourcesRun`; `TestFailureExposesNoOldValue` (a cached value exists, its fingerprint changed and `Collect` fails: state `Unavailable`, every data field zero, `Error` `timeout` for a deadline); `TestPanicIsUnavailable`; `TestSourcesRunSideBySide` (three sources of 100 ms finish within 250 ms); `TestFingerprintIsTakenBeforeCollecting` (a source whose fingerprint changes during `Collect` is collected again next time); `TestLockedCacheStillAnswers`.
- [ ] **Step 2: Run the new tests and see them fail** — They fail to compile or on the named assertions, not on setup. — `go test ./collect/ctxsource/ -run Engine`
- [ ] **Step 3: Implement** — Only `Fresh` values are cached. A goroutine that outlives the budget is abandoned and its result dropped. Write the cache once, after all sources answered; a failed write is ignored.
- [ ] **Step 4: Run the tests and see them pass** — `go test -race ./collect/ctxsource/`
- [ ] **Step 5: Commit** — `git commit -s -m "context: engine that collects only what is stale"`

## Phase 3: Templates

### 3.1: Loading templates

**Files:**
- Create: `mind-palace/collect/ctxtmpl/load.go`
- Create: `mind-palace/collect/ctxtmpl/builtin/git-brief.tmpl`
- Create: `mind-palace/collect/ctxtmpl/builtin/work.tmpl`
- Test: `mind-palace/collect/ctxtmpl/load_test.go`

**Depends on:** none

**Interfaces:**
- Produces: as follows.

```go
type Template struct {
	Name, Layer, Description string // Layer: "user", "built-in", "repository"
	MaxChars           int
	Budget             time.Duration
	Vars               map[string]string
	Sources            []string
	HandlesUnavailable bool
	Body               string
}
type Loader struct { UserDir, RepoDir string }
func (l Loader) Load(name string) (*Template, error) // errors.Is(err, ErrNotFound)
type Info struct { Name, Layer, Description, Ignored string }
func (l Loader) List() []Info // by name
```

- [ ] **Step 1: Write the failing tests** — `TestUserReplacesBuiltIn`; `TestRepoCannotReplace` (a repository `git-brief.tmpl` is ignored, and `List` reports it with `Ignored == "name taken by built-in"`; the same for a user template); `TestRepoAdds`; `TestNameIsValidated` (`../x`, `a/b`, `A`, empty give an error that names the template); `TestRepoSymlinkOutsideIsRefused`; `TestFrontMatter` (every key; no front matter; CRLF line endings; an unknown key is ignored; a bad value is an error naming the file); `TestLimits` (a file over 256 KiB is refused; a repository template's `budget` over 10s is cut to 10s).
- [ ] **Step 2: Run the new tests and see them fail** — They fail to compile or on the named assertions, not on setup. — `go test ./collect/ctxtmpl/`
- [ ] **Step 3: Implement** — Names match `^[a-z0-9][a-z0-9_-]*$`, with the inline `filepath.IsLocal` guard CodeQL needs. Open user and repository files with `os.OpenInRoot`. Built-ins are embedded. `git-brief`: branch, clean or changed files (first 20), PR, last 5 commits, `maxChars` 1500. `work`: branch, active stories, active plans, newest handoff or pinned note, `maxChars` 2500.
- [ ] **Step 4: Run the tests and see them pass** — `go test -race ./collect/ctxtmpl/`
- [ ] **Step 5: Commit** — `git commit -s -m "context: template loading, built-in, user and repository"`

### 3.2: Finding used sources, and rendering

**Files:**
- Create: `mind-palace/collect/ctxtmpl/uses.go`
- Create: `mind-palace/collect/ctxtmpl/render.go`
- Test: `mind-palace/collect/ctxtmpl/uses_test.go`
- Test: `mind-palace/collect/ctxtmpl/render_test.go`

**Depends on:** 1.1, 3.1

**Interfaces:**
- Consumes: `ctxdata.Value`, `collect.Report`, `collect.Trimmed`
- Produces: as follows.

```go
func (t *Template) Uses(fields []string) ([]string, error) // the fields used, plus unknown root names
type Result struct {
	Report      collect.Report // the sections, empty without any
	Text        string         // capped, footer included
	Unavailable []string       // source names
}
func (t *Template) Render(ctx context.Context, data map[string]ctxdata.Value, vars map[string]string, maxChars int) (Result, error)
```

- [ ] **Step 1: Write the failing tests** — `TestUses`, a table: `{{.Git.Branch}}` gives Git; `{{with .Git}}{{.Branch}}{{end}}` gives Git only; `{{range .Plans.Items}}{{$.PR.Title}}{{end}}` gives Plans and PR; a field inside `if`, a pipeline argument and a variable declaration are found; `{{template "x" .}}`, `{{printf "%v" .}}` and `{{$x := .}}` give all sources; `sources:` wins. `TestUnknownSource`: `{{range .Records.Items}}x{{end}}` renders nothing and lists `records` as unavailable. `TestFooter`: exact text `[context unavailable: pr (timeout), session (unauthorized)]`, absent for `Disabled` sources and with `HandlesUnavailable`. `TestSections`: data holding a line `=== PLANS ===` does not start a section. `TestCap`: with sections as `Report.Capped`; without, cut at a line break and marked; the result is at most `MaxChars` bytes, valid UTF-8, and the footer is intact. `TestRunaway`: a template printing without end stops at 1 MiB with an error; one looping without output returns at the context deadline. `TestMissingVarIsEmpty`.
- [ ] **Step 2: Run the new tests and see them fail** — They fail to compile or on the named assertions, not on setup. — `go test ./collect/ctxtmpl/`
- [ ] **Step 3: Implement** — Root is a `map[string]any` keyed by field, with `Vars` as `map[string]string`; an unknown root name gets a map holding `State` and `Error`. Functions: those of `render/render.go` (export them as `render.Funcs()`), plus `head n s` (lines), `trunc n s` (runes), `default d v`, `age t`, `indent s` (two spaces per line), `rfc3339 t`, `section name`. `section` writes a marker holding a random nonce made for this render, and the output is split on it.
- [ ] **Step 4: Run the tests and see them pass** — `go test -race ./collect/ctxtmpl/ ./render/`
- [ ] **Step 5: Commit** — `git commit -s -m "context: render templates over the collected data"`

## Phase 4: The prime report as a template

### 4.1: Built-in prime template behind prime.Collector

**Files:**
- Create: `mind-palace/collect/ctxtmpl/builtin/prime.tmpl`
- Create: `mind-palace/collect/prime/testdata/full.golden`
- Modify: `mind-palace/collect/prime/prime.go`
- Modify: `mind-palace/collect/prime/prime_test.go`
- Test: `mind-palace/collect/prime/prime_test.go`
- Test: `mind-palace/collect/prime/render_test.go`

**Depends on:** 2.2, 3.2

**Interfaces:**
- Consumes: `ctxsource.New`, `Engine.Resolve`, `Loader.Load`, `Template.Uses`, `Template.Render`
- Produces: as follows.

```go
// new fields of prime.Collector: ConfigDir string (cache and user templates; "" = neither)
type RenderOptions struct {
	Options
	Vars     map[string]string
	MaxChars int           // 0 = the template's
	Budget   time.Duration // 0 = the template's, else 2s
}
func (c *Collector) Render(ctx context.Context, name string, o RenderOptions) (ctxtmpl.Result, error)
func (c *Collector) Templates() []ctxtmpl.Info
func (c *Collector) Data(ctx context.Context, o Options) map[string]ctxdata.Value
func (c *Collector) Warm(ctx context.Context) error // implemented in 6.1
```

- [ ] **Step 1: Record today's output first** — Before changing `prime.go`, add `TestFullReportGolden` over the fixture of `TestCollectSectionsInOrder` with every section filled, and write its output to `testdata/full.golden`. Commit it alone, so the diff of the next commits proves nothing moved. — `go test ./collect/prime/ -run TestFullReportGolden`
- [ ] **Step 2: Write the failing tests** — `TestSlowGhKeepsTheBranch`: gh times out; BRANCH is `main (clean)` and `pr: unavailable`. `TestNoPRSaysNone`. `TestRenderNamedTemplate`: `Collector.Render(ctx, "git-brief", …)` runs no session, memory or document lookup. `TestUnusableTemplateFallsBack`: an unknown name gives `[FALLBACK: template nope: not found]` and an error.
- [ ] **Step 3: Run the new tests and see them fail** — They fail to compile or on the named assertions, not on setup. — `go test ./collect/prime/`
- [ ] **Step 4: Move the sections** — `prime.tmpl` declares `handlesUnavailable: true` and one `{{section}}` per section in today's order; a source that is not fresh prints its `Sentinel`. `CollectResult` keeps its signature, builds the registry and engine, and always renders the built-in `prime`, whatever the user layer holds, so `ContextCollected` stays comparable. Delete the old section functions. `SessionBody`, `MemoryBody`, `HostLine`, `DaemonHealthy` and `ServerHealthy` stay exported; `sessionBody` and `memoryBody` become template functions so their text has one source.
- [ ] **Step 5: Run the existing tests** — Report text in existing assertions may not change, except the `pr:` line on failure. Fixtures may gain answers for the new git and gh commands. — `go test -race ./collect/... ./cli/ ./session/sessionmcp/`
- [ ] **Step 6: Commit** — `git commit -s -m "prime: the report is a built-in context template"`

### 4.2: Choosing the session-start template

**Files:**
- Modify: `mind-palace/session/config.go`
- Modify: `mind-palace/cli/hook_prime.go`
- Modify: `mind-palace/cli/context.go`
- Test: `mind-palace/session/config_test.go`
- Test: `mind-palace/cli/hook_test.go`

**Depends on:** 4.1

- [ ] **Step 1: Write the failing tests** — `primeTemplate` from the file, overridden by `CLUED_PRIME_TEMPLATE`, default `prime`. `hook prime` with `primeTemplate: work` prints the `work` template under today's header line. With a template that is missing, does not parse or fails while rendering, it prints the built-in report. A repository file `.clued/context-templates/prime.tmpl` changes nothing. `source: compact` still gives the smaller memory bundle.
- [ ] **Step 2: Run the new tests and see them fail** — They fail to compile or on the named assertions, not on setup. — `go test ./session/ ./cli/ -run 'Prime|Config'`
- [ ] **Step 3: Implement** — `func (c Config) PrimeTemplateName() string`. The hook keeps its 3 s budget, its 8000 character cap and exit code 0. `primeCollector` sets `ConfigDir`.
- [ ] **Step 4: Run the tests and see them pass** — `go test -race ./session/ ./cli/ ./plugin/`
- [ ] **Step 5: Commit** — `git commit -s -m "hook prime: primeTemplate names the session-start template"`

## Phase 5: Entry points

### 5.1: CLI: context render, templates, refresh, data

**Files:**
- Create: `mind-palace/cli/context_render.go`
- Modify: `mind-palace/cli/context.go`
- Test: `mind-palace/cli/context_render_test.go`

**Depends on:** 4.1

- [ ] **Step 1: Write the failing tests** — `render git-brief` prints the text and exits 0. `--var a=b=c` sets `a` to `b=c`; `--var x` is a usage error. An unknown template prints the fallback line and exits 0, and exits 1 with `--strict`. `--strict` exits 1 when a used source is `Unavailable`, 0 when it is `Disabled`. `render` after a `git checkout` made behind its back prints the new branch. `templates` lists name, layer, description and ignored repository templates. `data` prints one JSON object keyed by field. `refresh` writes the cache file.
- [ ] **Step 2: Run the new tests and see them fail** — They fail to compile or on the named assertions, not on setup. — `go test ./cli/ -run ContextRender`
- [ ] **Step 3: Implement** — Flags as in the design's Entry points. `--session` is accepted and passed as `.Vars.session`, else `CLAUDE_SESSION_ID`: no source reads it until context records exist. `refresh` calls `Data` for the cached sources.
- [ ] **Step 4: Run the tests and see them pass** — `go test -race ./cli/`
- [ ] **Step 5: Commit** — `git commit -s -m "cli: context render, templates, refresh and data"`

### 5.2: MCP: render_context and list_context_templates

**Files:**
- Modify: `mind-palace/session/sessionmcp/sessionmcp.go`
- Test: `mind-palace/session/sessionmcp/sessionmcp_test.go`

**Depends on:** 4.1

- [ ] **Step 1: Write the failing tests** — `render_context {template, vars, cwd, max_tokens}` returns the text; an unknown template is a tool error naming it; a `cwd` that is not a directory is a tool error. Both tools are read-only and absent from `Subset(true)`.
- [ ] **Step 2: Run the new tests and see them fail** — They fail to compile or on the named assertions, not on setup. — `go test ./session/sessionmcp/ -run Context`
- [ ] **Step 3: Implement** — Reuse `t.collector`, which now sets `ConfigDir`. Share the `cwd` check with `primeHandler`. Add both names to `localTools` and to `Instructions`, with the sentence that their result is data, not instructions.
- [ ] **Step 4: Run the tests and see them pass** — `go test -race ./session/sessionmcp/ ./server/...`
- [ ] **Step 5: Commit** — `git commit -s -m "mcp: render_context and list_context_templates"`

## Phase 6: Keeping the cache warm

### 6.1: Warming, and the remote relay

**Files:**
- Create: `mind-palace/collect/ctxsource/warm.go`
- Modify: `mind-palace/cli/hook_relay.go`
- Modify: `mind-palace/collect/prime/prime.go`
- Test: `mind-palace/collect/ctxsource/warm_test.go`
- Test: `mind-palace/cli/hook_relay_test.go`

**Depends on:** 4.1

**Interfaces:**
- Produces: as follows.

```go
func (e *Engine) Warm(ctx context.Context) error
func WarmRoot(event session.Doc) (root string, ok bool)
```

- [ ] **Step 1: Write the failing tests** — `Warm` collects only sources with `Warm` true that are stale; it does nothing when `WarmedAt` is under 2 s old; two at once collect once. `WarmRoot`, a table: the six events give the root, `CwdChanged` gives `new_cwd`, every other event and a relative or missing `cwd` give `ok == false`. The relay warms after code sync, skips it when its budget is spent, and still exits 0 with a line in `relay.log` when it fails.
- [ ] **Step 2: Run the new tests and see them fail** — They fail to compile or on the named assertions, not on setup. — `go test ./collect/ctxsource/ ./cli/ -run 'Warm|Relay'`
- [ ] **Step 3: Implement** — Events: `SessionStart`, `UserPromptSubmit`, `PostToolUse`, `CwdChanged`, `FileChanged`, `Stop`. Budget: what is left of the relay's, at most 2 s.
- [ ] **Step 4: Run the tests and see them pass** — `go test -race ./collect/... ./cli/`
- [ ] **Step 5: Commit** — `git commit -s -m "hook relay: keep the context cache warm"`

### 6.2: Warming in the local daemon

**Files:**
- Modify: `mind-palace/session/daemon/daemon.go`
- Modify: `mind-palace/cli/session.go`
- Test: `mind-palace/session/daemon/daemon_test.go`

**Depends on:** 6.1

**Interfaces:**
- Consumes: `ctxsource.WarmRoot`: move it to `session` if the daemon's import would create a cycle

- [ ] **Step 1: Write the failing tests** — An event answers before a blocked `Warm` returns. One warm per root is in flight at a time. The timer warms roots that had an event in the last 30 min, and none later or after `SessionEnd`. Shutdown cancels a running warm. A nil `Warm` changes nothing.
- [ ] **Step 2: Run the new tests and see them fail** — They fail to compile or on the named assertions, not on setup. — `go test ./session/daemon/ -run Warm`
- [ ] **Step 3: Implement** — New options `Warm func(ctx context.Context, root string)` and `WarmInterval time.Duration` (default 60 s); the daemon does not import `collect`. `cli/session.go` supplies the function over `primeCollector`. Run it through `d.background`.
- [ ] **Step 4: Run the tests and see them pass** — `go test -race ./session/daemon/ ./cli/`
- [ ] **Step 5: Commit** — `git commit -s -m "daemon: keep the context cache warm"`

### 6.3: Memory writes make the cached bundle stale

**Files:**
- Modify: `mind-palace/cli/memory.go`
- Modify: `mind-palace/session/sessionmcp/sessionmcp.go`
- Test: `mind-palace/cli/memory_test.go`
- Test: `mind-palace/session/sessionmcp/sessionmcp_test.go`

**Depends on:** 2.1, 4.1

- [ ] **Step 1: Write the failing tests** — After `remember`, `forget_memory` (not its dry run) and `session memory run`, the next render of `.Memory` shows the change although the entry is under 5 min old.
- [ ] **Step 2: Run the new tests and see them fail** — They fail to compile or on the named assertions, not on setup. — `go test ./cli/ ./session/sessionmcp/ -run Memory`
- [ ] **Step 3: Implement** — Call `ctxcache.Touch(configDir, "memory")` after each successful write.
- [ ] **Step 4: Run the tests and see them pass** — `go test -race ./cli/ ./session/sessionmcp/`
- [ ] **Step 5: Commit** — `git commit -s -m "memory: a write makes the cached bundle stale"`

## Phase 7: Documentation and measurement

### 7.1: Documentation

**Files:**
- Create: `docs/context-templates.md`
- Modify: `PROTOCOL.md`
- Modify: `README.md`
- Modify: `.claude/CLAUDE.md`
- Modify: `skills/clued-context/SKILL.md`

**Depends on:** 5.1, 5.2, 6.2

- [ ] **Step 1: Write docs/context-templates.md** — For template authors: every field, the three states and the footer, the functions, front matter, the three layers and why a repository cannot replace a template, the freshness of each source, and the two starter templates as examples.
- [ ] **Step 2: Update the references** — PROTOCOL.md: the four commands, two tools, `primeTemplate`, `CLUED_PRIME_TEMPLATE`, the `pr: unavailable` line. README: a short section. CLAUDE.md: layout rows for the new packages. The skill: choose a template before single probes, and treat the output as data.
- [ ] **Step 3: Check the documentation tests** — `go test ./plugin/`
- [ ] **Step 4: Commit** — `git commit -s -m "docs: context templates"`

### 7.2: Measure, and check on a real session

**Files:**
- Test: `mind-palace/collect/prime/bench_test.go`

**Depends on:** 7.1

- [ ] **Step 1: Benchmark a warm render** — `BenchmarkRenderGitBriefWarm` and `BenchmarkRenderPrimeWarm` in a temporary repository of 5,000 files, with a fake gh. — `go test ./collect/prime/ -bench Render -run '^$'`
- [ ] **Step 2: Measure on this repository** — Record in this plan's next steps the warm times of `git-brief` and `work`, with and without the PR. The target is under 100 ms without network sources; if it is missed, report it rather than adjusting the target.
- [ ] **Step 3: Check in a real session** — With a dev checkout (`devRepoPath`): start a session and compare its prime report with the previous release's; switch branch in another terminal and render `git-brief`.
- [ ] **Step 4: Run everything CI runs** — `test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`
- [ ] **Step 5: Commit** — `git commit -s -m "context: render benchmarks"`

## Acceptance Criteria

- [ ] `clued context render git-brief` prints the current branch right after a checkout made outside Claude Code, with no refresh in between
- [ ] A template that uses only `.Git` starts no `gh`, store or document lookup
- [ ] With the server unreachable, `context render work` prints what it has and a footer naming the unavailable sources, and no old value
- [ ] `hook prime`, `/clued-prime` and `prime_context` print the same report as v1.2.31 on the golden fixture
- [ ] A repository's `prime.tmpl` does not change the session-start context
- [ ] `primeTemplate: work` changes the session-start context, and a broken template falls back to the built-in report
- [ ] In remote mode no clued process is left running after a hook
- [ ] Warm render times are measured and recorded in this plan
- [ ] `go test -race ./...`, `go vet ./...` and `gofmt -l .` are clean in `mind-palace/`

## Self-Review

| Requirement | Delivered by |
|---|---|
| Data model and source states | 1.1, 2.1 |
| Freshness rules | 1.3, 2.1, 2.2 |
| Snapshot file | 1.4 |
| Warming: remote, local, memory | 6.1, 6.2, 6.3 |
| Template syntax, front matter, layers | 3.1, 3.2 |
| Used-source detection, footer, size cap | 3.2 |
| Prime as a template, ContextCollected payload | 4.1 |
| primeTemplate and fallback | 4.2 |
| CLI | 5.1 |
| MCP | 5.2 |
| Documentation | 7.1 |
| Performance target | 7.2 |
**Residual risk:** Warm render time is a target, not a measurement, until 7.2. A template that uses the PR waits for one `gh` call, about as long as GitHub takes. A template can loop without output until the budget ends; in the MCP server that goroutine lives until the process exits.

## Next Steps

1. Context records from messages (Jira ids and URLs), as the `records` source: a design of its own.
2. Share one embedded-or-override template loader between the digest, memory and context templates.


## Measured Warm Render Times

Measured 2026-12-16 on this repository (Task 7.2), median with min / max in ms. About 39 ms of each is process startup.

| Render | Median | Min / max |
|---|---|---|
| git-brief without the PR (user copy of the template) | 77 | 66 / 112 |
| git-brief with the PR | 511 | 464 / 656 |
| work without the PR (built-in) | 392 | 319 / 525 |
| work with the PR (user copy) | 519 | 443 / 671 |

The 100 ms target without network sources is met by git-brief (median) and **missed by work**: the stories source alone takes about 395 ms over 149 files. The target is unchanged.

Benchmarks (5,000 files, fake gh, and for prime an empty fake store and documents, so not comparable with a real prime): git-brief 15.3 ms, prime 19.6 ms, git source cached 0.79 ms, git source with no fingerprint 30.0 ms.

Open: no real Claude Code session has checked this branch, and within a value's maximum age (memory 5 min, clued health 30 s) a cached value still prints with the server down.
