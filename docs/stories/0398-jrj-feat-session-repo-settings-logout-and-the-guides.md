---
id: 0398-jrj
title: session repo-settings, logout and the guides
purpose: A user can see what the cloud sets in a repository, allow or refuse a checkout, and accept a loosened value without hooks.
type: feat
status: pending
priority: "3"
effort: M
created: "2027-01-01T04:50:58.375Z"
updated: "2027-01-01T04:50:58.375Z"
tags:
  - config
  - cloud
  - context
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 12
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - mind-palace/cli/session_repo.go
      - mind-palace/cli/session_repo_test.go
      - mind-palace/cli/session.go
      - mind-palace/cli/session_login.go
      - mind-palace/cli/session_login_test.go
      - PROTOCOL.md
      - docs/session-capture.md
      - docs/server.md
      - docs/other-agents.md
  stories:
    - ["0394-w3t", "depends"]
    - ["0395-ndj", "depends"]
  plans:
    - ["0072-bp4", "included", ["4.4"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
---

# session repo-settings, logout and the guides

## Problem Statement

Nothing shows what applies in a repository and why. A checkout whose slug is not from its origin has no way to be allowed, a client without hooks no way to accept a loosening value, and a logout leaves the copies behind.

**Impact:** The yes for a checkout and the record of an announced value could not be given by a person.

## Steps

### 1: Tests first

The tests of plan 0072-bp4, section 4.4, Step 1.

### 2: Implement

`session repo-settings [--cwd dir] [--refresh] [--allow | --deny] [--accept]` in `cli/session_repo.go`, and `Store.Logout` in `session logout`.

### 3: The guides

PROTOCOL.md sections 9 and 11.3, `docs/session-capture.md`, `docs/server.md` and `docs/other-agents.md`.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test -race ./...`
- [ ] VERIFY: `cd mind-palace && go vet ./... && GOOS=windows go vet ./...`
- [ ] Without a flag the command sends nothing and writes nothing
- [ ] `--accept` is refused in a checkout that needs a yes and has none
- [ ] Logout removes the copies and the decisions, with and without `--keep-config`, and a fetch that ends after it writes nothing
- [ ] PROTOCOL.md describes the command and the four files, and the three guides are updated

## Files

- `mind-palace/cli/session_repo.go`
- `mind-palace/cli/session_repo_test.go`
- `mind-palace/cli/session.go`
- `mind-palace/cli/session_login.go`
- `mind-palace/cli/session_login_test.go`
- `PROTOCOL.md`
- `docs/session-capture.md`
- `docs/server.md`
- `docs/other-agents.md`

## Work Log
