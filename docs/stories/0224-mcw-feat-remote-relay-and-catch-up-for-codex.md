---
id: 0224-mcw
title: Remote relay and catch-up for Codex
purpose: Codex sessions reach a clued server in remote mode with their exact text, and an old server is refused.
type: feat
status: complete
priority: "3"
created: "2026-12-21T14:50:52.384Z"
updated: "2026-12-26T09:42:36.201Z"
started: "2026-12-24T01:29:09.136Z"
completed: "2026-12-26T09:42:35.792Z"
tags:
  - codex
  - remote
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
    PR 180: https://github.com/robbiebyrd/clued/pull/180
  stories:
    - ["0223-pzk", "depends"]
    - ["0299-fop", "depends"]
  plans:
    - ["0033-tlp", "included", ["5.4"]]
    - ["0041-he5", "included"]
progress:
  "1":
    status: complete
  "2":
    status: complete
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# Remote relay and catch-up for Codex

## Problem Statement

In remote mode there is no daemon: `hook relay` runs `session/catchup`, which accepts only Claude Code transcripts and keeps one offset per session. A Codex thread can have several files, and a server without the capability `transcriptLines` would drop the line's agent and treat it as Claude Code's.

## Steps

### 1: Failing tests

Section 5.4 of plan 0033-tlp.

### 2: Implement

Catch-up accepts the Codex root, places files with the code of 0223-pzk and keeps its offset per file. It sends `line`, `agent`, `cwd` and `original`, and goes on only when the server names as many originals as were sent. Rollouts newer than the last run are caught up too. A `token_count` line gives a limits sample on the server, picked by the code of 0223-pzk, because no daemon samples it. Against a server below `transcriptLines: 1` it sends nothing for Codex, notes it once and exits 0.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test ./session/catchup ./cli ./plugin`: a relay stores a rollout line by line with its exact text, the second file of a thread follows the first, a `token_count` line gives a limits sample, and Claude Code relays are unchanged
- [x] VERIFY: `cd mind-palace && go test ./session/catchup`: a server without the capability gets no Codex line; an answer that names fewer originals leaves the offset where it was
- [x] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go test -race ./...`
- [x] VERIFY: `cd mind-palace && go test ./plugin/ -run TestDocs`: docs/codex.md, docs/session-capture.md, docs/server.md and the agent pages describe the record of Codex sessions with a clued server, and no page says any more that it is missing

## Work Log

### 2026-12-22T17:51:58.341Z - Blocked (2026-12-22): waits on story 0236-td7, the agent-neutral transcript model, which decides how Codex rollouts are stored instead of translating them into Claude Code's shape (design 0036-how). The recorded rollouts are on main under mind-palace/session/agents/codex/testdata/rollouts/.

### 2026-12-23T14:31:03.991Z - Rewritten in part (2026-12-23) as approved design 0041-he5 says: lines as written with their original text, an offset per file, refused below the capability transcriptLines 1. Blocked: it waits only on 0223-pzk, whose placing code it shares, and on 0299-fop, because Clued Cloud must be deployed with the capability before this ships.

### 2026-12-24T01:15:28.202Z - 2026-12-24: 0223-pzk is merged (PR 152) and the relay is being built on a branch. Still blocked for its merge: Clued Cloud must be deployed with the capability first (0299-fop).

### 2026-12-24T01:29:07.442Z - Unblocked and started 2026-12-24: 0223-pzk is merged (PR 152) and Clued Cloud is live with the capability (0299-fop).

### 2026-12-24T01:35:10.440Z - 2026-12-24: the first version is built on a branch. Before its pull request: check a session's new files against the excluded folders before new lines of its other files are sent.

### 2026-12-26T05:12:57.564Z - 2026-12-26: the review's two findings and the check of excluded folders are being corrected, then the branch takes over what 0225-17h and 0232-cau changed.

### 2026-12-26T05:29:45.907Z - 2026-12-26: the guide docs/codex.md is on main (PR 164). The changes that remote mode needs in the pages are now part of this story.

### 2026-12-26T05:56:12.698Z - 2026-12-26: finished on its branch, with the guide's pages; an independent review is running before the pull request.

### 2026-12-26T06:05:22.276Z - 2026-12-26: the independent review found seven defects on the unmerged branch. They are being corrected, each with a test, before the pull request.

### 2026-12-26T06:53:20.597Z - 2026-12-26: all seven findings of the review are corrected on the branch, with tests, and main is merged into it. A second independent review of the corrections is running before the pull request.

### 2026-12-26T07:30:06.404Z - 2026-12-26: the second independent review confirmed further findings on the unmerged branch, about sessions in excluded folders and about sending after a failed request. They are being corrected, each with a test, before the pull request. The whole test suite passed on the state before.

### 2026-12-26T08:16:15.108Z - 2026-12-26: the findings of the second review are corrected on the branch, with tests, and main with 0305 to 0307 is merged into it. A check of only these corrections and the whole test suite are running.

### 2026-12-26T08:39:00.360Z - 2026-12-26: the whole test suite passed (122 packages). The check of the last corrections confirmed nine narrow findings; they are being corrected in a last round before the pull request.

### 2026-12-26T09:10:29.474Z - 2026-12-26: the nine findings are corrected (5dce8f5f) and the whole test suite passed again (122 packages). One more independent check confirmed eleven narrow findings; they are being corrected before the pull request.

### 2026-12-26T09:42:36.201Z - 2026-12-26: merged (PR 180), after two reviews and two checks of the corrections; all that they confirmed is corrected with a test or named as a limit in PROTOCOL.md. The whole race suite with MongoDB passed (122 packages), and the stress runs lost no event and no line. The run with a real Codex against Clued Cloud is in 0285-bbw.
