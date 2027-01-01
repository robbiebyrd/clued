---
id: 0400-5d5
title: 'Clued Cloud: who may change a scope''s settings, notes and guidance'
purpose: Only the roles the design names change what reaches members' machines and agents, and every change is checked, masked and recorded.
type: feat
status: pending
priority: "3"
effort: M
created: "2027-01-01T04:51:02.210Z"
updated: "2027-01-01T04:51:02.210Z"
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
    status: pending
  "2":
    status: pending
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

- [ ] VERIFY: `cd ../clued-cloud && go test -race ./account/...`
- [ ] Owners and admins change settings and guidance; a member changes only a project's notes; an outsider nothing; a personal project only its user
- [ ] A refused input names the key or the field, and nothing is stored
- [ ] A credential pasted into a text is not stored
- [ ] A change of settings or guidance is audited and mailed to the members, a change of notes audited only, and no text is in the audit log

## Files

- `account/reposettings.go`
- `account/reposettings_test.go`
- `account/audit.go`

## Work Log
