---
id: 0304-hte
title: Start with a MongoDB user that has only the readWrite role
purpose: A new version that changes the session_full view did not start when its database user may not run collMod.
type: bugs
status: complete
priority: "2"
created: "2026-12-23T18:51:05.964Z"
updated: "2026-12-23T19:17:28.027Z"
started: "2026-12-23T19:06:14.162Z"
completed: "2026-12-23T19:17:28.027Z"
tags:
  - mongodb
  - server
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  web:
    PR 142: https://github.com/robbiebyrd/clued/pull/142
progress:
  "1":
    status: complete
  "2":
    status: complete
---

# Start with a MongoDB user that has only the readWrite role

## Problem Statement

`mongosession.Connect` updates an existing `session_full` view with `collMod`, which the `readWrite` role does not allow. Since #130 changed the pipeline, a store with an older view and such a user refused every start with `not authorized ... collMod`. Clued Cloud v0.2.33 did not start for this reason; the version before kept serving.

**Impact:** clued with a restricted database user captures nothing after the update; a server does not start.

## Steps

### 1: Create the view again

When collMod is not allowed, drop the view and create it again, which readWrite allows. Never drop a collection of that name. A failure is a warning, because nothing in clued reads the view.

### 2: Clued Cloud

Pin the release, try the image against a copy of the database with a readWrite user, then deploy it.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && MIND_PALACE_TEST_MONGODB_URI=mongodb://127.0.0.1:27017 go test -race ./session/mongosession`: a refused update replaces the view and leaves a collection of its name alone
- [x] VERIFY: Against a MongoDB that enforces rights, a user with only readWrite connects to a store with an older view, and the view has the new pipeline
- [x] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`
- [x] VERIFY: clued.cloud runs a released image that contains this change

## Work Log

### 2026-12-23T19:06:19.724Z - PR 142 passed its checks. Rehearsed on a restored copy of the Clued Cloud database with a readWrite user: the released v0.2.33 stops with the collMod error, the build with this change starts and updates the view. Going back to a version without this change needs the view dropped first.

### 2026-12-23T19:17:24.788Z - clued.cloud runs v0.2.34, which contains this change. It started at once, updated the view and stores new events.
