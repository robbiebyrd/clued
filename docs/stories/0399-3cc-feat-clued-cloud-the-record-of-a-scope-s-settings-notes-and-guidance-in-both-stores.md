---
id: 0399-3cc
title: 'Clued Cloud: the record of a scope''s settings, notes and guidance in both stores'
purpose: A workspace, a workspace's project and a personal project each keep their settings, notes and guidance.
type: feat
status: complete
priority: "3"
effort: M
created: "2027-01-01T04:51:00.870Z"
updated: "2027-01-01T19:57:44.930Z"
started: "2027-01-01T19:29:50.528Z"
completed: "2027-01-01T19:57:44.930Z"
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
    status: complete
  "2":
    status: complete
  "3":
    status: complete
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

- [x] VERIFY: `cd ../clued-cloud && go test -race ./account/...`
- [x] VERIFY: `cd ../clued-cloud && CLUED_CLOUD_TEST_MONGODB_URI=mongodb://127.0.0.1:27031 go test -race ./account/mongoaccount/`
- [x] Both stores pass the same cases
- [x] Deleting a workspace removes its record and its projects' records; deleting an account removes the user's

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

### 2027-01-01T19:57:21.712Z - Built in Clued Cloud's worktree on branch feat/0072-phase-5 (commits 64f9c19 and e4c29da on 4b5e636). The module is pinned to clued's release v1.2.121 (913e0da6); the pin broke nothing. account/reposettings.go has the record of a scope's settings, notes and guidance, with one Normalized form that both stores write and read, so that a whole number comes back as int64, a list as []string, a time in UTC and a key with a dot (memory.budgetTokens) as it was put. Both stores have Get, Put, the deletions with a workspace and with a user, and the list of a user's own projects; the shared cases in account/accounttest cover them. At start-up the MongoDB store adds one collection, repo_settings, with the indexes workspace_id and user_id, and reads or changes no existing document. Beyond the plan: the account export holds the records of the account's own projects (key repository_settings in account.json, format unchanged), since the export promises everything the cloud holds for an account. Review (task): approved, no critical or important finding; its probe of both stores found them equal for slugs with a slash or a dot, keys with a dot or a dollar sign, extreme numbers and empty lists, and deletion exact by owner. Two small points go into the next task: Normalized clears the fields that do not belong to the scope, and cuts times to milliseconds. Checks on e4c29da: gofmt, vet, build, go test -race for account and export with MongoDB on port 27031 pass; the implementer ran the whole suite on the final tree.
