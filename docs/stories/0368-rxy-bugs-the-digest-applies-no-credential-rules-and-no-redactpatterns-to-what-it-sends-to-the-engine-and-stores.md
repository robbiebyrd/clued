---
id: 0368-rxy
title: The digest applies no credential rules and no redactPatterns to what it sends to the engine and stores
purpose: 'The digest keeps the promise of the memory guide: the built-in rules and the user''s patterns apply to its prompt and to what it stores, whether or not capture masks.'
type: bugs
status: complete
priority: "2"
effort: S
created: "2026-12-28T19:43:43.680Z"
updated: "2026-12-28T21:05:08.733Z"
started: "2026-12-28T20:06:57.114Z"
completed: "2026-12-28T20:31:23.324Z"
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
      - mind-palace/session/digest/digest.go
      - mind-palace/session/digest/report.go
      - mind-palace/session/summary/summary.go
      - docs/memory.md
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
---

# The digest applies no credential rules and no redactPatterns to what it sends to the engine and stores

## Problem Statement

`docs/memory.md`, "Privacy", promises that the built-in redaction rules (API keys, AWS keys, JWTs, GitHub and Slack tokens, private keys, the login in an address) and the user's `redactPatterns` always apply to memory, to the prompt and to the note, whether or not `redactAtCapture` is on. The session notes do that (`redactor()` in `mind-palace/session/summary/summary.go` and `session/memory/memory.go`). `mind-palace/session/digest` has no redactor: with capture masking off, a key that stands in a session's prompt, reply or command is part of the report that the digest sends to its engine (`claude -p` or the configured one) and can be part of the digest that is stored. Found on 2026-12-28 by the agent that built 0367-39o, by reading the code; not reproduced.

**Impact:** A user without `redactAtCapture` can have a credential sent to the engine that writes the daily digest, and stored in the digest, against what the guide says.

## Steps

### 1: Reproduce

With `redactAtCapture` off and a fake engine: a session with a made-up API key and a text that a `redactPatterns` rule matches, in a prompt, a reply, a command and a title. Show what the digest's prompt (day and range) and the stored digest hold.

### 2: Fix

The digest masks by the same rules and in the same places as the session notes do: the report in the prompt, titles, stored day digests that go into a range prompt, and the engine's answer before it is stored. One way to get the redactor, shared with the notes; no second list of rules.

### 3: Docs

`docs/memory.md` and PROTOCOL.md name the digest where they say what is masked, if they do not already.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./session/...`
- [x] VERIFY: A test with `redactAtCapture` off shows that neither a made-up key nor a text that a user pattern matches is in the digest's prompt or in the stored digest

## Files

- `mind-palace/session/digest/digest.go`
- `mind-palace/session/digest/report.go`
- `mind-palace/session/summary/summary.go`
- `docs/memory.md`

## Work Log

### 2026-12-28T20:06:58.816Z - Started on 2026-12-28 by the lead, with an Opus agent in its own worktree, branch fix/0368-digest-credential-rules, on main at 6f341948.

### 2026-12-28T20:22:09.547Z - Built by an Opus agent and reviewed by the lead; one commit, 0dd88dee after a rebase onto main, pull request 226. Reproduced first with redactAtCapture off, a fake engine and a made-up key (session/digest/masking_test.go, failing before): the story was right, and besides it the project path, the repository name and a sub-agent's answer were shown, and a text across the report's cut at 120 characters showed its first part. The fix: digest.Service.Redact (nil means the built-in rules), masking before the report cuts a text, stored day digests masked when they go into the prompt of a range, the engine's answer masked before it is stored; redact.OrBuiltin is the one way the notes, the roll-ups and the digest get their redactor, and in cli one helper builds it from the config. session report shows the texts as captured, on purpose. For Clued Cloud: it must set Redact to the account's redactor to get the account's patterns; with nothing set the built-in rules apply. Found by the agent and named by the automated security review of the commit: a secret that the 300-character cut of a stored activity splits is not known by its rule, in the notes as before and in the digest; that is its own story. Checks: lint for Linux and Windows, go test -race -count=1 ./session/... ./cli, the docs tests, the MongoDB store suite.

### 2026-12-28T20:31:22.341Z - Merged as e3e8c83d (pull request 226) on 2026-12-28 after all 19 checks passed, by the lead under Robbie's standing go-ahead for pull requests that pass their checks. Criterion 1: go test -race -count=1 ./session/... passed on the final tree and in CI. Criterion 2: session/digest/masking_test.go and TestSessionDigestMasksWithTheConfiguredPatterns show a made-up key and a match of a user pattern masked in the prompt of a day, the prompt of a range and the stored digest. Follow-up: 0371-ooq (a secret that the 300-character cut of an activity splits). Clued Cloud: its jobs must set Redact to get an account's patterns; that goes with the next raise of its pin.

### 2026-12-28T20:37:41.974Z - Released in clued v1.2.102 on 2026-12-28.

### 2026-12-28T20:51:42.619Z - Clued Cloud: its pull request 64, merged on 2026-12-28 after its four checks passed, sets one redactor on the memory, summary and digest services of the hosted jobs: the built-in rules and the patterns of the account's workspace policies (an account has no patterns of its own there), whether or not its capture masks. An account whose settings cannot be read is left for the next run. Its pin moves to e9390525, which holds this story and 0370-58f. A test of the cloud fails without the change: a text that a workspace pattern matches is in the hosted engine's prompt.

### 2026-12-28T21:05:08.733Z - Clued Cloud v0.2.44 holds this change and the account's patterns on the hosted jobs: released on 2026-12-28 at 20:57 UTC and seen running in the cluster at 21:00 UTC with one pod ready and no restart.
