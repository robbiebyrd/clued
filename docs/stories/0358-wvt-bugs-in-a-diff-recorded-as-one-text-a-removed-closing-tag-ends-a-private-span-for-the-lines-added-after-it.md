---
id: 0358-wvt
title: In a diff recorded as one text, a removed closing tag ends a private span for the lines added after it
purpose: A private part of a file stays masked in a Codex diff when an edit removes or moves its closing tag.
type: bugs
status: complete
priority: "3"
effort: M
created: "2026-12-28T17:18:44.637Z"
updated: "2026-12-28T18:52:17.247Z"
started: "2026-12-28T18:01:28.141Z"
completed: "2026-12-28T18:35:54.266Z"
tags:
  - capture
  - privacy
  - codex
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - mind-palace/session/redact/carry.go
      - mind-palace/session/redact/redact.go
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
  "4":
    status: complete
---

# In a diff recorded as one text, a removed closing tag ends a private span for the lines added after it

## Problem Statement

Since 0354-he4 the lines of an edit that Claude Code records one by one (`structuredPatch`) are read as two texts, the file as it was and as it is, so that the closing tag of a removed line does not end the span of the line added for it. A diff that is recorded as one string, as Codex does (`unified_diff`), is still read as one text: a removed line that holds `</private>` ends the span, and the added lines after it are stored in clear although they are inside the span in the new file. Read from the code while 0354-he4 was built, on 2026-12-28, and stated in the guide as a limit; not reproduced with a test, and not checked against a recording of Codex.

**Impact:** Text between private tags can be stored in clear from a Codex edit that touches the line of the closing tag.

## Steps

### 1: Reproduce

A failing test with a diff in the form that the recordings of the pinned Codex hold (`session/agents/codex/testdata/README.md`).

### 2: Decide

Whether masking parses a unified diff inside a string (it must then recognise one reliably, and a text that only looks like a diff would be masked differently), or the limit stays as stated.

### 3: Build

In `session/redact`, with the rule of 0354-he4 for removed and added lines.

### 4: Guide and protocol

The last sentences of "Private spans" in `docs/session-capture.md`.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./session/...`
- [x] VERIFY: A test shows that an added line inside a private span is masked in a diff recorded as one string, also when a removed line before it holds the closing tag

## Files

- `mind-palace/session/redact/carry.go`
- `mind-palace/session/redact/redact.go`

## Work Log

### 2026-12-28T18:01:30.099Z - Step 2, decided by Robbie on 2026-12-28 in the question dialog: masking reads the diff field that Codex records as it reads Claude Code's edits since 0354-he4, removed and added lines apart; only that known field, so no text is guessed to be a diff. An Opus agent builds it on branch fix/0358-codex-diff-span.

### 2026-12-28T18:31:31.784Z - Built by an Opus agent and reviewed by the lead; commit 9a1eca17 after a rebase onto main (one row of PROTOCOL.md that 0357-939 had also changed; both insertions kept), pull request 220. session/redact/carry.go has a place for the key unified_diff and keepDiff, which gives each line to the keepLine and spans of 0354. A hunk header stays and text after it is an unchanged line; a line that begins with --- or +++ is a removed or an added line, because the recordings hold no file header; a span does not run from one file's diff into another's. For a diff with a private context line, a removed line with the closing tag and two added lines, the store held the two added lines in clear and now holds -[PRIVATE], +[PRIVATE], +[PRIVATE]. Every stored form was traced: the rollout line parsed and as original text are masked by the rule; record.FileWrite.Diff and the tool result detail are computed from the masked line; Codex's hook events carry no unified_diff. Found and not covered, as decided (only the known field): the patch text that Codex records for the same edit is still read as one text; that is its own story. session/remotesession failed once in a first race run on a loaded machine and passed three times after it.

### 2026-12-28T18:35:51.549Z - Merged on 2026-12-28 as 4eae376a, pull request 220, after all 19 checks passed. Criteria: go test -race ./session/... passed on the agent's machine and in CI; the tests in session/redact (carry_test.go, text_test.go, store_test.go) and the store contract case in session/sessiontest show that an added line inside a private span is masked in a diff recorded as one string, also when a removed line before it holds the closing tag. The patch text that Codex records for the same edit is 0364-xzc.

### 2026-12-28T18:52:17.247Z - Released in clued v1.2.96 on 2026-12-28.
