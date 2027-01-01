---
id: 0401-pb3
title: 'Clued Cloud: what one account gets for one project'
purpose: One function answers for a user and a slug, with the workspace over the project and the enforced policy over both.
type: feat
status: pending
priority: "3"
effort: M
created: "2027-01-01T04:51:03.656Z"
updated: "2027-01-01T04:51:03.656Z"
tags:
  - config
  - cloud
  - context
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 15
links:
  repo:
    remote: https://github.com/robbiebyrd/clued-cloud
    local: ../clued-cloud
    files:
      - account/reposettings.go
      - account/reposettings_test.go
  stories:
    - ["0400-5d5", "depends"]
  plans:
    - ["0072-bp4", "included", ["5.3"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
---

# Clued Cloud: what one account gets for one project

## Problem Statement

The records exist and nothing resolves them. The answer for a client depends on which workspace a slug leads to for that user, on the workspace's entitlement, and on the enforced policy of every workspace the user is in.

**Impact:** A project of one workspace could switch off the redaction that another workspace enforces on the same member.

## Steps

### 1: Tests first

The tests of plan 0072-bp4, section 5.3, Step 1.

### 2: Implement

`Service.ClientSettings`, the five steps of the design's resolution in their order, ending in `WithRevision`.

## Acceptance Criteria

- [ ] VERIFY: `cd ../clued-cloud && go test -race ./account/...`
- [ ] The workspace's value wins key by key, and the joined lists hold both levels' entries with their sources
- [ ] The enforced policy of every workspace of the user is in the answer with the source `policy`
- [ ] A lapsed entitlement gives nothing of that workspace
- [ ] Without a workspace the user's own record answers
- [ ] The revision changes only with the answer

## Files

- `account/reposettings.go`
- `account/reposettings_test.go`

## Work Log
