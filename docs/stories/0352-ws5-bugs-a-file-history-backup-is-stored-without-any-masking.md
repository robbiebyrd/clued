---
id: 0352-ws5
title: A file-history backup is stored without any masking
purpose: A credential or a private span in a file that the agent edited is not stored in clear.
type: bugs
status: complete
priority: "2"
effort: M
created: "2026-12-28T16:33:24.660Z"
updated: "2026-12-28T17:10:32.865Z"
started: "2026-12-28T16:59:37.132Z"
completed: "2026-12-28T17:10:32.865Z"
tags:
  - capture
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
      - mind-palace/session/redact/store.go
      - mind-palace/session/tail/artifacts.go
      - mind-palace/session/restore/restore.go
      - docs/session-capture.md
progress:
  "1":
    status: rejected
  "2":
    status: complete
  "3":
    status: rejected
  "4":
    status: complete
---

# A file-history backup is stored without any masking

## Problem Statement

Claude Code keeps a backup of each file it edits. Session capture stores these backups as base64 blobs, and `UpsertBlob` in `session/redact/store.go` masks only text blobs: base64 content is stored as given. Neither the masking rules nor `<private>` spans are applied to it. Found while 0346-4b9 was built, on 2026-12-28, by reading the code.

**Impact:** An edited file that holds a key, for example a `.env` file, or a part marked private, is stored whole, also on a shared server. The guide does not say so.

## Steps

### 1: Reproduce

A failing test: a file-history backup with a credential and a private span, stored through the redacting store.

### 2: Decide

With the user. Masking the decoded text changes the bytes, so `session restore` no longer puts the file back as it was. The choices: mask the decoded text and mark the blob as masked, skip a backup in which a rule fires, or do not store backups at all when masking is on.

### 3: Build

In `session/redact`, with what restore and export do for a masked or skipped backup.

### 4: Guide and protocol

`docs/session-capture.md` and PROTOCOL.md say what happens to a backup.

## Acceptance Criteria

- [x] VERIFY: The guide and the protocol page say that a file of Claude Code's file history is stored unmasked, and which settings keep it out


## Files

- `mind-palace/session/redact/store.go`
- `mind-palace/session/tail/artifacts.go`
- `mind-palace/session/restore/restore.go`
- `docs/session-capture.md`

## Work Log

### 2026-12-28T16:59:37.585Z - Step 2, decided by Robbie on 2026-12-28 in the question dialog: leave the backups as they are and say so in the guide. Nothing is built: steps 1 and 3 are skipped. The lead writes the sentences for docs/session-capture.md and PROTOCOL.md (step 4).

### 2026-12-28T17:09:51.449Z - The two criteria that asked for masking were removed and one for the guide was added, after Robbie's decision of 2026-12-28 to leave the backups as they are. The lead wrote the sentences: docs/session-capture.md (Data model) and PROTOCOL.md (section 4), commit 422ddfe1, pull request 211. Checked in the code first: redact.Store.UpsertBlob stores base64 content as given, and stores no blob for a session under excludePaths or with captureContent false.

### 2026-12-28T17:10:31.023Z - Merged on 2026-12-28 as e4e7a27a, pull request 211, docs only, so no release follows. The story is completed with the behaviour unchanged, as decided: a file of Claude Code's file history is stored unmasked, and the guide and the protocol page say so.
