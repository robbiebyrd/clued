---
id: 0207-hy1
title: Read a session's blobs by type
purpose: Lets a reader fetch one kind of blob (subagent-meta) without loading every tool result and file backup of the session.
type: impr
status: complete
priority: "2"
effort: S
created: "2026-12-21T14:36:31.175Z"
updated: "2026-12-21T14:44:00.345Z"
started: "2026-12-21T14:36:51.004Z"
completed: "2026-12-21T14:44:00.344Z"
tags:
  - session-store
  - subagents
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
sessions:
  - 398e2f1b-59a5-4cae-bfe7-7a5bab963ba4
---

# Read a session's blobs by type

## Problem Statement

`session.Store.Blobs(ctx, accountID, sessionID)` returns every blob of a session with its content: subagent-meta, tool-result and file-history. A reader that needs only the subagents' meta blobs (Clued Cloud's session page, story 0048-23y in clued-cloud) loads all of them on every view. For session 398e2f1b that is about 3 MB, mostly file-history backups, and it grows with every edit a session makes.

**Impact:** Session pages on Clued Cloud get slower and heavier on MongoDB as sessions grow, for a list that needs a few hundred bytes per subagent.

## Steps

### 1: Port method

Add `BlobsOfType(ctx, accountID, sessionID, blobType string) ([]Doc, error)` to `session.Store`, sorted by name like `Blobs`. Implement it in memsession, mongosession (filter on `blob_type`; check that an index serves it), remotesession, and every wrapper in this repository that embeds `session.Store`, so no wrapper passes it through without its own logic.

### 2: Server route

`GET /api/v1/session/blobs?session=<id>&type=<blob type>` filters by type; without `type` it behaves as today. remotesession sends `type`. An unknown type returns an empty list.

### 3: Tests and docs

`sessiontest` conformance cases: only the asked type is returned, another account's blobs never are, and an unknown type gives none. A remotesession test over httptest against `server/sessionapi`. PROTOCOL.md documents the `type` parameter.

## Acceptance Criteria

- [x] VERIFY: `session.Store` has `BlobsOfType`; memsession, mongosession, remotesession and every embedding wrapper implement it, and `sessiontest` checks type filtering and account isolation
- [x] VERIFY: `GET /blobs?session=&type=` returns only that type, and without `type` returns every blob as before
- [x] VERIFY: `go test -race ./...` and the Mongo suites pass; PROTOCOL.md documents `type`

## Files

- `mind-palace/session/store.go` - BlobsOfType in the port
- `mind-palace/session/memsession/memsession.go` - filter by type
- `mind-palace/session/mongosession/mongosession.go` - filter on blob_type
- `mind-palace/session/remotesession/remotesession.go` - type parameter
- `mind-palace/server/sessionapi/sessionapi.go` - type parameter on GET /blobs
- `mind-palace/session/sessiontest/sessiontest.go` - conformance cases
- `PROTOCOL.md` - the type parameter

## Work Log

### 2026-12-21T14:43:59.676Z - Done in worktree wt/0206-subagent-batch. BlobsOfType(ctx, accountID, sessionID, blobType) on the port: memsession filters under its lock; mongosession filters on session_id, blob_type and account_id sorted by name, served by the existing unique {session_id, blob_type, name} index (a test asserts the winning plan is that IXSCAN with no SORT), so no index was added; remotesession sends blob_type and filters the answer too, for older servers that ignore it. The server's blob read is POST /blobs/query, not GET /blobs, so the type is an optional blob_type field in its body (without it, every blob as before; an invalid value is 400). No wrapper in this repository overrides Blobs (redact, sessionevents and memory.watched pass reads through), so none needed BlobsOfType. gofmt, go vet, go test -race ./... (102 packages) and the Mongo session suites (127.0.0.1:27031) pass.
