---
id: 0378-3e3
title: Tests in cli, plugin, collect/envprobe and session/mongosession give a port back before they use it
purpose: A test that needs a free port, or a port that nothing answers on, says the same whatever other processes do with the machine's ports.
type: bugs
status: complete
priority: "4"
effort: M
created: "2026-12-29T04:22:16.784Z"
updated: "2026-12-29T06:16:48.790Z"
started: "2026-12-29T04:23:17.425Z"
completed: "2026-12-29T06:16:48.790Z"
tags:
  - tests
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - mind-palace/cli/session_test.go
      - mind-palace/plugin/helpers_test.go
      - mind-palace/plugin/code_tools_test.go
      - mind-palace/collect/envprobe/envprobe_test.go
      - mind-palace/session/mongosession/failfast_test.go
      - mind-palace/session/daemon/freeaddr_linux_test.go
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
---

# Tests in cli, plugin, collect/envprobe and session/mongosession give a port back before they use it

## Problem Statement

0376-eb0 fixed the tests of `session/daemon`, which listened on a port the kernel picked, closed the listener and used the address later: another process could be given the port in between. Its agent read the other test files of the module with the same helper and judged them; none was run under load and none has been seen to fail. `cli/session_test.go` can fail both ways: daemons bind ports that were given back, one test checks that nothing answers after a stop, and one expects a refusal; `otlp_env_test.go`, `hook_prime_test.go`, `session_status_test.go`, `server_run_test.go` and `daemon_folder_test.go` use its helper. `plugin/helpers_test.go` gives `closedPort` back and then uses it as a place where nothing is, or as a daemon's port. In `plugin/code_tools_test.go` the server process may find its port taken, and the window lasts as long as the process takes to start. `collect/envprobe/envprobe_test.go` dials a port it gave back in `TestDetectPort`, with a very short window. `session/mongosession/failfast_test.go` needs a refusal, and sees another error or a long wait when another process has the port. Not in this case: `collect/prime/prime_test.go` and `cli/context_test.go`, whose listeners stay open.

**Impact:** A test run can fail with no fault in the code, more often the more test processes run at once; on main that skips a release, as it did once for another test on 2026-12-28.

## Steps

### 1: Measure

Run the tests of each file while other processes hold many ports of the kernel's choice (the program of 0376-eb0), and give for each how often it fails.

### 2: Fix

One helper for the module's tests that keeps the port on Linux, as `freeAddr` in `session/daemon` does (a socket that is bound and never listens), also where the port goes to a process that the test starts. Start with `cli`. A check that nothing answers is made only where the port is the test's own. No production code, no retries or longer waits in the place of a fix.

### 3: What stays

Say what stays on other systems than Linux and for each file that is left as it is.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./cli ./plugin ./collect/...` and, with MongoDB, `./session/mongosession`
- [x] VERIFY: With other processes holding many ports, each changed test passes in every run of 100, and the numbers before are given

## Files

- `mind-palace/cli/session_test.go`
- `mind-palace/plugin/helpers_test.go`

## Work Log

### 2026-12-29T04:22:18.234Z - Filed on 2026-12-29 on Robbie's word (file the story for port release). From the report of the agent on 0376-eb0, which judged these files by reading. Not started: Robbie asked for the story, not for the work.

### 2026-12-29T04:23:18.191Z - Started on 2026-12-29 at about 04:25 UTC on Robbie's word (you can start 0378 when possible), with an Opus agent in its own worktree, branch fix/0378-ports-kept-in-tests, on main at v1.2.110. It runs beside the work on 0377-xdd, which changes other files.

### 2026-12-29T04:40:41.060Z - Seen for real on 2026-12-29 at about 04:30 UTC, in the lead's run of go test -race ./session/... on another branch while this story's four port holders ran: TestConnectFailsFastWhenEveryHostRefuses in session/mongosession failed for one host and for two (took 20 s where 5 s is the limit; server selection error: context deadline exceeded, no refusal). So that test does fail in this way.

### 2026-12-29T05:54:42.541Z - Built by the Opus agent, rebased by the lead on main at v1.2.111 as aa799bb6, pull request 237 opened on 2026-12-29 at about 05:56 UTC. A new package porttest, imported by tests only, holds a port until the test ends (Linux); cli, plugin, collect/envprobe, session/mongosession, collect/prime, remote, session/codesync and session/daemon use it. Under four port holders 18 tests failed or skipped themselves before (up to 82 of 100), none in 100 runs each after. Reviewed by the lead: lint for three systems and the race runs of the changed packages but plugin and mongosession, which the agent ran, are ok after the rebase. Left: macOS and Windows, and plugin/verifycodex.

### 2026-12-29T06:15:55.257Z - Merged as 05778a12 (pull request 237, 19 checks passed) and released in v1.2.112 on 2026-12-29 at 06:11 UTC; all jobs of the release run passed.
