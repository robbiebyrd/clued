---
id: 0372-7u2
title: A redaction pattern written for plain text does not match the escaped form inside a nested text
purpose: A user's pattern masks its text also where a record holds that text inside a string that is itself JSON, or the guide says exactly where it does not.
type: bugs
status: complete
priority: "3"
effort: M
created: "2026-12-28T20:57:45.155Z"
updated: "2026-12-29T03:13:21.212Z"
started: "2026-12-28T21:59:59.297Z"
completed: "2026-12-28T22:40:27.210Z"
tags:
  - capture
  - memory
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
      - mind-palace/session/enrichers/hide_private.go
      - docs/session-capture.md
      - docs/memory.md
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
---

# A redaction pattern written for plain text does not match the escaped form inside a nested text

## Problem Statement

The redaction rules run on the strings of a record as it is stored. The `arguments` of a Codex function call are JSON inside a string, so a quote in them is written with a backslash and a line break as backslash and `n`. A `redactPatterns` rule that holds a quote, a line break or white space written for plain text does not match there, while what clued decodes from the string afterwards (the neutral record, the activity labels, memory's texts) holds the plain text. The built-in rules are not affected: a key or a token has no such character, and the private-key rules know a written line break. Capture masking has had this limit all along. Since 0371-ooq memory masks each whole line before it cuts a text, by the same raw form, and then masks the cut text once more; what is left is a pattern's match that shows only in the decoded form and is split by the cut. Named on 2026-12-28 by the automated security review of the commit of 0371-ooq and by the agent that built it; read from the code, not reproduced. The guide says it since 0371-ooq.

**Impact:** A user's pattern with a quote, a line break or a space can miss its text inside a Codex call at capture, and the start of such a text can reach a note or a digest when the cut splits it.

## Steps

### 1: Reproduce

Failing tests with a Codex function call whose arguments hold a text that a pattern with a quote, with a line break and with a space matches in plain form: the stored line with `redactAtCapture` on, and the prompts of a note and of a digest with it off, with the text across the 300-character cut.

### 2: Decide

The ways: (a) memory masks the decoded texts before they are cut (it changes no stored line); (b) capture also runs the rules on the decoded form of the known nested texts and masks the line when one matches there (what is masked then, and how, in a string whose bytes may not change); (c) leave it with the sentence in the guide. For the private tag the user chose on 2026-12-28 not to decode nested texts at capture (0369-iz4).

### 3: Build

What was decided, with the guide and PROTOCOL.md in the same commit.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./session/...`
- [x] VERIFY: A test shows what a pattern with a quote and with a line break does inside the arguments of a Codex call, at capture and in memory, as the guide says it

## Files

- `mind-palace/session/redact/redact.go`
- `mind-palace/session/enrichers/hide_private.go`
- `docs/session-capture.md`
- `docs/memory.md`

## Work Log

### 2026-12-28T21:37:58.483Z - Decided by Robbie on 2026-12-28 in the question dialog: capture and memory. The rules are also tried on the decoded text of a Codex call's arguments, and a match found there is masked at the same place in the stored line, so only the matched bytes change; memory then gets it too. It covers the nested texts clued knows, not JSON quoted inside a shell command. Not chosen: memory only (the stored line and what session report and get_activities show from it would keep the text), and leaving it with the sentence in the guide. It starts when 0369-iz4 is merged, because both change the masking walk in session/redact.

### 2026-12-28T22:00:01.373Z - Started on 2026-12-28 on Robbie's word (start 0372 and 0373 once pull request 229 merges), with an Opus agent in its own worktree, branch fix/0372-rules-in-nested-text, on main with 0369-iz4 in it. 0373-xli runs beside it in the same package; each agent keeps its change local and the second to merge is rebased.

### 2026-12-28T22:33:14.743Z - Built by an Opus agent and reviewed by the lead; one commit, 5818e02c on main at v1.2.105, pull request 230. Reproduced first with failing tests: with masking at capture on, a text that a pattern with a quote, with a line break and with \s over a line break matches inside a Codex call's arguments was clear in the stored line, its original text, the neutral record, the search text and the activity; with it off it was in memory's prompts and stored texts. Fix, in session/redact (nested.go): a string that is a JSON object under the key arguments, input or output, or an item or the text of an item of a list there, is also read by the decoded text of each string in it that has an escape; a match is masked at its place in the stored string, whole escapes at a time, no other byte changes and the string stays valid JSON. What the rules find in the written form is masked as before, and the two are joined. The rules run on each decoded string on its own, so no decoded match crosses from one string into the next. Memory needed no change of its own, because it masks the whole line by the same places (0371-ooq). The lead's own cases beside the agent's: a quote, a unicode escape of a letter, an argument list, a match that ends in a surrogate pair, leading blanks, a key with a quote; all masked, valid JSON, and masking again changes nothing. Not covered and said in the guide: a script for the tool exec, JSON quoted inside a shell command or a decoded string, arguments that are not valid JSON, a match from one string into the next, ^ or $ against a string without an escape. Cost for arguments of 1 MiB: with escapes 6.5 ms before and 32 ms after with the built-in rules, 96 ms and 218 ms with three patterns; without escapes unchanged. No exported name changes. Checks: lint for Linux and Windows, go test ./session/... ./agenthook/... ./planreview, the docs tests; the race run and the MongoDB store suite on the agent's tree.

### 2026-12-28T22:40:24.970Z - Merged as a2d65689 (pull request 230) on 2026-12-28 after all 19 checks passed, under Robbie's standing word that a pull request which passes its checks may be merged. Criterion 1: go test -race ./session/... passed in CI and on the agent's tree. Criterion 2: session/redact/nested_test.go and nested_store_test.go show it at capture (the stored line, its original text, the neutral record, the search text, the activity) and session/memory/cut_secret_test.go in memory; docs/session-capture.md has the section What a pattern sees. The agent on 0373-xli was told to rebase onto this commit and to make its union hold on the nested path too. Clued Cloud does not build against this commit yet.

### 2026-12-29T01:26:31.988Z - The release run of the merge (workflow Mind palace on a2d65689) failed on 2026-12-28 at 22:45 UTC in the job test (1): TestAClaudeCodeSessionThatWasInAnExcludedFolder/gate_true in session/daemon, no trace is sent. The release job was skipped, so no version was published. The lead saw it on 2026-12-29 at 01:22 UTC, when Robbie asked. The merge changed nothing in session/daemon, the same tree had passed the pull request's checks, and on a checkout of the commit the test passed 550 times with the race detector. The failed job was started again at 01:30 UTC. The test has its own story.

### 2026-12-29T01:33:50.216Z - Released in clued v1.2.106 on 2026-12-29 at 01:33 UTC: the failed job passed when it ran again (started at about 01:25 UTC, not at 01:30 as the entry above says), and the release job followed. The flaky test is story 0374-3qt.

### 2026-12-29T03:00:27.556Z - Clued Cloud: its pull request 66 raises the pin to 6f003edf, which holds this story, with a test that fails on the old pin (a workspace's pattern with a quote did not find its text in the arguments of a Codex call).

### 2026-12-29T03:13:21.212Z - Clued Cloud v0.2.46 holds this change (its pull request 66, merged on 2026-12-29 after its four checks passed): released at 03:10 UTC and seen running at 03:12 UTC with one pod ready and no restart.
