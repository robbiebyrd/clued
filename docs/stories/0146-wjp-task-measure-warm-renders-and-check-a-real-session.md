---
id: 0146-wjp
title: Measure warm renders and check a real session
purpose: The speed target is a measured fact before release.
type: task
status: complete
priority: "3"
effort: S
created: "2026-12-15T19:16:45.797Z"
updated: "2026-12-18T04:34:26.909Z"
started: "2026-12-16T17:08:59.776Z"
completed: "2026-12-18T04:34:26.909Z"
tags:
  - context
  - templates
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 17
links:
  repo:
    remote: https://github.com/robbiebyrd/clued.git
    files:
      - mind-palace/collect/prime/bench_test.go
  stories:
    - ["0145-b09", "depends"]
  plans:
    - ["0014-tqk", "included", ["7.2"]]
    - ["0013-r1f", "included"]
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
sessions:
  - 21681597-40e7-5be6-97ba-c17e552bd882
---

# Measure warm renders and check a real session

## Problem Statement

The design aims for a warm render under 100 ms, which nobody has measured.

This is section 7.2 of plan 0014-tqk, which holds the exact types and signatures to build and the constraints every story shares.

## Steps

### 1: Benchmark a warm render

`BenchmarkRenderGitBriefWarm` and `BenchmarkRenderPrimeWarm` in a temporary repository of 5,000 files, with a fake gh.

`go test ./collect/prime/ -bench Render -run '^$'`

### 2: Measure on this repository

Record in this plan's next steps the warm times of `git-brief` and `work`, with and without the PR. The target is under 100 ms without network sources; if it is missed, report it rather than adjusting the target.

### 3: Check in a real session

With a dev checkout (`devRepoPath`): start a session and compare its prime report with the previous release's; switch branch in another terminal and render `git-brief`.

### 4: Run everything CI runs

`test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`

### 5: Commit

`git commit -s -m "context: render benchmarks"`

## Acceptance Criteria

- [x] Warm times of `git-brief` and `work`, with and without the PR, are recorded in plan 0014-tqk
- [x] A miss of the 100 ms target without network sources is reported, not hidden
- [x] [MANUAL] A session started from a dev checkout shows the same prime report as the previous release, and `git-brief` shows a branch switched in another terminal
- [x] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`

## Files

- `mind-palace/collect/prime/bench_test.go` - tests

## Work Log

### 2026-12-18T04:34:17.230Z - Real-session check (2026-12-18, Claude Code 2.1.352, Linux cloud container, main at 05caa78). Prime: the plugin's own SessionStart command (`scripts/clued hook prime`, devRepoPath = this checkout, so the shim built main) run for this repository, compared with release v1.2.31 (the last before PR #74) on the same input. Same sections in the same order, same values, except three expected differences: STORIES and PLANS list the open stories and plans where v1.2.31 printed [FALLBACK: STORIES] and [FALLBACK: PLANS]; FILES keeps fewer README lines because those filled sections now share the report's byte cap (Capped halves the longest section); and `pr: unavailable` where v1.2.31 said `pr: none`, because gh's GraphQL is refused in this container and the new probe reports the failure instead of hiding it. The live Claude Code session that ran this check received one copy of the template-rendered report at startup (release v1.2.37). A nested `claude -p` session could not sign in inside the container, so the report was taken from the hook command rather than from a second session. git-brief: rendered on branch feature-a, then another shell created and switched to feature-b and added a file; the next render showed feature-b and the changed file (0.12 s).
