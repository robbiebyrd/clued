---
id: 0025-tb2
title: Implement context report accuracy fixes
type: impl
status: complete
priority: "3"
created: "2026-12-18T15:04:06.608Z"
updated: "2026-12-18T15:41:15.505Z"
completed: "2026-12-18T15:41:15.505Z"
tags:
  - context
  - prime
  - memory
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
  specs:
    - docs/plans/0024-g0c-dsgn-context-report-accuracy.md
  plans:
    - ["0024-g0c", "parent"]
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
  "4":
    status: complete
  "5":
    status: complete
  "6":
    status: complete
sessions:
  - 398e2f1b-59a5-4cae-bfe7-7a5bab963ba4
---

# Implement context report accuracy fixes

## Summary

**Goal:** The six findings of plan 0024-g0c are fixed, tested and documented on one branch from `origin/main`.

**Problem:** See plan 0024-g0c: stale base branch, missing account, root-only build detection, commit commands instead of subjects and trailing headings in memory, merged pull requests reported as none, a silent work template.

**Approach:** Six independent phases, one per finding, each test-first and committed on its own; a last check renders the three templates on this repository. For agents: execute with superpowers:subagent-driven-development or superpowers:executing-plans.

---

# Part 2 — Implementation

**Architecture:** Each fix sits in the probe or source that gathers the value (`collect/gitprobe`, `collect/ctxsource`, `collect/envprobe`, `collect/ghprobe`, `session/enrichers`, `session/summary`) and the built-in templates under `collect/ctxtmpl/builtin/` that print it; `ctxdata` gains the new fields. No entrypoint changes.

**Tech Stack:** Go 1.26, text/template, git and gh run through `collect.Runner`.

## Constraints

- Branch `fix/context-report-accuracy` from `origin/main` (the current `fix/security-alerts` is merged).
- Every commit signed off: `git commit -s` with `Signed-off-by: Robbie Byrd <me@robbiebyrd.com>` and the `Co-Authored-By` trailer.
- Before each commit, from `mind-palace/`: `test -z "$(gofmt -l .)" && go vet ./...`.
- Read-only probes: no `git fetch`, no write to refs.
- `.PR.Number` keeps meaning the open pull request; the root build label keeps its current text.
- Do not edit files under `docs/plans/` or `docs/stories/` by hand.

## Files

| File | Change | Responsibility |
|---|---|---|
| `mind-palace/collect/gitprobe/gitprobe.go` | modify | `HasRef` |
| `mind-palace/collect/ctxsource/sources.go` | modify | base ref choice, CLUED principal, build fingerprint, PR call |
| `mind-palace/collect/ctxsource/health.go` | modify | `ServerPrincipal` |
| `mind-palace/collect/ctxdata/ctxdata.go` | modify | `Git.BaseRef`, `Clued.Account`/`Token`, `PR.Closed*` |
| `mind-palace/collect/ctxcache/ctxcache.go` | modify | `Schema = 2` |
| `mind-palace/collect/envprobe/envprobe.go` | modify | subdirectory build detection, `BuildMarkerPaths` |
| `mind-palace/collect/ghprobe/ghprobe.go` | modify | `BranchPR` replaces `OpenPR` |
| `mind-palace/session/enrichers/activity_kind.go` | modify | here-document commit messages |
| `mind-palace/session/summary/extract.go` | modify | no trailing heading in a roll-up block |
| `mind-palace/collect/ctxtmpl/builtin/prime/*.tmpl, git-brief.tmpl, work.tmpl` | modify | print the new fields |
| `mind-palace/collect/prime/testdata/full.golden` | modify | new labels |
| `docs/context-templates.md` | modify | field reference and example templates |

## Phase 1: Base branch from the remote-tracking ref

### 1.1: Git source reads origin/<default>

**Files:**
- Modify: `mind-palace/collect/gitprobe/gitprobe.go`
- Modify: `mind-palace/collect/ctxsource/sources.go`
- Modify: `mind-palace/collect/ctxdata/ctxdata.go`
- Modify: `mind-palace/collect/ctxcache/ctxcache.go`
- Modify: `mind-palace/collect/ctxtmpl/builtin/prime/050-log-base.tmpl`
- Modify: `mind-palace/collect/ctxtmpl/builtin/prime/070-diff-stat.tmpl`
- Modify: `mind-palace/collect/prime/testdata/full.golden`
- Test: `mind-palace/collect/gitprobe/gitprobe_test.go`
- Test: `mind-palace/collect/ctxsource/sources_test.go`
- Test: `mind-palace/collect/prime/prime_test.go`

**Depends on:** none

**Interfaces:**
- Produces: `func (p Probe) HasRef(ctx context.Context, ref string) (bool, error)` (full ref name; `HasBranch(name)` = `HasRef("refs/heads/"+name)`); `ctxdata.Git.BaseRef string` (`"origin/main"`, `"main"` or `""`).

- [ ] **Step 1: Write the failing tests** — `TestHasRef` (a remote ref `refs/remotes/origin/main` true, `refs/remotes/origin/nope` false, outside a repo `ErrNotRepo`). In `sources_test.go`: `TestBaseIsTheRemoteTrackingBranch` — `newRepo`, set `refs/remotes/origin/main` to `HEAD`, `origin/HEAD` → it, reset local `main` to the first commit; assert `g.BaseRef == "origin/main"`, `g.BaseLog[0].SHA` is HEAD's short SHA, `g.DiffStat == ""`. `TestBaseFallsBackToTheLocalBranch` — no origin refs: `g.BaseRef == "main"`, base log as today. Rename `TestDefaultBranchWithoutALocalRefIsEmptyAndFresh` to `TestDefaultBranchOnlyOnTheRemoteHasALog`: `BaseRef == "origin/trunk"`, `len(BaseLog) == 3`. Add `{"remote ref check times out", []string{"rev-parse", "refs/remotes/origin/main"}, timeout}` to `TestGitSourceFailuresAreNotCachedAsEmpty` with origin refs set. In `prime_test.go`, a merged branch renders `=== LOG:origin/main ===` and `no diff against origin/main`.
- [ ] **Step 2: Run them and see them fail** — `cd mind-palace && go test ./collect/gitprobe/ ./collect/ctxsource/ ./collect/prime/`
- [ ] **Step 3: Implement** — `HasRef`; in the git source check `refs/remotes/origin/<default>` then `refs/heads/<default>`, set `BaseRef` to the short name, read `Commits` and `DiffStatAgainst` from the full ref. Templates: section `LOG:{{.Git.BaseRef}}` (keep `LOG:base` for the fallback and no-default cases), empty diff `no diff against {{.Git.BaseRef}}`. `ctxcache.Schema = 2`. Regenerate `full.golden` and read its diff: only these two lines may change.
- [ ] **Step 4: Run them and see them pass** — `cd mind-palace && go test -race ./collect/...`
- [ ] **Step 5: Commit** — `git commit -s -m "context: LOG and DIFF-STAT read the remote-tracking default branch"`

**Validation:** `cd mind-palace && go test -race ./collect/...`

## Phase 2: Server account and token

### 2.1: CLUED keeps the whoami principal

**Files:**
- Modify: `mind-palace/collect/ctxsource/health.go`
- Modify: `mind-palace/collect/ctxsource/sources.go`
- Modify: `mind-palace/collect/ctxdata/ctxdata.go`
- Modify: `mind-palace/collect/ctxtmpl/builtin/prime/010-env.tmpl`
- Modify: `mind-palace/collect/ctxtmpl/builtin/prime/020-clued.tmpl`
- Test: `mind-palace/collect/ctxsource/sources_test.go`
- Test: `mind-palace/collect/prime/render_test.go`

**Depends on:** none

**Interfaces:**
- Produces: `func ServerPrincipal(ctx context.Context, c *remote.Client) (Principal, bool)`; `ServerHealthy` returns its bool. `ctxdata.Clued.Account, Token string`.

- [ ] **Step 1: Write the failing tests** — `TestCluedSourceKeepsThePrincipal`: an `httptest` server answering `/api/v1/whoami` with `{"name":"dev","account_id":"acct-1","projects":["*"],"version":"v0"}`; assert `Health == "healthy"`, `Token == "dev"`, `Account == "acct-1"`. A 401 server: `Health == "unreachable"`, both empty. Render test: server mode prints `account_id: acct-1` (ENV) and `server: healthy (<url>) token dev, account acct-1`; unreachable prints `server: unreachable (<url>)` and ENV keeps `Env.AccountID`; daemon mode unchanged.
- [ ] **Step 2: Run them and see them fail** — `cd mind-palace && go test ./collect/ctxsource/ ./collect/prime/`
- [ ] **Step 3: Implement** — Cache the `Principal` in `healthyServers` (value, not `struct{}`); `cluedSource` copies `Name` and `AccountID`. ENV: `account_id: {{if and (eq .Clued.Mode "server") .Clued.Account}}{{.Clued.Account}}{{else}}{{or .Env.AccountID "none"}}{{end}}`.
- [ ] **Step 4: Run them and see them pass** — `cd mind-palace && go test -race ./collect/... ./session/sessionmcp/ ./cli/`
- [ ] **Step 5: Commit** — `git commit -s -m "context: server mode shows the token's name and account"`

**Validation:** `cd mind-palace && go test -race ./collect/...`

## Phase 3: Build tools one level down

### 3.1: DetectBuildTool scans subdirectories

**Files:**
- Modify: `mind-palace/collect/envprobe/envprobe.go`
- Modify: `mind-palace/collect/ctxsource/sources.go`
- Test: `mind-palace/collect/envprobe/envprobe_test.go`
- Test: `mind-palace/collect/ctxsource/sources_test.go`

**Depends on:** none

**Interfaces:**
- Produces: `func (p Probe) BuildMarkerPaths() []string` (existing marker files at the root and one level down, sorted); `DetectBuildTool` signature unchanged.

- [ ] **Step 1: Write the failing tests** — `TestDetectBuildToolFindsSubdirectoryProjects`: a root with `mise.toml`, `api/go.mod`, `web/package.json`, `node_modules/x/package.json`, `.hidden/go.mod`, `vendor/go.mod`, and a fake runner answering `go version` → `go version go1.26 linux/amd64`, `node --version` → `v22`, `npm --version` → `10`; want exactly `"=== Go Project (api/) ===\ngo version go1.26 linux/amd64\n=== Node Project (web/) ===\nv22\n10\n=== mise (mise.toml) ==="`. `TestDetectBuildToolRootFirst`: a root `go.mod` prints `=== Go Project ===` first, unchanged. `TestDetectBuildToolCapsProjects`: 10 subdirectories with `go.mod` list 8. `TestBuildFingerprintFollowsSubdirectoryMarkers`: creating `api/go.mod` changes the build source's fingerprint.
- [ ] **Step 2: Run them and see them fail** — `cd mind-palace && go test ./collect/envprobe/ ./collect/ctxsource/`
- [ ] **Step 3: Implement** — Root first (first matching marker, as today), then `os.ReadDir(root)` sorted: skip non-directories, symlinks, names starting with `.`, `node_modules`, `vendor`, `testdata`; first matching marker per directory, label suffixed ` (<dir>/)`; stop at 8 projects; append `=== mise (mise.toml) ===` when the root has `mise.toml`. The build source fingerprints `fingerprint.Files(BuildMarkerPaths()...)` plus the root markers.
- [ ] **Step 4: Run them and see them pass** — `cd mind-palace && go test -race ./collect/...`
- [ ] **Step 5: Commit** — `git commit -s -m "context: BUILD lists the projects one level down and mise.toml"`

**Validation:** `cd mind-palace && go test -race ./collect/...`

## Phase 4: Memory notes

### 4.1: Commit subjects from here-documents

**Files:**
- Modify: `mind-palace/session/enrichers/activity_kind.go`
- Test: `mind-palace/session/enrichers/activity_kind_test.go`

**Depends on:** none

- [ ] **Step 1: Write the failing table test** — `TestCommitMessageFromAFileHereDocument`: `"git commit -q -F - <<'EOF'\nmind-palace: Go 1.26.12\n\nbody\nEOF"` → `"mind-palace: Go 1.26.12"`; the same with `-s -F -`, `--file -`, `--file=-`, `<<EOF`, `<<\"EOF\"`, `<<-EOF` with a tab-indented body; `git commit -F msg.txt` → `"git commit -F msg.txt"` (unchanged); the existing `-m` and `$(cat <<'EOF' …)` cases still pass.
- [ ] **Step 2: Run it and see it fail** — `cd mind-palace && go test ./session/enrichers/ -run CommitMessage`
- [ ] **Step 3: Implement** — Before the fallback, match `(?:-F|--file)(?:=|\s+)-\b` in the commit stage and a here-document `<<-?\s*(['"]?)(\w+)\1\n(.*?)\n\s*\2\b` anywhere after it; return `firstLine` of the body.
- [ ] **Step 4: Run it and see it pass** — `cd mind-palace && go test -race ./session/enrichers/`
- [ ] **Step 5: Commit** — `git commit -s -m "enrichers: a commit's message from a -F - here-document"`

**Validation:** `cd mind-palace && go test -race ./session/enrichers/`

### 4.2: No roll-up block ends on a heading

**Files:**
- Modify: `mind-palace/session/summary/extract.go`
- Test: `mind-palace/session/summary/summary_test.go`

**Depends on:** none

- [ ] **Step 1: Write the failing test** — `TestExtractNotesNeverEndsOnAHeading`: one `<note label="2026-12-14">` whose body is `## First request\nx\n## Commits\n- a\n- b\n- c\n- d\n- e\n## Files edited\n- f`; want `"### 2026-12-14\nFirst request:\nx\nCommits:\n- a\n- b\n- c\n- d\n- e"`. A second note whose 8th line is the plain `Files edited:` (already converted) is trimmed the same way. A note of headings only keeps its `### label` line alone.
- [ ] **Step 2: Run it and see it fail** — `cd mind-palace && go test ./session/summary/ -run ExtractNotes`
- [ ] **Step 3: Implement** — In `extractNotes`, collect each block's kept lines, then drop trailing lines that came from a `#` heading or are non-bullet lines ending in `:` before writing them.
- [ ] **Step 4: Run it and see it pass** — `cd mind-palace && go test -race ./session/summary/ ./session/memory/`
- [ ] **Step 5: Commit** — `git commit -s -m "memory: a roll-up block never ends on an empty heading"`

**Validation:** `cd mind-palace && go test -race ./session/...`

## Phase 5: Closed pull requests

### 5.1: BranchPR reports the newest closed one when none is open

**Files:**
- Modify: `mind-palace/collect/ghprobe/ghprobe.go`
- Modify: `mind-palace/collect/ctxdata/ctxdata.go`
- Modify: `mind-palace/collect/ctxsource/sources.go`
- Modify: `mind-palace/collect/ctxtmpl/builtin/prime/040-branch.tmpl`
- Modify: `mind-palace/collect/ctxtmpl/builtin/git-brief.tmpl`
- Test: `mind-palace/collect/ghprobe/ghprobe_test.go`
- Test: `mind-palace/collect/prime/render_test.go`

**Depends on:** none

**Interfaces:**
- Produces: `func (p Probe) BranchPR(ctx context.Context, branch string) (*ctxdata.PR, error)`; `ctxdata.PR.ClosedNumber int, ClosedTitle, ClosedState string`.

- [ ] **Step 1: Write the failing tests** — Fake runner answers `gh pr list --head b --state all --limit 5 --json number,title,url,state,isDraft`: `[{83,MERGED},{90,OPEN}]` → `Number 90`, `ClosedNumber 0`; `[{83,MERGED},{71,CLOSED}]` → `Number 0`, `ClosedNumber 83`, `ClosedState "MERGED"`; `[]` → nil; `notSetUp` errors still `ErrNotSetUp`. Render: `pr: none (#83 merged: Security alerts)` in BRANCH and git-brief; an open PR renders as today.
- [ ] **Step 2: Run them and see them fail** — `cd mind-palace && go test ./collect/ghprobe/ ./collect/prime/`
- [ ] **Step 3: Implement** — Rename `OpenPR` to `BranchPR` (one call site, `sources.go:304`); pick the open one, else the highest number; lower-case the state in templates (`{{lower .PR.ClosedState}}`, or spell `merged`/`closed`).
- [ ] **Step 4: Run them and see them pass** — `cd mind-palace && go test -race ./collect/...`
- [ ] **Step 5: Commit** — `git commit -s -m "context: pr shows the branch's merged or closed pull request when none is open"`

**Validation:** `cd mind-palace && go test -race ./collect/...`

## Phase 6: work template, documentation and the real check

### 6.1: note: none, docs, render on this repository

**Files:**
- Modify: `mind-palace/collect/ctxtmpl/builtin/work.tmpl`
- Modify: `docs/context-templates.md`
- Test: `mind-palace/collect/ctxtmpl/builtin_test.go`

**Depends on:** none

- [ ] **Step 1: Write the failing test** — Rendering `work` with no `memory-handoff` or `memory-pinned` item ends with `note: none`; with one it prints `note:` and the text as today. (Put it with the existing built-in template tests; create `builtin_test.go` only if none exists.)
- [ ] **Step 2: Implement** — `{{else}}note: none` after the `$found` branch.
- [ ] **Step 3: Update the documentation** — `docs/context-templates.md`: `.Git.BaseRef` (and that `BaseLog`/`DiffStat` read it), `.Clued.Account`, `.Clued.Token`, `.PR.ClosedNumber`/`ClosedTitle`/`ClosedState`, BUILD's subdirectory projects; update the git-brief example at lines 325-335 to the new pr line.
- [ ] **Step 4: Run the full suite** — `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go test -race ./...`
- [ ] **Step 5: Render all three templates on this repository and compare** — With local `main` left behind `origin/main`: `go run ./cmd/mind-palace context render prime`, `… git-brief`, `… work` from the repository root; check each acceptance criterion.
- [ ] **Step 6: Commit** — `git commit -s -m "context: work says when there is no note; docs for the new fields"`

**Validation:** `cd mind-palace && go test -race ./...`

## Acceptance Criteria

- [ ] On a checkout whose local `main` is behind `origin/main`, `prime` shows `=== LOG:origin/main ===` starting at `origin/main`'s newest commit, and a branch merged into it shows `no diff against origin/main`.
- [ ] A repository with no `origin` shows `LOG:main` and its diff as before.
- [ ] In server mode ENV `account_id` is the token's account and CLUED reads `server: healthy (https://clued.cloud) token dev, account 55fc17fbc7767a38`; an unreachable server shows neither.
- [ ] BUILD on this repository lists `=== Go Project (mind-palace/) ===`, `=== Node Project (vscode-extension/) ===` and `=== mise (mise.toml) ===`.
- [ ] A `git commit -s -F - <<'EOF'` commit is captured with its subject; no MEMORY block ends on a heading.
- [ ] `pr:` reads `none (#83 merged: …)` on a branch whose pull request was merged, and an open pull request renders as before.
- [ ] `work` prints `note: none` when no handoff or pinned note exists.
- [ ] `gofmt -l` empty, `go vet ./...` silent, `go test -race ./...` passes, with and without `MIND_PALACE_TEST_MONGODB_URI`.

## Self-Review

| Requirement | Delivered by |
|---|---|
| Stale base branch | 1.1 |
| account_id unknown / no server account | 2.1 |
| No build tool detected | 3.1 |
| Commit commands in notes | 4.1 |
| Empty headings in roll-ups | 4.2 |
| pr: none for a merged branch | 5.1 |
| work silent without a note | 6.1 |
| Docs | 6.1, Step 3 |

**Placeholder scan:** No TBDs; every step names its test, values or command.
**Residual risk:** The commit fix reaches clued.cloud's enricher only when clued-cloud pins the release; notes already stored keep the old text. `gh pr list` ordering is not relied on (highest number wins).

## Next Steps

1. After merge, bump the mind-palace pin in clued-cloud so the server-side enricher reads here-document commits.
