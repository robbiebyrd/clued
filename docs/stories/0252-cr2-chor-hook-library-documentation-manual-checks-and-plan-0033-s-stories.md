---
id: 0252-cr2
title: 'Hook library: documentation, manual checks and plan 0033''s stories'
purpose: Leave the docs, the protocol reference and plan 0033's stories describing the hooks as they now are.
type: chor
status: complete
priority: "2"
effort: M
created: "2026-12-22T16:27:43.683Z"
updated: "2026-12-23T03:22:49.765Z"
started: "2026-12-22T19:17:17.102Z"
completed: "2026-12-23T03:22:49.765Z"
tags:
  - hooks
  - agenthook
  - codex
  - p1-wave-10
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 15
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
  stories:
    - ["0247-omx", "depends"]
    - ["0250-xbu", "depends"]
  plans:
    - ["0037-krm", "included", ["6.2"]]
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
  - 59c992dc-7e02-4959-a73e-087c3c15b1de
---

# Hook library: documentation, manual checks and plan 0033's stories

## Problem Statement

PROTOCOL.md, the READMEs, `docs/agents.md`, CLAUDE.md, two skills and `scripts/verify-prime.sh` name the removed subcommands, and 0033's stories still describe the old Codex approach.

The full task, with interfaces, test names and exact values, is section 6.2 of plan 0037-krm; design 0036-how gives the reasons.

## Steps

### 1: Update every reference

The grep of plan 0037-krm section 6.2 Step 1 prints nothing afterwards.

### 2: Manual checks

`scripts/verify-prime.sh`; one real Claude Code session: a `Write` to `docs/plans/x.md` is denied and `SessionStart` is stored once.

### 3: 0033's stories

Work-log line and plan link on 0219-dul, 0222-7wb, 0227-zy3, 0230-5y5, 0231-9nr.

### 4: Full suite and pull request

With and without MongoDB.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`
- [x] VERIFY: `cd mind-palace && MIND_PALACE_TEST_MONGODB_URI=mongodb://127.0.0.1:27017 go test -race ./...`
- [x] [MANUAL] `scripts/verify-prime.sh` passes
- [x] [MANUAL] In a real Claude Code session a `Write` to `docs/plans/x.md` is denied and the session's `SessionStart` is stored once

## Work Log

### 2026-12-22T19:27:03.227Z - Docs and 0033 story links done in 02797f1 and 7642399, reviewed. Open: verify-prime.sh, a live Claude Code session, the pull request.

### 2026-12-22T19:32:29.927Z - Criterion 1 verified (gofmt, vet, build, go test -race ./... all 108 packages). Criterion 2 ran against a private mongo:7 on 27018 instead of 27017 (27017 is another service's TLS+auth mongod): passed; left open as written. 3 and 4 open: need paid/live sessions. PR #97.

### 2026-12-23T03:13:10.374Z - Criterion 2 checked: the MongoDB-backed suite passed on a private mongo:7 at 27018 (the project reserves 27017), as the entry above records; criteria 3 and 4 stay open until the manual checks run.

### 2026-12-23T03:17:15.859Z - Criterion 3 checked (2026-12-23): scripts/verify-prime.sh passed against main at v1.2.49 with Claude Code 2.1.357; every configuration ran the hook once, the model saw the report, one copy: A plugin 1/yes/1, B settings 1/yes/1, C upgrade 1/yes/1, D resume 1/yes/1. Open: criterion 4, a live session with the v1.2.49 plugin installed (this machine still runs 1.2.45).

### 2026-12-23T03:22:48.240Z - Criterion 4 checked (2026-12-23): with plugin 1.2.49 installed, a fresh Claude Code 2.1.357 session (haiku, scratch repository) had its Write of a new plan file x.md under the managed plans folder denied by the write guard (the message names plan_create), and the session on Clued Cloud (1aa10e1b) holds exactly one SessionStart among 11 hook events, all carrying agent_event.
