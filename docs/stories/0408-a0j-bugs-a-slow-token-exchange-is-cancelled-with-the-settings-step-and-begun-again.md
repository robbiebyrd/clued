---
id: 0408-a0j
title: A slow token exchange at a session start is cancelled with the settings step and begun again
purpose: A session in a fresh cloud container starts with its context also when the token exchange is slow, and the test for it can no longer fail a release run by timing.
type: bugs
status: pending
priority: "2"
effort: S
created: "2027-01-02T15:35:24.199Z"
updated: "2027-01-02T15:35:24.199Z"
tags:
  - config
  - cloud
  - hooks
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - mind-palace/remote/exchange.go
      - mind-palace/remote/exchange_test.go
      - mind-palace/session/repocall/renew.go
      - mind-palace/cli/hook_prime_test.go
  stories:
    - ["0393-cfu", "included"]
  plans:
    - ["0072-bp4", "included"]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
---

# A slow token exchange at a session start is cancelled with the settings step and begun again

## Problem Statement

Since v1.2.122 the step before the listeners of a hook asks the server for the repository's settings, and authenticates first, under the step's own limit of 2 s (`session/repocall/renew.go`, `RenewTimeout`). On a machine with an environment key and no cached token, a fresh cloud container, that is the first token exchange of the session. The exchange runs under its caller's context (`remote/exchange.go`, `obtain`), so when the step's time is over the exchange is cancelled with it. The prime report then begins a second exchange, and its lookups run out of time: the report says `server: unreachable` and `store unavailable (timeout)` for the session, the links and the memory, although the server is healthy.

Story 0264-a8r built the opposite: a session start waits for one exchange, which the report and the status review share.

**Issue:** `TestPrimeWaitsForTheTokenExchange` (`mind-palace/cli/hook_prime_test.go:67`) failed the release run of v1.2.123 once with "2 exchanges, want the one the report and the status review share", and the release was skipped until the job was run again. The test's exchange takes 1.6 s, which leaves 0.4 s of the step's 2 s for everything before it on a loaded runner.

**Impact:** A session in a fresh cloud container whose exchange takes longer than the step has left starts without its session and memory context. Every release run can fail on the test by timing, and a failed run skips the release.

## Steps

### 1: Tests first

A hook test with an exchange that outlasts the settings step (`RenewTimeout` and a little more): the session start makes exactly one exchange, and its report has `server: healthy`, the session and the memory. A test in `remote/` for the rule itself: a caller whose time is over leaves the exchange running, and the next caller gets its token without a second request. See both fail.

### 2: Implement

An exchange that one caller began is not cancelled when that caller's time is over: the next caller of the same client joins it. The exchange keeps a limit of its own and ends with the process. The settings step still ends at its limit, and says that the server gave no answer in time, as today.

### 3: The test's timing and the documents

`TestPrimeWaitsForTheTokenExchange` no longer depends on 0.4 s of slack. PROTOCOL.md says in the same commit what a session start does with a slow exchange, where it describes the exchange and the step.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test -race ./remote/ ./session/repocall/ ./cli/`
- [ ] VERIFY: `cd mind-palace && go vet ./... && GOOS=windows go vet ./...`
- [ ] With a token exchange that takes longer than the settings step has, a session start makes one exchange, and its report has `server: healthy`, the session and the memory
- [ ] `TestPrimeWaitsForTheTokenExchange` passes 30 times in a row under `-race` while another run of the suite loads the machine
- [ ] The sums of a session start and of a prompt stay inside Codex's limit (`TestCodexSyncDeadlinesFitTheEntryTimeout`)

## Files

- `mind-palace/remote/exchange.go` - An exchange outlives the caller that began it; the next caller joins it.
- `mind-palace/remote/exchange_test.go` - The rule, with a caller whose time is over.
- `mind-palace/session/repocall/renew.go` - The step authenticates without ending the exchange at its own limit.
- `mind-palace/cli/hook_prime_test.go` - An exchange that outlasts the step; no dependence on the runner's speed.

## Work Log
