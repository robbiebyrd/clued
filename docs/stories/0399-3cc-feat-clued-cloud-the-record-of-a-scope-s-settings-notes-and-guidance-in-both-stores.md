---
id: 0399-3cc
title: 'Clued Cloud: the record of a scope''s settings, notes and guidance in both stores'
purpose: A workspace, a workspace's project and a personal project each keep their settings, notes and guidance.
type: feat
status: in_progress
priority: "3"
effort: M
created: "2027-01-01T04:51:00.870Z"
updated: "2027-01-01T19:29:51.810Z"
started: "2027-01-01T19:29:50.528Z"
tags:
  - config
  - cloud
  - context
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 13
links:
  repo:
    remote: https://github.com/robbiebyrd/clued-cloud
    local: ../clued-cloud
    files:
      - go.mod
      - go.sum
      - account/reposettings.go
      - account/account.go
      - account/memaccount/memaccount.go
      - account/mongoaccount/mongoaccount.go
      - account/accounttest/accounttest.go
      - account/workspace.go
  stories:
    - ["0392-pim", "depends"]
  plans:
    - ["0072-bp4", "included", ["5.1"]]
progress:
  "1":
    status: in_progress
  "2":
    status: pending
  "3":
    status: pending
---

# Clued Cloud: the record of a scope's settings, notes and guidance in both stores

## Problem Statement

Clued Cloud keeps a policy for a workspace and nothing for a project. The design needs one record for each of three kinds of scope, in the in-memory store and in the MongoDB store.

**Impact:** Nothing entered in the app could be stored.

## Steps

### 1: Pin the module

`go get` clued's main with the overlay on it, as the earlier pins were made.

### 2: Store cases first

The cases of plan 0072-bp4, section 5.1, Step 2, in `accounttest.Run`.

### 3: Implement

`RepoSettings` and the four store methods in both stores; the collection `repo_settings`; a deleted workspace and a deleted account take their records with them.

## Acceptance Criteria

- [ ] VERIFY: `cd ../clued-cloud && go test -race ./account/...`
- [ ] VERIFY: `cd ../clued-cloud && CLUED_CLOUD_TEST_MONGODB_URI=mongodb://127.0.0.1:27031 go test -race ./account/mongoaccount/`
- [ ] Both stores pass the same cases
- [ ] Deleting a workspace removes its record and its projects' records; deleting an account removes the user's

## Files

- `go.mod`
- `go.sum`
- `account/reposettings.go`
- `account/account.go`
- `account/memaccount/memaccount.go`
- `account/mongoaccount/mongoaccount.go`
- `account/accounttest/accounttest.go`
- `account/workspace.go`

## Work Log
