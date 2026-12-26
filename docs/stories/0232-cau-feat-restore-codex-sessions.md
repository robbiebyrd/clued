---
id: 0232-cau
title: Restore Codex sessions
purpose: A captured Codex session can be written back byte for byte and resumed with `codex resume`.
type: feat
status: complete
priority: "3"
created: "2026-12-21T14:50:59.808Z"
updated: "2026-12-26T05:12:49.811Z"
started: "2026-12-24T02:45:38.586Z"
completed: "2026-12-26T05:12:49.811Z"
tags:
  - codex
  - restore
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
    PR 159: https://github.com/robbiebyrd/clued/pull/159
  stories:
    - ["0225-17h", "depends"]
  plans:
    - ["0033-tlp", "included", ["7.3"]]
    - ["0041-he5", "included"]
progress:
  "1":
    status: complete
  "2":
    status: complete
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# Restore Codex sessions

## Problem Statement

`session/restore` writes only Claude Code transcripts under `~/.claude/projects`. Codex finds a session only when its rollout is back at its recorded path, cannot open a fork without its parent's file, and refuses a fork whose parent file is shorter than the recorded offset.

## Steps

### 1: Failing tests

Section 7.3 of plan 0033-tlp: byte equality for every recorded rollout, and each refusal.

### 2: Restore

Writes `original` line by line to `<codexSessionsDir>/YYYY/MM/DD/<recorded name>`, for every file of the thread and its subagents and for each missing ancestor. Everything is read and checked first, then written to a temporary file in the same folder and renamed. An existing file, plain or `.jsonl.zst`, is never overwritten. A session whose text was masked is restored with a notice. Restore refuses, and names the cause, when a line has no `original`, an ancestor was never captured, or masking changed the length of a file that another one refers to. The recorded findings show that `codex resume` needs no change to Codex's state database.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test ./session/restore`: every recorded rollout comes back byte for byte, and a fork restored into an empty folder brings its parent
- [x] VERIFY: `cd mind-palace && go test ./session/restore`: a line without its original, an ancestor never captured or changed in length, and an existing file with other content are each refused by name; a failure in the middle leaves no file behind and changes none
- [x] VERIFY: `cd mind-palace && go test ./session/restore ./session/sessionmcp`: a masked session is restored with a notice, and the result names `codex resume <id>`
- [x] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go test -race ./...`

## Work Log

### 2026-12-22T17:52:01.614Z - Blocked (2026-12-22): waits on story 0236-td7, the agent-neutral transcript model, which decides how Codex rollouts are stored instead of translating them into Claude Code's shape (design 0036-how). The recorded rollouts are on main under mind-palace/session/agents/codex/testdata/rollouts/.

### 2026-12-23T14:31:16.867Z - Rewritten in part (2026-12-23) as approved design 0041-he5 says: restore from the original text, missing ancestors of a fork, existing files never overwritten, a masked session restored with a notice (approved by the owner). Blocked: it waits only on 0225-17h. Whether codex resume accepts a masked file is a check by a person and belongs to 0285-bbw.

### 2026-12-24T01:35:09.058Z - 2026-12-24: the build is started on a branch that already holds the import of 0225-17h. The story stays blocked until that import is merged.

### 2026-12-24T02:38:20.072Z - 2026-12-24: built, reviewed and corrected on a branch, together with the import. It also ends a defect in the released version: restoring a Codex session wrote it in Claude Code's layout.

### 2026-12-24T02:45:36.995Z - Unblocked 2026-12-24: 0225-17h is merged (PR 157). The restore is built, reviewed and corrected; the whole test suite runs before its pull request.

### 2026-12-26T05:12:47.762Z - 2026-12-26: merged (PR 159). The whole race suite passed with MongoDB (121 packages), and the checks of the pull request. That codex resume opens a restored file is checked by 0233-2so.
