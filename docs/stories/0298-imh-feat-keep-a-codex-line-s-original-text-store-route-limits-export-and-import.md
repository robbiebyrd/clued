---
id: 0298-imh
title: 'Keep a Codex line''s original text: store, route, limits, export and import'
purpose: A Codex transcript can be given back byte for byte, with secrets masked.
type: feat
status: complete
priority: "2"
created: "2026-12-23T14:28:29.102Z"
updated: "2026-12-23T22:24:38.337Z"
started: "2026-12-23T17:13:40.970Z"
completed: "2026-12-23T22:24:38.337Z"
tags:
  - agents
  - transcripts
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
  web:
    PR 145: https://github.com/robbiebyrd/clued/pull/145
    PR 148: https://github.com/robbiebyrd/clued/pull/148
    PR 150: https://github.com/robbiebyrd/clued/pull/150
  stories:
    - ["0293-ana", "depends"]
    - ["0297-0bo", "depends"]
  plans:
    - ["0042-xa0", "included", ["5.1", "5.2", "5.3"]]
    - ["0041-he5", "included"]
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
---

# Keep a Codex line's original text: store, route, limits, export and import

## Problem Statement

Go writes JSON keys sorted, so a rollout line does not come back as it was from the decoded `line`, and `codex resume` needs the exact bytes. This is story H of design 0041-he5: the `original` text on Codex lines, masked in place, with its read route, size limits, export and import, and the capability `transcriptLines`.

**Impact:** The text cannot be added later, so it must be stored from the first captured line.

## Steps

### 1: Store, mask and send

Section 5.1: `original` and `original_bytes` in the unit rule, `JSONText`, `OriginalLines` and its route, the write answer that names the originals, the capability as an option of the host.

### 2: Size limits

Section 5.2: batches by lines and bytes, `original` only while one line stays under 12 MiB, one retry without it, a line refused again counted and skipped. A server names the lines its own store refused, so a client passes them too.

### 3: Export and import

Section 5.3: a zip round trip keeps every byte, exports mask the original, import copies agent, originals and `rollout_files`.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./session/redact ./session/remotesession ./server/sessionapi`: masking changes only matching strings, an older server is refused before anything is sent, missing originals are an error
- [x] VERIFY: `cd mind-palace && go test -race ./session/linebatch ./session/agentline/linestore ./session/catchup ./session/backfill ./session/remotesession ./server/sessionapi ./remote`: the limits, and a session goes on after a line that is too large, also when the server's store refuses it
- [x] VERIFY: `cd mind-palace && go test -race ./session/export`: every recorded rollout keeps its bytes through export and import, and a default export holds no secret
- [x] VERIFY: `cd mind-palace && MIND_PALACE_TEST_MONGODB_URI=mongodb://127.0.0.1:27017 go test -race ./session/...`: originals are hidden, removed on a rewrite without one and read back in order
- [x] VERIFY: `cd mind-palace && go test ./session/transcriptgolden/ && git diff --exit-code $(git merge-base origin/main HEAD) -- session/transcriptgolden/testdata && test -z "$(git status --porcelain -- session/transcriptgolden/testdata)"`: Claude Code output is unchanged on every reader
- [x] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`

## Work Log

### 2026-12-23T14:28:29.574Z - Blocked (2026-12-23): needs the story that stores the record. It also follows the store-query story, because both change the same files. Three pull requests, one per section.

### 2026-12-23T15:59:54.668Z - 2026-12-23: 0293-ana is merged; waits only on 0297-0bo, which is being built.

### 2026-12-23T17:13:42.684Z - Unblocked and started 2026-12-23: 0293-ana (PR #130) and 0297-0bo (PR #134) are merged. Beside 0296-3qi; they share no file but PROTOCOL.md, in different sections.

### 2026-12-23T19:39:58.520Z - Step 1 is in PR 145. Independent checks found one narrow case: after going back to an older server, a rewritten line can keep a stale original; PROTOCOL.md says to send such lines again, and step 2 adds a guard on reading.

### 2026-12-23T19:43:32.467Z - Step 1 is merged (PR 145). Step 2 (size limits) is being built, with a guard so that a stale original is never read as the line's own text.

### 2026-12-23T22:24:37.669Z - Steps 2 and 3 are merged 2026-12-23 (PR 148, PR 150). The full suite passed with MongoDB on both branches merged with main; the reviews' findings are corrected.
