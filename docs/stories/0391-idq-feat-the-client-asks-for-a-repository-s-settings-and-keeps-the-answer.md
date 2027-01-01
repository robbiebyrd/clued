---
id: 0391-idq
title: The client asks for a repository's settings and keeps the answer
purpose: One conditional request brings a repository's settings to the client, and every other answer of the server has a defined effect.
type: feat
status: pending
priority: "3"
effort: M
created: "2027-01-01T04:50:45.446Z"
updated: "2027-01-01T04:50:45.446Z"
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
    status: pending
  "2":
    status: pending
  "3":
    status: pending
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

- [ ] VERIFY: `cd mind-palace && go test -race ./session/reposettings/ ./remote/`
- [ ] 200 renews the copy, 304 only its time, 401 and 403 clear it, 404 clears it for an hour, anything else keeps it
- [ ] A key or a value the client does not accept is dropped and the rest is kept
- [ ] An answer that is no JSON envelope or is larger than 1 MiB counts as a failed fetch
- [ ] PROTOCOL.md describes the route, its answer and 304

## Files

- `mind-palace/session/reposettings/fetch.go`
- `mind-palace/session/reposettings/fetch_test.go`
- `PROTOCOL.md`

## Work Log
