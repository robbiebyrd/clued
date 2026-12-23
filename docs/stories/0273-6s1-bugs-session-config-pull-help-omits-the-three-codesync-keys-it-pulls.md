---
id: 0273-6s1
title: session config-pull --help omits the three codeSync keys it pulls
purpose: The help text of `session config-pull` lists every key the command writes.
type: bugs
status: complete
priority: "4"
effort: XS
created: "2026-12-23T04:22:52.287Z"
updated: "2026-12-23T06:53:30.557Z"
started: "2026-12-23T06:50:29.232Z"
completed: "2026-12-23T06:53:30.557Z"
tags:
  - cli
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
  web:
    pull-request: https://github.com/robbiebyrd/clued/pull/111
progress:
  "1":
    status: complete
sessions:
  - 7d27cf17-fb92-477e-b060-e69bfbeb42bb
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# session config-pull --help omits the three codeSync keys it pulls

## Problem Statement

`mind-palace session config-pull --help` (`mind-palace/cli/session_login.go`, around lines 311-312) lists the plugin config keys the command pulls from the server, but leaves out `codeSync`, `codeSyncMaxFileBytes` and `codeSyncExclude`, which `pulledConfigKeys` (line 39) does pull and write. Found by the verification of `docs/code-sync.md` (story 0271-i33); the page documents what the code does.

**Impact:** A user reading the help does not learn that a config pull can turn code sync on or change its limits in their plugin config.

## Steps

### 1: Name the three keys in the help

Add `codeSync`, `codeSyncMaxFileBytes` and `codeSyncExclude` to the key list in the command's long help, in the order `pulledConfigKeys` uses, and keep `PROTOCOL.md` section 9's description in step with it.

## Acceptance Criteria

- [x] VERIFY: cd mind-palace && go run ./cmd/mind-palace session config-pull --help | grep -q codeSyncExclude
- [x] [MANUAL] Every key in `pulledConfigKeys` appears in the help text and no key in the help text is missing from `pulledConfigKeys`

## Work Log

### 2026-12-23T06:50:31.162Z - Fixed (2026-12-23) on fix/doc-comments; the text was checked against the code it describes.

### 2026-12-23T06:53:29.952Z - Merged to main in PR #111.
