---
id: 0344-afd
title: An update of a plan refuses a write that names an older updated
purpose: Two sessions on one machine can not overwrite each other's draft.
type: feat
status: complete
priority: "2"
effort: M
created: "2026-12-28T14:47:18.865Z"
updated: "2026-12-28T16:11:55.790Z"
started: "2026-12-28T14:47:59.765Z"
completed: "2026-12-28T16:03:42.244Z"
tags:
  - plans
  - skills
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - mind-palace/service/
      - mind-palace/cli/
      - skills/clued-brainstorm/SKILL.md
      - PROTOCOL.md
  plans:
    - ["0069-8a8", "included", ["7.6"]]
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
  "4":
    status: complete
---

# An update of a plan refuses a write that names an older updated

## Problem Statement

`plan_update` does not check that the plan is unchanged since the caller read it. Only a shared project refuses the second write.

**Impact:** The brainstorming skill keeps a draft over a long interview and compares `updated` by itself, which narrows the gap without closing it.

## Steps

### 1: Tests first

An update that names the plan's current `updated` goes through; an older one is refused as a conflict and changes nothing; none behaves as today. Two updates at the same moment can not both pass.

### 2: The service

The rule lives in `service/`; the command and the MCP tool only pass the value on.

### 3: Within the budget

`TestCodexPluginToolBudget` passes; 472 bytes were left.

### 4: The skill and the protocol

The skill passes the `updated` it read; PROTOCOL.md in the same commit.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./service ./cli ./plugin`
- [x] [MANUAL] A stale update changes nothing and is refused as a conflict
- [x] [MANUAL] `TestCodexPluginToolBudget` passes

## Files

- `mind-palace/service/`
- `mind-palace/cli/`
- `skills/clued-brainstorm/SKILL.md`
- `PROTOCOL.md`

## Work Log

### 2026-12-28T15:05:02.186Z - Built by an Opus agent and reviewed by the lead; on feat/0069-plan-review as 055d4037. plan_update and story_update take an optional expectedUpdated, the commands --expected-updated. Another updated on the document is a Conflict (exit 9, HTTP 409) that writes nothing and gives the current one; an empty or unreadable value is a BadRequest; without the value an update is as before. The read, the comparison and the write run under the document's lock (Service.UpdateExpected) and the store compares again as it writes (store.PutIf), so of two updates that name the same updated one passes, also from two processes; such a write always changes updated, even within one millisecond. On a shared project the server's copy is compared and a hand edit it does not have yet is not replaced. Stories got it too, since they share the operation; the MCP text budget went from 472 to 264 bytes left. Limits, said in PROTOCOL.md: a body edit made in the file of a local project does not change updated; setters and updates without the value take no lock; SQL, WebDAV and Firestore as the primary store have no conditional write; the REST shortcut PUT content does not take the value. The race tests of service, ops, clientcfg and cli and the plugin tests pass.

### 2026-12-28T15:57:56.156Z - Verified on feat/0069-plan-review at 5c7f1c40, which is pushed to pull request 202: gofmt, go vet for Linux and Windows, go build, and go test -race ./... with the MongoDB suites, 126 packages ok and none failed. Criteria: go test -race ./service ./cli ./plugin passes; the service tests show that a stale update writes nothing and is a Conflict; TestCodexPluginToolBudget passes with 264 bytes left.

### 2026-12-28T16:03:47.219Z - Merged on 2026-12-28 as cb4e9260, pull request 202, after all 19 checks passed. The release that follows carries it.

### 2026-12-28T16:11:55.790Z - Released in clued v1.2.88 on 2026-12-28.
