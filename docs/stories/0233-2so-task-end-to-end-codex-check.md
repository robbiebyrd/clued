---
id: 0233-2so
title: End-to-end Codex check
purpose: One script proves capture, prime, guards, restore and upgrade survival with a real Codex CLI.
type: task
status: complete
priority: "3"
created: "2026-12-21T14:51:01.790Z"
updated: "2026-12-26T06:17:22.500Z"
started: "2026-12-26T05:12:56.272Z"
completed: "2026-12-26T06:17:22.213Z"
tags:
  - codex
  - verify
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
    - docs/plans/0030-nrn-dsgn-clued-for-codex-and-other-agents-through-open-standards.md
    - docs/plans/0032-z7t-impl-implement-clued-for-codex-and-other-agents.md
  web:
    PR 172: https://github.com/robbiebyrd/clued/pull/172
  plans:
    - ["0033-tlp", "included", ["8.1"]]
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# End-to-end Codex check

## Problem Statement

Unit tests cannot show that Codex really runs the hooks, keeps trusting them across a plugin upgrade, and resumes a restored session.

## Steps

### 1: Write `scripts/verify-codex.sh`

Gated by `CLUED_VERIFY_CODEX=1`, per section 8.1 of plan 0033-tlp. It also checks that the stored usage equals Codex's own totals and that no line of the run is of an unknown type.

### 2: Run once

Record the output in the PR.

### 3: IDE extension

Capture one IDE session; record the result in `docs/codex.md`.

## Acceptance Criteria

- [x] [MANUAL] `CLUED_VERIFY_CODEX=1 go test ./plugin -run VerifyCodex` passed once against the pinned Codex, output in the PR
- [x] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go test -race ./...`

## Work Log

### 2026-12-22T17:52:10.048Z - Blocked (2026-12-22): runs last, after plan 0037-krm, plan 0038-vw4 and the transcript stories behind 0236-td7.

### 2026-12-24T01:51:48.360Z - 2026-12-24: waits only for 0232-cau, whose restore the script checks. Its other dependencies are merged.

### 2026-12-24T02:38:20.839Z - 2026-12-24: the script is being built on the branch of 0232-cau. It runs the real Codex against a stand-in for the model on the same machine, so it needs no login.

### 2026-12-26T05:12:54.429Z - Unblocked and started 2026-12-26: 0232-cau is merged (PR 159). The script is being built on a branch.

### 2026-12-26T06:17:22.500Z - 2026-12-26: merged (PR 172). The run against codex-cli 0.179.0 passed all 12 checks (output in the pull request), and the whole race suite passed with MongoDB (122 packages). The check of the editor extension moved to 0285-bbw.
