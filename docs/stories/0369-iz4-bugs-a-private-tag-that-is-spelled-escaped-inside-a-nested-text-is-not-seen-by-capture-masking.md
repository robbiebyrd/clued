---
id: 0369-iz4
title: A private tag that is spelled escaped inside a nested text is not seen by capture masking
purpose: Text of a private span is masked also when the tag reaches clued escaped inside a string that itself holds JSON or code.
type: bugs
status: complete
priority: "3"
effort: M
created: "2026-12-28T19:43:44.303Z"
updated: "2026-12-28T22:17:57.803Z"
started: "2026-12-28T20:07:00.119Z"
completed: "2026-12-28T21:59:58.103Z"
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
      - mind-palace/session/redact/text.go
      - mind-palace/session/linestore/linestore.go
      - docs/session-capture.md
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
---

# A private tag that is spelled escaped inside a nested text is not seen by capture masking

## Problem Statement

Capture masking looks for the literal `<private>` in the strings of a record. Some strings hold a text of their own with its own escapes: the `arguments` of a Codex function call are JSON in a string, and a script for Codex's tool `exec` is JavaScript. Such a text can spell the tag as `\u003cprivate\u003e` (some JSON encoders escape `<` and `>` by default, and a model can write any valid escape). The string of the record then holds no opening tag, so nothing is masked; but what clued decodes from that string afterwards holds the tag and the private text: the neutral record beside a line is made from the stored line (`linestore` sits inside the redaction) and decodes the arguments, and the activity labels are taken from it. Named on 2026-12-28 by the agent that built 0367-39o and by the automated security review of its commit; read from the code, not reproduced, and no recording of the pinned Codex holds an escaped tag. Since 0367-39o memory leaves such an activity out; capture is unchanged.

**Impact:** With `redactAtCapture` on, text between private tags could be stored in clear in the transcript line and in what is derived from it, when the tag arrives escaped inside a nested text.

## Steps

### 1: Reproduce

Failing tests with a Codex function call whose `arguments` spell the tag escaped, and with an `exec` script that does: the stored line, its original text, the neutral record and the activity. Find out from the recordings and from Codex's and Claude Code's encoders whether the escaped form occurs in practice, and which other strings of a record hold a nested text.

### 2: Decide

The ways: (a) the escaped spellings of the tag count as the tag in every string (a second search per string, and where a span begins is then the escaped spelling's place); (b) the known nested texts are decoded, masked and written back, which changes bytes of the original line; (c) what is derived from a decoded text is masked again where it is made; (d) leave it and say so in the guide. They can be combined.

### 3: Build

In `session/redact`; the guide and PROTOCOL.md follow.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./session/...`
- [x] VERIFY: A test shows that text between private tags that are spelled escaped inside a Codex function call's arguments is in no stored form of the line

## Files

- `mind-palace/session/redact/redact.go`
- `mind-palace/session/redact/text.go`
- `mind-palace/session/linestore/linestore.go`
- `docs/session-capture.md`

## Work Log

### 2026-12-28T19:50:10.441Z - Decided by Robbie on 2026-12-28 in the question dialog: the escaped spelling counts. Wherever a string is masked, the escaped spellings of the tag are read as the tag, so the span is masked without decoding anything, at one search per string. Not chosen: leaving it with a sentence in the guide, and decoding the known nested texts, which changes bytes of the stored original line. It starts when 0367-39o is merged, because both change session/redact.

### 2026-12-28T20:07:01.143Z - Started on 2026-12-28 by the lead, with an Opus agent in its own worktree, branch fix/0369-escaped-private-tag, on main at 6f341948. Memory's side of this is done in 0367-39o (redact.SpellsPrivate knows the escaped spellings).

### 2026-12-28T21:52:23.710Z - Built by an Opus agent and reviewed by the lead; one commit, 7c4ec1e5 on main after the agent's rebase over 0368, 0370 and 0371, pull request 229. Reproduced with nine synthetic cases (session/redact/escaped_test.go; no recording holds an escaped tag): the stored line, its original text, the neutral record and the activity held the private text in clear before and hold [PRIVATE] after. One search (session/redact/tag.go) serves every place a tag is looked for; the signs of a tag count literal or written as \u003c, \u{3c}, \x3c, \74, \074 (and the same for the greater-than sign and the slash, with \/), with any number of backslashes, each sign in its own way; the word must be in plain small letters. Kept hidden by the agent, against the first brief and right by the rule that the fix may only hide more: an escaped closing tag does not end a span that a literal opening tag began. Memory keeps the public text around an escaped span now; its check of the decoded record stays as a safety net. Added by the lead in the same commit: a private note drops its tags in any spelling and keeps what they hold (it became [PRIVATE] otherwise), with a test seen failing first; and the four expected values of memory's tests that follow from the change. Put to Robbie on 2026-12-28 in the question dialog, because one input is less hidden than before: spans are masked before the credential rules run, so an escaped tag inside a credential now leaves the credential's start visible, as a literal one always did. His answer: merge, and fix the order for both spellings next; that is its own story. Cost, median of five runs over 16 MiB: masking 223/790/83 ms before, 218/768/94 ms after; a value without private text 12.2 ms before, 14.4 ms after. Checks: lint for Linux and Windows, go test ./session/... ./agenthook/... ./planreview, the docs tests, the MongoDB store suite (the agent's run).

### 2026-12-28T21:59:57.136Z - Merged as 8997312d (pull request 229) on 2026-12-28 after all 19 checks passed, on Robbie's word (you can merge 229 after it successfully completes checks). Criterion 1: go test -race ./session/... passed in CI and, with the two memory tests the lead then patched, on the agent's tree. Criterion 2: session/redact/escaped_test.go shows text between escaped tags inside a Codex call's arguments in no stored form of the line. Follow-ups, both started the same day: 0373-xli (a tag inside a credential) and 0372-7u2 (a pattern inside a nested text). Clued Cloud does not build against this commit yet.

### 2026-12-28T22:10:00.800Z - Released in clued v1.2.105 on 2026-12-28. Clued Cloud: its pull request 65 raises the pin to this commit, merged the same day after its four checks passed, with a test that fails on the old pin (a workspace that masks at capture stored what an escaped span held).

### 2026-12-28T22:17:57.803Z - Clued Cloud v0.2.45 holds this change: released on 2026-12-28 at 22:15 UTC and seen running in the cluster at 22:17 UTC with one pod ready and no restart.
