---
id: 0400-5d5
title: 'Clued Cloud: who may change a scope''s settings, notes and guidance'
purpose: Only the roles the design names change what reaches members' machines and agents, and every change is checked, masked and recorded.
type: feat
status: complete
priority: "3"
effort: M
created: "2027-01-01T04:51:02.210Z"
updated: "2027-01-01T20:13:14.699Z"
started: "2027-01-01T19:58:36.614Z"
completed: "2027-01-01T20:13:14.699Z"
tags:
  - config
  - cloud
  - context
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 14
links:
  repo:
    remote: https://github.com/robbiebyrd/clued-cloud
    local: ../clued-cloud
    files:
      - account/reposettings.go
      - account/reposettings_test.go
      - account/audit.go
  stories:
    - ["0399-3cc", "depends"]
  plans:
    - ["0072-bp4", "included", ["5.2"]]
progress:
  "1":
    status: complete
  "2":
    status: complete
---

# Clued Cloud: who may change a scope's settings, notes and guidance

## Problem Statement

Settings win over every member's machine and guidance directs every member's agent. The design gives both to owners and admins, a project's notes also to members, and a personal project to its user; it wants input checked, texts masked, and changes audited and mailed.

**Impact:** Any member could steer teammates' agents or change what leaves their machines, and a pasted token would reach every member's machine.

## Steps

### 1: Tests first

The tests of plan 0072-bp4, section 5.2, Step 1, with the rights as one table.

### 2: Implement

`RepoScope`, `RepoSettingsOf`, `SetRepoSettings`, `SetRepoGuidance`, `SetRepoNotes`, `ErrBadRepoSettings` and the three audit kinds.

## Acceptance Criteria

- [x] VERIFY: `cd ../clued-cloud && go test -race ./account/...`
- [x] Owners and admins change settings and guidance; a member changes only a project's notes; an outsider nothing; a personal project only its user
- [x] A refused input names the key or the field, and nothing is stored
- [x] A credential pasted into a text is not stored
- [x] A change of settings or guidance is audited and mailed to the members, a change of notes audited only, and no text is in the audit log

## Files

- `account/reposettings.go`
- `account/reposettings_test.go`
- `account/audit.go`

## Work Log

### 2027-01-01T20:13:00.880Z - Built in Clued Cloud's worktree on branch feat/0072-phase-5 (commit bbf73cf on e4c29da). account/reposettings.go has RepoScope, RepoSettingsOf, SetRepoSettings, SetRepoGuidance and SetRepoNotes, with ErrBadRepoSettings and RepoSettingsError. One function decides the scope and the right for all four: owner and admin change all three in a workspace and its projects, a member only a project's notes, every member reads, a personal project belongs to its user alone, and an outsider gets the same error whether a workspace or a slug exists or not. Every value is checked with the shared definitions (reposettings.Plain and Check) before the one write; a text is trimmed, checked for its length, masked with the built-in rules and stored. Audit entries and mails hold key names or a length, never a value or a text; settings and guidance are mailed to the current members, notes and personal projects to nobody. Beyond the plan: the store method PutRepoSettingsPart writes one part of the record with its "by" and "at" in one update, so that two people who change two parts at the same moment both keep their change; Normalized clears the fields that do not belong to a scope and cuts times to milliseconds. Review (task): approved, no critical or important finding; it walked the rights table over both stores with hostile scopes (another workspace's id, a slug with dots, an empty user) and ran thirty rounds of three simultaneous first changes without a loss. Four small points go to the phase's fix wave and to phase 6 (the form of a refusal's text, a pattern repeated in an error, a store method without a caller, a test of a failing mail sender). Checks on bbf73cf: gofmt, vet, build, go test -race for account, web and export with MongoDB on port 27031 pass; the implementer ran the whole suite.
