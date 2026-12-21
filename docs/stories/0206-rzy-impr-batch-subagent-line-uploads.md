---
id: 0206-rzy
title: Batch subagent line uploads
purpose: Send subagent transcript lines in batches and keep each batch's progress, so long subagent transcripts reach the server within a hook's time budget.
type: impr
status: complete
priority: "2"
created: "2026-12-19T02:28:49.641Z"
updated: "2026-12-21T16:39:51.526Z"
started: "2026-12-21T14:23:25.839Z"
completed: "2026-12-21T16:39:51.526Z"
tags:
  - capture
  - remote
  - performance
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
    files:
      - mind-palace/session/tail/artifacts.go
      - mind-palace/session/store.go
      - mind-palace/session/remotesession/remotesession.go
      - mind-palace/server/sessionapi/sessionapi.go
      - mind-palace/session/mongosession/mongosession.go
      - PROTOCOL.md
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
  "4":
    status: complete
  "5":
    status: in_progress
sessions:
  - 398e2f1b-59a5-4cae-bfe7-7a5bab963ba4
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# Batch subagent line uploads

## Problem Statement

`tail.MirrorArtifacts` (used by `session/catchup` in `hook relay`, and by the daemon's `WatchArtifacts`) stores a subagent transcript with one `UpsertSubagentLine` call per line (`session/tail/artifacts.go`, `subagentLines`). Over a clued server, each call is a separate `PUT /api/v1/session/subagent-lines` round trip. A subagent writes 200 to 350 lines (1–1.7 MB) in a story's worth of work, and several run at once. A short-lived relay therefore spends its whole budget on single-line requests.

When a request times out, `subagentLines` returns before stamping the file. Every line already sent in that pass is sent again next time, and a large file can keep restarting from the same offset.

The server has accepted an array body on that route since 2026-10-12 (`upsertSubagentLines`, sessionapi.go:895), but no client sends one. The server also writes an array line by line (`UpsertSubagentLine` in a loop) and does not apply `MaxLines` to it, unlike `PUT /transcript-lines`.

Observed on 2026-12-19 (session 398e2f1b, 18 subagents, 3,299 lines on Clued Cloud):
- `relay.log` shows repeated `catch-up: store subagents/agent-….jsonl: remote: PUT /api/v1/session/subagent-lines: … context deadline exceeded`.
- The server's copy of a running subagent lags its local file by minutes: 71 of 77 tool calls.

**Impact:** Subagent work reaches Clued Cloud late, and on a slow link perhaps not until a later hook with spare budget. Anything that reads it live sees a partial picture: the peers report, the peer-guard hook, the cloud's session pages and `get_full_session`. Each resent line also costs extra requests and server writes.

## Steps

### 1: A batch port method

Add `UpsertSubagentLines(ctx, []session.SubagentLine) error` to `session.Store`, idempotent by (session_id, subagent_id, seq) like `UpsertSubagentLine`. Implement it everywhere the port is implemented:
- memsession;
- mongosession: one `BulkWrite` of `UpdateOne` upserts, as `UpsertTranscriptLines` does;
- remotesession: one `PUT /subagent-lines` with an array body;
- the `redact` and `sessionevents` decorators: redact each line, and publish as the single-line path does;
- any other wrapper.

Keep `UpsertSubagentLine` for existing callers, or make it call the batch method with one line. Add `sessiontest` conformance cases: a batch, the same batch again (no duplicates), and an empty batch (no call).

### 2: Mirror in batches and keep each batch's progress

In `tail` `subagentLines`, send the new lines in batches of at most 500 lines or about 4 MiB of JSON, whichever comes first. A single line larger than that limit goes alone. After each batch succeeds, advance the file's offset and seq in `m.next`, so a later failure keeps what was stored.

Check that `catchup` saves those partial stamps: a `FileError` currently leaves the stamp unchanged. Then the next pass starts at the first unsent line. A store refusal (`ErrTooLarge`) of a single line keeps today's behaviour.

### 3: Server: cap and bulk-write the array

In `sessionapi` `upsertSubagentLines`:
- Refuse an array longer than `MaxLines`, as `PUT /transcript-lines` does, with the same status and kind.
- Call `UpsertSubagentLines` once instead of looping.
- Keep the single-object body for older clients.

The 502 message names how many lines were stored when the store fails part-way. For a bulk write that may be unknown; say so.

### 4: Tests

1. `tail`: a file of 1,200 lines is mirrored in 3 batches. A store that fails the second batch leaves a stamp at the end of the first, and the next pass sends only the rest. A line larger than the byte limit goes alone.
2. `catchup`: a timeout mid-file followed by a second run stores every line exactly once. Count the store calls.
3. `remotesession` over httptest against `server/sessionapi`: one request per batch, and 501 lines refused by the server.
4. mongosession: run the conformance cases with `MIND_PALACE_TEST_MONGODB_URI`.

### 5: Docs and run

Update PROTOCOL.md for `PUT /subagent-lines`: the array body as the normal form, the `MaxLines` cap, and the single object kept for compatibility. Note the batching in the catch-up description.

Run `go test -race ./...` and the Mongo suites. Then, against Clued Cloud, run a subagent session and check that `relay.log` has no subagent-lines timeouts and that the server's line count matches the local file within one relay.

## Acceptance Criteria

- [x] VERIFY: `session.Store` has `UpsertSubagentLines`; memsession, mongosession (one bulk write), remotesession (one PUT with an array) and the decorators implement it, and `sessiontest` checks that a repeated batch adds no duplicates
- [x] VERIFY: `MirrorArtifacts` sends subagent lines in batches of at most 500 lines or about 4 MiB, and a test counts one store call per batch
- [x] VERIFY: A failure after the first batch keeps that batch's progress: the next pass sends only the lines not yet stored (test in `tail` and in `catchup`)
- [x] VERIFY: `PUT /subagent-lines` refuses an array over `MaxLines` like `PUT /transcript-lines`, writes an array with one store call, and still accepts a single object
- [x] VERIFY: PROTOCOL.md documents the batch form and the cap; `go test -race ./...` and the Mongo suites pass
- [x] [MANUAL] On Clued Cloud, a session with a subagent of over 200 lines shows all of its lines on the server within one relay after the file stops growing, with no subagent-lines timeout in `relay.log`

## Files

- `mind-palace/session/store.go` - UpsertSubagentLines in the port
- `mind-palace/session/tail/artifacts.go` - Batched subagentLines with per-batch stamps
- `mind-palace/session/catchup/catchup.go` - Keep partial stamps on a file error
- `mind-palace/session/remotesession/remotesession.go` - Array PUT
- `mind-palace/session/mongosession/mongosession.go` - BulkWrite
- `mind-palace/session/memsession/memsession.go` - Batch upsert
- `mind-palace/server/sessionapi/sessionapi.go` - MaxLines cap; one store call
- `mind-palace/session/sessiontest/sessiontest.go` - Conformance cases
- `PROTOCOL.md` - The batch form of PUT /subagent-lines

## Work Log

### 2026-12-21T14:35:43.221Z - Steps 1-4 and the docs part of step 5 done in worktree wt/0206-subagent-batch: UpsertSubagentLines on the port (memsession, mongosession one unordered BulkWrite, remotesession one PUT array per 500 lines, redact and sessionevents decorators; memory.watched does not override the line methods and needs none); tail.MirrorArtifacts stores subagent lines in batches of at most 500 lines or 4 MiB of JSON (a longer line alone) and stamps each batch, a failed file keeps an unmatched stamp (size -1) at the last batch stored, which catchup saves; PUT /subagent-lines caps arrays at MaxLines (400 invalid) and makes one store call, single object kept; PROTOCOL.md 4.4 and the route row updated. gofmt, go vet, go test -race ./... pass (one unrelated timing flake in server/eventstream TestFollowEndsWhenTheTokenIsGone under load, passes on rerun); Mongo suites pass against 127.0.0.1:27031. Left open: the [MANUAL] Clued Cloud check after a release.

### 2026-12-21T16:30:54.994Z - Clued Cloud runs v0.2.29 (pins v1.2.43, batched subagent writes on the server). The installed plugin on this machine is still 1.2.41, so its hooks do not send batches yet; the manual check waits for the plugin to update to 1.2.43 or later.

### 2026-12-21T16:39:35.010Z - Live check on 1.2.44 against Clued Cloud: subagent ab4bc83f of session 7c25eee7 wrote 641 transcript lines (120 Bash calls); the server held all 641 after the next relay, and relay.log has no subagent-lines timeout since the update (16:28). The classicy session 3047943f, still driven by an older Claude Code process, has 26 of its 654 subagents stored so far; it catches up as that session relays.
