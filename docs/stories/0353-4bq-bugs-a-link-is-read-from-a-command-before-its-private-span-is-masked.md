---
id: 0353-4bq
title: A link is read from a command before its private span is masked
purpose: What a user marked private in a command does not come back as a link of the session.
type: bugs
status: complete
priority: "3"
effort: S
created: "2026-12-28T16:33:25.513Z"
updated: "2026-12-28T17:45:49.161Z"
started: "2026-12-28T16:49:31.007Z"
completed: "2026-12-28T17:09:44.172Z"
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
      - mind-palace/session/links/scan.go
      - mind-palace/session/redact/redact.go
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
---

# A link is read from a command before its private span is masked

## Problem Statement

The link scanner (`session/links/scan.go`) removes private spans from a prompt before it looks for links, but reads the input of a tool as it is. A command such as `git commit -m '<private>https://github.com/acme/hidden/pull/7 HID-12</private>'` is stored masked, and the session's links still hold the address and the ticket id in clear. By the code, the inputs and outputs of fetch and MCP tools have the same gap. This happens with tags that pair up too. Found while 0346-4b9 was built, on 2026-12-28, with a throwaway test.

**Impact:** An address or a ticket id that was marked private is stored and shown as a link of the session.

## Steps

### 1: Reproduce

Failing tests: a private span in a shell command, in the input of a fetch tool and in the result of an MCP tool.

### 2: Scan what is stored

The scanner reads every text after its private spans are removed, as it does for a prompt. Check whether a link that a masking rule hides should be kept.

### 3: Guide

The guide says that links come from the masked text.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./session/...`
- [x] VERIFY: A test shows that nothing inside a private span of a tool's input or result becomes a link

## Files

- `mind-palace/session/links/scan.go`
- `mind-palace/session/redact/redact.go`

## Work Log

### 2026-12-28T16:49:35.788Z - Robbie chose on 2026-12-28 to start this story and 0354-he4 now. Built by an Opus agent; commit fa996a87 on fix/0353-links-after-masking, on top of the commit of 0346-4b9 (pull request 207), not pushed yet. Every text the link scanner reads has its private spans removed before it is clipped or searched: the shell command, the output of a creating command, the input of a fetch tool, the input and the result of an MCP tool. Both paths that store links (an event as it comes, and one replayed from the write-ahead log) go through the one scanner. Not changed: links that are already stored, and a client from before the fix can still send one. Three gaps between links and the masking rules were found and are filed as their own story.

### 2026-12-28T16:59:34.201Z - Rebased onto main after 0346-4b9 merged (commit 3cae00ee) and pushed as pull request 209.

### 2026-12-28T17:09:42.369Z - Merged on 2026-12-28 as 83717b78, pull request 209, after all 19 checks passed. Criteria: go test -race ./session/... passed on the agent's machine and in CI; TestEventLeavesOutPrivateSpans (23 cases, 21 of them failed before the fix) and TestNoLinkComesFromAPrivateSpanOfACommand show that nothing inside a private span of a tool's input or result becomes a link. Left open, for 0355-awl: since 0354-he4 a span is carried through a list of strings in masking, and the link scanner still reads each string alone.

### 2026-12-28T17:45:49.161Z - Released in clued v1.2.90.
