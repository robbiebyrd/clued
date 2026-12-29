---
id: 0386-qcd
title: TestARewrittenCodexFileIsReported fails when the daemon reads the file between its truncation and its write
purpose: A test of the daemon does not fail by chance, since such a failure on main skips a release.
type: bugs
status: complete
priority: "3"
effort: S
created: "2026-12-29T12:34:48.740Z"
updated: "2026-12-29T13:04:16.753Z"
started: "2026-12-29T12:34:51.035Z"
completed: "2026-12-29T13:04:16.753Z"
tags:
  - tests
  - codex
  - flaky
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - mind-palace/session/daemon/codex_test.go
progress:
  "1":
    status: complete
  "2":
    status: complete
---

# TestARewrittenCodexFileIsReported fails when the daemon reads the file between its truncation and its write

## Problem Statement

The test replaces a rollout file with `os.WriteFile`, which truncates the file and then writes it. When the daemon looks between the two, it finds an empty file and reports it as shorter, then finds the new content and reports it as rewritten: two warnings, and the test wants one. Seen once on 2026-12-29 in the race suite of 0385-lwb (`codex_test.go:562: 2 warnings`), whose change does not touch this; the agent on that story got the same two warnings on unchanged main by widening the gap.

**Impact:** A failure on main skips the release of that push until the job is run again.

## Steps

### 1: Reproduce

The failure with the gap widened, or its rate under load.

### 2: Build

The test replaces the file in one step (a temporary file and a rename), or says what it means to test otherwise. Look for the same pattern in the other tests that rewrite a file which a daemon or a tailer reads. No product code changes, unless a real rewrite by Codex would mislead a user, which is to be reported and not changed.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race -count=100 -run TestARewrittenCodexFileIsReported ./session/daemon`
- [x] VERIFY: The test still fails when the daemon reports a rewritten or a shorter file twice, or not at all

## Files

- `mind-palace/session/daemon/codex_test.go`

## Work Log

### 2026-12-29T12:34:51.364Z - Filed and started by the lead on 2026-12-29 at about 12:40 UTC, with the Opus agent that found it, in a worktree of its own on main at v1.2.115.

### 2026-12-29T12:50:55.140Z - Built as b41ed05c, tests only; reviewed by the lead, pull request 241. With the gap widened to 60 ms the old test fails 5 of 5 and the new one passes 20 of 20; 100 of 100 with -race under load. The old wait of 80 ms was also too short to see a daemon that warns at every look; the new one does. Reported and not changed: a real rewrite in place by Codex can give a user two warnings, shorter and then rewritten, about a minute apart; nothing wrong is stored.

### 2026-12-29T13:04:16.041Z - Merged as 7e1b448b (pull request 241, the 18 checks that apply passed) and released in v1.2.116 on 2026-12-29 at 13:03 UTC. Criterion 2: with the daemon's code broken for a moment the test failed for two reports, for no log line, for no report, and for a warning at every look; the first three were run before the last wait was made longer, which only lets it see more.
