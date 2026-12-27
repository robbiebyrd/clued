---
id: 0320-ww1
title: An export does not hold the whole session in memory
purpose: The export of a session of 840 MB takes 8 GB of memory on the machine that asks for it.
type: impr
status: complete
priority: "3"
created: "2026-12-26T20:09:25.779Z"
updated: "2026-12-27T13:30:59.376Z"
started: "2026-12-26T20:18:28.385Z"
completed: "2026-12-27T13:30:59.376Z"
tags:
  - export
  - memory
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
---

# An export does not hold the whole session in memory

## Problem Statement

`export.Load` reads a session with all its lines, hook events and blobs into one bundle, masks it, and then writes `session.json`, the JSONL and the Markdown from it. Measured on 2026-12-26 with release 1.2.82 and a clued server: a session of 32,626 transcript lines, 43,261 subagent lines, 34,700 hook events and 1,059 blobs was exported whole in 198 s, 110 s of them computing, with a peak of 8.0 GB. `md`, `html` and `jsonl` load the subagents, events and blobs too, although they do not write them.

**Impact:** On a machine with less free memory the export of a very large session can fail or slow everything else down.

## Steps

### 1: Only what is written

`md`, `html` and `jsonl` read only the lists that they write.

### 2: Write as it is read

The zip is written part by part while the session is read: `session.json`, the JSONL and the Markdown each from the pages. The files stay the same, so that a released clued imports them.

### 3: Import

See whether `session import` can read a large `session.json` part by part as well.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./session/export`: the files of an export are the same as before, and a released import reads them
- [x] VERIFY: A synthetic session of 800 MB is exported with less than 1 GB of memory; the numbers are in the work log
- [x] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`

## Work Log

### 2026-12-26T20:18:28.927Z - 2026-12-26: started, on a branch of its own.

### 2026-12-27T13:06:13.567Z - The export reads each list through the new Store.EachPart and writes it as it comes; answers without parts are decoded as they arrive. Measured over HTTP with a synthetic session of the reported counts (32,626 lines, 43,261 subagent lines, 34,700 events, 1,059 blobs; session.json 977 MB), peak memory before and after: zip 6,421 to 413 MB, md 2,236 to 370, html 2,069 to 311, jsonl 2,868 to 81; as a Codex session zip 10,849 to 384, jsonl 5,195 to 91. Every file is byte for byte the same, and the previous build imports the new zip. session import reads session.json part by part too: 4,910 to 85 MB.

### 2026-12-27T13:30:56.579Z - CI is green on PR 192 at ba47381, with the MongoDB suites. It found that a time limit within an answer could show as a closed connection; the client now names the limit.
