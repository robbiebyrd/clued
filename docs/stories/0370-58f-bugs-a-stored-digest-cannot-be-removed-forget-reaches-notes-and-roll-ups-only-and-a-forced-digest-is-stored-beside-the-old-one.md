---
id: 0370-58f
title: 'A stored digest cannot be removed: forget reaches notes and roll-ups only, and a forced digest is stored beside the old one'
purpose: 'A person can remove a digest that holds what it should not: forgetting memory reaches digests, and a forced digest replaces the one of its period.'
type: bugs
status: complete
priority: "2"
effort: M
created: "2026-12-28T20:03:28.364Z"
updated: "2026-12-28T21:05:09.376Z"
started: "2026-12-28T20:07:02.459Z"
completed: "2026-12-28T20:37:48.601Z"
tags:
  - memory
  - privacy
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - mind-palace/session/memory/memory.go
      - mind-palace/session/digest/digest.go
      - mind-palace/cli/memory.go
      - docs/memory.md
      - PROTOCOL.md
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
---

# A stored digest cannot be removed: forget reaches notes and roll-ups only, and a forced digest is stored beside the old one

## Problem Statement

`session memory forget` and the MCP tool `forget_memory` remove memory records by id or by a regex over their text (`Service.Forget` in `mind-palace/session/memory/memory.go`), but they reach notes and roll-ups only. A digest is stored as a memory record of kind `digest` and `search_memory` finds it, yet no command removes it. `session digest --force` makes a new digest and stores it beside the old one of the same period; the new one is the one shown, the old one stays in the store and is still found by a search. Found on 2026-12-28 by the agent that built 0367-39o, by reading the code. Since 0367-39o the guide says that older versions could write text of a private span into a digest; a person who finds such a digest has no way to remove it.

**Impact:** Private text in a stored digest cannot be removed with clued's own commands, and forcing a new digest does not replace the old one.

## Steps

### 1: Reproduce

Tests that show: `forget` by id and by a regex leaves a record of kind `digest` in place; a forced digest of a period leaves the earlier one in the store and in a search. Find out what holds the records apart (the hash of scope, from, to and text) and what local and remote mode do.

### 2: Fix

Decided by Robbie on 2026-12-28: `session memory forget` and the existing tool `forget_memory` also remove digests, by id or by a regex over their text, with the dry run they already have; `session digest --force` replaces the stored digest of that period. No new tool and no new command; the tool's text stays within the budget. The rule lives in `session/memory` and `session/digest`; the CLI and the MCP server only translate. Remote mode and Clued Cloud's store are checked: what the server needs for it is said in the report, and nothing is changed in clued-cloud.

### 3: Docs

`docs/memory.md` (the sentence that says no command removes a digest goes) and PROTOCOL.md in the same commit.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./session/... ./cli`
- [x] VERIFY: A test shows that forgetting by id and by a regex removes a digest, with and without the dry run, and that a search no longer finds it
- [x] VERIFY: A test shows that after a forced digest the store holds one digest of that period

## Files

- `mind-palace/session/memory/memory.go`
- `mind-palace/session/digest/digest.go`
- `mind-palace/cli/memory.go`
- `docs/memory.md`
- `PROTOCOL.md`

## Work Log

### 2026-12-28T20:07:09.304Z - Decided by Robbie on 2026-12-28 in the question dialog: forget reaches digests (session memory forget and the tool forget_memory, by id or by a regex), and session digest --force replaces the old digest of its period; no new tool or command. Not chosen: leaving it with the sentence in the guide. Started the same day by the lead, with an Opus agent in its own worktree, branch fix/0370-forget-digests, on main at 6f341948.

### 2026-12-28T20:31:28.309Z - Built by an Opus agent and reviewed by the lead; one commit, 852b093d after a rebase onto 0368-rxy (one conflict in a test file, both tests kept), pull request 227. Cause: Forget read the native kinds, and digest is not one; it filtered on the record's project, which a digest does not have; and a digest is stored without an id, so a search showed none. Generate only ever inserted. The fix: Forget also reads the account's digests; a digest's id is digest/<day> or digest/<from>..<to> (session.MemoryRecordID) and a search shows it; a forced digest lists the stored ones of its period, stores the new one and then deletes the listed ones, so a failure never leaves the period without one. Judgement of the lead, said in the pull request: a digest covers every project and names none, so a regex finds the account's digests whichever project is named; that follows from the decision, the dry run (the default) lists each one, and the guide, the help and the tool's text say it. No new tool, command, flag, route, index or stored format; the tool text is at 57,277 of 57,500 bytes. Not covered: a run for today without --force still adds a digest beside the earlier ones of today; forgetting a day does not touch a range written from it. Nothing writes a forgotten digest again unasked in this module. Checks: lint for Linux and Windows, go test -race -count=1 ./session/... ./cli ./server/..., the docs and tool-budget tests, the MongoDB store suite.

### 2026-12-28T20:37:46.355Z - Merged as e9390525 (pull request 227) on 2026-12-28 after all 19 checks passed, by the lead under Robbie's standing go-ahead for pull requests that pass their checks. Criterion 1: go test -race -count=1 ./session/... ./cli passed on the agent's final tree and in CI. Criterion 2: the tests in session/memory/edit_test.go remove a digest by id and by a regex, with and without the dry run, and a search no longer finds it. Criterion 3: session/digest/replace_test.go shows one digest of the period after a forced run.

### 2026-12-28T20:51:41.435Z - Released in clued v1.2.103 on 2026-12-28.

### 2026-12-28T21:05:09.376Z - Clued Cloud v0.2.44 builds against this commit (its pin at e9390525), deployed on 2026-12-28. Its jobs never force a digest; nothing else of this story is used there.
