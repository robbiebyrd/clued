---
id: 0312-h45
title: The report of register-hooks --codex is right on the run that downloads the binary
purpose: On that run the command can say that all Codex hooks are trusted when one is not.
type: bugs
status: complete
priority: "4"
created: "2026-12-26T09:59:58.377Z"
updated: "2026-12-26T16:03:07.875Z"
started: "2026-12-26T09:59:59.733Z"
completed: "2026-12-26T16:03:07.365Z"
tags:
  - codex
  - hooks
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  web:
    PR 182: https://github.com/robbiebyrd/clued/pull/182
progress:
  "1":
    status: complete
  "2":
    status: complete
---

# The report of register-hooks --codex is right on the run that downloads the binary

## Problem Statement

`hooks/register-hooks --codex` reads the JSON of `mind-palace hook install` together with its standard error. When the shim downloads the binary first, its message is in front of the JSON, `jq` finds nothing, and the command always takes the branch "registered the Codex hooks as trusted", without the name of the file. The registration itself works.

**Impact:** On the first use, or the first after an update, an entry that Codex does not trust is reported as trusted, and the user learns nothing of the download. A second run reports correctly.

## Steps

### 1: Test first

In `mind-palace/plugin/register_hooks_test.go`: a run in which the shim writes a message, with all entries trusted and with one edited entry.

### 2: Keep the two outputs apart

Standard error goes to the terminal, or nowhere with `--quiet`, and never into what is parsed. An error of the command is still shown.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./plugin -run TestRegisterHooks`: on a run that also prints a message of the shim, the report names the file, and an edited entry is reported as not trusted
- [x] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`

## Work Log

### 2026-12-26T10:00:00.594Z - 2026-12-26: checked against the current code before it was written down, and started on a branch of its own.

### 2026-12-26T16:03:07.875Z - 2026-12-26: merged (PR 182). The whole race suite with MongoDB passed (122 packages).
