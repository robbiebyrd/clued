---
id: 0038-vw4
title: 'Agent-neutral hooks, plan 2: the projection''s fill job and the hook-event readers'
type: impl
status: complete
priority: "2"
created: "2026-12-22T15:58:29.705Z"
updated: "2026-12-23T03:16:10.531Z"
completed: "2026-12-23T03:16:10.531Z"
tags:
  - hooks
  - codex
  - agenthook
  - storage
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  plans:
    - ["0036-how", "parent"]
    - ["0037-krm", "depends"]
    - ["0033-tlp", "blocks"]
progress:
  "1":
    status: complete
  "1.1":
    status: complete
  "2":
    status: pending
  "2.1":
    status: complete
  "2.2":
    status: in_progress
  "2.3":
    status: pending
  "3":
    status: pending
  "3.1":
    status: pending
  "3.2":
    status: pending
  "3.3":
    status: pending
  "3.4":
    status: in_progress
  "4":
    status: pending
  "4.1":
    status: pending
  "4.2":
    status: pending
sessions:
  - 59c992dc-7e02-4959-a73e-087c3c15b1de
---

# Agent-neutral hooks, plan 2: the projection's fill job and the hook-event readers

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

## Summary

**Goal:** Every reader of stored hook events works on Claude Code and Codex events alike. The readers covered are the file history, peers, command search, enrichers, live state, model tracking, warming, code sync, the OpenTelemetry export and the hub's hook events.

- **How they read:**
  - Mongo queries read the `agent_event` projection.
  - Go code decodes the raw payload through the agent's adapter.
- **What is added for them:**
  - A fill job that gives older events their projection.
  - Typed rows over the remote API.

**Problem:** Plan 1 (0037-krm) stores `agent_event` on new events, but every reader still matches Claude Code names (`tool_name: "Bash"`, `PostToolUse` + `tool_input.file_path`). So:

- Codex events are invisible to `file_history`, peers and `search_commands`.
- Events stored before plan 1 have no projection.

**Approach:** Ship as two pull requests (two releases).

- **A:** the store operations, the indexes and the fill job.
- **B:** the readers, the v2 enrichers, typed remote rows with their capability and version error, and the Go readers moved onto the decoded event.

Clued Cloud starts the fill job with A and is deployed before B's client release.

---

# Part 2 — Implementation

**Spec:** design 0036-how (`docs/plans/0036-how-dsgn-agent-neutral-hook-events.md`), and plan 1 (`docs/plans/0037-krm-impl-agent-neutral-hooks-plan-1-hook-library.md`), whose `agenthook`, adapters and `agentstore` this plan builds on. Read both.

**Architecture:**

- **Two read paths:**
  - Mongo and memsession queries filter on `agent_event.*` and return typed rows (`session.FileRow`, `session.CommandRow`).
  - Go code that needs an event's details calls `agentstore.Decode(doc)`. It picks the adapter by `clued_agent` (`claude-code` when absent) and decodes the stored raw payload.
- **Enrichers** never read the projection (the loop marks non-matching documents `_skipped` for good).
- **The fill job** (`agentstore.Filler`) pages through hook events that have no `agent_event`, using two new generic store operations, and sets the projection with a conditional write. It runs in the daemon, in `server run`, in Clued Cloud, and once from `mind-palace session migrate agent-events`.
- **The remote API** returns the typed rows from `/file-events` and `/bash-events`, and `GET /capabilities` advertises them.

**Tech Stack:** Go 1.26, MongoDB (aggregation `$unwind`/`$filter`), the existing `sessiontest` conformance suite, `httptest`-based remote tests.

## Global Constraints

- **Branches and pull requests:** two branches, `agent-events-fill` (Phases 1–2) and `agent-events-readers` (Phases 3–5). One pull request each, merged in that order. Every push to main is a release.
- **Commits:** signed off: `git commit -s`, with `Signed-off-by: Robbie Byrd <me@robbiebyrd.com>` and the `Co-Authored-By:` trailer.
- **Before each commit, from `mind-palace/`:** `test -z "$(gofmt -l .)" && go vet ./... && go build ./...` and the task's tests.
- **Before each pull request:** `go test -race ./...` with and without `MIND_PALACE_TEST_MONGODB_URI=mongodb://127.0.0.1:27017`.
- **Stores:** memsession and mongosession change together and pass `sessiontest`. `remotesession` passes it over `httptest` against `sessionapi`. A store persists what it is given; no adapter code goes into a store.
- **Plans and stories:** never edit files under `docs/plans/` or `docs/stories/` by hand.
- **Paths from stored events** are validated inline where used (`filepath.IsLocal`, or `filepath.Clean` plus a prefix check).
- **clued's own records** (`session.CluedRecordNames`) keep being read by `hook_event_name`.
- **No compatibility window:** no legacy wire shape, no dual-format reader, no client fallback.
- **File ops** in rows are the neutral ones: `read`, `list`, `write`, `edit`, `delete`, `move`.

## Review Focus

1. **Codex events stored between the plan 1 and plan 2 releases** were marked `_skipped` for good by `bash-binaries`, `bash-outcome`, `tool-classifier` and `prompt-features`, whose old `Matches` knew only Claude Code names. They must be enriched once those enrichers decode through the adapter. Tested in 3.2.
2. **A Codex patch that touches three files:** `file_history` must report each file with its own lines added and removed, not the event's total three times. Tested in 3.1 and 3.3.
3. **A daemon starting against a large store:** the fill job's first pass must not delay the socket, `/health` or the enrichment loop. Tested in 2.2.
4. **A metadata-only event** (stored with `tool_input` cut to `file_path`) or a redacted one must not loop through the enrichment failure path. The v2 enrichers give it a result with zero counts and no span. Tested in 3.2.
5. **The transcript's tool-use links on a Codex session:** `HookEventIDsByToolUse` must find events by `agent_event.tool.call_id`, so `hook-linker` links Codex lines as it links Claude Code's. Tested in 3.1.

## Files

| File | Change | Responsibility |
|---|---|---|
| `mind-palace/agenthook/agentstore/decode.go` | create | `Decode(doc session.Doc) (*agenthook.Event, error)` |
| `mind-palace/agenthook/claudecode/codec.go` | modify | `tool.post` file ops get `Hunks` from `tool_response.structuredPatch` |
| `mind-palace/agenthook/agentstore/filler.go` | create | `Filler.Pass`, `Filler.Run` |
| `mind-palace/session/store.go`, `session/model.go` | modify | `HookEventsWithout`, `SetHookEventFieldIfAbsent`; `FileRow`, `CommandRow`; `FileEvents`/`BashEvents` return rows; `Capabilities.AgentEvents`, `.Version` |
| `mind-palace/session/memsession/memsession.go` | modify | The new operations and readers |
| `mind-palace/session/mongosession/mongosession.go` | modify | Same, plus indexes |
| `mind-palace/session/remotesession/remotesession.go` | modify | Typed rows, capability check, `ErrServerTooOld` |
| `mind-palace/session/sessiontest/sessiontest.go` | modify | Conformance cases |
| `mind-palace/server/sessionapi/sessionapi.go` | modify | Typed rows; capability and version |
| `mind-palace/session/enrichers/file_tracker_v2.go`, `edit_diff_stats_v2.go` | create | The v2 enrichers |
| `mind-palace/session/enrichers/file_tracker.go`, `edit_diff_stats.go` | delete | The old two |
| `mind-palace/session/enrichers/bash_binaries.go`, `bash_outcome.go`, `tool_classifier.go`, `prompt_features.go`, `model.go` | modify | Decode through the adapter |
| `mind-palace/session/query/files.go`, `peers.go`, `query.go` | modify | Rows instead of documents |
| `mind-palace/session/livestate/livestate.go`, `modeltrack/modeltrack.go`, `warmroot.go`, `ingest/ingest.go` | modify | Take `*agenthook.Event` |
| `mind-palace/session/otel/otel.go`, `session/daemon/daemon.go`, `session/daemon/warm.go`, `session/sessionevents/hook.go` | modify | Decoded event or projection |
| `mind-palace/cli/hook_listeners.go` | modify | `codeSyncRequest` and warming on `*agenthook.Event` |
| `mind-palace/cli/session_migrate.go` | create | `session migrate agent-events` |
| `mind-palace/server/clued.go` | modify | Start the filler beside the enrichment loop |
| `PROTOCOL.md`, `docs/memory.md` (if it names the enrichers), `README.md` | modify | Routes, capability, enricher names |
| `../clued-cloud/cloud/cloud.go` | modify | Start the filler |

## Phase 1: Groundwork

### 1.1: Settle the reader list, the stored-event decode helper, and Claude Code hunks on `tool.post`

**Depends on:** plan 0037-krm complete

**Files:**
- Create: `mind-palace/agenthook/agentstore/decode.go`, `decode_test.go`
- Modify: `mind-palace/agenthook/claudecode/codec.go`, its `testdata/events/` goldens
- Test: `mind-palace/agenthook/claudecode/claudecode_test.go`

**Interfaces:**
- **Produces:**
  - `func agentstore.Decode(doc session.Doc) (*agenthook.Event, error)`. It marshals the document without `_id`, `account_id`, `host`, `created_at`, `enrichments`, `agent_event` and `clued_agent`, then calls `adapters.Default()[agent].Decode` with `created_at` as the time. The agent is `clued_agent`, or `claude-code` when absent. A document named in `session.CluedRecordNames` returns `ErrCluedRecord`.
  - The Claude Code adapter fills `FileOp.Hunks` for `PostToolUse` of `Edit`, `MultiEdit` and `Write` from `tool_response.structuredPatch` (with `session/structpatch`'s parser). Each structured-patch hunk's lines starting with `-` go to `Removed`, those with `+` go to `Added`, and context lines go to `Before` (before the first change) or `After`.
  - Write-guard is unaffected: it runs on `tool.pre`, which has no `tool_response`.

- [x] **Step 1: Repeat the design's grep and write the result into this section's notes** (with `scripts/clued plan update`).

  **Notes (2026-12-22, task 1.1, commit ecd3b2a):** the grep matched the expected list with one addition. *Moves here:* `mongosession`, `memsession`, `query/{files,peers,query}.go`, `otel/otel.go`, `sessionevents/hook.go`, `livestate`, `modeltrack`, `warmroot.go`, `daemon/{daemon,warm}.go`, the enrichers `bash_binaries`, `bash_outcome`, `tool_classifier`, `prompt_features`, `edit_diff_stats`, `file_tracker`, and **`cli/hook_relay.go`** (`hook_event_name`, `tool_name`, `ToolInput()` in `captureRemote` and `codeSyncRequest`; not on the expected list — it becomes a step of task 3.4, the Go readers). `cli/hook_listeners.go` is on the expected list but no longer matches (it reads the neutral event since plan 1). *Transcript readers (0236-td7):* `activity_kind`, `error_flag`, `tool_result_detail`, `query/activities.go`, `query/verify.go`. *Own records (stay):* `memory/*`, `summary`, `digest`, `limits`, `ingest`, `sessionapi.go:427`, `collect/snapshot`, `enrichers/privacy_redact.go`, `sessionevents/sessionevents.go:281`, plus `session/doc.go`'s accessors and `session/store.go`'s `HookContentFields`. *OTLP (stay):* `otlp/otlp.go`, `query/telemetry.go`. *Not a reader:* `eval/codesearch/harness.go`.

  ```
  cd mind-palace && grep -rn '"tool_name"\|"tool_input"\|"hook_event_name"\|"tool_response"\|"tool_use_id"\|ToolInput()\|ToolResponse()' --include=*.go . | grep -v '_test.go\|sessiontest\|agenthook/\|hookguard/'
  ```

  Classify every file as **moves here** (a task below), **transcript reader** (story 0236-td7), **clued's own records** (stays), or **OTel or OTLP attributes** (stays).

  The expected classification:
  - **Moves here:** `mongosession`, `memsession`, `query/files.go`, `query/peers.go`, `query/query.go`, `otel/otel.go`, `sessionevents/hook.go`, `livestate`, `modeltrack`, `warmroot.go`, `daemon/daemon.go`, `daemon/warm.go`, the 7 hook-event enrichers, `cli/hook_listeners.go`.
  - **Transcript readers:** `activity_kind`, `error_flag`, `tool_result_detail`, `query/activities.go`, `query/verify.go`.
  - **Own records:** `memory/*`, `summary`, `digest`, `ingest`'s `LimitsSampled` check, `sessionapi.go:427`.
  - **OTLP:** `otlp/otlp.go`, `query/telemetry.go`.
  - **Not a reader:** `eval/codesearch/harness.go`, which reads `claude -p` output.

  Any file outside this list becomes a step in the task that owns its package.
- [x] **Step 2: Write failing tests.**
  - **`TestDecodeStoredPicksAdapterByCluedAgent`:**
    - a stored Codex document with `clued_agent: "codex"` decodes with `Agent == "codex"`;
    - one without `clued_agent` decodes as `claude-code`;
    - a `MemorySaved` record gives `ErrCluedRecord`;
    - a metadata-only document (`tool_input: {file_path}` only) decodes with its one `FileOp` and empty `Old`/`New`.
  - **Claude Code conformance:** add a recorded `PostToolUse` `Edit` payload with a two-hunk `structuredPatch`. Its golden event has two hunks whose `Removed`/`Added` are the patch's `-`/`+` lines.
- [x] **Step 3: Run them and see them fail.**
  `go test ./agenthook/...`
- [x] **Step 4: Implement,** then refresh the Claude Code goldens with `-update` and read the diff: only `tool.post` edit events gain `Hunks`.
- [x] **Step 5: Run them and see them pass.**
  `go test ./agenthook/... ./hookguard/`
- [x] **Step 6: Commit** `agentstore: decode stored events through their adapter; Claude Code post-edit hunks`.

## Phase 2: The fill job (pull request A)

### 2.1: Generic store operations and the indexes

**Depends on:** 1.1

**Files:**
- Modify:
  - `mind-palace/session/store.go`
  - `mind-palace/session/memsession/memsession.go`
  - `mind-palace/session/mongosession/mongosession.go:100-210` (index list and creation)
  - `mind-palace/session/remotesession/remotesession.go`
  - `mind-palace/session/redact/store.go`, `session/sessionevents/*.go` (decorators pass the new methods through)
- Test: `mind-palace/session/sessiontest/sessiontest.go`

**Interfaces:**
- **Produces** (on `session.Store`):
  - `HookEventsWithout(ctx context.Context, field string, after any, limit int) ([]Doc, error)`. It returns hook events (with `_id`) where `field` is absent, in `_id` order after `after` (from the start when nil), at most `limit`.
  - `SetHookEventFieldIfAbsent(ctx context.Context, id any, field string, value any) (bool, error)`. It sets `field` only while it is still absent, and reports whether it wrote.
  - Both accept only `field == "agent_event"` and return an error naming the field otherwise. A store persists; it does not choose what.
  - `remotesession` returns `session.ErrUnsupported` for both, since no route exposes them.
  - Decorators pass both through unchanged. Redaction does not apply: the value is a projection computed from an already-redacted document. **This is my call; review it.**
- **New Mongo indexes on `hook_events`:**
  - `{agent_event.v: 1, _id: 1}`. The fill scan's query is `{"agent_event.v": null}`, sorted by `_id`. MongoDB partial indexes cannot express "field missing" (`$exists: false` is not allowed in `partialFilterExpression`), and a null equality on this index finds missing fields.
  - `{account_id: 1, agent_event.kind: 1, created_at: 1}`
  - `{account_id: 1, agent_event.tool.files.path: 1}`
  - `{account_id: 1, agent_event.tool.kind: 1, created_at: -1}`, for `BashEvents`. **My call:** the design names the first two.
  - The `{account_id: 1, enrichments.file-tracker.file_path: 1}` index is dropped by name when present (in B, when the old enricher goes).

- [x] **Step 1: Write failing `sessiontest` cases.**
  - `HookEventsWithoutPagesByID`: 5 events, 2 already holding `agent_event`. Pages of 2 return the 3 others in `_id` order across two calls.
  - `SetHookEventFieldIfAbsentWritesOnce`: two concurrent calls on one event write once (exactly one `true`), and the stored value is the first.
  - `HookEventFieldOperationsRefuseOtherFields`.
  - The remote store returns `ErrUnsupported`.
- [x] **Step 2: Run them and see them fail.**
  `go test ./session/...` and with MongoDB.
- [x] **Step 3: Implement.**
  - **Mongo:** `Find` with filter `{"agent_event.v": null, "_id": {"$gt": after}}`, sort `_id`, limit. `UpdateOne` with filter `{_id, "agent_event": {"$exists": false}}` and `$set`.
  - **memsession:** the same, under its lock.
  - Add the indexes.
- [x] **Step 4: Run them and see them pass,** on both stores.
  `go test ./session/... && MIND_PALACE_TEST_MONGODB_URI=mongodb://127.0.0.1:27017 go test ./session/mongosession/`
- [x] **Step 5: Commit** `session: HookEventsWithout and SetHookEventFieldIfAbsent; agent_event indexes`.

### 2.2: The filler, its starters, and `session migrate agent-events`

**Depends on:** 2.1

**Files:**
- Create: `mind-palace/agenthook/agentstore/filler.go`, `filler_test.go`; `mind-palace/cli/session_migrate.go`, `session_migrate_test.go`
- Modify: `mind-palace/session/daemon/daemon.go:637-710`, `mind-palace/server/clued.go:750-770`, `mind-palace/cli/session.go` (register the command)
- Test: `mind-palace/session/daemon/daemon_test.go`, `mind-palace/server/clued_test.go`

**Interfaces:**
- **Produces:**
  - `type Filler struct{ Store session.Store; Adapters map[string]agenthook.Adapter; Batch int /* default 500 */; Interval time.Duration /* default 10 * time.Minute */; Log func(string) }`
  - `func (f *Filler) Pass(ctx context.Context, progress func(done int)) (filled int, err error)`. It pages `HookEventsWithout("agent_event", after, Batch)` until a page comes back empty, computing each value by the decorator's rule (plan 1's `agentstore` rule, factored into `func ProjectDoc(doc session.Doc, adapters map[string]agenthook.Adapter) map[string]any`). It writes with `SetHookEventFieldIfAbsent`. A failed batch ends the pass with its error; the next pass starts from the beginning, since documents already filled are no longer returned.
  - `func (f *Filler) Run(ctx context.Context)`: one `Pass` at once, then one every `Interval` until `ctx` ends, logging errors.
  - **Started by:**
    - the daemon: `go filler.Run(ctx)` beside `enrich.Loop`, only when the store is not remote;
    - `server.Clued`'s run path: beside `enrich.LoopWithPolicy`, on `c.opts.Sessions`;
    - `mind-palace session migrate agent-events [--config]`: opens the local store (refusing remote mode with "the server fills its own store") and runs one `Pass`, printing `filled N` every 10 000 and a final count.
  - **`--requeue-skipped`** (Review Focus 1, used once in B's release notes): calls `RequeueSkipped("hook_events", account, name)` for `bash-binaries`, `bash-outcome`, `tool-classifier` and `prompt-features`, for the configured account.
- [x] **Step 1: Write failing tests.**
  - **`TestFillerFillsExistingEvents`:** 3 Claude Code and 1 Codex event inserted without the decorator all get their projection. A `MemorySaved` record gets agent `clued`.
  - **`TestFillerFindsEventsInsertedAfterAPass`:** an older writer's event inserted after the first pass is filled by the next.
  - **`TestFillerUndecodablePayloadGetsOther`:** `{"hook_event_name":"PreToolUse","tool_input":"not an object"}` gets kind `other` with native `PreToolUse`, and a second pass returns 0.
  - **`TestTwoFillersWriteEachEventOnce`:** two `Pass`es run concurrently on memsession. Each event's projection is written once (`SetHookEventFieldIfAbsent` true-count equals the event count).
  - **`TestDaemonServesWhileFillerRuns`** (Review Focus 3): a store whose `HookEventsWithout` blocks until released. The daemon answers `/health` on its socket and accepts `/event` while the filler is blocked.
  - **`TestMigrateAgentEventsRefusesRemote`** and **`TestMigrateAgentEventsReportsCount`.**
- [x] **Step 2: Run them and see them fail.**
  `go test ./agenthook/agentstore/ ./session/daemon/ ./cli/ -run 'Filler|Migrate'`
- [x] **Step 3: Implement** the filler, `ProjectDoc` (refactoring the decorator to use it) and the three starters.
- [x] **Step 4: Run them and see them pass.**
  `go test -race ./agenthook/... ./session/daemon/ ./server/ ./cli/`
- [x] **Step 5: Measure Clued Cloud** before pull request A merges.
  - Done after the merge instead (ruling of 2026-12-22): Clued Cloud v0.2.32's first pass filled 376,890 events between the rollout at 00:09 UTC and 00:19:20 UTC on 2026-12-23 (section 2.3).
  - Ask Robbie for the count of `hook_events` documents on Clued Cloud, or run `db.hook_events.estimatedDocumentCount()` if he gives read access.
  - Time one `Pass` on a local copy of that size (generate it with a loop over the recorded fixtures).
  - Record both in this section's notes and tick the design's open question with `plan_setCheckbox`.
  - The answer does not change the two-release split; it says how long to wait between them.
- [x] **Step 6: Commit** `agentstore: the projection fill job, started by the daemon, server run and session migrate`.

### 2.3: Clued Cloud starts the filler, and pull request A ships

**Depends on:** 2.2

**Files:**
- Modify: `../clued-cloud/cloud/cloud.go` (beside its enrichment loop, `cloud.go:624`), `../clued-cloud/go.mod`
- Test: `../clued-cloud/cloud/cloud_test.go`

- [x] **Step 1: Open pull request A** (`agent-events-fill`), with the full test commands from Global Constraints passing. Merge it once it is reviewed; CI releases it.
- [x] **Step 2: Read `../clued-cloud/CLAUDE.md`** and follow its rules.
  Write `TestCloudStartsAgentEventFiller`: an event inserted without the decorator is filled after `Serve` starts (with a short `Interval`).
- [x] **Step 3: Implement.**
  Bump the `mind-palace` pin to A's release. Start `agentstore.Filler{Store: <the cloud's base session store>, Adapters: adapters.Default()}.Run` in the same goroutine group as the enrichment loop.
- [x] **Step 4: Run the cloud's tests, commit with sign-off, and deploy** per its CLAUDE.md.
- [x] **Step 5: Confirm the fill finished.**
  The cloud's log line from the filler reports a pass with `filled 0`. Record the time in this section's notes. Pull request B waits for it.

## Phase 3: The readers (pull request B)
  Done: Clued Cloud v0.2.32 (clued-cloud #56, f52992f) rolled out at 00:09 UTC on 2026-12-23; its filler's first pass logged `agent_event fill: filled 376890 events (first pass)` at 2026-12-23T00:19:20Z.
### 3.1: Typed rows from `FileEvents` and `BashEvents`; `HookEventIDsByToolUse` by call id

**Depends on:** 2.3

**Files:**
- Modify:
  - `mind-palace/session/store.go:53-104,356,431-446`
  - `mind-palace/session/model.go`
  - `mind-palace/session/memsession/memsession.go:950-990`
  - `mind-palace/session/mongosession/mongosession.go:1000-1060`
  - `mind-palace/session/sessiontest/sessiontest.go:1680-1730`
- Test: `mind-palace/session/sessiontest/sessiontest.go`

**Interfaces:**
- **Produces:**
  - `type FileRow struct{ SessionID, AgentID, AgentType, Agent, Kind, Tool, CallID, Path, Op, From string; LinesAdded, LinesRemoved int; Span, Language, ArtifactType string; CreatedAt time.Time }`, with JSON tags in snake_case.
  - `type CommandRow struct{ SessionID, Agent, CallID, Command string; CreatedAt time.Time }`
  - `FileEvents(ctx, FileQuery) ([]FileRow, error)` returns one row per matching file of each event:
    - `tool.pre` with op `read` or `list`;
    - or `tool.post` with op `write`, `edit`, `delete` or `move` whose event holds `enrichments.edit-diff-stats-v2`. The lines and span come from that enrichment's entry for the same `file_path`.
    - `Language` and `ArtifactType` come from `file-tracker-v2`'s entry for that path when present.
    - `PathRe` applies to `Path`. Newest first, at most `Limit` rows.
  - `BashEvents(ctx, CommandQuery) ([]CommandRow, error)`: events with `agent_event.tool.kind == "shell"` and `agent_event.tool.command` matching `PatternRe`, newest first.
  - `HookEventIDsByToolUse` filters `agent_event.tool.call_id`.
  - Each `FileRow` has `AgentID`/`AgentType` from `agent_event.subagent`, and `Agent` from `agent_event.agent`.
- [x] **Step 1: Replace the `sessiontest` cases** at `sessiontest.go:1680-1730` with cases over events carrying `agent_event` and v2 enrichments:
  - a Claude Code `Read` (pre) and `Edit` (post, measured);
  - a Codex `apply_patch` touching `a.go` (+2 −1), `b.go` (+5 −0) and deleting `c.go`, all post and measured. It gives three rows with their own counts (Review Focus 2).
  - an unmeasured post `Write` gives one row with zero lines and no span (changed by the whole-branch review: under metadata-only capture a Codex patch is never measured, and after the upgrade nothing is measured until the v2 backfill ends; the row appears at once, its counts follow);
  - a pre `Write` gives no row;
  - `PathRe` `^b\.` gives only `b.go`;
  - `BashEvents` returns a Claude Code `Bash` and a Codex shell event, with commands;
  - `HookEventIDsByToolUse` finds a Codex event by its `call_id` (Review Focus 5);
  - an event with `tool.post` and an empty `files` gives no row and no error.
- [x] **Step 2: Run them and see them fail.**
  `go test ./session/...` and with MongoDB.
- [x] **Step 3: Implement.**
  - **Mongo:** an aggregation that does the following, with projection to the row fields and `$sort` `created_at: -1`, `$limit`:
    - `$match` on `account_id`, the session ids, and `agent_event.tool.files.path` (`$regex`);
    - `$unwind` `agent_event.tool.files`;
    - `$match` on the path regex and the kind/op rule (a `tool.pre` read or list, or a `tool.post` changing op, measured or not);
    - `$addFields` with the v2 entries picked by `$filter` on `file_path`.
  - **memsession:** the same in Go.
  - Change the port's doc comments to describe the rows.
- [x] **Step 4: Run them and see them pass,** on both stores.
- [x] **Step 5: Commit** `session: FileEvents and BashEvents return typed rows from agent_event`.

### 3.2: The v2 enrichers, the old two removed, and the other hook-event enrichers on the decoded event

**Depends on:** 3.1

**Files:**
- Create: `mind-palace/session/enrichers/file_tracker_v2.go`, `edit_diff_stats_v2.go` and their tests
- Delete: `mind-palace/session/enrichers/file_tracker.go`, `edit_diff_stats.go` and their tests
- Modify:
  - `mind-palace/session/enrichers/bash_binaries.go`, `bash_outcome.go`, `tool_classifier.go`, `prompt_features.go`, `model.go`, and their tests
  - `mind-palace/session/mongosession/mongosession.go` (drop the old index)
- Test: the enricher test files

**Interfaces:**
- **Consumes:** `agentstore.Decode`.
- **Produces:**
  - **`file-tracker-v2`** (`hook_events`, enabled):
    - `Matches` when `Decode` succeeds, the kind is `tool.pre`, and `Tool.Files` holds any op.
    - The result is `{"files": [{"file_path", "op", "language", "artifact_type"}]}`. It keeps file-tracker's language and artifact rules (`detectArtifact`, `session.ExtToLang`), moved into the new file.
  - **`edit-diff-stats-v2`** (`hook_events`, enabled):
    - `Matches` when `Decode` succeeds, the kind is `tool.post`, and some op is `write`, `edit`, `delete` or `move`.
    - The result is `{"files": [{"file_path", "op", "lines_added", "lines_removed", "net_change", "span"}]}`, one entry per such op.
    - Counts:
      - with `Hunks`: the totals of `Added` and `Removed`;
      - otherwise, for `write`: the lines of `New`;
      - otherwise, for `edit`: the lines of `New` and `Old`;
      - `delete`, `move` and metadata-only events: zero.
    - `span` is the hunks' span in `structpatch`'s format, or empty.
  - **`bash-binaries`, `bash-outcome`, `tool-classifier`, `prompt-features`, `model`:** same names and result shapes. `Matches`/`Enrich` read `agentstore.Decode(doc)`:
    - shell → `Tool.Kind == shell` and `Tool.Command`;
    - outcome → `Tool.Output`/`Tool.Error`, Claude Code's shape read through the adapter's fields;
    - prompt → `Event.Prompt`;
    - tool classifier → `Tool.Kind` and `Tool.Name`;
    - model → `Event.Session.Model`.

    A `Decode` error gives `Matches` false, as a non-matching document does today.
- [x] **Step 1: Write failing tests.**
  - **v2 on Claude Code events:** `Read`, `Glob`, `Write`, `Edit` and `MultiEdit` payloads give the same language and artifact values, and the same line counts, as today's tests for the old enrichers.
  - **v2 on a Codex patch:** three files with their own counts and ops.
  - **Metadata-only and redacted documents** (Review Focus 4): `edit-diff-stats-v2` returns zero counts without error.
  - **Older writers:** a document without `agent_event` is enriched (the enrichers never read the projection).
  - **The other five on Codex:** a Codex shell event is matched by `bash-binaries` and `bash-outcome`.
  - **Requeue** (Review Focus 1): in `cli/session_migrate_test.go`, a Codex event marked `enrichments.bash-outcome_skipped` is enriched after `session migrate agent-events --requeue-skipped` and one enrichment pass.
- [x] **Step 2: Run them and see them fail.**
  `go test ./session/enrichers/ ./cli/ -run 'Enrich|Requeue|V2'`
- [x] **Step 3: Implement.**
  Delete the old two, drop their index by name in `mongosession`'s index setup (ignore "index not found"), and update any `enabledEnrichers` or `disabledEnrichers` documentation that names `file-tracker` or `edit-diff-stats` (`grep -rn "file-tracker\|edit-diff-stats" ../docs ../README.md ../PROTOCOL.md`).
- [x] **Step 4: Run them and see them pass.**
  `go test ./session/...`
- [x] **Step 5: Commit** `enrichers: file-tracker-v2 and edit-diff-stats-v2; hook-event enrichers decode through the adapter`.

### 3.3: `query` files, peers and commands on rows

**Depends on:** 3.1, 3.2

**Files:**
- Modify: `mind-palace/session/query/files.go:57-140`, `peers.go:81-230`, `query.go:283-320,666-690`
- Test: `mind-palace/session/query/*_test.go`, `mind-palace/session/sessionmcp/*_test.go`

**Interfaces:**
- **Consumes:** `FileRow`, `CommandRow`.
- **Produces:**
  - **`FileHistory`:**
    - per session, `Files` from `row.Path`;
    - `Operations[row.Op]++`;
    - lines summed per row;
    - `Spans` as `path + " " + span`.
    - The operation keys become the neutral ops: `glob` and `ls` become `list`. **My call:** the design said the existing tests pass unchanged, but neutral ops are the point. Only those keys change in the tests.
  - **`Peers`:** `editedPath(row)` is `row.Path` when `row.Op` is `write`, `edit`, `delete` or `move`.
  - **`SearchCommands` and `topCommands`:** `row.Command` and `row.CallID` (the rejected-call check keys on the call id).
- [x] **Step 1: Update the tests.**
  - The existing `query` tests build stores with `agent_event` and v2 enrichments, and keep every expectation except the `glob`/`ls` keys.
  - Add `TestFileHistoryCodexPatchPerFile`: three files with their own lines (Review Focus 2).
  - Add `TestPeersSeeCodexEdits`.
  - Add `TestSearchCommandsFindsCodexShell`.
- [x] **Step 2: Run them and see them fail.**
  `go test ./session/query/ ./session/sessionmcp/`
- [x] **Step 3: Implement.**
- [x] **Step 4: Run them and see them pass.**
- [x] **Step 5: Commit** `query: file history, peers and command search on typed rows`.

### 3.4: Go readers on the decoded event

**Depends on:** 1.1

**Files:**
- Modify:
  - `mind-palace/session/ingest/ingest.go:115-135`
  - `mind-palace/session/livestate/livestate.go:56-80`
  - `mind-palace/session/modeltrack/modeltrack.go:80`
  - `mind-palace/session/warmroot.go`
  - `mind-palace/session/daemon/daemon.go:358`, `daemon/warm.go`
  - `mind-palace/session/otel/otel.go:51-250`
  - `mind-palace/session/sessionevents/hook.go:86-140`
  - `mind-palace/cli/hook_listeners.go` (`codeSyncRequest`, `context-warm`)
- Test: each package's tests

**Interfaces:**
- **Produces:**
  - `livestate.StateOf(ev *agenthook.Event) (state, reason string)`:
    - `prompt.submitted`, `tool.post`, `tool.error` and `subagent.start` → working;
    - `tool.pre` → working, or waiting when `ev.Agent == claude-code && Tool.Name == "AskUserQuestion"`;
    - `agent.stop`, `agent.stop_failure` and `permission.request` → waiting;
    - `notification` → per today's `waitingNotifications` on `Notification.Type`;
    - `session.end` → ended.
    - The reason is `NativeName` (with `:tool` or `:type` as today).
  - `modeltrack.EventModel(ev *agenthook.Event) string` returns `ev.Session.Model`. The Claude Code adapter already fills it from either `model.id` or `model`; add that case to its goldens if missing.
  - `session.WarmRoot` moves to `agenthook.WarmRoot(ev *Event) (string, bool)`. It returns `Session.CWD` for `session.start`, `prompt.submitted`, `tool.post`, `file.edited` and `agent.stop`. For `cwd.changed` it returns the new directory, which the Claude Code adapter puts in `Session.CWD` from `new_cwd` (add that mapping, with a golden, if plan 1 did not). It is absolute and cleaned.
  - `ingest.Service.Handle` decodes the incoming document once with `agentstore.Decode` and passes the event to `StateOf`, `EventModel` and the daemon's warm trigger. A decode error skips those three, as an unknown event does today.
  - The daemon's `SessionEnd` OTel trigger becomes `ev.Kind == session.end`.
  - `otel.Build` reads each stored event with `agentstore.Decode`: span names from `NativeName`, tools from `Tool.Name` and `Tool.CallID`, errors from `Tool.Error`.
  - `sessionevents/hook.go` puts `agent_event.kind` and `agent_event.tool.name` (when present) into its preview data beside `hook_event_name`.
  - `codeSyncRequest(ev *agenthook.Event)` triggers on `session.start`, `session.end`, `tool.post` with a `write`/`edit`/`delete`/`move` op, `file.edited`, `agent.stop`, `subagent.stop`, `cwd.changed`, `worktree.create` and `worktree.remove`.
- [x] **Step 1: Convert each package's tests** to build events through the Claude Code adapter's fixtures, with today's expected outputs. Add one Codex case per package:
  - a Codex `Stop` is waiting;
  - a Codex `apply_patch` post triggers code sync;
  - a Codex `SessionEnd` triggers the OTel export;
  - a Codex prompt is warmed.
- [x] **Step 2: Run them and see them fail.**
  `go test ./session/... ./cli/`
- [x] **Step 3: Implement.**
- [x] **Step 4: Run them and see them pass.**
  `go test -race ./session/... ./cli/`
- [x] **Step 5: Commit** `session: live state, model, warming, code sync, OTel and hub previews read the decoded event`.

## Phase 4: The wire

### 4.1: Typed rows over `sessionapi`, the capability, and the version error

**Depends on:** 3.1

**Files:**
- Modify:
  - `mind-palace/session/model.go:157` (`Capabilities`)
  - `mind-palace/server/sessionapi/sessionapi.go:105-160,366-370`
  - `mind-palace/server/clued.go` (pass the version)
  - `mind-palace/session/remotesession/remotesession.go:44-64,216`
- Test: `mind-palace/server/sessionapi/sessionapi_test.go`, `mind-palace/session/remotesession/remotesession_test.go`

**Interfaces:**
- **Produces:**
  - `session.Capabilities{ Agent bool; AgentEvents int /* json:"agentEvents"; 1 */; Version string /* json:"version" */ }`
  - `sessionapi.Options.Version string`, set from `server.Clued`'s `opts.Version`.
  - `/file-events` answers `[]FileRow`; `/bash-events` answers `[]CommandRow`.
  - `type remotesession.ErrServerTooOld struct{ URL, ServerVersion, ClientVersion, Feature string }`. Its `Error()` reads:
    `the clued server at <URL> runs <ServerVersion or "a version without agent events">; <Feature> needs a server from release <ClientVersion> or later — upgrade the server`
  - `remotesession.Store` asks `Capabilities` once (cached for the store's life) before its first `FileEvents` or `BashEvents`. When `AgentEvents < 1`, or on `ErrNoAgentSupport`, it returns `ErrServerTooOld`:
    - `FileEvents`: `Feature` "file history and peers";
    - `BashEvents`: `Feature` "command search".
  - `sessionmcp` returns that error as the tool error, never an empty result.
- [x] **Step 1: Write failing tests.**
  - `TestRemoteFileEventsTypedRows` runs `sessiontest`'s file and bash cases through `remotesession` over `httptest`.
  - `TestCapabilitiesAdvertiseAgentEventsAndVersion`.
  - `TestNewClientAgainstOldServerErrors`: an `httptest` server answering `{"agent": true}` without `agentEvents`. `file_history` through `sessionmcp` returns a tool error containing the server URL and `upgrade the server`, not `[]`.
- [x] **Step 2: Run them and see them fail.**
  `go test ./server/sessionapi/ ./session/remotesession/ ./session/sessionmcp/`
- [x] **Step 3: Implement.**
- [x] **Step 4: Run them and see them pass.**
- [x] **Step 5: Commit** `sessionapi: typed file and command rows, agentEvents capability, version error for older servers`.

### 4.2: Documentation, pull request B, and the release order

**Depends on:** 3.2, 3.3, 3.4, 4.1

**Files:**
- Modify:
  - `PROTOCOL.md` (sessionapi routes `/file-events` and `/bash-events` with the row JSON; `GET /capabilities` fields; `session migrate agent-events`; the stored `agent_event` and the v2 enrichments)
  - `README.md` and `docs/*.md` that name the old enrichers
  - `.claude/CLAUDE.md` (`agenthook/agentstore` row: decorator, `Decode`, filler)
- [x] **Step 1: Update the docs.**
  `grep -rn "file-tracker\b\|edit-diff-stats\b\|tool_input.file_path\|/file-events\|/bash-events" ../PROTOCOL.md ../README.md ../docs ../.claude/CLAUDE.md` shows only the new descriptions afterwards.
- [x] **Step 2: Run the full suite,** with and without MongoDB, then open pull request B (`agent-events-readers`; opened as #99 from `agent-hooks-p2-3.4`, pull request A is #98).
  Its description says three things:
  - Clued Cloud must run the release before clients update (it does, since the release builds the image).
  - Run `mind-palace session migrate agent-events --requeue-skipped` once locally.
  - Older plugin installs lose file history and command search until they update.
- [x] **Step 3: Release Clued Cloud, then run the manual check.**
  - Clued Cloud v0.2.32 (clued-cloud #56, f52992f) rolled out 2026-12-23 00:09 UTC; `GET /capabilities` reports `agentEvents: 1`, and `/file-events` and `/bash-events` return typed rows for a Claude Code session on it. The Codex half of the check (a Codex and a Claude Code session side by side, then `--requeue-skipped`) moved to bug 0266-xho: Codex hook events are dropped in remote mode, so the cloud holds no Codex event to check or requeue yet (`session find --agent codex` is empty).
  After merge, bump Clued Cloud's pin to B's release and deploy it before using the new client. Check with one Codex session (story 0233-2so's setup) and one Claude Code session:
  - `file_history` on a file each touched lists both sessions;
  - `search_commands` finds a command from each;
  - `peers` names the other session.

  Record the result in this section's notes.
- [x] **Step 4: Update stories 0222-7wb and 0220-52i.**
  - Add a link to this plan to each (`story_addPlanLink`, relation `included`).
  - Append a work-log line to each: "Hook-event half carried out by plan 2 of design 0036-how (<this plan's id>)".
  - Note that 0220's transcript half waits on 0236-td7.

## Acceptance Criteria

- [x] Every hook event in the local store and on Clued Cloud has `agent_event`, and the filler's pass reports `filled 0`.
- [x] `file_history`, peers and `search_commands` return Claude Code and Codex events alike. A Codex patch gives one row per file with its own counts.
- [x] `file_history` still reports reads and listings (as `read` and `list`).
- [x] `file-tracker-v2` and `edit-diff-stats-v2` run; `file-tracker` and `edit-diff-stats` and their index are gone.
- [x] The other five hook-event enrichers enrich Codex events, including those skipped before the release (after `--requeue-skipped`).
- [x] Live state, model tracking, warming, code sync, the OTel export and hub previews work on Codex events.
- [x] `/file-events` and `/bash-events` return typed rows. `GET /capabilities` reports `agentEvents: 1` and the version. A newer client against an older server gets an error naming both versions.
- [x] The filler runs in the daemon, `server run` and Clued Cloud, never through an HTTP route, and does not delay the daemon's start.
- [x] `go test -race ./...` passes with and without MongoDB, and gofmt and vet are clean.

Notes (2026-12-23): checked on main at v1.2.49 (#98, #99) and Clued Cloud v0.2.32. Every hook event on Clued Cloud carries `agent_event` after the first pass (376,890 filled); this machine runs in remote mode and has no local store, and the server refuses a client fill (`the server fills its own store`), so the local half is covered by the filler's tests. The Codex rows, the requeue and the live Codex checks are proven by the conformance suites and the Codex fixtures; a live Codex session waits on bug 0266-xho. The review's open bug, 0267-2fb (the by-tool-use route ignores the token's account), is linked to this plan and tracked on its own.

## Self-Review

**Coverage:**

| Requirement (design 0036-how, plan 2's part) | Delivered by |
|---|---|
| Fill job: idempotent, batched, conditional, no lease, reruns on an interval; started by the daemon, `server run`, Clued Cloud and `session migrate` | 2.1, 2.2, 2.3 |
| Indexes on kind and file path; a cheap scan for missing projections | 2.1 |
| Readers move: `BashEvents`, `FileEvents` (today's union), `HookEventIDsByToolUse` | 3.1 |
| `PurgeContent` and `WithoutContent` | Done in plan 1 (0037-krm, 4.1) |
| The 7 hook-event enrichers; v2 replaces two; old removed; enrichers never read the projection | 3.2 |
| `query` peers, files and commands; `file_history` keeps reads and listings | 3.3 |
| `session/otel`, daemon `SessionEnd`, `sessionevents/hook.go`, livestate, modeltrack, warm trigger, `warmroot`, `codeSyncRequest` | 3.4 |
| Typed remote rows, capability, version error, no fallback | 4.1 |
| Grep for missed readers first | 1.1 |
| Release order: the filler before the readers | Global Constraints, 2.3, 4.2 |
| Clued Cloud: start the filler, upgrade before the client release | 2.3, 4.2 |
| Open questions: enricher plumbing vs generic operations; Clued Cloud size | 2.1 (generic operations), 2.2 Step 5 |

**My calls** (not in the design):

- **Two pull requests always**, whatever Clued Cloud's size. It costs little and removes the open question's risk.
- **A full index on `agent_event.v`** instead of a partial index. MongoDB's `partialFilterExpression` cannot select a missing field.
- **A fourth index** for `BashEvents`.
- **`SetHookEventFieldIfAbsent` bypasses redaction.** It writes a projection computed from a stored, already-redacted document.
- **`glob` and `ls` become `list`** in `file_history`'s operations.
- **Claude Code `tool.post` edits get `Hunks`** from `structuredPatch`, so `edit-diff-stats-v2` computes spans the same way for both agents.
- **`ingest` decodes each incoming event once** for live state, model, warming and the OTel trigger, rather than reading the stored projection.
- **`--requeue-skipped`** for Codex events skipped between the two releases.

**Placeholder scan:** No TBDs. Two facts are gathered in-plan before they are used: the triage of 1.1 Step 1, and Clued Cloud's size in 2.2 Step 5. Neither changes the tasks, only their timing.

**Residual risk:**

- Rows on events filled late depend on the filler's interval (up to 10 minutes after an older writer inserts).
- A projection written by an older adapter version is never recomputed. A later projection version needs its own fill with `v` checked, which this plan does not build.
- The decoded-event path in `otel.Build` decodes every event of a session at export. Measure on a 5 000-event session in 3.4 if the export's 2 s budget is at risk.

## Next Steps

1. Story 0236-td7: the agent-neutral transcript model. It unblocks the transcript half of 0220 and 0033's transcript stories.
2. A projection `v: 2`, if ever needed: the filler gains a `v < 2` scan, built then.
