---
id: 0192-ji7
title: review-brief template and documentation for both reports
purpose: Put the branch, its commits and files, the sessions that wrote it and its checks into one report for writing or reviewing a pull request, and document both new templates.
type: feat
status: complete
priority: "3"
effort: S
created: "2026-12-18T23:03:36.484Z"
updated: "2026-12-19T00:02:53.166Z"
started: "2026-12-18T23:41:01.346Z"
completed: "2026-12-19T00:02:53.166Z"
tags:
  - context
  - templates
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
    files:
      - mind-palace/collect/ctxtmpl/builtin/review-brief.tmpl
      - mind-palace/collect/ctxtmpl/load_test.go
      - mind-palace/collect/ctxtmpl/render_test.go
      - mind-palace/session/sessionmcp/sessionmcp.go
      - docs/context-templates.md
      - PROTOCOL.md
      - README.md
      - skills/clued-context/SKILL.md
  specs:
    - docs/plans/0026-mah-dsgn-verify-and-review-brief-context-reports.md
  stories:
    - ["0190-o2l", "depends"]
    - ["0189-smx", "depends"]
    - ["0191-204", "depends"]
  plans:
    - ["0027-cmw", "included", ["5"]]
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
  "4":
    status: complete
sessions:
  - 398e2f1b-59a5-4cae-bfe7-7a5bab963ba4
---

# review-brief template and documentation for both reports

## Problem Statement

Once `verify`, `changes` and `touches` exist (0190-o2l, 0189-smx, 0191-204), nothing combines them into the review report, and the documentation, the `render_context` description and the clued-context skill name only `prime`, `git-brief` and `work`.

This story adds `builtin/review-brief.tmpl` and documents both new templates (plan 0027-cmw section 5.1).

**Impact:** Pull request descriptions keep being assembled by hand, and agents are never told the new reports exist.

## Steps

### 1: Failing golden tests

review-brief with all sources fresh (the layout in 0026-mah), with `.Touches` unavailable, with `.Changes` disabled on a detached HEAD, and with 60 commits and 120 files; loader list `git-brief,prime,review-brief,team,verify,work`.

### 2: Write review-brief.tmpl

maxChars 4000, sources `[git, changes, touches, verify, worktree, pr]`, at most 20 commits and 30 files printed, each block guarded by its `.State`.

### 3: Documentation

`docs/context-templates.md` built-in section with both templates; PROTOCOL.md and README built-in lists; the `render_context` description in sessionmcp.go; `skills/clued-context/SKILL.md`: `verify` before claiming a change works or when resuming, `review-brief` before writing a pull request description.

### 4: Full checks and the real render

gofmt, vet, build, `go test -race ./...` with and without MongoDB; render both on a branch of this repository and check each line against git and the captured sessions; edit a file and see `verify` go stale; commit signed off.

## Acceptance Criteria

- [x] VERIFY: cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...
- [x] `context render review-brief` on a branch of this repository shows the base and merge base, commits, files with line counts, stories and plans, the sessions that edited the files, the checks, uncommitted files and the pull request, each matching git and the captured data.
- [x] With one source unavailable the other blocks still print and the footer names it.
- [x] docs/context-templates.md, PROTOCOL.md, README, the `render_context` description and the clued-context skill name `verify` and `review-brief`.
- [x] The prime report is unchanged.

## Work Log

### 2026-12-19T00:02:44.430Z - Implemented in 435149b, merged at 19c33ba. review-brief.tmpl (sources git, changes, touches, verify, worktree, pr; budget 8s) with goldens; docs in context-templates.md, README, PROTOCOL.md, the render_context description and the clued-context skill. maxChars is 6000, not the planned 4000: a branch of ten commits with its files, touching sessions and checks needs it. A real render matched git (10 commits, 46 files +4718 -35, 14 uncommitted, no PR). Follow-ups: efd12bd (verify ignores plan and story documents, HEAD moved (merge), verify maxChars 3000) and a08ceee (a run's directory is the line's cwd, not the session's; Activities projects line.cwd).
