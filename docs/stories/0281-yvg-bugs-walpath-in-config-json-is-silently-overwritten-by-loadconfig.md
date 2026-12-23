---
id: 0281-yvg
title: walPath in config.json is silently overwritten by LoadConfig
purpose: A `walPath` key in the plugin config either takes effect or is rejected, never ignored.
type: bugs
status: complete
priority: "4"
effort: XS
created: "2026-12-23T04:24:09.069Z"
updated: "2026-12-23T07:27:13.106Z"
started: "2026-12-23T06:53:15.368Z"
completed: "2026-12-23T07:27:13.106Z"
tags:
  - config
  - session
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
    pull-request: https://github.com/robbiebyrd/clued/pull/116
progress:
  "1":
    status: complete
  "2":
    status: complete
sessions:
  - 7d27cf17-fb92-477e-b060-e69bfbeb42bb
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# walPath in config.json is silently overwritten by LoadConfig

## Problem Statement

`mind-palace/session/config.go:27` declares `WalPath string json:"walPath"`, so the plugin config file accepts the key, but `LoadConfig` (`config.go:419`) sets `WalPath` to `<config dir>/events.wal` unconditionally after decoding the file and before applying `CLUED_WAL_PATH`. A `walPath` value in `config.json` is therefore read and discarded without a warning; only the environment variable changes the WAL path. Found by the verification of `mind-palace/README.md` (story 0271-i33); the pages say the path is set only through `CLUED_WAL_PATH`.

**Impact:** A user who sets `walPath` in the config file gets the default path and no error; the WAL lands where they did not expect it.

## Steps

### 1: Reproduce

A test in `session/` that loads a config file with `walPath` set and expects `Config.WalPath` to hold it fails today.

### 2: Honour or refuse the key

Either apply the default only when the decoded value is empty (then `CLUED_WAL_PATH` still wins), or drop the JSON tag so an unknown key is reported; update `PROTOCOL.md` 11.1's `walPath` row either way.

## Acceptance Criteria

- [x] VERIFY: cd mind-palace && go test ./session/ -run Config
- [x] [MANUAL] `PROTOCOL.md` 11.1's `walPath` row describes what `LoadConfig` does with the file key

## Work Log

### 2026-12-23T07:21:47.872Z - Implemented, reviewed and the findings fixed; PR #116 open.

### 2026-12-23T07:27:11.579Z - Merged to main in PR #116.
