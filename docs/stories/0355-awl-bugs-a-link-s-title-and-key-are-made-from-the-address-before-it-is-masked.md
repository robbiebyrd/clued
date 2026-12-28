---
id: 0355-awl
title: A link's title and key are made from the address before it is masked
purpose: What a masking rule hides in an address is hidden in the link made from it too.
type: bugs
status: complete
priority: "3"
effort: M
created: "2026-12-28T16:49:42.878Z"
updated: "2026-12-28T17:54:19.300Z"
started: "2026-12-28T16:59:42.758Z"
completed: "2026-12-28T17:45:45.356Z"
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
      - mind-palace/session/links/links.go
      - mind-palace/session/links/scan.go
      - mind-palace/session/redact/store.go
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

# A link's title and key are made from the address before it is masked

## Problem Statement

A link of a session is made from an address or a ticket key that a command, a prompt or a tool result names. Masking then reads each field of the link alone. Found while 0353-4bq was built, on 2026-12-28, with a throwaway test and by reading the code: (1) the title is taken from the address with `-`, `_` and `+` turned into spaces, so a rule no longer matches it: for `https://linear.app/acme/issue/ENG-42/sk-abcdefghijklmnopqrstuvwxyz` the address is masked and the title is stored as `sk abcdefghijklmnopqrstuvwxyz`; (2) a user pattern that needs the text around a match, such as `project HID-\d+`, masks the command and not the link `HID-12`; (3) the key of a link is a hash without a salt of the unmasked name, so a masked ticket key could be guessed from it.

**Impact:** A part of an address or a ticket key that a rule masks in the transcript can be stored in clear in the session's links.

## Steps

### 1: Reproduce

Failing tests for the three cases.

### 2: Decide

Whether a link is made from the masked text, so that what a rule hides makes no link at all, or made first and then masked with its title and key derived from the masked fields. The first is simpler and loses links whose address holds something a rule masks.

### 3: Build

In `session/links` and where the store masks a session's links. Links that are already stored are not changed; say so.

### 4: Guide and protocol

Where links come from and what masking does with them.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./session/...`
- [x] VERIFY: A test shows that no field of a stored link holds text that a masking rule hides in the address or the command it came from

## Files

- `mind-palace/session/links/links.go`
- `mind-palace/session/links/scan.go`
- `mind-palace/session/redact/store.go`

## Work Log

### 2026-12-28T16:59:45.493Z - Step 2, decided by Robbie on 2026-12-28 in the question dialog: the link is made first, and its title and key are then derived from the masked fields. The lead's reading for the build: with masking on, nothing that a rule hides in the text a link came from may be readable in any field of the stored link; a rule that needs the text around a match is honoured by masking the source text and looking at the place the link was read from; a link of which nothing is left is not stored. An Opus agent builds it on branch fix/0355-links-masked-parts, on top of the commits of 0346-4b9 and 0353-4bq.

### 2026-12-28T17:33:48.002Z - Built by an Opus agent in two rounds and reviewed by the lead; commit a70a85f2 on main, pull request 215. The link is made first and its title and key are then derived from the masked fields. The scanner has the redactor: Redactor.Hidden says which places of the source text masking hides, so a rule that needs the text around a match is honoured; when it touches the place a link was read from, the link is made again from what is left, and dropped when its name is gone. For the story's examples: the Linear address is stored as ENG-42 with the masked address and no title; with the pattern project HID-\d+ no link is stored for HID-12; a link whose name is hidden has no key. Keys of links with nothing hidden do not change. Second round, after 0354-he4 merged and an automated security review of the first commit: the scanner reads private spans as masking does (one implementation, redact.Place), so a span that runs on through a list or content blocks hides the links in all of it; and a store that masks applies the field part of the rule (links.MaskStored) to links that a client sent or a user added, on a server too, with one redactor for a store and the tools that write through it. Not covered and stated in PROTOCOL.md: a server never sees the text around a link that a client sent; links already stored are not changed. The lead compared the new keepPublic with the replacePrivate it replaces, case by case, and ran lint and the session, server and link tests on the rebased commit. Found on the way and filed: 0357-939 (the git branch is stored unmasked), and that Clued Cloud does not pass the link rule to its stores.

### 2026-12-28T17:45:43.549Z - Merged on 2026-12-28 as de11a7fc, pull request 215, after all 19 checks passed. Criteria: go test -race ./session/... passed on the agent's machine and in CI, and on the lead's without -race after the rebase; TestStoredLinksHoldNothingThatIsMasked, TestMaskStored, TestHiddenIsWhatValueMasks and TestAServerThatMasksKeepsNothingHiddenOfALink show that no field of a stored link holds text that a masking rule hides in the address or the command it came from. The follow-up for Clued Cloud is 0362-hgu.

### 2026-12-28T17:54:19.300Z - Released in clued v1.2.93.
