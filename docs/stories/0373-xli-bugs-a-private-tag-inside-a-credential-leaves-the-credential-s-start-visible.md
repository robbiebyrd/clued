---
id: 0373-xli
title: A private tag inside a credential leaves the credential's start visible
purpose: 'A credential is masked whole also when a private tag is written inside it: what the rules know and what a span hides are both masked.'
type: bugs
status: complete
priority: "2"
effort: M
created: "2026-12-28T21:52:21.385Z"
updated: "2026-12-29T03:13:20.565Z"
started: "2026-12-28T22:00:03.703Z"
completed: "2026-12-29T02:54:23.079Z"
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
      - mind-palace/session/redact/tag.go
      - mind-palace/session/redact/carry.go
      - docs/session-capture.md
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
---

# A private tag inside a credential leaves the credential's start visible

## Problem Statement

Masking cuts the private spans of a text first and runs the credential rules on what is left. A tag written inside a credential splits it: of `https://me:pa<private>ss@host/` the span hides `ss@host/` and the rule for a login no longer knows `me:pa`, which stays in clear; a private key with a tag after a few of its characters shows those characters. A literal tag has always done this. Since 0369-iz4 a tag written with escapes does too, where before that change such a text was masked whole by its rule. Reported on 2026-12-28 by the agent that built 0369-iz4. Robbie decided the same day to merge 0369-iz4 with it and to fix the order for both spellings next.

**Impact:** Text that the built-in rules or a user's pattern would mask can stay in clear when a private tag, in any spelling, stands inside it.

## Steps

### 1: Reproduce

Failing tests in `session/redact`: a login, an API key, a JWT, a private key and a text that a user pattern matches, each with a literal and with an escaped tag inside, open and closed; in a plain string, in a place with its own rule (an edit's lines, a patch, a script) and in the original text of a line.

### 2: Fix

Decided by Robbie on 2026-12-28: the rules also run on the text as it was before the spans were cut, and what they match there is masked together with what the spans hide (the union), so nothing that either hides today shows. Not the other order alone: rules first can swallow an opening tag and leave the text up to its closing tag in clear. Work out what the masked text looks like where a rule's match and a span overlap, that masking twice changes nothing, and what it costs for a text without a tag (nothing more) and with one (the rules run twice).

### 3: Docs

`docs/session-capture.md` and PROTOCOL.md in the same commit, where they describe the order.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./session/...`
- [x] VERIFY: A test shows that no part of a credential with a private tag inside it, literal or escaped, is stored in clear, and that everything a span hid before is still hidden

## Files

- `mind-palace/session/redact/redact.go`
- `mind-palace/session/redact/tag.go`
- `mind-palace/session/redact/carry.go`
- `docs/session-capture.md`

## Work Log

### 2026-12-28T22:00:04.475Z - Decided by Robbie on 2026-12-28 in the question dialog, with the merge of 0369-iz4: the order is fixed for both spellings of the tag. Started the same day on his word, with an Opus agent in its own worktree, branch fix/0373-credential-with-a-tag, on main with 0369-iz4 in it. 0372-7u2 runs beside it.

### 2026-12-29T02:31:06.285Z - Built by an Opus agent and reviewed by the lead on 2026-12-29; one commit, b0b359f5 on main at v1.2.106 (rebased by the agent over 0372-7u2), pull request 231. Reproduced first with failing tests: a login, an API key, a JWT, a private key and a text that a user pattern matches, each with a literal and with an escaped tag inside, showed their start; memory showed it too (200 leaks in the new test of session notes, roll-ups, digests and titles on main). Fix, in session/redact (tagged.go): a string without a tag is read once, as before; one with a tag is read three ways (with [PRIVATE] in the place of its spans, exactly as before; without its tags but with what they hold; as it is), and what one of them or a span hides is masked. A span within a match gets the mark of the rule, a match within a span that of the span, two that overlap in part both marks. In a patch or a diff an added match is masked line by line, in the arguments of a Codex call string by string, so both keep their form. The original text, links and the search text follow. Memory, the session notes and the digests drop spans and mask in one step (Redactor.Public, Redactor.PublicText, the two new exported names). Decided by the agent and accepted by the lead, because it only hides more: a closing tag with no opening tag before it, inside a credential, no longer keeps the credential in clear; the guide says so now. Not covered: a text that is no part of the credential between tags inside it, and a credential split over two strings of a list. The lead's own check beside the package's randomized test: the same 30,000 random texts with credentials and tags masked on main and on the branch at eight kinds of place and as memory reads them; in none of 480,000 comparisons does the branch show a token that main hides, and masking again changes the result less often than on main. Cost: nothing more without a tag; with one the rules read up to three times (1 MiB with ten tags 22 to 84 ms, before 5.5 to 47 ms); the package's tests take about 40 percent longer. Checks: lint for Linux and Windows, go test ./session/... ./agenthook/... ./planreview, the memory and digest tests of ./cli, the docs tests; the race run and the MongoDB store suite on the agent's tree.

### 2026-12-29T02:54:20.947Z - Merged as 6f003edf (pull request 231) on 2026-12-29 after all 19 checks passed, under Robbie's standing word that a pull request which passes its checks may be merged. The first run of the checks had two that were red: CodeQL (go/unsafe-quoting in tagged.go, where the mark of a bare JSON value was put between quotes by hand; no rule of today has a name with a quote, but the lead changed it to the package's own JSON string function and added a test that fails with the old line) and image (a network error at the registry, passed on the next run). Criterion 1: go test -race ./session/... passed in CI and on the agent's tree. Criterion 2: session/redact/tagged_test.go and session/memory/split_secret_test.go.

### 2026-12-29T03:00:26.349Z - Released in clued v1.2.107 on 2026-12-29 at 02:58 UTC; the lead watched the release run to its end. Clued Cloud: its pull request 66 raises the pin to this commit, with a test of the masking store and one of the hosted jobs that fail on the old pin (the prompt of a hosted summary held the start of a login whose password had a tag in it).

### 2026-12-29T03:13:20.565Z - Clued Cloud v0.2.46 holds this change (its pull request 66, merged on 2026-12-29 after its four checks passed): released at 03:10 UTC and seen running at 03:12 UTC with one pod ready and no restart.
