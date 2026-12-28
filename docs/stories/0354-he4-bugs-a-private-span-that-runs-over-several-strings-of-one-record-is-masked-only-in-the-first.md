---
id: 0354-he4
title: A private span that runs over several strings of one record is masked only in the first
purpose: A private span of several lines stays private where a record holds the text one line per string.
type: bugs
status: complete
priority: "3"
effort: M
created: "2026-12-28T16:33:26.725Z"
updated: "2026-12-28T17:45:50.634Z"
started: "2026-12-28T16:49:38.872Z"
completed: "2026-12-28T17:18:50.943Z"
tags:
  - capture
  - privacy
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - mind-palace/session/redact/redact.go
      - mind-palace/session/redact/store.go
      - docs/session-capture.md
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
  "4":
    status: pending
---

# A private span that runs over several strings of one record is masked only in the first

## Problem Statement

Masking reads each string of a record alone. A private span that opens in one string and closes in a later one is masked to the end of the first string, and the strings after it are stored in clear. Seen for the lines of an edit (`structuredPatch.hunks[].lines`, where Claude Code records one string per line), for separate content blocks, for the arguments of a command and for fields beside each other. Found while 0346-4b9 was built, on 2026-12-28, with a throwaway test. The guide states the limit since 0346-4b9.

**Impact:** A part of a file that a user marked private over several lines is stored in clear, but for its first line, when the agent edits that file.

## Steps

### 1: Reproduce

Failing tests: a span over the lines of a structured patch, over two content blocks, over the arguments of a command.

### 2: Decide

Where an open span is carried on: through the strings of one list in their order, and whether through sibling fields, whose order means nothing. A span carried too far masks text that was never private.

### 3: Build

In `session/redact`, where a value is walked.

### 4: Guide and protocol

What is carried on and what is not.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./session/...`
- [x] VERIFY: A test shows that no line of a private span of several lines is stored in the lines of an edit

## Files

- `mind-palace/session/redact/redact.go`
- `mind-palace/session/redact/store.go`
- `docs/session-capture.md`

## Work Log

### 2026-12-28T16:49:40.150Z - Robbie chose on 2026-12-28 to start this story now. An Opus agent builds it on branch fix/0354-span-across-strings, on top of the commit of 0346-4b9 (pull request 207). The lead's guidance for step 2: an open span is carried through a list of strings in their order (the lines of an edit, the arguments of a command), never across the fields of an object.

### 2026-12-28T17:09:48.276Z - Built by an Opus agent and reviewed by the lead; rebased onto main after 0346-4b9 and 0353-4bq merged (commit a07c80b4), pull request 210. An open span is carried through a list of strings, through the field text of the content blocks of one list, and through the lines of all hunks of one structuredPatch; a wholly private patch line keeps its first character (+[PRIVATE]). Two departures from the lead's guidance, both accepted: spans carry across the hunks of one patch, and removed and added lines are each read with the unchanged lines, as the file was and as it is, because read as one text the closing tag of a removed line would end the span of the line added for it. Not carried, and stated in the guide: between the fields of an object, between records, an edit inside a private part whose opening tag is not among the recorded lines, and a diff recorded as one string (Codex). A test that fails now and then, unrelated to this change, was found and is filed as 0356-wku.

### 2026-12-28T17:18:48.263Z - Merged on 2026-12-28 as 5138a26c, pull request 210, after all 19 checks passed. Criteria: go test -race ./session/... passed on the agent's machine and in CI; the tests of carry_test.go, the case in the store contract that every store runs, and store_test.go show that no line of a private span of several lines is stored in the lines of an edit.

### 2026-12-28T17:45:50.634Z - Released in clued v1.2.91.
