---
id: 0205-odj
title: Hand edits to a shared project's plans and stories are silently lost
purpose: Stop a body Edit to a plan or story file from being silently overwritten when the project's primary store is the clued server.
type: bugs
status: complete
priority: "2"
created: "2026-12-19T02:18:54.876Z"
updated: "2026-12-21T16:30:58.820Z"
started: "2026-12-21T14:25:59.441Z"
completed: "2026-12-21T16:30:58.819Z"
tags:
  - mind-palace
  - remote
  - data-loss
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
    files:
      - mind-palace/hookguard/write.go
      - mind-palace/clientcfg/clientcfg.go
      - mind-palace/store/remotestore
      - PROTOCOL.md
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
  "4":
    status: complete
  "5":
    status: complete
sessions:
  - 398e2f1b-59a5-4cae-bfe7-7a5bab963ba4
---

# Hand edits to a shared project's plans and stories are silently lost

## Problem Statement

When Clued Cloud lists a project as part of a workspace, `clientcfg.Open` makes the `clued-server` store the primary store (`Remote.Shared`). The local Markdown files then become fan-out copies. `mind-palace stores` shows `clued-server (clued)` before `file (file)` for this repository.

The write-guard still allows an `Edit` inside a plan's or story's body: it answers "Editing the body of plan …" with additional context and lets the edit through. That edit changes only the local file. Nothing sends it to the server. Two things follow:
- Reads (`plan get`, `plan validate`, `plan set-progress`'s section check) see the server's older body.
- The next write through the service (any setter, such as `set-status`, `set-progress`, `check` or `log`) reads the server copy, changes it, and fans it out. That overwrites the local file and silently discards the hand edit.

This happened on 2026-12-19, on branch feat/peers-budget-impact:
- Body fixes to plan 0028-yf9 (doubled `****` bold) and plan 0029-8t0 (a template path) were reverted by later setter calls without any message.
- Section 2.2, added to 0029-8t0 by Edit, was invisible to `plan set-progress 0029-8t0 2.2` (UnknownSection) until it was pushed with `plan update`.

**Issue:** hookguard/write.go:246 allows body edits whatever the primary store. On a shared project the fan-out write of the server copy overwrites a local file that changed since the last sync, with no check.

**Impact:** Silent data loss. An agent follows the guard's own advice ("use the Edit tool for a change inside the body"), sees the edit in the file and in `git diff`, and loses it at the next status change. The loss shows up only if someone rereads the file. Reviews, plans and acceptance criteria can regress without anyone noticing, and a commit can capture the reverted text.

## Steps

### 1: Reproduce in a test

Write a test with a shared project: a `server/storeapi` httptest server whose workspaces route binds the project, so `Remote.Shared` is true.
1. Create a plan through the service.
2. Change its body in the file directly, as an `Edit` would.
3. Call a setter (`SetStatus`).

Assert that today the file's body edit is gone (the failing case). Add a second case: `Get` after the file edit returns the server's old body.

### 2: Never overwrite a local copy that changed

Before the fan-out writes a document to the file store, compare the file with the content mind-palace last wrote or read for it. Use a content hash recorded per document, kept beside the file store's state or derived from the server's `updated`. If they differ, do not overwrite. Choose one of these behaviours and document it:
- (a) push the local body to the server first, as `update` would, with If-Match on the server's version, then apply the setter;
- (b) refuse the write with a conflict error that names the document and the command that resolves it (`mind-palace sync --from file --to clued-server --id <id>`, or `update`).

(a) keeps the guard's advice true. (b) is safer when another workspace member changed the server copy too: the If-Match conflict then has to surface in either case.

### 3: Make the write-guard tell the truth on shared projects

When the project is server-primary, the write-guard's answer to a body Edit must no longer suggest that the Edit is enough. Do one of these:
- deny it, naming `plan_update` / `mind-palace plan update <id> --content body.md`;
- allow it, and have a PostToolUse step push the edited document to the server (one-document sync).

The guard must find out whether the project is shared without a network call on every edit, for example from a cached answer of `GET /api/v1/me/workspaces` under the config dir. If the answer is unknown, keep today's behaviour and rely on step 2's check.

### 4: Reads see a pending local change

When a document's file differs from its last-synced content on a server-primary project, `get`, `validate` and the section checks of `set-progress` and `story link` must not silently use the server's older body. Either step 2's push runs first, or they warn on stderr that the local copy has unsynced changes and name the sync command.

### 5: Docs and run

Document the rule in PROTOCOL.md (the plan and story store section, and the write-guard's answers), README "Where plans and stories live", and the `plan-storage` skill (its "Only an Edit inside a document's body is allowed" line). Then run `go test -race ./...`, the store conformance suites, and `go test ./plugin/`.

## Acceptance Criteria

- [x] VERIFY: On a shared (server-primary) project, a body change made to the file and followed by a setter call is kept: either it reaches the server before the setter applies, or the setter fails with a conflict that names the document and how to sync it. It is never silently overwritten. A test proves it.
- [x] VERIFY: On a shared project the write-guard either denies a body Edit with the `update` command, or the edited document is pushed to the server after the Edit. Either way, `plan get` returns the edited body right after it.
- [x] VERIFY: `get`, `validate` and the section checks of `set-progress` do not act on a server body that is older than an unsynced local edit without saying so
- [x] VERIFY: Local-primary projects behave exactly as before: the existing write-guard and store tests pass unchanged
- [x] VERIFY: `go test -race ./...` and `go test ./plugin/` pass
- [x] [MANUAL] In this repository (shared on Clued Cloud): Edit a plan's body, run `mind-palace plan set-status <id> <same-or-next status>`, and confirm the edit is still in the file and in `plan get`

## Files

- `mind-palace/hookguard/write.go` - Body-edit answer on server-primary projects
- `mind-palace/clientcfg/clientcfg.go` - Expose whether the project is shared to the guard (cached), and the fan-out order
- `mind-palace/store/remotestore` - Push or refuse before overwriting a changed local copy; If-Match
- `PROTOCOL.md` - The rule for hand edits on shared projects
- `skills/plan-storage/SKILL.md` - The body-edit advice

## Work Log

### 2026-12-21T14:43:52.841Z - Steps 1-5 (commits f2d0393, 7f566fb on wt/0205-shared-edits). Step 1: clientcfg/localedit_test.go reproduces the loss against storeapi over httptest with a workspaces route binding the project (SetStatus after a file edit dropped it; Get returned the old body; set-progress on a hand-added section was UnknownSection); both failed before the fix. Step 2, option (a): store.MultiStore.TrackLocal (on for shared projects only, clientcfg.Open) records per document the SHA-256 of the file as mind-palace last wrote it and its updated, in <config dir>/local-edits/<scope>/docs/<id>.json. service.Resolve first calls pushLocalEdit: a file whose hash changed while its updated is still the recorded one is a hand edit, pushed as update would (validation, progress-key check, new updated, operation update) with If-Match on the recorded version. A 412 is a Conflict naming the file and the way out (plan update <id> --content <file> keeps the edit; git restore keeps the other change), nothing written; the same edit already on the server (two agents of one checkout) is no conflict. A file with another updated (git checkout) is replaced as before; with no record the file is compared with the server's copy. MultiStore.Put/PutIf refuse to overwrite an unpushed edit (store.ErrLocalEdit). Update replaces an edit instead of pushing. mind-palace sync has no --id, so the message names update. Step 3: allow + accurate answer; Open writes local-edits/<scope>/shared.json per kind dir (removed when the server says unshared), the guard reads it, no request; without it the old answer. Step 4: get, validate, set-progress, story link all resolve through the push (tests for get, set-progress, validate, conflict on get). Step 5: PROTOCOL.md 7.4 and 2.6, README remote-mode table and write-guard section, docs/server.md, mind-palace/README.md, skills/plan-storage. go test -race ./... 4372 pass 0 fail (156 skip, optional DSNs); Mongo (27031) store+service suites pass; go test ./plugin/ passes. Known limit, unchanged: a write made while the server is down (local-primary for that command) is replaced by the server's older copy at the next shared command unless sync --from file --to clued-server runs first.

### 2026-12-21T16:30:46.732Z - Manual check on Clued Cloud v0.2.29 with clued v1.2.43: edited the body of plan 0029-8t0 by hand (the 5.1 result paragraph), ran plan set-status 0029-8t0 in_progress, and the edit was still in the file and in plan get. The write-guard's note named the shared project and the update command.
