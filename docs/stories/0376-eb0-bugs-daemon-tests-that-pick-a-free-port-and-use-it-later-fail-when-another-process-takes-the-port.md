---
id: 0376-eb0
title: Daemon tests that pick a free port and use it later fail when another process takes the port
purpose: A test of the daemon says what the daemon did, whatever other processes do with the machine's ports.
type: bugs
status: complete
priority: "3"
effort: S
created: "2026-12-29T03:34:07.323Z"
updated: "2026-12-29T04:40:42.480Z"
started: "2026-12-29T03:34:10.073Z"
completed: "2026-12-29T04:19:02.983Z"
tags:
  - tests
  - daemon
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - mind-palace/session/daemon/socket_test.go
      - mind-palace/session/daemon/daemon_test.go
      - mind-palace/session/daemon/otlp_test.go
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
---

# Daemon tests that pick a free port and use it later fail when another process takes the port

## Problem Statement

`TestRunGivesUpOnALockNeverReleased` in `session/daemon` failed in 1 of 24 runs of the whole package under load (8 processes at once, race detector), seen on 2026-12-29 by the agent on 0374-3qt. Its helper `freeAddr` listens on `127.0.0.1:0`, closes the listener and returns the address. `runRefused` starts the daemon with that address, waits for the refusal and then dials the address: a connection means `the TCP address is still served after the refusal`. Between the close and the dial another process can be given the same port, and the test then blames the daemon for a listener that is not its own. The failure's output was not kept, but its length was: 127 bytes more than a passing run, which is that message and no other of the test. Shown by the lead: the test passes 40 of 40 times alone, and with one other process that holds many ports of the kernel's choice it fails 157 of 240 times, each with that message at `socket_test.go:542`. The daemon is not wrong. 14 tests of the package call `runRefused`, and 24 take an address from `freeAddr`; those that then let the daemon listen on it can fail the other way round, with the address in use.

**Impact:** A test run fails with no fault in the code, more often the more test processes run at once; on main that skips a release.

## Steps

### 1: Reproduce

Done by the lead with a small program that holds many listeners on ports the kernel picks; the agent keeps it as the check of the fix.

### 2: Fix

In the tests of `session/daemon`: a refusal is checked by what this daemon did (it never listened), not by whether anything answers on a port that was given back. Where a test lets the daemon serve on an address from `freeAddr`, the port is not given back before the daemon has it, or the test reads the address the daemon bound. No new entrypoint, flag or config key.

### 3: Elsewhere

List the other test files of the module with the same helper and say for each whether it can fail in this way; change them only where it is as simple.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race -count=1 ./session/daemon`
- [x] VERIFY: With another process holding many ports, `TestRunGivesUpOnALockNeverReleased` and the other tests that call `runRefused` pass in every run of 200

## Files

- `mind-palace/session/daemon/socket_test.go`
- `mind-palace/session/daemon/daemon_test.go`

## Work Log

### 2026-12-29T03:34:11.981Z - Filed and started on 2026-12-29 on Robbie's word (we need to look into that test). The lead found the cause before the agent started: the length of the one failing log (300 bytes against 173) fits only the message the TCP address is still served after the refusal; freeAddr gives its port back before runRefused dials it; with another process holding about 3000 ports of the kernel's choice the test failed 157 of 240 times with that message at socket_test.go:542, and alone it passed 40 of 40. An Opus agent fixes the tests in its own worktree, branch fix/0376-port-given-back, on main at v1.2.108. The agent on 0375-msv works in the same package at the same time, in other files.

### 2026-12-29T04:04:44.924Z - Built by the Opus agent in one commit, rebased by the lead on main at 722d419c as 1b5348cd, pull request 235 opened on 2026-12-29 at about 04:06 UTC. Only tests change. On Linux freeAddr holds its port until the test ends with a socket that is bound and never listens; runRefused checks that the daemon recorded no try to listen (tcpState unset) and that nothing answers on the port, which is now the test's own. Agent's runs with one and with four port holders: TestRunGivesUpOnALockNeverReleased 10 of 200 and 44 of 100 before, 0 after; TestRunLeavesALiveSocketAlone 1 of 200 and 5 of 100 before, 0 after; TestRunServesOTLPOverTLSOnItsOwnPort 4 of 200 and 25 of 100 before, 0 after. Lead's run with the holder of 3000 ports: 157 of 240 before, 0 of 240 after; lint for Linux, Windows and macOS ok; the package twice with the race detector ok. Left as they are: other systems than Linux, and the test files of cli, plugin, collect/envprobe and session/mongosession that give a port back in the same way.

### 2026-12-29T04:10:58.551Z - Pull request 235 merged on 2026-12-29 at about 04:11 UTC as f053e2f5, by squash, with 18 checks passed and no open code scanning alert, on Robbie's word of the same hour (once checks pass you can merge the PRs here). The lead watches the release run on main to its end.

### 2026-12-29T04:18:59.773Z - Released in clued v1.2.110 on 2026-12-29 at 04:18 UTC. The lead watched the run on main to its end: lint, the three test jobs, the binaries, the image and the release passed at the first try. Not done here, and no story yet: the test files of cli, plugin, collect/envprobe and session/mongosession give a port back in the same way; the agent judged them by reading and did not run them under load.

### 2026-12-29T04:40:42.480Z - Shown once more on 2026-12-29 at about 04:30 UTC: on a branch cut before this story's merge, with four port holders running, session/daemon failed in five tests (three with timed out waiting for the health endpoint, the SSE stream or the OTLP receiver, one with the TCP address is still served after the refusal); after a rebase on main, with the holders still running, the package passed.
