---
id: 0371-ooq
title: A secret that the 300-character cut of an activity splits is not masked in the notes and the digest
purpose: Memory masks a line's secrets before a text is cut from it, so a key or token that the cut of an activity splits reaches no engine and no stored note or digest.
type: bugs
status: complete
priority: "2"
effort: M
created: "2026-12-28T20:22:05.482Z"
updated: "2026-12-28T22:17:58.169Z"
started: "2026-12-28T20:38:58.677Z"
completed: "2026-12-28T21:11:50.353Z"
tags:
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
      - mind-palace/session/query/activities.go
      - mind-palace/session/enrichers/hide_private.go
      - mind-palace/session/summary/summary.go
      - mind-palace/session/digest/digest.go
      - mind-palace/session/redact/redact.go
      - docs/memory.md
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
---

# A secret that the 300-character cut of an activity splits is not masked in the notes and the digest

## Problem Statement

`docs/memory.md`, "Privacy", promises that the built-in redaction rules and `redactPatterns` always apply to the prompt and the stored text of the notes, the roll-ups and the digests. Memory takes its texts from the stored activities, which keep the first 300 characters of a text of the unmasked line (with `redactAtCapture` off). The rules run on that cut text. A secret that the cut splits is not known by its rule: a PEM private key loses its `END` line, a token across character 300 loses its end, and the first part is shown, up to about 300 characters in a note and 120 in the digest's report. Confirmed on 2026-12-28 by the agent that built 0368-rxy with a throwaway test on the prompts of the notes and of the digest, and named by the automated security review of that commit. It was so before 0368-rxy for the notes. Since 0367-39o memory already reads each whole line once, to leave out private spans (`query.ActivitiesArgs.WithoutPrivate`, `enrichers.HidePrivate`).

**Impact:** With `redactAtCapture` off, the start of a long or badly placed secret can be sent to the engine that writes a note or a digest and be stored in it, against what the guide says.

## Steps

### 1: Reproduce

Failing tests that go through the real activity-kind and tool-result-detail enrichers, with `redactAtCapture` off and a fake engine: a made-up PEM private key longer than 300 characters in a command, a made-up token that lies across character 300 of a task result, and a text that a `redactPatterns` rule matches across the cut. Assert on the prompts of the note, the roll-ups and the digest, and on what is stored.

### 2: Fix

Where memory reads the whole line (the path of 0367-39o), the line is masked by the redactor of the notes before the activity is made again, so the cut comes after the masking. One read of the line serves both. As defence in depth, decide and say: a `-----BEGIN … PRIVATE KEY-----` without its end is masked to the end of the text; a cut text that ends in the middle of what looks like a token. `session report` and `get_activities` keep showing what was captured. Measure the cost of masking each line of up to 500 activities.

### 3: Docs

`docs/memory.md` and PROTOCOL.md say what is masked when, in the same commit.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./session/... ./cli`
- [x] VERIFY: A test with `redactAtCapture` off shows that no part of a private key longer than 300 characters and of a token across the cut reaches the prompt or the stored text of a note or a digest

## Files

- `mind-palace/session/query/activities.go`
- `mind-palace/session/enrichers/hide_private.go`
- `mind-palace/session/summary/summary.go`
- `mind-palace/session/digest/digest.go`
- `mind-palace/session/redact/redact.go`
- `docs/memory.md`

## Work Log

### 2026-12-28T20:39:01.165Z - Started on 2026-12-28 by the lead without a new question to Robbie: it is a gap against what the guide already promises, and the fix only hides more. The Opus agent that built 0368-rxy and confirmed the gap continues in its own worktree, branch fix/0371-mask-before-the-cut, on main at e9390525. The cost of masking each whole line is the open point; the agent measures it and reports before anything is decided against the promise.

### 2026-12-28T20:57:51.442Z - Built by the Opus agent of 0368-rxy and reviewed by the lead; one commit, f4e088e9 after a rebase onto main and one sentence of the lead in the guide, pull request 228. Reproduced through the real enrichers with redactAtCapture off and a fake engine (session/memory/cut_secret_test.go): a private key longer than the cut, a token across character 300 of a task result or a reply, a match of a user pattern across the cut, a pattern over two lines where memory keeps the first, and a pattern over a folder and a file name where memory keeps the name; all reached a prompt before and none after. A second test shows a note's prompt equal to that of the same session captured with redactAtCapture on. The fix: where memory reads a whole line (0367-39o) the line is masked with the redactor of the notes before the activity is made again (enrichers.HidePrivate takes it, query.ActivitiesArgs.Redact carries it). Masking only where a text was cut would have been incomplete: the last two cases leak without any cut. A new built-in rule masks a private key without its END line, the BEGIN line and the key text after it, with 20 key characters in a row needed; not to the end of the text, because programs and guides often name the BEGIN line alone and capture would lose the rest for good. Cost for one prompt over 500 activities in the in-memory store: lines of 4 KiB 13 ms before, 30 to 37 ms with the built-in rules, about 0.3 s with three slow user patterns; lines of 200 KiB 54 ms before, about 0.5 s, about 18 s. Accepted by the lead: the memory run is detached from the hooks and an engine call follows; the worst case is the user's own patterns over a session of 100 MB. Named by the automated security review of the commit: the rules see a text as the record holds it, so a pattern with a quote or a line break misses its text inside the arguments of a Codex call; capture has the same limit; the guide says it now and it is its own story. Checks: lint for Linux and Windows, go test -race -count=1 ./session/... ./cli, the docs tests, the MongoDB store suite.

### 2026-12-28T21:05:09.874Z - The automated security review of the commit found a gap in the new rule for a key without its end: it did not follow a key on the removed lines of a diff (a minus before each line), on lines marked with a less-than sign, or one whose line breaks are written with two backslashes. Fixed by the lead in the same commit (now 05d883f0): the breaks of a key also take a minus and a less-than sign and any number of backslashes before n, r or t; three new cases in TestPrivateKeyWithoutItsEnd fail with the old rule and pass with the new one.

### 2026-12-28T21:11:49.474Z - Merged as 1f2982fd (pull request 228) on 2026-12-28 after all 19 checks passed on the final commit, by the lead under Robbie's standing go-ahead for pull requests that pass their checks. Criterion 1: go test -race -count=1 ./session/... ./cli passed on the agent's final tree and in CI. Criterion 2: session/memory/cut_secret_test.go shows that no part of a private key longer than 300 characters and of a token across the cut reaches a prompt or a stored text of a note, a roll-up or a digest. Follow-up: 0372-7u2 (a pattern written for plain text inside a nested text). Clued Cloud does not build against this commit yet; its pin is raised with 0369-iz4.

### 2026-12-28T21:20:36.919Z - Released in clued v1.2.104 on 2026-12-28.

### 2026-12-28T22:10:02.947Z - Clued Cloud: its pull request 65 raises the pin to 8997312d, which holds this story, merged on 2026-12-28 after its four checks passed, with a test that fails on the old pin (the start of a private key that was cut is in the hosted engine's prompt).

### 2026-12-28T22:17:58.168Z - Clued Cloud v0.2.45 holds this change: released on 2026-12-28 at 22:15 UTC and seen running in the cluster at 22:17 UTC with one pod ready and no restart.
