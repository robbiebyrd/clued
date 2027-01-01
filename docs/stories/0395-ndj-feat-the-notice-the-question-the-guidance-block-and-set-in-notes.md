---
id: 0395-ndj
title: The notice, the question, the guidance block and set-in notes
purpose: The texts that the user and the agent read are the design's, and a note can not pose as anything else.
type: feat
status: pending
priority: "3"
effort: S
created: "2027-01-01T04:50:52.576Z"
updated: "2027-01-01T04:50:52.576Z"
tags:
  - config
  - cloud
  - context
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 9
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - mind-palace/session/reposettings/text.go
      - mind-palace/session/reposettings/text_test.go
  stories:
    - ["0392-pim", "depends"]
  plans:
    - ["0072-bp4", "included", ["4.1"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
---

# The notice, the question, the guidance block and set-in notes

## Problem Statement

The design fixes the wording of the notice of a loosened key and of the guidance block, and it wants a member's notes rendered so that they can not forge a section heading or the guidance block.

**Impact:** A note could read as an instruction or as a section of the report.

## Steps

### 1: Tests first

The tests of plan 0072-bp4, section 4.1, Step 1, with the design's two examples as golden text.

### 2: Implement

`text.go`: `Show`, `Notice`, `Question`, `GuidanceBlock`, `SetIn`, `SettingsLine` and `Author`.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test -race ./session/reposettings/`
- [ ] The notice and the guidance block are the design's text, word for word
- [ ] Every line of a set-in text starts with the mark, also with Windows line ends, tabs and forged headings

## Files

- `mind-palace/session/reposettings/text.go`
- `mind-palace/session/reposettings/text_test.go`

## Work Log
