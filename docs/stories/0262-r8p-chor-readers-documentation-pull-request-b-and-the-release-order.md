---
id: 0262-r8p
title: 'Readers: documentation, pull request B and the release order'
purpose: Ship the readers in the right order and leave the protocol reference and stories current.
type: chor
status: in_progress
priority: "2"
effort: M
created: "2026-12-22T16:27:56.223Z"
updated: "2026-12-22T23:41:33.817Z"
started: "2026-12-22T22:27:13.741Z"
tags:
  - hooks
  - agenthook
  - codex
  - p2-wave-8
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 26
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
  stories:
    - ["0258-guj", "depends"]
    - ["0259-xdg", "depends"]
    - ["0260-mt3", "depends"]
    - ["0261-yt8", "depends"]
    - ["0222-7wb", "included"]
  plans:
    - ["0038-vw4", "included", ["4.2"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
  "4":
    status: pending
sessions:
  - 59c992dc-7e02-4959-a73e-087c3c15b1de
---

# Readers: documentation, pull request B and the release order

## Problem Statement

PROTOCOL.md and the docs describe the old routes, enrichers and fields. Clued Cloud must run the readers' release before clients use it.

The full task, with interfaces, test names and exact values, is section 4.2 of plan 0038-vw4; design 0036-how gives the reasons.

## Steps

### 1: Docs

PROTOCOL.md routes, capability, `session migrate agent-events`, v2 enrichments; README and docs naming the old enrichers; CLAUDE.md's `agentstore` row.

### 2: Pull request B

Branch `agent-events-readers`; the description gives the release order and the one-time `--requeue-skipped`.

### 3: Release Clued Cloud, then check

One Codex and one Claude Code session: `file_history` lists both, `search_commands` finds a command from each, `peers` names the other.

### 4: Stories

Work-log line and plan link on 0222-7wb and 0220-52i; note 0220's transcript half waits on 0236-td7.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`
- [ ] VERIFY: `cd mind-palace && MIND_PALACE_TEST_MONGODB_URI=mongodb://127.0.0.1:27017 go test -race ./...`
- [ ] [MANUAL] With one Codex and one Claude Code session, `file_history` lists both, `search_commands` finds a command from each and `peers` names the other
- [ ] [MANUAL] `mind-palace session migrate agent-events --requeue-skipped` was run once on the local store

## Work Log

### 2026-12-22T22:44:47.681Z - Whole-branch review of plan 2 (a0f00c1..5d97121): With fixes; 0 Critical, 3 Important (I1 Codex edits invisible under metadata-only capture, I2 edits invisible until the v2 backfill ends, I3 the older-server error takes down get_session_context and prime), 10 Minor; fix wave running (FileEvents admits unmeasured changing post rows; a session-level sentinel degrades get_session_context's top commands, prime and peer-guard; index, logging, adapter and doc fixes). Full suite passed on 5d97121 with and without Mongo. Story 0267-2fb filed for the un-scoped by-tool-use route.

### 2026-12-22T23:41:33.817Z - Pull request B opened: https://github.com/robbiebyrd/clued/pull/99 (agent-hooks-p2-3.4 → agent-hooks-p2-1.1, head cc8fe66), with the release-order notes (Clued Cloud first, migrate --requeue-skipped once, older plugins lose file history and command search until they update). Step 2 done; Step 3 (Clued Cloud release, manual check) remains.
