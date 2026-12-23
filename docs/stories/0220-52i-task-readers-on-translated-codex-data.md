---
id: 0220-52i
title: Readers on Codex data
purpose: Every transcript reader gives right output on real Codex rollout lines.
type: task
status: complete
priority: "3"
created: "2026-12-21T14:50:48.237Z"
updated: "2026-12-23T22:12:47.757Z"
started: "2026-12-23T19:40:02.782Z"
completed: "2026-12-23T22:12:47.757Z"
tags:
  - codex
  - capture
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
    PR 147: https://github.com/robbiebyrd/clued/pull/147
  stories:
    - ["0217-mo2", "depends"]
    - ["0294-a8a", "depends"]
    - ["0295-ww8", "depends"]
    - ["0296-3qi", "depends"]
    - ["0297-0bo", "depends"]
  plans:
    - ["0033-tlp", "included", ["4.4"]]
    - ["0038-vw4", "included"]
    - ["0041-he5", "included"]
progress:
  "1":
    status: complete
  "2":
    status: complete
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
  - 59c992dc-7e02-4959-a73e-087c3c15b1de
---

# Readers on Codex data

## Problem Statement

Codex lines are stored as Codex wrote them, and every reader works from the neutral record. Each reader is tested alone when it moves. Nothing yet runs whole recorded Codex sessions through all of them together, on both stores.

The hook-event readers (`file_history`, peers, `search_commands`) are done: plan 0038-vw4 carried them out.

## Steps

### 1: Tests

Section 4.4 of plan 0033-tlp: load every recorded rollout, main thread and subagents, into the memory store and MongoDB, run the enrichers and check the timeline, search, errors, checks, budget, page, event excerpts, memory notes and digest. Golden outputs beside the Claude Code ones.

### 2: Fix what fails

In the reader or in the Codex adapter, whichever is wrong. A fix in a reader keeps the Claude Code goldens as they are.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./session/...`: a `go test` is found as a check with its folder and exit code, also when it ran in another folder; the rollout b-shell gives 1 turn of 6,084 ms; the refused MCP call of i-env-mcp counts as rejected; the digest shows what the subagent of d-subagent returned
- [x] VERIFY: `cd mind-palace && go test -race ./session/...`: no injected text is shown as the person's, no text of the conversation appears twice, and no session is flagged with an error because of its instructions
- [x] VERIFY: `cd mind-palace && MIND_PALACE_TEST_MONGODB_URI=mongodb://127.0.0.1:27017 go test -race ./session/...`: the same on MongoDB
- [x] VERIFY: `cd mind-palace && go test ./session/transcriptgolden/ && git diff --exit-code $(git merge-base origin/main HEAD) -- session/transcriptgolden/testdata/golden && test -z "$(git status --porcelain -- session/transcriptgolden/testdata/golden)"`: Claude Code output is unchanged (the Codex goldens are in `testdata/codex`)
- [x] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go test -race ./...`

## Work Log

### 2026-12-22T17:51:53.609Z - Blocked (2026-12-22): design 0036-how replaces this story's approach (Codex events become an adapter of the agent-neutral hook library, not a translation into Claude Code's shape). The hook-event readers are carried by plan 0038-vw4; the transcript readers wait on story 0236-td7 (agent-neutral transcript model). Do not start it from plan 0033.

### 2026-12-22T19:21:21.507Z - Carried out by plan 2 of design 0036-how (0038-vw4)

### 2026-12-22T22:28:28.782Z - Hook-event half carried out by plan 2 of design 0036-how (0038-vw4): file_history, peers and search_commands read agent_event rows for Codex as for Claude Code. The transcript half waits on 0236-td7 (agent-neutral transcript model).

### 2026-12-23T14:30:46.934Z - Rewritten (2026-12-23) as approved design 0041-he5 says: raw rollout lines through every reader instead of translated ones, and a failure is fixed in the reader or the adapter. Blocked: it waits only on other stories, 0217-mo2 for more recordings and 0294-a8a, 0295-ww8, 0296-3qi and 0297-0bo for the moved readers.

### 2026-12-23T15:23:20.027Z - From the recordings of 0217-mo2: a reader that lists files must join view_image by action id and take the later path; a reverted thread has two files whose ordinals overlap; a script that prints an MCP picture leaves its base64 text in a text part, which must not fill the search text.

### 2026-12-23T15:59:56.366Z - 2026-12-23: 0217-mo2 and 0294-a8a are merged; still waits on 0295-ww8, 0296-3qi and 0297-0bo.

### 2026-12-23T17:13:43.121Z - 2026-12-23: 0295-ww8 and 0297-0bo are merged; waits only on 0296-3qi, which is being built.

### 2026-12-23T19:39:59.921Z - Unblocked and started 2026-12-23: 0296-3qi is merged (PR 144), the last story it waited for.

### 2026-12-23T22:12:45.360Z - Merged 2026-12-23 (PR 147). 28 whole sessions run through every enricher and reader on both stores; the goldens led to eight corrections in the readers and the Codex adapter. The full suite passed with MongoDB on the branch merged with main.
