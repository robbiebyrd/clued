---
id: 0042-xa0
title: Implement neutral transcript records in storage and readers
type: impl
status: complete
priority: "2"
created: "2026-12-23T14:26:09.224Z"
updated: "2026-12-24T01:31:19.367Z"
completed: "2026-12-24T01:31:19.367Z"
tags:
  - agents
  - transcripts
  - codex
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
  plans:
    - ["0041-he5", "parent"]
progress:
  "1":
    status: complete
    stories:
      - 0293-ana
  "1.1":
    status: complete
    stories:
      - 0293-ana
  "1.2":
    status: complete
    stories:
      - 0293-ana
  "2":
    status: complete
    stories:
      - 0294-a8a
      - 0295-ww8
  "2.1":
    status: complete
    stories:
      - 0294-a8a
  "2.2":
    status: complete
    stories:
      - 0295-ww8
  "3":
    status: complete
    stories:
      - 0296-3qi
  "3.1":
    status: complete
    stories:
      - 0296-3qi
  "3.2":
    status: complete
    stories:
      - 0296-3qi
  "4":
    status: complete
    stories:
      - 0297-0bo
  "4.1":
    status: complete
    stories:
      - 0297-0bo
  "5":
    status: complete
    stories:
      - 0298-imh
  "5.1":
    status: complete
    stories:
      - 0298-imh
  "5.2":
    status: complete
    stories:
      - 0298-imh
  "5.3":
    status: complete
    stories:
      - 0298-imh
  "6":
    status: complete
    stories:
      - 0299-fop
  "6.1":
    status: complete
    stories:
      - 0299-fop
  "6.2":
    status: complete
    stories:
      - 0299-fop
---

# Implement neutral transcript records in storage and readers

## Summary

**Goal:** Every transcript reader works from the neutral record of design 0041-he5, and a Codex line is stored with its exact text, so that Codex capture can be switched on.

**Problem:** The record types and both adapters are on main, but nothing uses them: lines do not name their agent, all readers still parse Claude Code's shape, and Codex's exact text has no place to go.

**Approach:** Store the record beside the line, move the readers in three steps, then add the original text and Clued Cloud. Stories C, D, E, F, H and G of the design; A (0290-spf) and B (0291-y6w) are done. Each step ships alone and leaves Claude Code output unchanged.

---

# Part 1 — Design

## Current State

**Done.** Story A (0290-spf, PR #120) put the output of every reader on synthetic Claude Code lines under `mind-palace/session/transcriptgolden`. Story B (0291-y6w, PR #124) added the record types, `agentline.Decode` and the Claude Code adapter. Story 0217-mo2 (PR #125) added the Codex adapter; it stays open only for more recordings. No reader and no writer uses a record yet.

**Checked in the code on main at 09a8426**, paths below `mind-palace/`:

- `agentline.Decode(agent string, seq int, line any) Record`; an empty agent is Claude Code, an unknown one gives a header and a note.
- `session.TranscriptLine` and `session.SubagentLine` have no `agent`. The three write methods set `line` and the fields around it with `$set` and remove nothing.
- `cli/session.go` `capturing` builds `agentstore( redact( sessionevents( store )))`. The daemon, the relay, import, the MCP tools and `server run` all use it.
- `session/remotesession` sends batches by number of lines only. `session/tail` limits subagent batches to 4 MiB; `session/catchup`, `session/backfill` and `session/export` have no byte limit.
- `session/mongosession` never returns `session.ErrTooLarge`; the driver reports a document above the limit as `driver.ErrDocumentTooLarge` or as a server error.
- `session/export` `importBundle` copies neither the session's agent nor fields it does not know.
- Nothing calls `codex.LimitsInput` yet. Story 0223 does.

**Clued Cloud** is a separate private repository. Its paths below come from the design (commit c580eee) and were not checked again for this plan.

## Decisions

- **The decorator is `session/agentline/linestore`; the adapters stay in `session/agents/claudecode` and `session/agents/codex`, the types in `session/agentline/record`.** — The design drew the adapters below `agentline/`, but PR #124 and #125 put them beside `limits.go` and gave the types a package that imports nothing of the module. So `session` itself can name `record.Record` without an import cycle.
- **The line field is `AgentLine *record.Record`, tagged `json:"-"`, and holds `Record.Stored()`.** — A typed field cannot be filled with the text by mistake: `Stored` is the one way to make it. The tag keeps it off the wire, as the design asks.
- **The server refuses a line that names another agent but no `cwd` in story C, together with the field.** — It is a check of the field, and then F and H do not both change that route for it.
- **The golden harness wraps its store with the new decorator in story C.** — The goldens then prove for every later story that no hidden field reaches an output.
- **D is two stories. The first moves `model`, `usage`, `search-text` and `embedding` and adds the guard to the eight unused enrichers. The second moves `activity-kind`, `tool-result-detail`, `system-record` and `error-flag`.** — The first four need one or two fields each and carry the helper the others need. The second four decide the timeline and hold all rules about calls, results and errors, so a reviewer sees them together.
- **`session.LineModel`, `session.LineTime` and `modeltrack.LineTime` stay where they are. `session.LineText` and `session.ResultText` go when their last reader has moved (story E).** — The raw branch of `LastModelBefore` still needs `LineModel`, and the timestamp is the same in both formats. The design wanted all four moved; moving code that stays in use gains nothing.
- **A system step with an error is tested before `turn_duration_ms`. Such a row is `api_error`, and turn statistics also count an `api_error` row that has a duration.** — From the notes of 0217: a failed Codex turn gives both events on one line. The order in the design would hide the error. No Claude Code line has both. The `api_error` rows are read with a query of their own, and only for a session of another agent: in one query they would use up the limit of 500 rows and change the statistics of a long Claude Code session.
- **An action without a name is a `result` when it has output or an exit code.** — From the notes of 0217: Codex can write the exit code of the model's own command on a separate item line without output. If that line were `other`, a command first reported as `running` would never get its outcome. A "subagent started" item has neither, so it stays `other` without a tool id, as the design wants.
- **Readers join by action id. An exit code on any line of an action overrules the status `running`; `running` alone is neither success nor failure.** — From the notes of 0217. Verification and the memory extractor would otherwise take an unfinished command for a passed one.
- **For a line with `agent` set, `error-flag` also stores the action id of a failed tool. `find_errors` and the hourly error counts take each action once.** — From the notes of 0217: a failed Codex command shows on up to three lines. For Claude Code nothing is added and nothing is counted differently, copied requests included. The design marks the hourly counts (rows 29 and 32) as unchanged, because both agents write a timestamp. This plan departs from that for `ErrorCounts` and only for lines with `agent`; `ActivityCounts` stays as it is.
- **`error-flag` looks for error text only in `Step.CheckedTexts`.** — From the notes of 0217: the instructions Codex injects contain words such as "Error:", so every session would be flagged.
- **A refused Codex call (`error.code: declined`) counts as rejected with the reason `other`.** — The record does not say who declined. `other` is a reason the enricher already knows.
- **The timeline row of a message between agents carries its `author`, and the digest joins it to the spawn call.** — From the notes of 0217: nothing else joins what a Codex subagent returned to the call that started it. The design says the digest does not change; without this change it would show no answer for a Codex subagent. Such a row is of kind `other`, which the digest does not read today. It reads them with a second query, and only for a session of another agent, so that they never push older rows out of the limit of 500 in a Claude Code digest.
- **On a row that is a call and also holds its result, the call's detail stays the detail; the result is in `result`.** — The design marks `activityOf` as unchanged, but today a result summary replaces the detail. For a Codex command that would hide the command, and two different commands with the same summary would be merged into one row.
- **Conversation rows need `native` `user` or `assistant`; a result is tested by `result_kind`; the summary of an injected step counts as its first part.** — From the notes of 0291. A copied request, an extension without a result kind and a compaction summary would each change Claude Code output.
- **A page does not show a result that has `injected`.** — From the notes of 0291: the adapter keeps the mark of an `isMeta` line on its tool results too. Today a page leaves out the whole line. A reader that looks only at the mark of a step would show these results.
- **`Activities` returns `agent_line.cwd` only on a line that names an agent.** — Claude Code rows then stay the same documents, in the store and on the server's route.
- **Reading the original text is a new method of `session.Store`, `OriginalLines`, not an optional interface.** — Every decorator embeds `session.Store`, so a method passes through all of them. An optional interface would be hidden by the first wrapper. The design forbids only a new write method, because that one would bypass capture rules.
- **Original lines are read from a sequence number on, and an answer ends at 4 MiB or 500 lines, with at least one line.** — A page of 500 originals could pass any sensible size, and a sequence number is a cursor that stays right while lines are added.
- **The new decorator retries a line that is too large, once without `original` and `agent_line`. A line refused again is named in one error, after the rest is stored.** — One place then serves the daemon, catch-up, backfill, import and the server, for MongoDB's document limit as well as for a server's body limit.
- **A server names the lines its own store refused: 413 `too_large` with their sequence numbers in `error.problems`.** — Today every such failure is 502, so a client could not tell it from an outage and would send the same batch at every hook. A plain 413 would not say which line was refused, nor that the others are stored.
- **The decorator counts the lines that have notes and logs each agent and `native` once per process.** — The design leaves this to the caller of `Decode`, and the stored form drops the notes. Without it nobody would see that a new Codex release writes a type the adapter does not know.
- **The client remembers a server's capability `transcriptLines` only when the answer is yes.** — A daemon runs for days. After a server upgrade it must find the capability without a restart.
- **`rollout_files` on the session is added with export and import (story H) and written by capture (0223).** — The import must copy it, and 0223 waits for H.
- **The three known Claude Code miscounts are not touched.** — The owner agreed to correct them, each as its own small change with its own golden diff, and never inside this work.

## Design

### Stories

| Story of the design | Sections here | Waits on |
|---|---|---|
| A, Claude Code goldens | none, done: 0290-spf | |
| B, types and the Claude Code adapter | none, done: 0291-y6w | |
| C, store the record: 0293-ana | 1.1, 1.2 | B, done |
| D, enrichers, first pull request: 0294-a8a | 2.1 | B, done |
| D, enrichers, second pull request: 0295-ww8 | 2.2 | 0294-a8a |
| E, queries and output: 0296-3qi | 3.1, 3.2 | 0295-ww8, and 0293-ana for the field `agent` |
| F, store and capture-side readers: 0297-0bo | 4.1 | 0293-ana |
| H, original text: 0298-imh | 5.1, 5.2, 5.3 | 0293-ana and, for shared files, 0297-0bo |
| G, Clued Cloud: 0299-fop | 6.1, 6.2 | 0293-ana, 0296-3qi, 0298-imh |

### What can run side by side

- **C and the first part of D start now, side by side.** C changes `session/model.go`, both stores, `cli/session.go`, the session API and `transcriptgolden/fixture_test.go`. D changes `session/agentline/stored.go`, a new file, and `session/enrichers`.
- **Then the second part of D beside F.** D stays in `session/enrichers` and `session/agents/claudecode/readers_test.go`. F changes `modeltrack`, `sidecar`, `redact/store.go` and both stores. Both change PROTOCOL.md, in different sections: D in 6.1.1 and 6.1.3, F at `POST /activities` and `excludePaths`. They share one name: F counts by `enrichments.error-flag.tool_use_id`, which D writes, as section 2.2 defines it.
- **Then E beside H.** E changes `query`, `render`, `summary`, `digest`, `sessionevents` and `session/text.go`. H changes the stores, `redact`, `remotesession`, the session API, `tail`, `catchup`, `backfill` and `export`. Both change PROTOCOL.md, in different sections: E in 6, H in 7.
- **Not side by side:** F and H both change `redact/store.go`, both stores and `sessiontest`. H therefore follows F, although the design needs only C for it. The parts of one story follow each other.

### How unchanged Claude Code output is proved

Every section keeps these three rules:

1. The files under `mind-palace/session/transcriptgolden/testdata` do not change, and the goldens pass on the memory store and on MongoDB. The command is `cd mind-palace && go test ./session/transcriptgolden/ && git diff --exit-code $(git merge-base origin/main HEAD) -- session/transcriptgolden/testdata && test -z "$(git status --porcelain -- session/transcriptgolden/testdata)"`. It compares the working tree with the point where the branch left main, so it also sees changes that are not committed and new files. Run it on the branch; on main after the merge it has nothing to compare. The MongoDB run needs `MIND_PALACE_TEST_MONGODB_URI`.
2. Sections 2.1, 2.2, 3.1 and 3.2 first add a test that runs the old reader on each line and the new one on its record and compares the two. Its lines are the 0290 fixtures, the shapes the goldens name, and `session/agents/claudecode/testdata/extra.jsonl`: only that file has an `isMeta` line with a tool result. The last commit of the pull request removes the old reader and that test; the goldens stay.
3. A test literal without a field that every real line has, such as an `assistant` line without `message.role`, gets the field. Its expected output does not change.

### Error Handling

- Conversion never blocks a write. A panic in an adapter stores the line with a header and no events, and the type of the line is logged once per process, never its content.
- A line of an unknown type, or a damaged one, is stored with what could be read. It is counted, and its agent, `native` and notes are logged once per process. Notes never quote the line.
- A line that a server's store refuses is named in the answer, and the client goes on with the next batch.
- A new client refuses to send Codex lines to a server without `transcriptLines: 1`, before it sends anything.
- An answer that names fewer originals than were sent is an error, so the caller sends the batch again later.
- A line that is too large even without its original is counted and skipped; the rest of the session is stored.

## Testing

- Unit tests per section, named below, first seen to fail.
- `sessiontest` runs each new store rule on the memory store and on MongoDB.
- The 0290 goldens in every section; the recorded Codex rollouts under `session/agents/codex/testdata/rollouts` for the Codex side.
- Reading every recorded rollout through every reader is story 0220-52i, not part of this plan. Here each reader is tested with the records that brought a rule about.

## Scope

**In scope:**

- Stories C, D, E, F, H and G of design 0041-he5

**Out of scope:**

- Capture, backfill and restore of Codex rollouts — plan 0033-tlp, stories 0223, 0224, 0225 and 0232
- Every reader on every Codex fixture — story 0220-52i
- What the design lists under "What can wait" — no reader needs it yet

---

# Part 2 — Implementation

**Architecture:** `agentline.Decode` turns a line into a neutral record. Readers call it when they read; a store decorator inside the redactor calls it when a line is written and stores the short form as `agent_line`. Codex lines also carry their exact text as `original`, masked in place. Readers move first; Codex capture is switched on by plan 0033-tlp, last.

**Tech Stack:** Go 1.26 (`mind-palace/`), MongoDB and the memory store, `httptest` for the server routes, the 0290 goldens and the recorded Codex rollouts.

## Constraints

- Claude Code output does not change in any section. The files under `session/transcriptgolden/testdata` stay as they are.
- Each section can be merged and released alone. Every push to main that touches the module is a release, so no section leaves a half state that a user could see.
- A record is made from its own line only. Nothing keeps state between lines.
- No new write method on `session.Store`: a wrapper that does not know it would bypass its own capture rules.
- A log names the type of a line, never its content.
- PROTOCOL.md changes in the same commit as a field, a route, a capability or a tool's answer.
- `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...` passes after every section; commits are signed off (`git commit -s`).
- Plans and stories change only through the `plan_*` and `story_*` tools or the CLI.

## Phase 1: Store the record (story C)

### 1.1: Line fields, written as one unit and hidden

**Files:**
- Modify: `mind-palace/session/model.go`
- Modify: `mind-palace/session/store.go`
- Modify: `mind-palace/session/memsession/memsession.go`
- Modify: `mind-palace/session/mongosession/mongosession.go`
- Modify: `mind-palace/session/sessiontest/sessiontest.go`
- Modify: `PROTOCOL.md`
- Test: `mind-palace/session/sessiontest/sessiontest.go`
- Test: `mind-palace/session/mongosession/mongosession_test.go`

**Depends on:** none

**Interfaces:**
- Consumes: `record.Record` (`session/agentline/record`, imports nothing of the module)
- Produces: On `session.TranscriptLine` and `session.SubagentLine`: ``Agent string `json:"agent,omitempty" bson:"agent,omitempty"` ``, ``Cwd string `json:"cwd,omitempty" bson:"-"` ``, ``AgentLine *record.Record `json:"-" bson:"agent_line,omitempty"` ``. The write methods keep their signatures. `ErrorLines` also returns `agent`.

- [x] **Step 1: Write the failing `sessiontest` cases** — `line fields are one unit`: a line written with `agent` and a record and written again without them has neither field, for `UpsertTranscriptLines`, `UpsertSubagentLine` and `UpsertSubagentLines`; `created_at` and `enrichments` stay. `line record is hidden`: `TranscriptLines`, `SubagentLines`, `FullSession` and `ErrorLines` return no `agent_line`, and `agent` only on a line that has one; `Unenriched` still returns the record, which is how the test sees it. `cwd is not stored`: no read returns the `cwd` a line was sent with.
- [x] **Step 2: Run them and see them fail** — `cd mind-palace && go test ./session/memsession`
- [x] **Step 3: Write the unit in both stores** — Each write sets `line`, `agent` and `agent_line` when present and removes them when absent (`$unset` in MongoDB). One list of these names per store, because 5.1 adds two.
- [x] **Step 4: Hide the record** — The two line reads, `FullSession` and the `session_full` view leave `agent_line` out. The view's definition is applied again by `Connect`, as today.
- [x] **Step 5: Test the view on MongoDB** — `TestSessionFullHidesTheRecord` reads a line with a record through `session_full` and finds no `agent_line`. — `cd mind-palace && MIND_PALACE_TEST_MONGODB_URI=mongodb://127.0.0.1:27017 go test -race ./session/...`
- [x] **Step 6: PROTOCOL.md** — The two line documents name `agent`, `agent_line` and `cwd`, who writes them and which reads leave them out; `POST /error-lines` returns `agent`.
- [x] **Step 7: Prove Claude Code output is unchanged and commit** — Nothing sets the fields yet, so every document stays as it is. — `cd mind-palace && go test ./session/transcriptgolden/ && git diff --exit-code $(git merge-base origin/main HEAD) -- session/transcriptgolden/testdata && test -z "$(git status --porcelain -- session/transcriptgolden/testdata)"`

**Validation:** `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`

### 1.2: The decorator computes the record

**Files:**
- Create: `mind-palace/session/agentline/linestore/linestore.go`
- Create: `mind-palace/session/agentline/linestore/linestore_test.go`
- Modify: `mind-palace/cli/session.go`
- Modify: `mind-palace/server/sessionapi/sessionapi.go`
- Modify: `mind-palace/session/transcriptgolden/fixture_test.go`
- Modify: `PROTOCOL.md`
- Test: `mind-palace/session/sessiontest/sessiontest.go`
- Test: `mind-palace/cli/session_events_test.go`
- Test: `mind-palace/server/sessionapi/sessionapi_test.go`

**Depends on:** 1.1

**Interfaces:**
- Consumes: `agentline.Decode`, `record.Record.Stored`, the fields of 1.1
- Produces: `func linestore.Wrap(inner session.Store) session.Store`, which fills `AgentLine` in the three write methods and passes everything else on. `func linestore.Noted() map[string]int` gives the number of lines with notes in this process, by agent and `native`; the daemon logs it when it stops. `capturing` becomes `agentstore( redact( linestore( sessionevents( store ))))`.

- [x] **Step 1: Write the failing tests of the package** — `TestEveryWriteCarriesTheRecord`: on all three methods the inner store gets `Decode(agent, seq, line).Stored()` and the line itself untouched. `TestARecordOfTheCallerIsReplaced`: a record the caller set is computed again. `TestUnknownAgent`: header with that name, no events. `TestAPanicStoresTheLine`: with a decoder that panics (a field of the store type, set by the test) the line is stored with a header and no events, and the log names the type, not the text. `TestLinesWithNotesAreCounted`: two lines of one unknown Codex type and a damaged line are stored; `Noted` has 2 and 1; each type is logged once, with its agent and notes and without any text of the line; a line without notes logs nothing.
- [x] **Step 2: Write the failing tests of the chain** — In `sessiontest`, both stores: a line with a secret, sent through `redact` around `linestore`, has the secret neither in `line` nor in `agent_line`. `sessiontest` must not import `sessionevents`: the tests of that package import `sessiontest`, which would be an import cycle. The full order is therefore tested in `cli`: `TestCapturingStoresTheRecord` writes a line with a secret through `capturing`, reads the record back with `Unenriched` and finds the secret in neither. `TestCapturingWithoutPublisherDoesNotWrap` keeps its assertion; only its comment changes.
- [x] **Step 3: Write the failing test of the route** — `TestCodexLineNeedsItsFolder`: `PUT /transcript-lines` and `PUT /subagent-lines` with `agent: codex` and no `cwd` answer 400 and store nothing; with `cwd` they answer as today; a line without `agent` needs none.
- [x] **Step 4: Implement** — A `native` comes from the line, so the log quotes it, cuts it at 64 characters and names at most 100 types per process; the rest is counted together. In remote mode the client computes a record too, and does not send it. That costs about 10 microseconds a line and keeps one chain for all callers.
- [x] **Step 5: Wrap the golden harness's store** — `seed` in `transcriptgolden/fixture_test.go` puts `linestore.Wrap` around its store.
- [x] **Step 6: Prove Claude Code output is unchanged** — Every line now has a record, and no golden shows it. — `cd mind-palace && go test ./session/transcriptgolden/ && git diff --exit-code $(git merge-base origin/main HEAD) -- session/transcriptgolden/testdata && test -z "$(git status --porcelain -- session/transcriptgolden/testdata)"`
- [x] **Step 7: PROTOCOL.md and commit** — The order of the wrappers, that the server computes its own record, and the 400 answer.

**Validation:** `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`

## Phase 2: Enrichers (story D, two pull requests)

### 2.1: Model, usage, search text and embedding

**Files:**
- Create: `mind-palace/session/agentline/stored.go`
- Create: `mind-palace/session/agentline/stored_test.go`
- Create: `mind-palace/session/enrichers/transcript_lines.go`
- Create: `mind-palace/session/enrichers/neutral_test.go`
- Modify: `mind-palace/session/enrichers/model.go`
- Modify: `mind-palace/session/enrichers/usage.go`
- Modify: `mind-palace/session/enrichers/search_text.go`
- Modify: `mind-palace/session/enrichers/embedding.go`
- Modify: `mind-palace/session/enrichers/attachment_extractor.go`
- Modify: `mind-palace/session/enrichers/code_language_detector.go`
- Modify: `mind-palace/session/enrichers/hook_linker.go`
- Modify: `mind-palace/session/enrichers/line_classifier.go`
- Modify: `mind-palace/session/enrichers/message_stats.go`
- Modify: `mind-palace/session/enrichers/skill_detector.go`
- Modify: `mind-palace/session/enrichers/thinking_stats.go`
- Modify: `mind-palace/session/enrichers/tool_use_summary.go`
- Test: `mind-palace/session/enrichers/model_test.go`
- Test: `mind-palace/session/enrichers/usage_test.go`
- Test: `mind-palace/session/enrichers/search_text_test.go`
- Test: `mind-palace/session/enrichers/embedding_test.go`

**Depends on:** none

**Interfaces:**
- Consumes: `agentline.Decode`, `(*record.Step).Text`, `(*record.Action).OutputText`, `record.StepFacts`, `record.MetricsFacts`
- Produces: `func agentline.OfDoc(d session.Doc) agentline.Record` decodes a stored or listed line from its `agent`, `seq` and `line`. `func agentline.LineText(r agentline.Record) string` is what `session.LineText` gives for a Claude Code line; of each injected part with `kinds` it takes the first `agentline.InjectedSearchChars` (1,024) characters. `func enrichers.EmbedText(doc session.Doc) (string, bool)` keeps its signature. In package `enrichers`: `func isClaudeCode(doc session.Doc) bool`.

- [x] **Step 1: Write the comparison test** — `TestNewReadersAgree`: for each 0290 fixture line, main file and subagent file, the result of each old reader equals the new one's, for the four enrichers and for `session.LineText`. The old functions are kept in the test file until the last commit.
- [x] **Step 2: Write the failing Codex tests** — `TestUsageOfACodexRequest`: input is `input_tokens` minus cache reads and writes, the context is all three, the message id is the response id, and `seq:<n>` without one. `TestUsageOfAnotherThread`: a record whose `thread_id` is not the line's `session_id` is not matched. `TestSearchTextOfInjectedParts`: 1,024 characters of each part, the person's text whole. `TestEmbeddingSkipsInjectedText`: injected text gives nothing, a Claude Code compaction summary is embedded as today. `TestModelOfACodexLine`: a `turn_context` line gives its own model.
- [x] **Step 3: Write the failing test of the guard** — `TestUnusedEnrichersSkipOtherAgents`: the eight enrichers of rows 10, 11, 15, 17, 18, 22, 24 and 26 do not match a line with `agent: codex`, and match a Claude Code line as before.
- [x] **Step 4: Run them and see them fail** — `cd mind-palace && go test ./session/enrichers ./session/agentline`
- [x] **Step 5: Move the four readers and add the guard** — A reader matches on the decoded line, never on `agent_line`. Usage is stored per request, not per turn: a sum over several requests could be charged the long-prompt price.
- [x] **Step 6: Remove the old readers, prove and commit** — `session.LineText` stays until 3.2. — `cd mind-palace && go test ./session/transcriptgolden/ && git diff --exit-code $(git merge-base origin/main HEAD) -- session/transcriptgolden/testdata && test -z "$(git status --porcelain -- session/transcriptgolden/testdata)"`

**Validation:** `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`

### 2.2: Timeline, results, system records and errors

**Files:**
- Modify: `mind-palace/session/enrichers/activity_kind.go`
- Modify: `mind-palace/session/enrichers/tool_result_detail.go`
- Modify: `mind-palace/session/enrichers/system_record.go`
- Modify: `mind-palace/session/enrichers/error_flag.go`
- Modify: `mind-palace/session/enrichers/rejections.go`
- Modify: `PROTOCOL.md`
- Test: `mind-palace/session/enrichers/activity_kind_test.go`
- Test: `mind-palace/session/enrichers/tool_result_detail_test.go`
- Test: `mind-palace/session/enrichers/system_record_test.go`
- Test: `mind-palace/session/enrichers/error_flag_test.go`
- Test: `mind-palace/session/enrichers/neutral_test.go`
- Test: `mind-palace/session/agents/claudecode/readers_test.go`

**Depends on:** 2.1

**Interfaces:**
- Consumes: `agentline.OfDoc`; `(*record.Step).ShownRole`, `CheckedTexts`, `ActionAt`; `record.ActionFacts`, `record.LineFacts`, `record.ErrorFacts`; `structpatch.Parse`
- Produces: The four result types keep their fields and names. Two additions, both absent for Claude Code: ``Author string `json:"author,omitempty" bson:"author,omitempty"` `` on `ActivityKindResult`, and `tool_use_id` on a `tool_failure` of a line with `agent` set (`enrichments.error-flag.tool_use_id`; 3.1 and 4.1 count by it). `func Rejection` and its texts leave `rejections.go`, which keeps the names of the reasons; the texts live only in `session/agents/claudecode/refusals.go`.

- [x] **Step 1: Extend the comparison test** — `TestNewReadersAgree` also covers the four enrichers, on the fixtures and on the lines of `readers_test.go`, copied requests with each role and compaction summaries included.
- [x] **Step 2: Write the failing tests of the timeline** — `TestActivityOfACompleteAction`: a hand-written action with call and result on one line gives `bash` with the command as detail and `is_error`; its output is in `tool-result-detail`. `TestActivityOfAnActionUpdate`: output or an exit code gives `result` with the tool id; "subagent started" gives `other` without one. `TestActivityOfAFailedTurn`: `api_error`, not `turn`. `TestActivityOfAnInjectedStep`: `other`, label `injected`; with an author the row carries it. `TestActivityKindOfEachCanonicalType`: deleted, moved and several files give `edit` with the first file; `script_exec`, MCP and waiting give `tool`.
- [x] **Step 3: Write the failing tests of results** — `TestResultDetailOfACodexCommand`: exit code, output and tool `bash`. `TestResultDetailOfSeveralFiles`: the diffs joined, the line counts summed. `TestNoDetailWithoutAResultKind`: a Claude Code result without a structured part is not matched, as today; an update that holds only an exit code is.
- [x] **Step 4: Write the failing tests of system records** — `TestSystemRecordOfACodexTurn`: subtype `turn_duration` with its milliseconds. `TestSystemRecordOfAFailedTurn`: subtype `api_error` with message and `duration_ms`. `TestSystemRecordOfACompaction`: subtype `compact_boundary`.
- [x] **Step 5: Write the failing tests of errors** — `TestErrorOfADeclinedCall`: `error.code: declined` is `tool_failure`, rejected, reason `other`, with its id. `TestInstructionsAreNoError`: injected text with "Error:" is not flagged. `TestFailedToolHasItsID`: only on a line with `agent` set.
- [x] **Step 6: Run them and see them fail** — `cd mind-palace && go test ./session/enrichers ./session/agents/...`
- [x] **Step 7: Move the four readers** — In the order of the design's rules, with the changes named under Decisions. The Claude Code subtypes keep their words for Codex lines, because the turn statistics and the timeline key on them.
- [x] **Step 8: Remove the old readers** — `session/agents/claudecode/readers_test.go` then compares with fixed expected values where it called an old enricher.
- [x] **Step 9: PROTOCOL.md, prove and commit** — Sections 6.1.1 and 6.1.3 name `author`, the one-line action and when an update is a result. — `cd mind-palace && go test ./session/transcriptgolden/ && git diff --exit-code $(git merge-base origin/main HEAD) -- session/transcriptgolden/testdata && test -z "$(git status --porcelain -- session/transcriptgolden/testdata)"`

**Validation:** `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`

## Phase 3: Queries and output (story E)

### 3.1: Queries

**Files:**
- Modify: `mind-palace/session/query/files.go`
- Modify: `mind-palace/session/query/verify.go`
- Modify: `mind-palace/session/query/budget_report.go`
- Modify: `mind-palace/session/query/activities.go`
- Modify: `mind-palace/session/query/query.go`
- Modify: `PROTOCOL.md`
- Test: `mind-palace/session/query/verify_test.go`
- Test: `mind-palace/session/query/budget_report_test.go`
- Test: `mind-palace/session/query/activities_test.go`
- Test: `mind-palace/session/query/query_test.go`

**Depends on:** 1.1, 2.2

**Interfaces:**
- Consumes: `agent` in the result of `ErrorLines` (1.1), without which a Codex line would be read as Claude Code's; `agentline.OfDoc`, `agentline.LineText`, `record.StatusRunning`; the enrichments of 2.1 and 2.2
- Produces: The methods of `query.Service` keep their signatures. ``Author string `json:"author,omitempty"` `` on `query.Activity`. `func newestRequest(lines []session.Doc) (request, bool)` and `func activityOf(l session.Doc) Activity` keep theirs.

- [x] **Step 1: Write the comparison test** — `TestQueriesAgree`: `newestRequest` and the text of `FindErrors` on the 0290 lines, old against new.
- [x] **Step 2: Write the failing tests of checks** — `TestCheckWithItsResultOnOneLine`: a `go test` whose row holds call and result has its exit code without a second line. `TestCheckThatStillRan`: a result with status `running` and a later line of the same id with exit code 1 gives `failed`; without the later line the check is `unknown`. `TestCheckInAnotherFolder`: a row with `agent_line.cwd` is placed by it, before `line.cwd` and the session's folder. The rows come from a stub store, because the real ones return `agent_line.cwd` only after 4.1.
- [x] **Step 3: Write the failing tests of errors, budget, timeline and turns** — `TestErrorsOnceByAction`: three flagged lines of one action give one hit; two Claude Code lines with the same id still give two. `TestNewestRequestOfACodexThread`: tokens from `Step.Metrics`, a record of another thread skipped, a side thread skipped. `TestCallKeepsItsDetail`: two commands with the same result summary stay two rows, each with its command. `TestTurnStatsCountAFailedTurn`: in a Codex session an `api_error` row with `duration_ms` counts as a turn, one without does not. `TestTurnStatsOfALongSession`: a Claude Code session with more than 500 `turn` and `api_error` rows gives the same statistics as before, and the store is asked for `turn` only.
- [x] **Step 4: Run them and see them fail** — `cd mind-palace && go test ./session/query`
- [x] **Step 5: Implement** — For a session of another agent `turnStats` asks a second time, for `api_error`, with a limit of its own. `usageTokens` stays for the status line's samples, which are not transcript lines.
- [x] **Step 6: PROTOCOL.md, prove and commit** — `find_errors`, `get_activities` (`author`, a call with its result) in section 6. — `cd mind-palace && go test ./session/transcriptgolden/ && git diff --exit-code $(git merge-base origin/main HEAD) -- session/transcriptgolden/testdata && test -z "$(git status --porcelain -- session/transcriptgolden/testdata)"`

**Validation:** `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`

### 3.2: Pages, event excerpts, memory notes and the digest

**Files:**
- Modify: `mind-palace/session/render/render.go`
- Modify: `mind-palace/session/sessionevents/transcript.go`
- Modify: `mind-palace/session/summary/extract.go`
- Modify: `mind-palace/session/digest/report.go`
- Modify: `mind-palace/session/text.go`
- Modify: `PROTOCOL.md`
- Test: `mind-palace/session/render/render_test.go`
- Test: `mind-palace/session/sessionevents/transcript_test.go`
- Test: `mind-palace/session/summary/summary_test.go`
- Test: `mind-palace/session/digest/digest_test.go`
- Test: `mind-palace/session/text_test.go`
- Test: `mind-palace/session/agents/claudecode/readers_test.go`

**Depends on:** 1.1, 3.1

**Interfaces:**
- Consumes: `session.TranscriptLine.Agent` (1.1), `agentline.OfDoc`, `agentline.Decode`, `(*record.Step).ShownRole`, `query.Activity.Author`, `query.Activity.Result`
- Produces: `func render.Build(in Input) Model` and `func summary.Material(sessionID string, acts []query.Activity) string` keep their signatures. `session.LineText` and `session.ResultText` are gone.

- [x] **Step 1: Write the comparison test** — `TestPagesAndExcerptsAgree`: `render.Build` and the excerpt of each 0290 line, old against new, with `{"raw": …}`, a top-level `text`, a list `content`, an `isMeta` line, and the lines `meta-result` and `meta-text-and-result` of `extra.jsonl`, whose results a page does not show.
- [x] **Step 2: Write the failing tests of the page and the excerpts** — `TestPageOfACodexSession` on the rollout `b-shell`: the prompt, the reply, each command and its output, no injected text and nothing twice from the event records. `TestExcerptOfACodexLine`: the text of the message; a line without a message uses today's fallback to the raw line; the event's type stays the line's `type`.
- [x] **Step 3: Write the failing tests of notes and digest** — `TestFailureOnOneLineIsListed`: a call that holds a failed result is an open error. `TestLaterSuccessClearsIt`: a later success of the same command clears it, and a result that is still `running` does not. `TestDigestShowsWhatASubagentReturned` on the rollout `d-subagent`: the task row's `Returned` ends with "3 lines.", joined by the author; a Claude Code task is still joined by its tool id. `TestDigestOfALongSession`: a Claude Code session with more than 500 rows, many of them `other`, gives the same report as before, and the store gets the same one query for it.
- [x] **Step 4: Run them and see them fail** — `cd mind-palace && go test ./session/render ./session/sessionevents ./session/summary ./session/digest`
- [x] **Step 5: Implement** — For a session whose agent is not Claude Code the digest calls `Activities` a second time, for kind `other`, with a limit of its own (`sessionScan`), and uses only the rows with an `author`. It finds the subagent's name in the `task_name` of the spawn call's output, and takes the last message of that author. The kinds of the first call stay as they are. An answer older than the newest 500 `other` rows is not shown.
- [x] **Step 6: Remove the old readers and helpers** — `LineText` and `ResultText` leave `session/text.go`; `Snippet` stays. `readers_test.go` calls the new ones.
- [x] **Step 7: Prove and commit** — `cd mind-palace && go test ./session/transcriptgolden/ && git diff --exit-code $(git merge-base origin/main HEAD) -- session/transcriptgolden/testdata && test -z "$(git status --porcelain -- session/transcriptgolden/testdata)"`

**Validation:** `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`

## Phase 4: Store and capture-side readers (story F)

### 4.1: Model, session fields, folders and store queries

**Files:**
- Modify: `mind-palace/session/modeltrack/modeltrack.go`
- Modify: `mind-palace/session/sidecar/sidecar.go`
- Modify: `mind-palace/session/redact/store.go`
- Modify: `mind-palace/session/memsession/memsession.go`
- Modify: `mind-palace/session/mongosession/mongosession.go`
- Modify: `PROTOCOL.md`
- Test: `mind-palace/session/modeltrack/modeltrack_test.go`
- Test: `mind-palace/session/sidecar/sidecar_test.go`
- Test: `mind-palace/session/redact/store_test.go`
- Test: `mind-palace/session/sessiontest/sessiontest.go`

**Depends on:** 1.2

**Interfaces:**
- Consumes: `agentline.Decode`, the fields of 1.1 and what the decorator of 1.2 stores in them; `enrichments.error-flag.tool_use_id` as 2.2 defines it (the test writes it by hand, so this section does not wait for 2.2)
- Produces: `func modeltrack.Lines(ctx context.Context, store session.Store, accountID string, lines []session.TranscriptLine, last string) (string, error)`, `func sidecar.Meta(d session.Doc) session.Doc` and the store methods keep their signatures. `Activities` returns `agent` and `agent_line.cwd` on a line that names an agent.

- [x] **Step 1: Write the failing tests of the capture side** — `TestModelOfCodexLines`: a `turn_context` line sets the session's model, once per change. `TestCodexLinesSetNoSessionFields`: `sidecar.Meta` gives nothing for a Codex line, because `claude_version` would name the wrong program. `TestExcludedFolderOfACodexLine`: lines sent one at a time with `cwd` in an excluded folder, without a hook event and split over two store instances, store nothing, on all three write methods; a later line of the same session with another folder stores nothing on the instance that saw the first.
- [x] **Step 2: Write the failing `sessiontest` cases** — `last model with and without records`: half of the lines have a record, half have none, and both kinds are found; a copied request is not. `activities name the folder of the record`: `agent_line.cwd` on a Codex line, no new field on a Claude Code line. `errors counted once by action`: three lines of one failed Codex action in one session are one in `ErrorCounts`, in the hour of the first; Claude Code lines are counted as today, and `ActivityCounts` does not change.
- [x] **Step 3: Run them and see them fail** — `cd mind-palace && go test ./session/modeltrack ./session/sidecar ./session/redact ./session/memsession`
- [x] **Step 4: Implement** — `LastModelBefore` reads `agent_line.model`, and for a line with neither record nor `agent` the raw path of today. The excluded-folder check asks both the `cwd` sent with the line and the record's `cwd`.
- [x] **Step 5: Run both stores** — `cd mind-palace && MIND_PALACE_TEST_MONGODB_URI=mongodb://127.0.0.1:27017 go test -race ./session/...`
- [x] **Step 6: PROTOCOL.md, prove and commit** — `POST /activities` names the two fields; `excludePaths` says that a Codex line is checked by the folder sent with it. — `cd mind-palace && go test ./session/transcriptgolden/ && git diff --exit-code $(git merge-base origin/main HEAD) -- session/transcriptgolden/testdata && test -z "$(git status --porcelain -- session/transcriptgolden/testdata)"`

**Validation:** `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`

## Phase 5: Original text (story H)

### 5.1: Store, mask and send the original text

**Files:**
- Create: `mind-palace/session/redact/text.go`
- Create: `mind-palace/session/redact/text_test.go`
- Modify: `mind-palace/session/model.go`
- Modify: `mind-palace/session/store.go`
- Modify: `mind-palace/session/memsession/memsession.go`
- Modify: `mind-palace/session/mongosession/mongosession.go`
- Modify: `mind-palace/session/redact/store.go`
- Modify: `mind-palace/session/remotesession/remotesession.go`
- Modify: `mind-palace/session/sessiontest/sessiontest.go`
- Modify: `mind-palace/server/sessionapi/sessionapi.go`
- Modify: `mind-palace/server/clued.go`
- Modify: `mind-palace/cli/server_run.go`
- Modify: `PROTOCOL.md`
- Test: `mind-palace/session/sessiontest/sessiontest.go`
- Test: `mind-palace/session/redact/store_test.go`
- Test: `mind-palace/session/remotesession/remotesession_test.go`
- Test: `mind-palace/server/sessionapi/sessionapi_test.go`

**Depends on:** 1.2, 4.1

**Interfaces:**
- Consumes: The unit rule and the hidden fields of 1.1; `requireAgentEvents` and `ErrServerTooOld` as patterns
- Produces: On both line types: ``Original string `json:"original,omitempty" bson:"original,omitempty"` `` and ``OriginalBytes int `json:"original_bytes,omitempty" bson:"original_bytes,omitempty"` ``. `session.Store` gains `OriginalLines(ctx context.Context, q OriginalQuery) ([]OriginalLine, error)` with ``OriginalQuery{AccountID string `json:"-"`; SessionID, SubagentID string; FromSeq, Limit int}`` (`sessionId`, `subagentId`, `fromSeq`, `limit` on the wire) and `OriginalLine{Seq int; Original string; OriginalBytes int}`. `const session.TranscriptLinesVersion = 1`; `Capabilities.TranscriptLines int` (`transcriptLines`); `var session.ErrOriginalsNotStored`. `func (r *redact.Redactor) JSONText(text string) (masked string, ok bool)`. `TranscriptLines bool` on `sessionapi.Options` and `server.CluedOptions`. Route `POST /transcript-lines/originals`.

- [x] **Step 1: Write the failing tests of masking in the text** — `TestTextIsMaskedInPlace`: for each recorded rollout line with a secret put into a string value, the result decodes to `Value` of the decoded line, and every byte outside the changed strings is the same. `TestSecretAfterANestedObject`: a secret after a closed nested object is masked; an earlier prototype missed exactly this. `TestGreedyPattern` and `TestEscapedQuote`: the result is valid JSON or `ok` is false. `TestOriginalIsDroppedWhenItDiffers`: the store drops an `original` that does not decode to the masked `line`, and keeps the line.
- [x] **Step 2: Write the failing `sessiontest` cases** — `originals are read in order`: by `FromSeq` and `Limit`, for the transcript and for one subagent; lines without an original are named with an empty one. `originals are hidden`: no whole-line read, no enrichment read and no `session_full` returns them. `a line rewritten without its original loses it`. `masking twice keeps the first length` in `original_bytes`. `a secret is in neither copy`.
- [x] **Step 3: Write the failing tests of the wire** — `TestOriginalsRoute`: the route follows the design's rule for it (Considerations); an answer ends at 4 MiB with at least one line; without the option the route is 404. `TestCapabilityFollowsTheOption`. `TestWriteAnswerNamesTheOriginals`: `{"upserted": n, "originals": m}`, `m` counts what was received, lines dropped by policy included. `TestCodexNeedsTheCapability`: against a server without it a batch with a Codex line fails with `ErrServerTooOld` before any request but `GET /capabilities`; Claude Code lines are sent; after the server is upgraded the same store sends. `TestMissingOriginalsAreAnError`: an answer without `originals`, or with fewer, is `session.ErrOriginalsNotStored`.
- [x] **Step 4: Run them and see them fail** — `cd mind-palace && go test ./session/redact ./session/memsession ./session/remotesession ./server/sessionapi`
- [x] **Step 5: Implement** — `ErrServerTooOld` names the feature it was asked for, instead of agent events only. `server run` sets the option, because its chain has the decorator. The enrichment reads leave `original` out.
- [x] **Step 6: Run both stores** — `cd mind-palace && MIND_PALACE_TEST_MONGODB_URI=mongodb://127.0.0.1:27017 go test -race ./session/...`
- [x] **Step 7: PROTOCOL.md, prove and commit** — The capability, both fields, the route, the write answer and `ErrServerTooOld`'s text, in the same commits. — `cd mind-palace && go test ./session/transcriptgolden/ && git diff --exit-code $(git merge-base origin/main HEAD) -- session/transcriptgolden/testdata && test -z "$(git status --porcelain -- session/transcriptgolden/testdata)"`

**Validation:** `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`

### 5.2: Size limits

**Files:**
- Create: `mind-palace/session/linebatch/linebatch.go`
- Create: `mind-palace/session/linebatch/linebatch_test.go`
- Modify: `mind-palace/session/store.go`
- Modify: `mind-palace/session/agentline/linestore/linestore.go`
- Modify: `mind-palace/session/mongosession/mongosession.go`
- Modify: `mind-palace/session/remotesession/remotesession.go`
- Modify: `mind-palace/remote/client.go`
- Modify: `mind-palace/server/sessionapi/sessionapi.go`
- Modify: `mind-palace/session/tail/artifacts.go`
- Modify: `mind-palace/session/catchup/catchup.go`
- Modify: `mind-palace/session/backfill/backfill.go`
- Modify: `mind-palace/session/daemon/daemon.go`
- Modify: `mind-palace/session/export/export.go`
- Modify: `mind-palace/cli/session.go`
- Modify: `PROTOCOL.md`
- Test: `mind-palace/session/agentline/linestore/linestore_test.go`
- Test: `mind-palace/session/mongosession/mongosession_test.go`
- Test: `mind-palace/server/sessionapi/sessionapi_test.go`
- Test: `mind-palace/session/remotesession/remotesession_test.go`
- Test: `mind-palace/remote/client_test.go`
- Test: `mind-palace/session/catchup/catchup_test.go`
- Test: `mind-palace/session/backfill/backfill_test.go`
- Test: `mind-palace/session/export/export_test.go`

**Depends on:** 5.1

**Interfaces:**
- Consumes: `session.ErrTooLarge`; the batching in `tail/artifacts.go`, which moves here
- Produces: `const linebatch.MaxLines = 500`, `MaxBytes = 4 << 20`, `MaxOriginalRequest = 12 << 20`. `func linebatch.Split[T session.TranscriptLine | session.SubagentLine](lines []T) [][]T` cuts by both limits; a line above the byte limit goes alone. `func linebatch.Trim[T session.TranscriptLine | session.SubagentLine](line T) T` drops `original` from a line whose own request would pass 12 MiB as encoded JSON. `type session.LinesTooLarge struct{ Seqs []int }` is an error that `errors.Is(err, session.ErrTooLarge)` recognises; the other lines of the batch are stored. Both line routes answer it with 413 `too_large` and the numbers in `error.problems`, and `remotesession` makes the same error from that answer. A 413 of `remote.Client` still wraps `remote.ErrTooLarge` and now also carries the `*remote.Error` with its `Problems`. `TooLarge int` on `catchup.Report`, `backfill.Stats`, `export.Imported` (`too_large`, left out when zero) and `tail.Counts`.

- [x] **Step 1: Write the failing tests of the limits** — `TestSplit`: by lines, by bytes, and one line alone. `TestTrimOfHTML`: a line whose text grows threefold when encoded loses `original` above 12 MiB and keeps it below. `TestMongoRefusesALargeLine`: a line above MongoDB's document limit is `session.ErrTooLarge` on all three write methods.
- [x] **Step 2: Write the failing tests of the retry** — `TestLargeLineIsStoredWithoutItsOriginal`: refused once, then stored without `original` and `agent_line`. `TestLineRefusedTwice`: the other lines of the batch are stored and the error names the one. `TestSessionGoesOn`: catch-up, backfill and import each store the rest and count one line; catch-up's offset passes it. `TestRefusedLineOnTheRoute`: both line routes, over a store that refuses one line, answer 413 with its number and store the rest; any other store failure is still 502. `TestSessionGoesOnOverTheWire` in `remotesession_test.go`: catch-up through the real session API over such a store counts the line, passes it, and does not send it again on the next run, for the transcript and for a subagent file.
- [x] **Step 3: Run them and see them fail** — `cd mind-palace && go test ./session/linebatch ./session/agentline/linestore ./session/catchup ./session/backfill ./session/export ./session/remotesession ./server/sessionapi ./remote`
- [x] **Step 4: Implement** — The decorator retries; the callers count. A plain `ErrTooLarge` does not name a line, so the decorator then writes the batch line by line. A `LinesTooLarge` from below it passes on without a retry, because a server has already tried again. A server that names lines is new enough to keep originals, so that answer needs no count of originals. Catch-up, backfill, import and the artifact mirror cut their batches with `linebatch.Split`. The daemon logs the session and the number of the line.
- [x] **Step 5: PROTOCOL.md, prove and commit** — The limits of a client's batches, what happens to a line that is too large, and the 413 with the refused numbers on both line routes (7.3). For Claude Code only a line that stopped a session's catch-up before behaves differently: it is now skipped. — `cd mind-palace && go test ./session/transcriptgolden/ && git diff --exit-code $(git merge-base origin/main HEAD) -- session/transcriptgolden/testdata && test -z "$(git status --porcelain -- session/transcriptgolden/testdata)"`

**Validation:** `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`

### 5.3: Codex export and import

**Files:**
- Modify: `mind-palace/session/model.go`
- Modify: `mind-palace/session/memsession/memsession.go`
- Modify: `mind-palace/session/mongosession/mongosession.go`
- Modify: `mind-palace/session/export/export.go`
- Modify: `mind-palace/session/export/run.go`
- Modify: `mind-palace/session/sessiontest/sessiontest.go`
- Modify: `mind-palace/cli/session.go`
- Modify: `PROTOCOL.md`
- Modify: `docs/session-capture.md`
- Test: `mind-palace/session/export/export_test.go`
- Test: `mind-palace/session/export/codex_test.go`
- Test: `mind-palace/session/sessiontest/sessiontest.go`

**Depends on:** 5.2

**Interfaces:**
- Consumes: `session.Store.OriginalLines`, `(*redact.Redactor).JSONText`, `linebatch.Split`
- Produces: `type session.RolloutFile struct{ ThreadID, Name string; FirstSeq int; Head string }` (`thread_id`, `name`, `first_seq`, `head`) and ``RolloutFiles []RolloutFile `json:"rollout_files,omitempty"` `` on `session.Session`; `UpsertSession` replaces the list when one is given and keeps the stored one otherwise. `LinesWithoutOriginal int` (`lines_without_original`, left out when zero) on `export.Result`. `export.Load`, `Run`, `Import` and the methods of `Bundle` keep their signatures.

- [x] **Step 1: Write the failing tests** — All with a session stored from a recorded rollout. `TestZipRoundTripKeepsEveryByte`: export without masking, import into an empty store, and every original, `original_bytes`, the session's agent and `rollout_files` are the same. `TestJSONLOfACodexSession`: the file equals the rollout byte for byte. `TestExportMasksTheOriginal`: stored without masking and exported by default, with an escaped quote, a `<private>` span and a greedy pattern, the zip and the JSONL hold no secret and only valid JSON. `TestExportWithoutAnOriginal`: the masked `line` is written and counted, and never unmasked text. `TestImportIntoAnExcludedFolder`: stores nothing, because the session's folder goes with each line.
- [x] **Step 2: Write the failing `sessiontest` case** — `rollout files are kept`: an upsert without the list keeps it, one with a list replaces it.
- [x] **Step 3: Run them and see them fail** — `cd mind-palace && go test ./session/export ./session/memsession`
- [x] **Step 4: Implement** — A Claude Code bundle has no originals, so its files stay as they are. The JSONL of a session with several rollouts holds their lines in the order of `seq`; the zip's `session.json` is what import reads.
- [x] **Step 5: PROTOCOL.md, docs/session-capture.md, prove and commit** — `cd mind-palace && go test ./session/transcriptgolden/ && git diff --exit-code $(git merge-base origin/main HEAD) -- session/transcriptgolden/testdata && test -z "$(git status --porcelain -- session/transcriptgolden/testdata)"`

**Validation:** `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`

## Phase 6: Clued Cloud (story G, a separate private repository)

### 6.1: Clued Cloud stores the record

**Files:**
- Modify: `clued-cloud: go.mod`
- Modify: `clued-cloud: the store chain in setupEvents`
- Modify: `clued-cloud: the session API's options`
- Test: `clued-cloud: the tests of setupEvents and of the session API`

**Depends on:** 1.2, 3.2, 5.3

**Interfaces:**
- Consumes: A release of this module that holds sections 1.2, 3.2 and 5.3; `linestore.Wrap`, `sessionapi.Options.TranscriptLines`
- Produces: `linestore` around Clued Cloud's `sessionevents` store. The capability `transcriptLines: 1`.

- [x] **Step 1: Write goldens of today's page and export first** — A synthetic session with an `isMeta` line, a `system` line with content and a copied request; the account export in both formats. They must not change in 6.1 and 6.2 for Claude Code.
- [x] **Step 2: Pin the release and add the decorator** — Test: a line sent to the route has `agent_line` in the database, made from the masked line.
- [x] **Step 3: Pass reads of originals through every wrapper** — The design's rule for the route holds here too. Test: a Codex line's original comes back through the whole chain.
- [x] **Step 4: Switch the capability on last** — Test: `GET /capabilities` names it, and a Codex line sent with its original comes back byte for byte.

**Validation:** `in the checkout of clued-cloud: its own CI commands`

### 6.2: Clued Cloud's page, account export and deployment

**Files:**
- Modify: `clued-cloud: web/render.go`
- Modify: `clued-cloud: export/export.go`
- Test: `clued-cloud: the tests of web and export`

**Depends on:** 6.1

**Interfaces:**
- Consumes: `agentline.OfDoc`, `(*record.Step).ShownRole`, `session.Store.OriginalLines`
- Produces: `lineViews` in `web/render.go` reads the record. The account export writes `original` and `original_bytes` on Codex lines in both formats.

- [x] **Step 1: Compare the page, old against new** — On the lines of the golden session: `isMeta` lines show as `user`, `system:*` lines are left out, copies are shown, all as today.
- [x] **Step 2: Test a Codex session** — The page shows prompt, reply, commands and output, and no injected text. The account export holds every original.
- [x] **Step 3: The owner deploys** — Clued Cloud is deployed by its owner. Until then a client refuses to send Codex lines to it. This must happen before the client release that captures Codex (0224-mcw).
- [x] **Step 4: Check the deployed server** — `GET /api/v1/session/capabilities` answers `transcriptLines: 1`.

**Validation:** `in the checkout of clued-cloud: its own CI commands`

## Acceptance Criteria

- [x] No file under `mind-palace/session/transcriptgolden/testdata` differs from the one 0290-spf added.
- [x] Every line written has `agent_line`, on both stores and all three write methods, and no whole-line output shows it.
- [x] Every reader of the design's table that is marked with step 2, 3 or 4 decodes the line through `agentline`, and the old readers are gone.
- [x] A Codex line keeps its exact text through store, server, export and import, or is reported.
- [x] A server without the capability is never sent a Codex line.
- [x] Clued Cloud answers `transcriptLines: 1` before a client release captures Codex.

## Self-Review

| Requirement | Delivered by |
|---|---|
| C: `agent`, `cwd`, unit rule, hidden fields, decorator | 1.1, 1.2 |
| D: rows 9, 12, 13, 19, 21, 23, 25, 27 and the guard | 2.1, 2.2 |
| E: rows 5 and 35 to 38, the memory extractor | 3.1, 3.2 |
| F: rows 1 to 3, 28, 30, 31, 33; of rows 29 and 32 only `ErrorCounts` | 4.1 |
| H: `original`, masking, route, capability | 5.1 |
| H: size limits, also for a line the server's store refuses | 5.2 |
| Notes counted, unknown types logged once | 1.2 |
| H: export and import, row 40 | 5.3 |
| G: decorator, capability, page, account export, deployment | 6.1, 6.2 |
| Join by action id, `running` and exit codes | 2.2, 3.1, 3.2 |
| Error step before duration; `CheckedTexts`; errors once by id | 2.2, 3.1, 4.1 |
| Author of a subagent's answer | 2.2, 3.1, 3.2 |
| Rows 6, 8 and 41, `rollout_files` written by capture | plan 0033-tlp: 5.3 and 7.3; row 8 for Codex can wait |

**Placeholder scan:** None. Section 6 names no line numbers, because Clued Cloud's repository was not read for this plan.
**Residual risk:** Rules for visible reasoning, images, API errors and legacy sessions follow Codex's source until 0217-mo2 has the recordings; a correction then touches the adapter, not a reader. Clued Cloud's page and export have no goldens yet, so 6.1 writes them first.

## Next Steps

1. 0293-ana and 0294-a8a start now, side by side.
2. After D and E: usage (0218-7ja) and every reader on the Codex rollouts (0220-52i), then plan 0033-tlp's capture.
