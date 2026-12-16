---
id: 0146-wjp
title: Measure warm renders and check a real session
purpose: The speed target is a measured fact before release.
type: task
status: in_progress
priority: "3"
effort: S
created: "2026-12-15T19:16:45.797Z"
updated: "2026-12-16T17:24:53.917Z"
started: "2026-12-16T17:08:59.776Z"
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
    status: pending
  "4":
    status: complete
  "5":
    status: complete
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
- [ ] [MANUAL] A session started from a dev checkout shows the same prime report as the previous release, and `git-brief` shows a branch switched in another terminal
- [x] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`

## Files

- `mind-palace/collect/prime/bench_test.go` - tests

## Work Log
