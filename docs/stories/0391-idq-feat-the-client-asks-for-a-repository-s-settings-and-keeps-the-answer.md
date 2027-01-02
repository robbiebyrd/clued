---
id: 0391-idq
title: The client asks for a repository's settings and keeps the answer
purpose: One conditional request brings a repository's settings to the client, and every other answer of the server has a defined effect.
type: feat
status: complete
priority: "3"
effort: M
created: "2027-01-01T04:50:45.446Z"
updated: "2027-01-01T19:37:19.455Z"
started: "2027-01-01T18:14:07.024Z"
completed: "2027-01-01T18:28:12.715Z"
tags:
  - config
  - cloud
  - context
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 5
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - mind-palace/session/reposettings/fetch.go
      - mind-palace/session/reposettings/fetch_test.go
      - PROTOCOL.md
  stories:
    - ["0389-xoz", "depends"]
  plans:
    - ["0072-bp4", "included", ["2.3"]]
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
---

# The client asks for a repository's settings and keeps the answer

## Problem Statement

Nothing asks the server for a repository's settings. The request has to be conditional, and a 304, a 401, a 403, a 404, an error and an answer that is no JSON each need their own outcome.

**Impact:** A proxy's error page or a route that went away would leave old values applying, or clear a good copy.

## Steps

### 1: Tests first

The tests of plan 0072-bp4, section 2.3, Step 1, against an `httptest` server and `remote.New`.

### 2: Implement

`fetch.go`: the four constants, `Sender`, `Fetch`, `Store.Renew` and `Copy.Stale`.

### 3: PROTOCOL.md

Section 7.16 for `GET /api/v1/projects/{project}/client-settings` and the client's part in section 8, in the same commit.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./session/reposettings/ ./remote/`
- [x] A key or a value the client does not accept is dropped and the rest is kept
- [x] An answer that is no JSON envelope or is larger than 1 MiB counts as a failed fetch
- [x] PROTOCOL.md describes the route, its answer and 304
- [x] 200 renews the copy and 304 only its time; 401, 403 and 404 clear it only as the server's own error (404 for an hour); the same status from something in between clears nothing, and anything else keeps it

## Files

- `mind-palace/session/reposettings/fetch.go`
- `mind-palace/session/reposettings/fetch_test.go`
- `PROTOCOL.md`

## Work Log

### 2027-01-01T18:27:59.649Z - Built in the worktree on branch feat/0072-phase-2 (commits be6e56f3, 7b17cd0f, 493c8b2f): session/reposettings/fetch.go with Fetch (one request to GET /api/v1/projects/{project}/client-settings, every answer mapped to an outcome), Renew (begin, fetch, commit through the store) and Copy.Stale. A stored revision is sent only by the client version and the login that stored it. A copy is cleared only by an answer in the server's own envelope: a proxy's page with 401, 403 or 404 clears nothing. Answer always encodes a settings object, so a cleared copy reads back. PROTOCOL.md 7.16 describes the route and says that no version of clued asks yet. Task review (opus): needs fixes (one untrue sentence in 7.16, a proxy's page clearing the copy); fix round 1 built both, re-review: all addressed, two wording points go to the phase's fix wave.
