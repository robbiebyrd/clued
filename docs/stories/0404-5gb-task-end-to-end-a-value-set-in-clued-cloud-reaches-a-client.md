---
id: 0404-5gb
title: 'End to end: a value set in Clued Cloud reaches a client'
purpose: One test runs the real server against the real client, and the checks only a person can do are written down.
type: task
status: pending
priority: "3"
effort: S
created: "2027-01-01T04:51:06.249Z"
updated: "2027-01-01T04:51:06.249Z"
tags:
  - config
  - cloud
  - context
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 18
links:
  repo:
    remote: https://github.com/robbiebyrd/clued-cloud
    local: ../clued-cloud
    files:
      - go.mod
      - go.sum
      - cloud/reposettings_test.go
  stories:
    - ["0398-jrj", "depends"]
    - ["0402-lpf", "depends"]
  plans:
    - ["0072-bp4", "included", ["6.3"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
---

# End to end: a value set in Clued Cloud reaches a client

## Problem Statement

Each side is tested against a fake of the other. Nothing shows that a value set in Clued Cloud arrives in a client's configuration, and three checks need a person with real agents.

**Impact:** The two repositories could disagree about the answer's shape and every test would still pass.

## Steps

### 1: Pin clued's main again

So that the test runs against the client that was released with `session repo-settings`.

### 2: The test

`TestRepositorySettingsReachAClient` in `cloud/reposettings_test.go`, as plan 0072-bp4, section 6.3, Step 2 describes it.

### 3: The manual checks

Add the three checks of the section's Step 4 to story 0285-bbw with `story_addCriterion`.

## Acceptance Criteria

- [ ] VERIFY: `cd ../clued-cloud && go test -race ./cloud/ -run TestRepositorySettingsReachAClient`
- [ ] VERIFY: `cd ../clued-cloud && go vet ./... && go test -race ./...`
- [ ] A tightening value applies after one renewal, a loosening one only after it is announced, and a removed member's copy is cleared
- [ ] Story 0285-bbw holds the three manual checks

## Files

- `go.mod`
- `go.sum`
- `cloud/reposettings_test.go`

## Work Log
