---
id: 0396-nc3
title: 'The cloud-settings listener: notice, question and guidance at a session start'
purpose: A loosened setting is announced before it applies, on Claude Code and on Codex, and the guidance reaches the agent.
type: feat
status: pending
priority: "3"
effort: M
created: "2027-01-01T04:50:55.034Z"
updated: "2027-01-01T04:50:55.034Z"
tags:
  - config
  - cloud
  - context
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 10
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - mind-palace/cli/hook_cloud.go
      - mind-palace/cli/hook_cloud_test.go
      - mind-palace/cli/hook_listeners.go
      - mind-palace/cli/hook_run_test.go
      - PROTOCOL.md
      - docs/session-capture.md
  stories:
    - ["0393-cfu", "depends"]
    - ["0395-ndj", "depends"]
  plans:
    - ["0072-bp4", "included", ["4.2"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
---

# The cloud-settings listener: notice, question and guidance at a session start

## Problem Statement

Nothing tells the user that the cloud loosened a key, so such a value is held back for ever, and the guidance has no way into a session. Codex shows no message of a hook at a session start, so there the message to the user comes with the first prompt.

**Impact:** Until this is built no loosening value of a workspace or a project ever applies, and no guidance is read.

## Steps

### 1: Tests first

The tests of plan 0072-bp4, section 4.2, Step 1, for both agents.

### 2: Implement

`listenCloudSettings` in `cli/hook_cloud.go` and its entry in `hookRegistry`: synchronous, priority 15, 500 ms, on `session.start` and `prompt.submitted`.

### 3: PROTOCOL.md and the guide

The listener in section 2.6 and the notice in `docs/session-capture.md`, in the same commit.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test -race ./cli/ ./plugin/ ./agenthook/...`
- [ ] VERIFY: `cd mind-palace && go test ./cli/ -run 'TestHooksJSONIsGenerated|TestCodexSyncDeadlinesFitTheEntryTimeout'`
- [ ] The notice is not removed by `primeOnStart`, `primeTemplate` or `cloudContext`
- [ ] The user is told only when the set of loosened values changed
- [ ] Codex gets the notice as context at its session start and as a message with its first prompt, and the value is recorded only then
- [ ] An announced value applies from the next hook call
- [ ] `cloudContext: false` removes the guidance block
- [ ] The guidance block counts against the context budget before the prime report

## Files

- `mind-palace/cli/hook_cloud.go`
- `mind-palace/cli/hook_cloud_test.go`
- `mind-palace/cli/hook_listeners.go`
- `mind-palace/cli/hook_run_test.go`
- `PROTOCOL.md`
- `docs/session-capture.md`

## Work Log
