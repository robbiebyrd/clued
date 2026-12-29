---
id: 0365-58g
title: A Codex edit made from an exec script is read as one text in the rollout, so a removed closing tag ends a private span for the added lines
purpose: An added line inside a private span is masked in the rollout line too when Codex edits from a script.
type: bugs
status: complete
priority: "3"
effort: M
created: "2026-12-28T19:01:41.824Z"
updated: "2026-12-28T20:37:50.289Z"
started: "2026-12-28T19:12:22.606Z"
completed: "2026-12-28T19:29:31.276Z"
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
      - mind-palace/session/agents/codex/testdata/README.md
      - docs/session-capture.md
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
---

# A Codex edit made from an exec script is read as one text in the rollout, so a removed closing tag ends a private span for the added lines

## Problem Statement

Since 0358-wvt and 0364-xzc the two places in which Codex records an edit as an edit are masked with removed and added lines apart: the diff of each file (`unified_diff`) and the patch that is the input of the tool call named `apply_patch`, in the rollout and in the hook events. In its default mode the pinned Codex does not call `apply_patch` directly: the model writes a script for the tool `exec`, and the script calls `tools.apply_patch("*** Begin Patch\n…")`. The rollout then holds a `custom_tool_call` named `exec` whose `input` is JavaScript with the patch inside a string of the script. Of the 8 recorded rollout calls that hold a patch, 3 are such scripts (`mind-palace/session/agents/codex/testdata/`). That script is read as one text, so a removed line with `</private>` ends the span, and the lines added after it are stored in clear in the rollout line. The hook events and the `unified_diff` of the same edit are masked. Found on 2026-12-28 by the agent that built 0364-xzc; the guide says so since that story.

**Impact:** With `redactAtCapture` on, text that a user marked private in a file can be stored in clear in the transcript when Codex, in its default mode, edits inside that span and removes or rewrites the line with the closing tag.

## Steps

### 1: Reproduce

A failing test with a rollout line in the recorded shape of an `exec` call whose script holds a patch (parsed form and original text).

### 2: Decide

A script is code, and the patch in it can be built in any way, so reading it as a patch means guessing. The ways: (a) in the input of a call named `exec`, a private span never ends: from the first opening tag to the end of the script everything is masked, which hides more than needed and never less; (b) find the string that `tools.apply_patch(` is called with when it is one plain string literal, read it as 0364-xzc reads a patch, and fall back to (a) for anything else; (c) leave it and keep the sentence in the guide.

### 3: Build

In `session/redact` with the functions of 0354, 0358-wvt and 0364-xzc; the guide and PROTOCOL.md follow.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./session/...`
- [x] VERIFY: A test shows that an added line inside a private span is masked in the rollout line of an `exec` call whose script holds the patch, also when a removed line before it holds the closing tag

## Files

- `mind-palace/session/redact/carry.go`
- `mind-palace/session/agents/codex/testdata/README.md`
- `docs/session-capture.md`

## Work Log

### 2026-12-28T19:12:25.395Z - Decided by Robbie on 2026-12-28 in the question dialog: mask to the script's end. In the script of an exec call a private span never ends: from the first opening tag to the end of the script everything is stored as [PRIVATE]. It hides more than needed, never less, and guesses nothing. Not chosen: reading the string that tools.apply_patch is called with, and leaving it as the guide describes. An Opus agent builds it in its own worktree.

### 2026-12-28T19:25:21.630Z - Built by an Opus agent and reviewed by the lead; commit 1260447c after a rebase onto main, pull request 223. session/redact/carry.go has a place for the string input beside the name exec and keepScript, which keeps what stands before the first opening tag; the mechanism of 0364-xzc now carries the tool's name; text.go does the same for the original text. An input that is an object or a list is not read as a script. The agent walked all recordings: the script exists only in payload.input of a custom_tool_call (42 lines, one in a subagent's rollout), and exec has no hook event. Nothing else is derived from a script: the adapter takes the language and the argument, and the neutral record is made from the masked line. For a script whose patch has a context line that opens the span, a removed line with the closing tag, two added lines and more script, the line holds the text up to the tag and one [PRIVATE]. Found by reading and outside this story: with redactAtCapture off, memory reads what it takes from an edit as one text, against the promise in docs/memory.md; that is its own story.

### 2026-12-28T19:29:30.313Z - Merged on 2026-12-28 as ef18c346, pull request 223, after all 19 checks passed. Criteria: go test -race ./session/... passed on the agent's machine and in CI; the tests in session/redact (carry_test.go, text_test.go, store_test.go) and the store contract case show that no added line inside a private span is stored in the rollout line of an exec call whose script holds the patch, also when a removed line before it holds the closing tag. What memory reads of an edit with redactAtCapture off is 0367-39o.

### 2026-12-28T19:32:59.260Z - Clued Cloud does not build against this commit yet; its pin is raised with 0367-39o.

### 2026-12-28T19:37:29.355Z - Released in clued v1.2.99 on 2026-12-28.

### 2026-12-28T20:37:50.289Z - Clued Cloud v0.2.43 holds this change (its pin at 6f341948), deployed on 2026-12-28.
