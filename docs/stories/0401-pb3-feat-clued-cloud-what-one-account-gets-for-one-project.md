---
id: 0401-pb3
title: 'Clued Cloud: what one account gets for one project'
purpose: One function answers for a user and a slug, with the workspace over the project and the enforced policy over both.
type: feat
status: complete
priority: "3"
effort: M
created: "2027-01-01T04:51:03.656Z"
updated: "2027-01-01T20:33:47.228Z"
started: "2027-01-01T20:13:26.616Z"
completed: "2027-01-01T20:33:47.228Z"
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
    status: complete
  "2":
    status: complete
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

- [x] VERIFY: `cd ../clued-cloud && go test -race ./account/...`
- [x] The workspace's value wins key by key, and the joined lists hold both levels' entries with their sources
- [x] The enforced policy of every workspace of the user is in the answer with the source `policy`
- [x] A lapsed entitlement gives nothing of that workspace
- [x] Without a workspace the user's own record answers
- [x] The revision changes only with the answer

## Files

- `account/reposettings.go`
- `account/reposettings_test.go`

## Work Log

### 2027-01-01T20:33:39.350Z - Built in Clued Cloud's worktree on branch feat/0072-phase-5 (commits 86fbc2c and bf4cab4 on bbf73cf). account/reposettings.go has ClientSettings: for one account and one slug it follows ProjectRoute to the workspace that the slug leads to today, lays the workspace's settings over the project's key by key where the workspace has the EnforcedSettings entitlement, keeps both levels' entries of the three joined lists with a source for each, answers with the account's own record where no workspace is routed, and lays the enforced policy over the result last with the source policy. Notes and guidance are lists with the workspace's entry first, each with the scope's name and time; only guidance names who changed it. The result goes through reposettings.WithRevision. A record alone gives nothing: an unbound project, a workspace the account left and a lapsed entitlement are out of the answer. Review (task): one important finding, the author of a guidance could be the current e-mail address of someone who left the workspace; fixed in one round and re-reviewed as addressed: no answer carries an address, the author is a name or one of the labels "a member", "a former member" and "deleted user", and a name that holds an @ counts as no name. Corrected in the same round, a mistake of the brief: a slug the account has no project for is answered like a project with nothing set, with the policy on top, so that a repository's first session start gets the policy's floor; ErrNotFound is left for an account that is gone. The same state gives the same encoded answer and revision from the in-memory store and from MongoDB (a test runs both). Three small points and one decided change (the author's name only while the author may still change the text, cleaned to one line) go to the phase's fix wave. Checks on bf4cab4: gofmt, vet, build, go test -race for account with MongoDB on port 27031 pass.
