---
id: 0139-lr0
title: primeTemplate chooses the session-start context
purpose: Each user decides what a session starts with.
type: feat
status: complete
priority: "3"
effort: S
created: "2026-12-15T19:16:36.935Z"
updated: "2026-12-16T15:05:55.375Z"
started: "2026-12-15T21:48:21.547Z"
completed: "2026-12-16T15:05:55.375Z"
tags:
  - context
  - templates
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 10
links:
  repo:
    remote: https://github.com/robbiebyrd/clued.git
    files:
      - mind-palace/session/config.go
      - mind-palace/cli/hook_prime.go
      - mind-palace/cli/context.go
      - mind-palace/session/config_test.go
      - mind-palace/cli/hook_test.go
  stories:
    - ["0138-7jj", "depends"]
  plans:
    - ["0014-tqk", "included", ["4.2"]]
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

# primeTemplate chooses the session-start context

## Problem Statement

`hook prime` always adds the whole report. A per-machine setting names another template, and a broken one must not leave the session without context.

This is section 4.2 of plan 0014-tqk, which holds the exact types and signatures to build and the constraints every story shares.

## Steps

### 1: Write the failing tests

`primeTemplate` from the file, overridden by `CLUED_PRIME_TEMPLATE`, default `prime`. `hook prime` with `primeTemplate: work` prints the `work` template under today's header line. With a template that is missing, does not parse or fails while rendering, it prints the built-in report. A repository file `.clued/context-templates/prime.tmpl` changes nothing. `source: compact` still gives the smaller memory bundle.

### 2: Run the new tests and see them fail

They fail to compile or on the named assertions, not on setup.

`go test ./session/ ./cli/ -run 'Prime|Config'`

### 3: Implement

`func (c Config) PrimeTemplateName() string`. The hook keeps its 3 s budget, its 8000 character cap and exit code 0. `primeCollector` sets `ConfigDir`.

### 4: Run the tests and see them pass

`go test -race ./session/ ./cli/ ./plugin/`

### 5: Commit

`git commit -s -m "hook prime: primeTemplate names the session-start template"`

## Acceptance Criteria

- [x] `primeTemplate` and `CLUED_PRIME_TEMPLATE` choose the template; the default is `prime`
- [x] A missing or broken template falls back to the built-in report, and the hook exits 0
- [x] A repository's `prime.tmpl` changes nothing
- [x] VERIFY: `cd mind-palace && go test -race ./session/ ./cli/ ./plugin/`

## Files

- `mind-palace/session/config.go` - changed
- `mind-palace/cli/hook_prime.go` - changed
- `mind-palace/cli/context.go` - changed
- `mind-palace/session/config_test.go` - tests
- `mind-palace/cli/hook_test.go` - tests

## Work Log
