---
id: 0341-yad
title: A login that is an environment variable reaches its own CLI reviewer
purpose: A user who signs in with a token or through Bedrock or Vertex can use the CLI as a reviewer.
type: feat
status: in_progress
priority: "3"
effort: S
created: "2026-12-28T14:47:14.854Z"
updated: "2026-12-28T14:47:56.562Z"
started: "2026-12-28T14:47:56.561Z"
tags:
  - plans
  - review
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - mind-palace/planreview/process.go
      - mind-palace/planreview/claude.go
      - mind-palace/planreview/codex.go
      - mind-palace/planreview/testdata/README.md
  stories:
    - ["0331-5jm", "depends"]
  plans:
    - ["0069-8a8", "included", ["7.3"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
---

# A login that is an environment variable reaches its own CLI reviewer

## Problem Statement

A CLI reviewer's environment loses every variable that looks like a secret, so a Claude Code OAuth token and Bedrock or Vertex credentials are removed.

**Impact:** Such a user shows as not signed in. The user decided on 2026-12-28 to pass each CLI its own login variables and the cloud credentials when Bedrock or Vertex is switched on.

## Steps

### 1: The variables

From each CLI's documentation; recorded in the testdata README with what was not observed.

### 2: Tests first

Without a stored login the variables stay and the CLI counts as signed in; with one they are removed, as the API key is today; everything else that looks like a secret is removed in both cases.

### 3: The notice

Names the variables that are passed, never a value.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test -race ./planreview`
- [ ] [MANUAL] No value of a kept variable appears in output, errors or arguments
- [ ] [MANUAL] With a stored login the login variables are removed

## Files

- `mind-palace/planreview/process.go`
- `mind-palace/planreview/claude.go`
- `mind-palace/planreview/codex.go`
- `mind-palace/planreview/testdata/README.md`

## Work Log
