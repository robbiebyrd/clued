---
id: 0262-r8p
title: 'Readers: documentation, pull request B and the release order'
purpose: Ship the readers in the right order and leave the protocol reference and stories current.
type: chor
status: complete
priority: "2"
effort: M
created: "2026-12-22T16:27:56.223Z"
updated: "2026-12-23T03:15:16.993Z"
started: "2026-12-22T22:27:13.741Z"
completed: "2026-12-23T03:15:16.386Z"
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

- [x] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`
- [x] VERIFY: `cd mind-palace && MIND_PALACE_TEST_MONGODB_URI=mongodb://127.0.0.1:27017 go test -race ./...`
- [~] [MANUAL] With one Codex and one Claude Code session, `file_history` lists both, `search_commands` finds a command from each and `peers` names the other
- [~] [MANUAL] `mind-palace session migrate agent-events --requeue-skipped` was run once on the local store

## Work Log

### 2026-12-22T22:44:47.681Z - Whole-branch review of plan 2 (a0f00c1..5d97121): With fixes; 0 Critical, 3 Important (I1 Codex edits invisible under metadata-only capture, I2 edits invisible until the v2 backfill ends, I3 the older-server error takes down get_session_context and prime), 10 Minor; fix wave running (FileEvents admits unmeasured changing post rows; a session-level sentinel degrades get_session_context's top commands, prime and peer-guard; index, logging, adapter and doc fixes). Full suite passed on 5d97121 with and without Mongo. Story 0267-2fb filed for the un-scoped by-tool-use route.

### 2026-12-22T23:41:33.817Z - Pull request B opened: https://github.com/robbiebyrd/clued/pull/99 (agent-hooks-p2-3.4 → agent-hooks-p2-1.1, head cc8fe66), with the release-order notes (Clued Cloud first, migrate --requeue-skipped once, older plugins lose file history and command search until they update). Step 2 done; Step 3 (Clued Cloud release, manual check) remains.

### 2026-12-23T03:13:18.719Z - Criteria 1 and 2 checked: gofmt, vet, build and go test -race ./... passed on the readers trunk without MongoDB (cc8fe66) and with it (4c9a389, mongo:7 on 27018), and CI passed on main at 0d3117d and 821c298 (v1.2.49).

### 2026-12-23T03:15:16.993Z - Criteria 3 and 4 moved to bug 0266-xho (2026-12-23): Clued Cloud holds no Codex event yet because Codex hook events are dropped in remote mode (session find --agent codex is empty), so neither the side-by-side check nor the requeue has anything to act on; this machine has no local store and the server takes no client requeue. Clued Cloud v0.2.32 is out with the readers; the Claude Code half is verified on it (typed rows from /file-events and /bash-events).
