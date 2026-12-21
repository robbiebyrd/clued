---
id: 0024-g0c
title: 'Context report accuracy: base branch, account, build tools, memory notes, pull request, handoff'
type: dsgn
status: complete
priority: "3"
created: "2026-12-18T15:03:03.669Z"
updated: "2026-12-21T16:51:02.982Z"
completed: "2026-12-21T16:51:02.982Z"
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
sessions:
  - 398e2f1b-59a5-4cae-bfe7-7a5bab963ba4
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# Context report accuracy: base branch, account, build tools, memory notes, pull request, handoff

## Summary

**Goal:** Every line of the rendered context templates (prime, git-brief, work) matches the repository, the server and the session as they are.

**Problem:** Rendered on 2026-12-18 on `fix/security-alerts` (merged in #83), the report misled in six ways: LOG and DIFF-STAT read a local `main` 9 commits behind `origin/main` (397 files, +44,116 lines of phantom diff against an empty real one); `account_id: unknown` on every Linux machine and no clued account in server mode; `no build tool detected` for a repository with `mind-palace/go.mod`, `vscode-extension/package.json` and `mise.toml`; memory notes listing `git commit -q -F - <<'EOF'` instead of commit subjects and blocks ending on an empty `Files edited:` heading; `pr: none` for a branch whose pull request was merged; `work` silent when there is no handoff.

**Approach:** Fix each at its source: the git source prefers the remote-tracking default branch, the CLUED source keeps the whoami principal, the build probe looks one level down, the commit enricher reads here-document messages and the roll-up never ends on a heading, the PR probe also reports the newest closed pull request, and the work template says `none`.

---

# Part 1 — Design

## Current State

- Base ref: [collect/ctxsource/sources.go:236-251](../../mind-palace/collect/ctxsource/sources.go) finds the default branch through `origin/HEAD` but reads `refs/heads/<default>` for `BaseLog` and `DiffStat`; with no local branch it reports nothing (pinned by `TestDefaultBranchWithoutALocalRefIsEmptyAndFresh`). The git fingerprint already includes `refs/remotes/origin/<default>`.
- Account: `session.AccountIDFor` reads `lastKnownAccountUuid` from `~/Library/Application Support/Claude/config.json` (macOS only); it is also the isolation key every capture is stamped with locally. `ctxsource.ServerHealthy` calls whoami and drops the `Principal`.
- Build: `envprobe.DetectBuildTool` checks five markers in the root only, first match wins.
- Commits: `enrichers.commitMessage` reads `-m`/`--message` (including `"$(cat <<'EOF' … EOF)"`); `-F -` with a here-document falls back to the command text.
- Roll-ups: `summary.extractNotes` keeps the first 8 lines of each note, headings included, so a block can end on a heading.
- The `memory-recent 2026-12-17` dated yesterday is correct: day and recent roll-ups cover days before today (UTC) by design; not changed here.
- PR: `ghprobe.OpenPR` lists `--state open` only.
- work: prints nothing when no `memory-handoff` or `memory-pinned` exists.

## Decisions

- **The base of LOG and DIFF-STAT is `refs/remotes/origin/<default>` when it exists, else `refs/heads/<default>`, else none; `ctxdata.Git.BaseRef` names it (`origin/main` or `main`) and the section is `LOG:<BaseRef>`.** — Pull requests merge into the remote branch; a local `main` lags until pulled, which is the normal state of a feature checkout. Nothing fetches: the report stays read-only and is as fresh as the last fetch.
- **The context cache `Schema` goes from 1 to 2.** — A cached git value from the old rule has the same fingerprint as the new one and would keep rendering the stale local base until a ref moves.
- **`ServerPrincipal` replaces the bool of `ServerHealthy` as the cached whoami answer; `ctxdata.Clued` gains `Account` and `Token`. In server mode ENV `account_id` shows `Clued.Account`, and the CLUED line names the token and the account.** — In server mode the server stamps every write with the token's account, so that is the account that matters; the whoami call already happens, so this costs no request.
- **`session.AccountIDFor` and the local isolation key are unchanged.** — Changing where the local account id comes from would re-key captures already stored as `unknown` and hide them from queries.
- **Build detection reports the root project and every immediate subdirectory with a marker (skipping dot directories, `node_modules`, `vendor`, `testdata`), at most 8, plus `mise.toml` as a label with no command. The root keeps today's label; a subdirectory adds ` (<dir>/)` to it.** — Monorepos put modules one level down (this one does); depth 1 bounds the cost and the output, and an unchanged root label keeps every root-only golden as it is.
- **`commitMessage` reads the first line of a here-document passed with `-F -`, `--file -` or `--file=-` (`<<EOF`, `<<-EOF`, `<<'EOF'`, `<<"EOF"`); `-F <path>` keeps today's fallback.** — That is how agents commit in this repository (CLAUDE.md asks for `git commit -s` with a heredoc), so most commits today are captured as the command.
- **`extractNotes` drops heading lines (a `#` heading or a non-bullet line ending in `:`) left at the end of a kept block.** — A heading without content is noise in the 1500-token bundle; dropping only trailing ones keeps the 8-line budget and every heading that has content.
- **`ghprobe.BranchPR` makes one `gh pr list --state all --limit 5` call: the open pull request stays in `Number`/`Title`/`URL`/`PRState`/`Draft`; with none open, the highest-numbered closed or merged one fills `ClosedNumber`, `ClosedTitle`, `ClosedState`. Templates print `pr: none (#83 merged: <title>)`.** — Keeping `Number` as the open pull request leaves user templates that test it correct; one call replaces one call.
- **`work` prints `note: none` when there is no handoff or pinned note.** — Its description promises the note; a missing line reads as a broken template.

### Rejected alternatives

- **`git fetch` before rendering** — Network on every render, a write to refs, and failures offline; the prime report is read-only.
- **Read the Claude account from `~/.claude.json` on Linux** — It is absent on this machine too, and it would change the isolation key (see decisions).
- **Make `.PR.Number` the newest pull request of any state** — Templates that treat `.PR.Number` as open would show a merged pull request as current.
- **Recursive build detection** — Unbounded on large trees; depth 1 covers the layouts seen.

## Design

### Git base ref

`gitprobe.Probe.HasRef(ctx, ref string) (bool, error)` generalises `HasBranch` (which becomes `HasRef(ctx, "refs/heads/"+name)`). The git source picks the base, sets `Git.BaseRef`, and reads `Commits` and `DiffStatAgainst` from it. Templates `050-log-base.tmpl` and `070-diff-stat.tmpl` use `BaseRef`; the empty diff reads `no diff against <BaseRef>`.

### Server principal

`ctxsource.ServerPrincipal(ctx, c) (Principal, bool)` caches the principal per URL and token as `ServerHealthy` cached success; `ServerHealthy` returns its bool. `cluedSource` fills `Clued.Account` and `Clued.Token`. `010-env.tmpl` prints the server account in server mode; `020-clued.tmpl` prints `server: healthy (<url>) token <name>, account <id>`.

### Build detection

`envprobe.Probe.DetectBuildTool` scans the root and its subdirectories as decided; `envprobe.Probe.BuildMarkerPaths() []string` lists every marker path that exists, so the build source fingerprints the files that decide the answer.

### Memory notes

`enrichers.commitMessage` gains the here-document case. `summary.extractNotes` trims trailing headings per block. Notes and roll-ups written from then on are correct; in server mode the enricher runs on the server, so the commit fix reaches clued.cloud when clued-cloud pins the release.

### Pull request

`ghprobe.Probe.BranchPR(ctx, branch) (*ctxdata.PR, error)` replaces `OpenPR`; `ctxdata.PR` gains `ClosedNumber int`, `ClosedTitle string`, `ClosedState string` (`MERGED` or `CLOSED`). `040-branch.tmpl` and `git-brief.tmpl` render the closed one after `none`.

### Error Handling

Unchanged rules: a git or gh failure fails the source rather than caching an empty answer (`TestGitSourceFailuresAreNotCachedAsEmpty` gains the remote-ref check); a failed version command is skipped; whoami failure is `unreachable`.

### Edge Cases

- No `origin`, or `origin/HEAD` unset: the local default branch, as today.
- `origin/HEAD` names a branch that exists only remotely: it now has a log and a diff.
- The branch is fully merged: `no diff against origin/main`.
- whoami fails or times out: `unreachable`, no account, no token; ENV falls back to the local account id.
- A branch name reused for several pull requests: the open one, else the highest-numbered closed one.
- A subdirectory that is a symlink, or more than 8 projects: symlinks are not followed; the first 8 by name are listed.
- A here-document with `<<-EOF` (tab-stripped) or a quoted delimiter; `-F msg.txt` stays the command.

## Considerations

- **Security:** No new commands beyond `git rev-parse --verify` of a remote ref and a wider `gh pr list`; both are already allowed read-only commands. The token's name and account id are shown, never the token.
- **Performance:** One extra `rev-parse`; one `ReadDir` of the root plus at most one `Stat` per subdirectory and marker; no extra network call.

## Testing

Unit tests per package against real temporary git repositories (as `ctxsource` does), a fake `collect.Runner` for `gh` and version commands, an `httptest` whoami server, table tests for `commitMessage` and `extractNotes`; `collect/prime/testdata/full.golden` updated for the new labels. A final check renders all three templates on this repository.

## Scope

**In scope:**

- The six findings above, their templates, `ctxdata` fields and `docs/context-templates.md`

**Out of scope:**

- Rewriting stored notes and roll-ups — Past days are not rebuilt; new notes are correct from the release on
- The local isolation account id — Re-keying stored captures is its own change
- Today's notes in the recent roll-up — Correct by design: roll-ups cover days before today
