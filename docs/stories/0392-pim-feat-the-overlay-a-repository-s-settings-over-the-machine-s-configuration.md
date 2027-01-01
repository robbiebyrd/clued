---
id: 0392-pim
title: 'The overlay: a repository''s settings over the machine''s configuration'
purpose: The cloud's values apply in the design's order, and one that loosens only after this machine announced it.
type: feat
status: pending
priority: "3"
effort: M
created: "2027-01-01T04:50:46.841Z"
updated: "2027-01-01T04:50:46.841Z"
tags:
  - config
  - cloud
  - context
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 6
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - mind-palace/session/reposettings/apply.go
      - mind-palace/session/reposettings/apply_test.go
  stories:
    - ["0388-j0m", "depends"]
    - ["0389-xoz", "depends"]
  plans:
    - ["0072-bp4", "included", ["3.1"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
---

# The overlay: a repository's settings over the machine's configuration

## Problem Statement

The copy is stored and nothing applies it. The rules of the design meet here: the order of the layers, the joined lists, what loosens, what is held back until it is announced, and what stops 24 hours after the server's last answer.

**Impact:** This is where a machine's redaction, content capture, link capture and code sync could be loosened unseen.

## Steps

### 1: Tests first

The tests of plan 0072-bp4, section 3.1, Step 1.

### 2: Implement

`apply.go`: `Change`, `Use`, `Applied`, `Effective`, `Loosening` and `Unannounced`, by the rules of the section's Step 3.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test -race ./session/reposettings/`
- [ ] A loosening value of each of the five keys with a direction keeps the machine's value until a mark names its key, value and source
- [ ] A value announced in a session start applies from that session's next call
- [ ] After 24 hours, and with a clock set back, only tightening values and the entries of the joined lists apply
- [ ] A key that an environment variable sets is no change
- [ ] A copy of another identity and a checkout without a yes apply nothing

## Files

- `mind-palace/session/reposettings/apply.go`
- `mind-palace/session/reposettings/apply_test.go`

## Work Log
