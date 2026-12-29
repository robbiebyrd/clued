---
id: 0367-39o
title: With redactAtCapture off, a session note's prompt can hold a line of an edit that is inside a private span
purpose: What memory sends to an engine or stores holds no text of a private span, also for an edit, whether or not capture masks.
type: bugs
status: complete
priority: "3"
effort: M
created: "2026-12-28T19:25:10.599Z"
updated: "2026-12-28T20:37:49.822Z"
started: "2026-12-28T19:25:35.401Z"
completed: "2026-12-28T20:06:56.558Z"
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
      - mind-palace/session/summary/summary.go
      - mind-palace/session/memory/private.go
      - mind-palace/session/redact/carry.go
      - docs/memory.md
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
---

# With redactAtCapture off, a session note's prompt can hold a line of an edit that is inside a private span

## Problem Statement

`docs/memory.md`, "Privacy", promises: private spans are dropped from everything before it reaches an engine or the store, whether or not `redactAtCapture` is on. Memory removes them with `redact.StripPrivate` over each text that it takes from a session (`clean` in `mind-palace/session/summary/summary.go`, `memory.go`), read as one text. Capture masking learned on 2026-12-28 to read an edit as an edit (0354, 0358-wvt, 0364-xzc, 0365-58g): removed and added lines apart, and in a script for Codex's tool `exec` a span never ends. Memory did not: with `redactAtCapture` off the stored records are unmasked, and a text that memory takes from an edit (for example the activity label of an `exec` call, up to 300 characters of the script) is read as one text, so a removed line with `</private>` ends the span and an added line after it can reach the prompt of a session note. Found on 2026-12-28 by the agent that built 0365-58g, by reading the code; not reproduced.

**Impact:** A user who relies on `<private>` without `redactAtCapture` can have text of a private span sent to the engine that writes session notes, and stored in a note.

## Steps

### 1: Reproduce

With `redactAtCapture` off: a session with an edit whose recorded form holds a context line that opens a span, a removed line with the closing tag and added lines, for each recorded form (Claude Code's `structuredPatch` and tool input, Codex's `unified_diff`, patch and `exec` script). Show which texts memory takes from each (activity labels, excerpts, the summary's and the digest's inputs) and which of them hold the added lines.

### 2: Fix

Memory reads a record by the same places as capture masking does (`redact.Place` is exported for the link scanner), private spans only, before it takes any text from it; no second implementation of where a span runs. With `redactAtCapture` on nothing changes.

### 3: Docs

`docs/memory.md` and PROTOCOL.md where they describe what memory drops; say what is still not covered, as the capture guide does.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./session/...`
- [x] VERIFY: A test with `redactAtCapture` off shows that no added line inside a private span of an edit reaches the prompt or the note, for each recorded form of an edit

## Files

- `mind-palace/session/summary/summary.go`
- `mind-palace/session/memory/private.go`
- `mind-palace/session/redact/carry.go`
- `docs/memory.md`

## Work Log

### 2026-12-28T19:25:37.023Z - Started on 2026-12-28 by the lead without a new question: the guide already promises that private spans are dropped before anything reaches an engine or the store, so the fix keeps a promise and changes none. An Opus agent first reproduces it for each recorded form of an edit with redactAtCapture off, then has memory read a record by the places that capture masking uses. It builds on the commit of 0365-58g.

### 2026-12-28T19:43:48.597Z - Built by an Opus agent and reviewed by the lead; one commit, 730708df after a rebase onto main. Reproduced first, with redactAtCapture off and fake engines (TestNoPrivateLineOfAnEditReachesMemory, run on the old and the new code): the leak is real and wider than the story said. Memory does not read records: it reads the stored activity labels and result details, up to 300 characters cut from the unmasked line, where the place in the record is lost. Leaked before: a script for Codex's tool exec (notes and digest; a failed one also in the note made without an engine), the message of a commit inside a span of a command, a file name after an open span, and in the digest any span in a prompt, a reply or a command, because the digest stripped nothing; also a session's title. Did not leak: edits proper (Claude Code's Edit, Write, MultiEdit and structuredPatch, Codex's unified_diff and apply_patch), because memory takes only file names and line counts from them. The fix: redact.WithoutPrivate reads a record by the places of capture masking and leaves nothing where a span was; enrichers.HidePrivate makes an activity again from the line without its spans; query.Activities takes WithoutPrivate (no tool can set it) and then reads the whole lines, newest first, a hundred at a time; the notes and the digest use it and clean titles, stored day digests and the engine's answer. Cost: a record without a tag is returned after one search; each prompt that is built now reads the whole lines of up to 500 activities from the store, which was not measured on a real transcript or over the network. Judgement calls of the agent: session report and get_activities still show what was captured; an unclosed span in a Codex function call now loses the whole command. Two findings of the agent are their own stories or questions: the digest applies no credential rules, and notes and digests written before this change keep what leaked. Sent back by the lead, on the automated security review of the commit: when an opening tag shows only after a nested text is decoded (spelled escaped inside JSON in a string or inside a script), memory leaves the derived texts of that activity out.

### 2026-12-28T19:50:07.095Z - Decided by Robbie on 2026-12-28 in the question dialog: notes, roll-ups and digests written before this change are left as they are; the guide says so and says how to remove one (session memory forget by id or by a regex over its text). Not chosen: a command that makes them again. The sentence goes into the same commit.

### 2026-12-28T20:03:29.447Z - The two additions are in, one commit, 0b0f65e2 after a rebase onto main, pull request 225. Escaped tags: the lead's rule (blank the texts when a tag still shows in them) alone missed two cases the agent's tests found, a tag around a whole commit command (the text taken out holds no tag) and a script that nothing decodes; so the decoded record is checked too and the escaped spellings are matched (redact.SpellsPrivate). Blanked then: detail, files and author, and of the result its summary, file path, description and keys; kept: kind, tool, ids and how the call ended. A prompt, reply or thought that only mentions the escaped spelling keeps its words, because nothing decodes it. The guide says what older versions could leave in a note, roll-up or digest and how to remove a note or roll-up. New finding of the agent: no command removes a digest, and a forced digest is stored beside the old one. Decided by Robbie on 2026-12-28 in the question dialog: forget reaches digests and a forced digest replaces the old one; that is its own story. Checks on the final tree: lint for Linux and Windows, go test -race -count=1 ./session/... (47 packages) and ./cli, the docs tests, the MongoDB store suite.

### 2026-12-28T20:06:54.569Z - Merged as 6f341948 (pull request 225) on 2026-12-28 after all 19 checks passed, by the lead under Robbie's standing go-ahead for pull requests that pass their checks. Criterion 1: go test -race -count=1 ./session/... passed on the final tree (47 packages) and in CI. Criterion 2: TestNoPrivateLineOfAnEditReachesMemory has a subtest for each recorded form of an edit and for the texts that did leak, run on the old and the new code. Follow-ups, each its own story: 0368-rxy (the digest applies no credential rules), 0369-iz4 (capture masking does not see an escaped tag), 0370-58f (forget reaches digests). Clued Cloud does not build against this commit yet; its pin is raised when the follow-ups are merged.

### 2026-12-28T20:22:06.320Z - Released in clued v1.2.101 on 2026-12-28. Clued Cloud: its pin is raised to this commit in its pull request 63, with a test that fails on the old pin (the hosted engine's prompt holds text of a private span) and passes on the new one.

### 2026-12-28T20:37:49.822Z - Clued Cloud v0.2.43 holds this change (its pull request 63, pin at 6f341948): released on 2026-12-28 at 20:30 UTC and seen running in the cluster at 20:31 UTC with one pod ready and no restart.
