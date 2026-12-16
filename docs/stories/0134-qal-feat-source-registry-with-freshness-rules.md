---
id: 0134-qal
title: Source registry with freshness rules
purpose: Each kind of context says how it is collected and when it is out of date.
type: feat
status: complete
priority: "3"
effort: L
created: "2026-12-15T19:16:30.935Z"
updated: "2026-12-15T20:10:30.624Z"
started: "2026-12-15T19:58:23.928Z"
completed: "2026-12-15T20:10:30.624Z"
tags:
  - context
  - templates
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 5
links:
  repo:
    remote: https://github.com/robbiebyrd/clued.git
    files:
      - mind-palace/collect/ctxsource/source.go
      - mind-palace/collect/ctxsource/sources.go
      - mind-palace/collect/prime/ports.go
      - mind-palace/collect/prime/prime.go
      - mind-palace/collect/ctxsource/sources_test.go
  stories:
    - ["0131-1jh", "depends"]
    - ["0132-w1z", "depends"]
    - ["0133-i1r", "depends"]
  plans:
    - ["0014-tqk", "included", ["2.1"]]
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
---

# Source registry with freshness rules

## Problem Statement

Collecting is spread over the section functions of `prime.go`, with no notion of freshness. A registry gives each source one collect function and one rule, and lets later sources plug in.

This is section 2.1 of plan 0014-tqk, which holds the exact types and signatures to build and the constraints every story shares.

## Steps

### 1: Write the failing tests

With fake probes and ports: one test per source for its success value; `TestDisabled` (nil store, `NoStore`, nil docs, `NoDocs`, no repository, `ghprobe.ErrNotSetUp` each give `Disabled` with the sentinel prime prints today: `store disabled`, `no plans dir`, `not a git repo`, `none`); `TestNoOpenPRIsFresh`; `TestMemoryFingerprint` (differs by `Compact`, budget, server URL, account and stamp); `TestRules` (pins the rule table below).

### 2: Run the new tests and see them fail

They fail to compile or on the named assertions, not on setup.

`go test ./collect/ctxsource/`

### 3: Implement the sources

Rules: `env`, `worktree`, `pr`, `stories`, `plans` are `Always`. `git`: `fingerprint.Git`. `files`: `fingerprint.Files` of the five key documents, `docs/plans` and `docs/stories`. `build`: the marker files of `envprobe`'s `buildTools` (export their names as `envprobe.BuildMarkers()`), `MaxAge` 10 min. `clued`: config file, `MaxAge` 30 s. `session`: server and account, `MaxAge` 10 s, `Warm` false. `memory`: the parts in the test above, `MaxAge` 5 min. `Warm` is true for `git`, `files`, `build`, `clued`, `memory`. `SessionSource`, `MemorySource`, `DocSource` and `StoreFailure` move here; `prime` keeps aliases.

### 4: Run the tests and see them pass

`go test -race ./collect/...`

### 5: Commit

`git commit -s -m "context: source registry with freshness rules"`

## Acceptance Criteria

- [x] The PR, plans, stories, worktree and env are always collected on use; the other rules match the table in plan 0014-tqk, 2.1
- [x] A source that cannot work here is `disabled`, with the text prime prints today
- [x] The memory fingerprint changes with the server, account, budget, compact flag and memory writes
- [x] VERIFY: `cd mind-palace && go test -race ./collect/...`

## Files

- `mind-palace/collect/ctxsource/source.go` - new
- `mind-palace/collect/ctxsource/sources.go` - new
- `mind-palace/collect/prime/ports.go` - changed
- `mind-palace/collect/prime/prime.go` - changed
- `mind-palace/collect/ctxsource/sources_test.go` - tests

## Work Log
