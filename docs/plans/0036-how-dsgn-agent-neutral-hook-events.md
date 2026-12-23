---
id: 0036-how
title: 'Agent-neutral hook events: one dispatcher, in-process listeners, an adapter per agent'
type: dsgn
status: complete
priority: "2"
created: "2026-12-22T15:07:55.602Z"
updated: "2026-12-23T00:03:58.607Z"
completed: "2026-12-23T00:03:58.607Z"
tags:
  - agents
  - codex
  - hooks
  - capture
  - design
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
    agenthooks: https://github.com/speakeasy-api/agenthooks
    kit-agenthook: https://pkg.go.dev/go.kenn.io/kit/agenthook
    otel-genai: https://opentelemetry.io/docs/specs/semconv/registry/attributes/gen-ai/
  plans:
    - ["0033-tlp", "blocks"]
sessions:
  - 59c992dc-7e02-4959-a73e-087c3c15b1de
  - 0b652a83-9f87-44b6-b56d-aa850fa8527d
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# Agent-neutral hook events: one dispatcher, in-process listeners, an adapter per agent

## Summary

**Goal:** Every hook clued serves (the guards, prime, status review, capture, context warming) is written once against an agent-neutral event. Claude Code and Codex reach it through one entrypoint, `mind-palace hook run --agent <agent>`, and adding an agent means writing one adapter.

**Problem:** clued's hooks are Claude Code hooks:

- `hooks/hooks.json` is written by hand.
- Each `mind-palace hook <name>` subcommand and the bash `event-relay` parse Claude Code's payload and print Claude Code's output.
- About 30 files read stored hook events by Claude Code event and tool names (`tool_name: "Bash"`, `PostToolUse` + `tool_input.file_path`).
- Plan 0033 would add Codex by hand-writing a second hook file and translating Codex payloads into Claude Code's shape, which makes Claude Code's format the schema for every agent.
- No code inside clued can react to hook events except by registering another hook command.

**Approach:**

- A new package `mind-palace/agenthook` owns a neutral event, a neutral response, a registry of listeners, and the dispatcher behind `hook run`.
- Per-agent adapters (Claude Code, Codex) are adapted from speakeasy-api/agenthooks v0.7.7 (MIT), copied with attribution rather than imported.
- The agents' hook configuration is generated from the listeners' declarations.
- Stored hook events keep their raw payload and gain a normalized `agent_event` sub-document, which the hook-event readers move to.
- The work is carried out as two implementation plans: the hook library first, the stored projection and its readers second (see Implementation split).

---

# Part 1 — Design

## Current State

**Hook registration.** `hooks/hooks.json` registers 29 Claude Code events.

- **Background relay.** Every event but `SessionStart` (28 of the 29) has an `async: true` entry running the bash `hooks/event-relay`.
  - **Local mode:** it posts to the daemon socket (bash, jq and curl, bounded; it never runs the shim or the binary) and appends to the WAL on failure.
  - **Remote mode:** it pipes to `mind-palace hook relay`.
  - On `SessionEnd` and `PreCompact` it also starts the memory engine detached.
  - `SessionStart` has no relay entry. `hooks/session-start` starts the daemon in local mode, where the event itself is not captured, and pipes the payload to `hook relay` in remote mode.
- **Other entries:**
  - `hooks/check-setup` (bash, synchronous).
  - `hooks/session-start` (bash, async; starts the daemon).
  - `hook status-review` on `SessionStart` and `UserPromptSubmit` (`--every 30m`).
  - `hook prime` on `SessionStart`.
  - `hook write-guard` on `PreToolUse` (`Write|Edit|MultiEdit|NotebookEdit|Bash|EnterPlanMode|ExitPlanMode`).
  - `hook peer-guard` on `PreToolUse` (`Write|Edit|MultiEdit|NotebookEdit`).
  - `hook stop-guard` on `Stop`.
- **Each subcommand speaks Claude Code itself:** it decodes Claude Code's JSON (`cli/hook*.go`, `hookguard/*`) and prints `hookSpecificOutput` or `decision: block`.
- **Layout test:** `plugin/hooks_layout_test.go` checks each hook is registered once.
- **Hooks of one event run side by side.** Claude Code starts an event's entries together, so today a `PreToolUse` costs the slower of write-guard and peer-guard, not their sum, and each hook has its own timeout. `guardDirs` (write-guard) and status-review call `os.Chdir`, which is safe only because each hook is its own process.

**Stored hook events.** There is no Go type. A hook event is the raw payload stored as a `session.Doc` in `hook_events`, stamped by `session/ingest` (`account_id`, `host`, `created_at`) and enriched under `enrichments.<name>`. The same collection also holds clued's own records: `SessionStateChanged`, `ModelChanged`, `MemorySaved`, `LimitsSampled` and snapshots. Those are read by `hook_event_name` in `MemoryEvents`, `LimitSamples` and `StateChanges`.

Readers that depend on Claude Code names:

- **Queries:**
  - `mongosession` and `memsession` `BashEvents` (`tool_name: "Bash"`, `tool_input.command`).
  - `FileEvents` (`PostToolUse` + `tool_input.file_path`, plus the `file-tracker` and `edit-diff-stats` enrichments).
  - `HookEventIDsByToolUse`, `PurgeContent` (`tool_input`) and `store.WithoutContent`.
- **Enrichers on hook events:** file-tracker, edit-diff-stats, bash-binaries, bash-outcome, tool-classifier, prompt-features and model.
- **Query functions:** `query.Peers`, `query.Files`, `query.SearchCommands` and `topCommands`.
- **Event and telemetry consumers:**
  - `session/otel`.
  - `sessionevents/hook.go` (the event hub's `hook` topic).
  - `livestate` and `modeltrack.EventModel`.
  - `session/daemon/daemon.go`, where `SessionEnd` triggers the OTel export.
- **Context warming:** `daemon/warm.go` and `session/warmroot.go` warm on `SessionStart`, `UserPromptSubmit`, `PostToolUse`, `FileChanged`, `Stop` and `CwdChanged`. They also keep warming each directory on a 60 s timer for 30 minutes after its last event.
- **Code sync:** `cli/hook_relay.go` `codeSyncRequest`.

Story 0236-td7 lists the transcript readers, which are out of scope here.

**Codex** (plan 0030, from docs fetched 2026-12-21):

- **Events:** 14, with a deliberately Claude-shaped payload and output.
- **Hooks run synchronously:** Codex parses `async` and skips it (agenthooks quirk #10).
- **Trust:** an edited hook is skipped until the user reviews it again.
  - agenthooks' `install/trust.go` reimplements Codex's trust hash. The hash covers the event name, matcher, command and timeout, not the script's contents.
  - Trust state lives in `$CODEX_HOME/config.toml` as `[hooks.state."<abs hooks.json>:<event label>:<group index>:<handler index>"] trusted_hash = …` (verified upstream against codex-cli 0.142.4, and observed on 0.179.0 by story 0209-tdt: the hash covers the event, matcher and handler settings with the command as written, not the script's content; the key's group and handler indexes mean reordering invalidates trust).
  - So trust is lost when the matcher, timeout or command changes, or when the entry's position in the file changes.
- **Shell calls:** Codex sends the shell command as an argv array (`["bash","-lc","ls -la"]`).

**Prior art:**

- **speakeasy-api/agenthooks v0.7.7** (MIT, Go, 10 agents):
  - A normalized event (`Kind`, `Session`, `Agent`, `Tool{ID, Name, Canonical, MCP, Input, RawInput}`, verbatim `Raw`), with kinds including `file.edited` and `model.request` / `model.response`.
  - 9 tool kinds.
  - Typed decisions per event kind, with a capability matrix. An unsupported ask falls back to `Policy.AskFallback`, which defaults to no decision.
  - Recorded payloads (12 Claude Code, 5 Codex) and a quirk registry.
  - Its decoders and encoders are unexported, reachable only through `Runner.Run`.
  - Its Codex event map and `DefinitionHash` know 11 Codex events.
- **go.kenn.io/kit/agenthook v0.71.0** (Apache-2.0):
  - Claude Code vocabulary only, no tool kinds.
  - A good install-ownership model: a marker in the command, an ownership sidecar, `ErrForeignHook`, and `Check` states ok / missing / outdated / untrusted / modified / disabled / foreign / unknown.
  - Its Codex check starts Codex's app-server.
  - The module needs Go 1.27.5 and pulls cloud SDKs.
- **No cross-agent hook standard exists.** The OpenTelemetry GenAI conventions name the shared concepts (`gen_ai.conversation.id`, `gen_ai.agent.id` / `name`, `gen_ai.tool.name`, `gen_ai.tool.call.id`), and `session/otel` already emits them.

## Decisions

- **One entrypoint, `mind-palace hook run --agent <agent> [--background]`, with listeners in-process.** — Robbie's call (approach A). Adding an agent is one adapter, and the guards, prime and the context collector become ordinary listeners. A daemon-hosted dispatcher was rejected: remote mode has no daemon, and a guard must not fail open when the daemon is down.
- **Listeners can answer the agent; background listeners only observe.** An answer can allow, deny or ask on a tool call, block a prompt, add context, keep the agent from stopping, or add a user-facing message. — Robbie's call. The guards are the main thing that has to work across agents.
- **Allow and ask stay in the response type. No listener of the first set uses them, and a reply that only adds context carries no permission decision.** — Robbie's call (2026-12-22): keep both. Today the guards print deny or context only. An explicit allow makes Claude Code skip its own permission prompt, so with `allow > none` in the merge rule one listener's allow would approve a call for all of them. The conformance suite therefore checks that context alone encodes no decision, and a listener that wants allow or ask gets its own review first.
- **clued owns the neutral event, the response, the listener registry, registration and storage. The Claude Code and Codex adapters are adapted from agenthooks v0.7.7 by copying, not importing.** — Robbie's call (option A, copy).
  - agenthooks' decoders and encoders are unexported, so importing forces a bridge through `Runner.Run`.
  - clued would use about a tenth of the module: none of the router, `Main`, the installer, MCP inventory, backfill, dedup, serve mode or the other 8 agents.
  - A 0.x API must not shape a stored schema.
- **Copied code keeps its MIT notice.**
  - Each copied or adapted file carries an attribution header naming agenthooks v0.7.7 and Copyright (c) 2026 Speakeasy.
  - The adapter folder holds `LICENSE.agenthooks` (the MIT text) and `UPSTREAM.md` (version, files taken, what changed).
  - NOTICE (both byte-identical copies) names it, and `plugin/license_test.go` checks all of it.

  — MIT requires the notice to travel with copies, and `go-licenses` only sees imported modules, so the release's THIRD_PARTY_LICENSES would miss copied code. MIT code under a compatible licence may be submitted under the DCO.
- **No code is copied from kit's agenthook.** Its install-ownership and check model (marker, ownership record, foreign hooks, check states with a reason and a next step) is adopted as a design and written fresh. — kit's code is bound to its own profiles and Codex app-server, and its module needs Go 1.27.5.
- **The neutral vocabulary follows agenthooks:**
  - Event kinds, including `file.edited` and `model.request` / `model.response`.
  - Its 9 tool kinds: `shell`, `file.read`, `file.write`, `file.edit`, `search`, `fetch`, `task`, `mcp`, `other`.
  - Field names come from the OpenTelemetry GenAI conventions where one exists; the mapping is a table in the schema.
  - Claude-only tools (`EnterPlanMode`, `ExitPlanMode`, `AskUserQuestion`, `Skill`) stay `other` and are matched by agent and native name inside the listener that needs them.

  — Robbie asked for a standardized structure. No hook standard exists, so OpenTelemetry names the shared concepts, and clued's OTel export already uses them. agenthooks' kinds are the most complete cross-agent vocabulary, and sharing them keeps a later switch to importing cheap.
- **clued adds kinds for events agenthooks leaves as `other`:** `cwd.changed`, `worktree.create`, `worktree.remove`, `agent.stop_failure`, `agent.interrupt` and `permission.denied`.
  - The Codex adapter also maps `Interrupt` → `agent.interrupt`, and `PreModelRequest` / `PostModelRequest` → `model.request` / `model.response` (carrying usage). agenthooks' Codex map lacks these.
  - Every other native event is `other`, with its native name.

  — Code sync, warming and live state react to these events by Claude Code name today.
- **Stored hook events keep the raw payload exactly as today and gain an `agent_event` sub-document (the projection).**
  - **It holds:** version, agent, kind and native name; the session's id, turn id, working directory, model, permission mode and source; the subagent; and the tool's call id, name, kind, MCP server and tool, the files touched with their operation, and the shell command.
  - **It holds no other content:** no prompt, tool input or response, assistant message, notification text or transcript path.

  — Robbie agreed: add, do not replace. Export and restore need the raw payload, and a later projection version can be recomputed from it wherever the payload was kept whole. A metadata-only capture (`WithoutContent` keeps only `tool_input.file_path`) or a redacted payload keeps only what the projection held at insert, which is why every new event gets its projection at insert from plan 1 on. Keeping content out keeps `WithoutContent`, `PurgeContent` and redaction simple. The working directory and model are in because `warmroot`, code sync and `modeltrack` read them, and metadata-only capture keeps them today. `command` is included because command search needs it. The redactor walks the whole document, so the command is redacted like the raw copy.
- **The projection is filled by a `session.Store` decorator.** Like `redact` and `sessionevents`, it wraps every session store that `cli` and `server run` open. On insert it fills `agent_event` when the document has none.
  - **Agent events:** computed with the adapter named by `clued_agent`. When that is absent, the agent is `claude-code`, which is every event written before Codex.
  - **clued's own records** (`SessionStateChanged`, `ModelChanged`, `MemorySaved`, `LimitsSampled`, snapshots) get `agent: "clued"`, kind `other` and their native name, so no reader mistakes them for Claude Code events.
  - **What this covers:** the daemon's ingest, WAL replay, `session import`, the relay, and older clients posting to a newer server.
  - **The server stays a bare transport:** the projection is a derived index field like `created_at`, holding no plan or story rule.
  - **Where it wraps:** every writer goes through `capturing()` in `cli/session.go` (the daemon, the relay, the commands, `sessionTools`, `server run`), so the decorator goes there. Peer-guard and the context sources open stores without it, but only read.
  - **Clued Cloud** does not open its store through `capturing()`: it builds its own decorator chain (`cloud/events.go`, `cmd/clued-cloud/main.go`) and runs its own enrichment loop. A pin bump is not enough; clued-cloud needs a change that wraps its store with the decorator (plan 1) and starts the fill job (plan 2). Each plan carries that clued-cloud change as a task.
  - **Order:** it wraps outside `redact`, so it projects from the full payload and redaction, `WithoutContent` and exclusion then treat the projection with the rest of the document. On a server, what an older client sent is already redacted, and the projection is computed from that.
  - **Built from walkable types only:** the projection is made of `map[string]any`, `[]any` and `string` values (numbers and booleans where needed), never structs or `[]session.Doc`. `Redactor.walk` descends only into `map[string]any`, `session.Doc`, `[]any` and `string`, and passes anything else through unredacted.
  - **It ships in plan 1.** It only adds a field, and no reader uses it until plan 2. A Codex event captured metadata-only during plan 1 would otherwise lose its paths: they live in `tool_input.command`, which `WithoutContent` drops.
  - **What it does not cover:** an older daemon writing straight to a MongoDB that newer machines share. Those events are filled by the job below, which is why that job runs again.

  — The builder check found documents that would never pass an ingest-time projection and would be invisible to the moved readers. A decorator closes every path at once.
- **The hook-event readers move to the projection.** Mongo queries filter on `agent_event.*`. Go readers that need content (bash-outcome's stdout, edit-diff-stats' old and new text, prompt-features' prompt) decode the raw payload through the adapter named by `clued_agent`; they never read Claude Code's fields themselves. — The adapter stays the only code that knows an agent's payload shape, which is the point of the library.
- **Enrichers decode the raw document through the adapter; they never depend on the stored projection.** An enricher's `Matches` and `Enrich` compute the event from the raw payload, with the adapter named by `clued_agent` (`claude-code` when absent). — The enrichment loop marks a document `_skipped` for good when `Matches` returns false (`session/enrich/loop.go`), so an enricher that read `agent_event` would skip, permanently, every event an older writer stored without one and every event still queued when plan 2 deploys.
- **file-tracker and edit-diff-stats are replaced by two new enrichers, `file-tracker-v2` and `edit-diff-stats-v2`, whose results are per-file arrays** (`files: [{file_path, op, …}]`).
  - A Codex patch can touch several files in one event.
  - New names, not a clear-and-recompute. The loop's watermarks live in memory, so there is nothing to reset. A new enricher is picked up for every event by the loop's normal passes and full sweeps. Older daemons sharing a database keep writing the old names, which no new reader reads.
  - The old two are removed in the same release. Their stored results stay unread; `session forget` and the retention rules clear them as today.

  — Readers must not handle two enrichment shapes, and a mixed-version shared database must not mix shapes under one name.
- **Events without a projection are filled by a job that runs again, not once.** An idempotent, batched job fills `agent_event` by the decorator's rule.
  - **Each pass:** it asks for hook events with no `agent_event` (a partial index makes this one indexed query when nothing is missing), fills a bounded batch, and repeats until none are left. Each write is conditional on the field still being absent.
  - **No lease and no cursor.** Two jobs on one database (server replicas, or daemons sharing a MongoDB) can only write the same value, and the conditional write makes the second a no-op. Duplicate work during the first pass is the only cost.
  - **When it runs:** in the background at daemon start (local mode) and at `server run` start, then again on an interval.
  - **Who starts it:**
    - the daemon;
    - `server.Clued`'s run path;
    - clued-cloud's own wiring (plan 2's clued-cloud task);
    - `mind-palace session migrate agent-events`, which runs one pass on a local store and reports progress.

  — Readers query only the projection. A dual-format reader would carry the Claude Code shape forever. Mongo queries may miss unfilled documents for the minutes a pass runs, which is acceptable. A done-marker would make the first pass the last, and every event an older daemon wrote to a shared database afterwards would stay invisible to the moved readers. The builder check found that `session.Store` has no lease or cursor operations, and nothing in the enrichment loop takes a lease today; idempotent writes make both unnecessary.
- **Remote readers keep working across client and server versions.**
  - **Where the readers run:** `FileEvents` and `BashEvents` run on the server (`/file-events`, `/bash-events`). The code that reads their results (`query.Files`, `query.Peers`, `query.SearchCommands`) runs on the client, through `remotesession`.
  - **New result shape:** plan 2 gives both routes typed result rows (path, op, tool, call id, session, subagent, agent; command, call id, session, agent), advertised in the existing `GET /api/v1/session/capabilities`.
  - **No compatibility window.** Robbie is the only user of the plugin and of clued.cloud, and breaking changes are allowed (2026-12-22). The server and client change in the same release, the legacy shape is not kept, and Clued Cloud is deployed with that release.
  - **New clients against an older server:** with the capability missing, `file_history`, peers and `search_commands` return an error naming the server's version and the one needed. They never return an empty answer, and there is no fallback reader.

  — The second builder check found that the reader change spans two processes. A typed wire shape keeps the shape change in one place. The error keeps a server that has not been redeployed from looking like an empty history.
- **`file_history` keeps reads, globs and listings.** The projection's `files[]` carries every file a tool touches:
  - **Ops:** `read`, `list`, `write`, `edit`, `delete` and `move`.
  - **Which events:** `tool.pre` for reads and listings, `tool.post` for changes.
  - **Which fields:** Claude Code's `Read`, `Glob` and `LS` paths (file-tracker's `file_path` falling back to `path`), and Codex's patch files.

  `FileEvents` keeps today's union: read and list ops from `tool.pre`, change ops from measured `tool.post`. `query.Peers` keeps filtering to writes and edits. — Today `query.Files` reports read, glob and ls in its `operations` map. Dropping them would change `file_history` for no reason.
- **The fill job is a service, not a method each store implements.** It scans and sets through generic store operations, as the enricher runner does with `UnenrichedAfter` and `SetEnrichment`. It is started only by the daemon, `server run` and a local CLI command. — A store persists what it is given; an adapter inside `mongosession` would break that rule, and each new store would have to repeat the logic. No `sessionapi` route starts it, so a token cannot start a store-wide job.
- **Transcript readers are out of scope.** Story 0236-td7 designs an agent-neutral transcript model. — Robbie's call.
- **The event hub's `hook` topic keeps its CloudEvents types** (`cloud.clued.hook.<native event>`). Their data gains the `agent_event` sub-document, described once in `agent-event.json` and written into each hook type's schema by a generator, with a test that keeps the copies in step. — An additive change: Clued Cloud and other subscribers keep working. None of the 30 hook schemas uses `$ref` today, so a cross-file reference would be new behaviour for every validator of the protocol; a generated copy needs none.
- **Answers combine with agenthooks' `All` rule:**
  - Every synchronous listener runs.
  - The strictest decision wins: deny > ask > allow > none, and continue > finish.
  - Added context is appended in listener order.
  - A stop-the-agent request is sticky.
  - Ties go to the earlier listener.

  — Guards must not cancel each other out, and peer-guard's warning must still reach the model when write-guard allows.
- **The adapter lowers what an agent cannot honour, using the copied capability table.** An ask on an agent without ask (Codex) becomes a deny. — clued's call, not agenthooks' default (which drops it to no decision): a listener that asks means "do not proceed without a person".
- **Listener failure is contained.** Each listener runs under its own deadline, with panics recovered. A failed or timed-out listener contributes no answer and is logged, so the dispatcher fails open. The dispatcher always prints a well-formed reply and exits 0, and the reply names the failed listener in a user-facing message where the agent has such a field. — This matches today's behaviour (a failing guard subcommand is a non-blocking error to Claude Code). Codex rejects unknown stdout, so an error must never reach stdout. The message replaces the error text Claude Code shows today when a guard exits non-zero: a guard that is down must not be silent.
- **`additionalContext` is budgeted per agent.**
  - The dispatcher holds a per-agent cap:
    - **Claude Code:** its limit, verified when built.
    - **Codex:** the `additionalContextLimit` clued writes on its entry.
  - Synchronous listeners run in declared priority order, and each receives the remaining budget on its context. Status review comes before prime.
  - Prime trims to its share with its existing cap: `Report.Capped` halves the longest section bodies at line breaks, and `CutText` cuts template output. Only the limit it is given changes, so its tests change only in the budget they pass.
  - The dispatcher truncates nothing silently: an over-budget answer is cut at the cap with a marker line.

  — Prime and status review used to be separate hooks with separate limits. Merged into one reply, they share one.
- **Synchronous listeners run one after another, and what that costs is measured, not assumed.**
  - The order is needed by the context budget, so it stays.
  - Claude Code overlaps an event's hooks today. In one process a `PreToolUse` costs write-guard plus peer-guard (whose own budget is 400 to 800 ms) and a `SessionStart` costs status review plus prime, against the slower of each pair now.
  - A benchmark compares wall time per event with the current subcommands. If an event is slower than today, the listeners that add no context run beside the ordered ones.
  - The Claude Code entry's timeout is the sum of its listeners' deadlines plus a fixed margin.
  - No listener changes process-wide state. The two `os.Chdir` calls are replaced by passing the directory, before the listeners move in-process: a listener past its deadline keeps running while the next one starts.

  — The design claimed one process instead of two as a saving. It saves a process start and adds the second listener's run time.
- **Registration is generated from listener declarations.**
  - **Claude Code:** `hooks/hooks.json` stays a checked-in file, written by `go generate` from the registry. A test fails when it is out of date.
    - Per event it holds at most one synchronous entry, whose matcher is the union of the synchronous listeners' tool kinds compiled to Claude Code tool names, and one `async: true` entry.
    - Bash entries that must run without the binary (`check-setup`, `session-start`) are declared as static entries in the same generator.
    - `SessionStart` is captured in both modes, by `session-start`: once the daemon answers (local mode), or at once (remote mode), it pipes the payload to `hook run --agent claude-code --background`. `SessionStart` gets no generated `async` entry, which would race the daemon's start and send every session's first event to the WAL.
  - **Codex:** one entry per event, with no matcher and a fixed timeout. The process runs the synchronous listeners, writes the reply, then detaches for the background listeners.

  — One source of truth. On Claude Code, a process only starts for a synchronous tool hook when some listener cares about that tool. On Codex, every hook is synchronous anyway, so one entry per event halves the processes. A Codex entry with no matcher and a constant timeout never changes when a listener's tool kinds change, so Codex's trust survives releases as long as the entries keep their positions.
  — Capturing `SessionStart` locally is Robbie's call (2026-12-22). Today only remote mode stores it.
- **Codex registration moves from bash to Go.** `mind-palace hook install|check|uninstall --agent codex` merges clued's entries into `$CODEX_HOME/hooks.json`.
  - **Launcher:** entries call the stable launcher, `<data>/bin/clued-hook hook run --agent codex`.
  - **Safe writes:** the installer follows `hooks/lib/settings.sh`'s rules in Go: mode kept, symlink written through, atomic replace, nothing left on failure.
  - **Ownership:** clued recognises its entries by the launcher path and an ownership record, keeps them grouped after the user's own entries, and reports foreign entries rather than taking them over.
  - `register-hooks --codex` calls it.
  - **Check:** `check` reports kit's states (missing / outdated / untrusted / modified / foreign, plus `unreachable` when the launcher's plugin root is gone) with a next step. It compares the copied `DefinitionHash` (extended to all 14 Codex events) against the trust table in `config.toml`. That is clued's own hash on both sides, so `check` catches drift and edits but cannot see Codex computing the hash differently; the proof that Codex agrees is its `/hooks` showing the entries Active without a review (story 0250-xbu), repeated after a Codex upgrade.
  - **Trust:** the installer also writes Codex's trust table, so clued's hooks run without a `/hooks` review. Robbie's call (2026-12-22).
    - For each entry it wrote, it sets `[hooks.state."<abs hooks.json>:<event label>:<group index>:<handler index>"] trusted_hash` in `$CODEX_HOME/config.toml` to that entry's `DefinitionHash`.
    - It touches only the state tables of its own entries, recorded in the ownership record. The rest of `config.toml` is kept byte for byte: the tables are edited in the text, not by re-serializing the file, under the same safe-write rules.
    - `uninstall` removes those tables with the entries.
    - `/clued-setup` and `register-hooks --codex` say that the hooks were registered as trusted, since the user no longer sees Codex's review.
    - After writing, `check` reads the table back and compares it with clued's own hash: a missing, stale or edited row is `untrusted` with `/hooks` or `register-hooks --codex` as the next step. A Codex version that hashes differently is invisible to `check` (both sides are clued's computation); that case shows only in Codex's `/hooks`, which is story 0250-xbu's manual check, repeated after each Codex upgrade.

  — Codex's hook set is generated from the same registry, and `check-setup` and the prime report can say exactly what to fix.
- **On Codex, background listeners self-detach.** After the synchronous part, `hook run` re-launches itself detached, with the payload on stdin, and exits 0 at once (the pattern from agenthooks' `detach.go`). — Codex's `SessionEnd` and `Interrupt` hooks time out after 1 s.
- **Guards on Codex tools.** The in-memory `Event` carries, per file, the edit's text: `Files []FileOp{Path, Op, From, Old, New, Hunks}` (never stored). `Hunks` is `[]Hunk{Before, Removed, Added, After}`, each hunk's context kept apart from its change. The Codex adapter fills it from the patch:
  - **Add** is a create, checked like `Write`.
  - **Update** is an edit, checked by its changed span:
    - each hunk is located in the file by its context and removed lines;
    - the changed span is the removed lines, or the insertion point for a hunk that only adds;
    - write-guard denies when that span meets the front matter, the H1 or a managed section. Context lines that merely sit next to a protected range do not count.
  - **Delete** and **move** of a managed document are denied, like the shell rule for those directories.

  Claude Code's `Edit` keeps today's check on its whole `old_string`: that is the text the model chose to replace. — A Codex patch carries about three lines of context. Checking context as old text would deny a body edit just below the H1 or the front matter that changes neither.

  The Codex shell command becomes a string: for `[sh|bash|zsh, -c|-lc, script]` it is the script; otherwise the argv is shell-quoted and joined. The same string is what write-guard's shell rules, `agent_event.tool.command` and command search see.

  `hookguard.CheckWrite` moves from Claude Code tool names to file operations and edit text. Its Claude Code behaviour must stay exactly as today, which the existing tests prove. — This rework lives here; story 0231-9nr no longer comes free.
- **`hooks/event-relay` shrinks to a wrapper.** It runs `scripts/clued hook run --agent claude-code --background`, and only if that cannot start (no binary yet, a failed download) appends the payload to the WAL as today. — An event is never lost while the shim is still downloading the binary on a first session.
- **The old subcommands are removed:** `hook write-guard`, `peer-guard`, `stop-guard`, `prime`, `status-review` and `relay`. `hook status` (the status line) stays; it is not a hook. — Breaking changes are allowed, so there are no aliases. `session-start` already refreshes an opt-in settings mirror from `hooks/hooks.json`, so a mirror moves to `hook run` at the next session.
- **The first listener set:**
  - **capture** (background, every event):
    - local mode: the daemon socket, or the WAL;
    - remote mode: store, transcript delta, code sync and the OTel export;
    - the memory engine on `session.end` and `compact.pre`.
  - **write-guard**, **peer-guard**, **stop-guard**, **status-review** and **prime**.
  - **context warming** (background, remote mode only): it warms the collector's cache for the event's working directory on `session.start`, `prompt.submitted`, file-changing `tool.post`, `file.edited`, `agent.stop` and `cwd.changed`, under ctxsource's existing warm claim.

  In local mode the daemon keeps warming, including its 60 s timer; its trigger reads `agent_event.kind`. — These are the hooks clued serves today plus the collector, the observer Robbie named. Remote mode has no daemon and today gets no warming at all. Doing it in every local hook process would duplicate the daemon's timer.
- **The work is two implementation plans, written when this design is approved.**
  - **The first** builds the hook library: the neutral event and response, the adapters, the dispatcher, the listeners (with the guard rework and the context budget), registration, removing the old subcommands, and the `event-relay` wrapper. Hook events are stored as today, plus `clued_agent` and the `agent_event` projection, which the store decorator adds on insert and no reader uses yet. The event protocol's `agent_event` addition ships with it, since the hub then carries the field.
  - **The second** moves the readers: the fill job for older events, the indexes, the readers and queries, the two v2 enrichers, and the typed remote rows with their capability.

  — Recommended by the adversarial review of 2026-12-22. The first plan gives Codex its guards, prime and capture and only adds fields to stored data. The second carries the risk (every reader, mixed client and server versions) and can be reviewed, released and, if needed, held back on its own. The decorator moved into the first plan after the second builder check: without it, Codex events captured metadata-only between the two plans could never get their file paths back.

### Rejected alternatives

- **A shared library with each hook kept as its own command** — No shared listener list; the collector would need its own hook command and a process per event.
- **The daemon runs the listeners and the hook command only forwards** — Remote mode has no daemon, and a guard would fail open whenever the daemon is down.
- **Import agenthooks and bridge through `Runner.Run`** — Its codecs are private, so every event needs a bridge per kind. Importing brings 8 unused agents, MCP inventory code that runs `claude mcp list`, and backfill and dedup state files, and couples clued to a 0.x API. Revisit when adding a third agent if upstream exports `Decode` / `Encode`.
- **Adopt agenthooks' types as clued's model and storage schema** — Stored data and the event protocol would follow a third party's pre-1.0 types.
- **go.kenn.io/kit/agenthook for the event model** — No tool kinds, Claude Code's vocabulary passed through, no capability table; the module needs Go 1.27.5.
- **Translate Codex hook events into Claude Code's shape** (plan 0030 / 0033 step 4.3) — Robbie wants agent-neutral readers, not Claude Code's format as everyone's schema.
- **Replace the stored raw payload with the neutral event** — Export and restore need the raw form, a projection change could not be recomputed, and agent-specific detail would be lost.
- **Compute the projection only at ingest** — Older clients, WAL replay, imports and clued's own records would never get one.
- **Readers that understand both the legacy shape and the projection** — Carries the Claude Code shape forever.
- **Return the first conclusive decision** (agenthooks' `Any` rule) — A warning listener after a deny would never run, and peer-guard's snapshot side effect would depend on order.
- **Matchers on Codex entries** — Every change to a listener's tool kinds would change the hash and silently skip the hook until the user reviews it again.
- **A one-time migration with a done-marker per store** — An older daemon writing to a shared database after the marker is set would leave events no moved reader ever finds.
- **A `MigrateAgentEvents` method on `session.Store`** — Puts an adapter inside each store and repeats the logic per store.
- **A lease and a stored cursor for the fill job** — No store has lease or cursor operations. Conditional, idempotent writes make concurrent passes safe without them.
- **Clear and recompute file-tracker and edit-diff-stats under their old names** — Watermarks are in memory, so nothing can be reset. Older daemons sharing a database would keep writing the old shape under the same name.
- **Enrichers that match on the stored projection** — The loop skips a non-matching document permanently, so events stored without a projection would never be enriched.
- **A client-side fallback reader for older servers** — That is the dual-format reader the design rejects. A clear version error is honest and temporary.
- **Treat a Codex hunk's context lines as replaced text** — Denies harmless edits next to protected ranges.
- **Run synchronous listeners side by side** — Keeps today's latency, but the context budget needs an order. Kept as the fallback for listeners that add no context, if the benchmark calls for it.

## Design

### Package layout

- **`mind-palace/agenthook/`:**
  - The neutral `Event`, `Response`, `ToolKind` and `Kind`.
  - The projection (`Projection(Event) session.Doc`), its JSON Schema, and the store decorator that fills it.
  - The `Adapter` interface, the listener `Registry`, and the dispatcher.
  - It has no dependency on `cli` or `hookguard`. Business logic stays in its packages; listeners are wired in `cli`.
- **`mind-palace/agenthook/claudecode/` and `mind-palace/agenthook/codex/`:** the adapters.
  - **Adapted from agenthooks v0.7.7:**
    - `codec.go`, `codec_claudecode.go` and `codec_codex.go`.
    - The tool-kind and MCP-name logic and `SynthesizeToolID` from `event.go`.
    - The Claude Code and Codex rows of `capability.go`.
    - The compiler from `matcher.go`.
    - `install/trust.go`'s `DefinitionHash`.
  - The quirk-registry entries for these two agents become comments beside the code they explain.
  - **Codex additions:** the patch parser (`apply_patch` → files with `add` / `edit` / `delete` / `move` and hunk text, as planned in 0033 step 4.3), the shell argv rule, and the three extra events.
- **`mind-palace/agenthook/register/`:** Claude Code `hooks.json` generation, and Codex install / check / uninstall.
- **`mind-palace/agenthook/agenthooktest/`:** a conformance suite every adapter passes: recorded payloads decode to golden events, each response kind encodes to golden replies, and payloads round-trip. Adapter number three is then tested the same way.
- **Listeners** live beside their logic (`hookguard`, `session/…`, `collect/…`) as small adapters from `agenthook.Event` to the existing functions, registered in one `cli` file.

### The neutral event

`Event` (in memory, full fidelity):

- **Identity:** `Agent` (`session.AgentClaudeCode` / `AgentCodex`, plus a variant), `Kind`, `NativeName` and `Time`.
- **`Session`:**
  - `ID` (`gen_ai.conversation.id`), `TurnID`, `CWD`, `TranscriptPath`.
  - `Model` (`gen_ai.request.model`), `PermissionMode`.
  - `Source` (startup / resume / clear / compact / fork) and `Reason`.
- **`Subagent`:** `ID` (`gen_ai.agent.id`) and `Type`.
- **`Tool`** (on tool kinds):
  - `CallID` (`gen_ai.tool.call.id`, synthesized when absent).
  - `Name` (`gen_ai.tool.name`, native), `Kind`, and `MCP{Server, Tool}`.
  - `Input` (a JSON object).
  - `Files []FileOp{Path, Op, From, Old, New, Hunks}`, with `Op` one of `read`, `list`, `write`, `edit`, `delete`, `move`.
  - `Command`, `Output` and `Error`.
- **Content:** `Prompt`, `LastMessage`, `Notification{Type, Message}`, `Compact{Trigger}`, `Usage` and `StopActive`.
- **`Raw`:** the verbatim payload.

The stored projection sits under `agent_event` with `v: 1`. It is the identity fields; `Session` without `TranscriptPath` and `Reason`; `Subagent`; and `Tool` without `Input`, `Output`, `Error` and each file's `Old`, `New` and `Hunks`. No content field is stored in it. It is built from `map[string]any`, `[]any`, strings, numbers and booleans only, so the redactor reaches every string in it.

Path fields are recorded as given. Every consumer validates them inline (`filepath.IsLocal` / `Clean` + prefix) where it uses them, per the repository rule.

### Listeners and the registry

A listener declares:

- a name and its event kinds;
- optionally, tool kinds and native tool names (for example write-guard: `file.write`, `file.edit`, `shell`, and Claude Code's `EnterPlanMode` / `ExitPlanMode`);
- the agents it supports (all by default);
- whether it runs synchronously or in the background;
- a priority (for ordering and the context budget) and a timeout;
- whether it is skipped when `CLUED_NO_CAPTURE=1` (today, every listener but write-guard is);
- optionally, its own rate rule (status-review's 30 minutes).

A synchronous listener is `func(ctx, *Event) (Response, error)`, with its context budget on `ctx`. A background listener is `func(ctx, *Event) error`.

The registry is built once in `cli` and feeds both the dispatcher and registration generation. Dependencies that cost time (stores, the network, the collector engine) are opened lazily by the listeners that need them.

### The dispatcher

`hook run --agent A [--background]`:

1. Read stdin, capped at the daemon's `maxBodyBytes` (16 MiB) and never lower, so no event the daemon accepts today is dropped.
2. Decode with A's adapter. An undecodable payload logs and prints A's no-opinion reply.
3. Select the listeners for the event's kind, tool and agent.
4. Run the synchronous ones in priority order, each under its deadline, passing the remaining context budget.
5. Merge their answers, lower what A cannot honour, encode, and write stdout.
6. Run the background listeners:
   - **Claude Code:** in the `--background` process, which the async entry runs.
   - **Codex:** in a detached child of the same process.

The process always exits 0, and logging never goes to stdout.

### Registration

**Claude Code.** The generated `hooks/hooks.json` replaces the hand-written one.

- Synchronous entries run `"${CLAUDE_PLUGIN_ROOT}/scripts/clued" hook run --agent claude-code`.
- Async entries run `"${CLAUDE_PLUGIN_ROOT}/hooks/event-relay"`.
- The static bash entries are included.
- `register-hooks --settings` keeps mirroring that file through the launcher.

**Codex.** One matcher-less entry per Codex event that some listener wants, running `<data>/bin/clued-hook hook run --agent codex` with a fixed timeout.

- `SessionStart` carries `additionalContextLimit`, sized for status review plus prime (0033 step 7.1).
- `hook check --agent codex`, `check-setup` and the prime report's `CLUED` section report the check state and its next step: `/hooks` to review, or `register-hooks --codex`.

### Storage, migration and readers

**The decorator.** It fills `agent_event` on insert, as decided above. The agent comes from `clued_agent`, which `hook run` adds to the event body from `--agent` (as plan 0030 specified); nothing guesses it from the payload.

**Indexes.** New indexes on `{account_id, agent_event.kind, created_at}` and on `agent_event.tool.files.path`.

**Readers that move:**

| Reader | Moves to |
|---|---|
| `BashEvents` | `agent_event.tool.kind: shell` and `agent_event.tool.command` |
| `FileEvents` | `agent_event.tool.files.path`: read and list ops on `tool.pre`, write, edit, delete and move ops on `tool.post` (today's union of file-tracker and measured `PostToolUse` events), and the `-v2` per-file enrichment arrays; typed rows over the wire |
| `BashEvents` (wire) | typed rows over the wire, as above |
| `HookEventIDsByToolUse` | `agent_event.tool.call_id` |
| `PurgeContent` and `WithoutContent` | also clear `agent_event.tool.command` |

Also moving:

- the 7 hook-event enrichers;
- the `query` peers, files and commands functions;
- `session/otel`, and the daemon's `SessionEnd` OTel export;
- `sessionevents/hook.go`;
- `livestate` and `modeltrack.EventModel`;
- the daemon's warm trigger and `warmroot`;
- `codeSyncRequest`.

clued's own records keep being read by `hook_event_name`, as today. The memsession and Mongo stores change together and stay under `sessiontest`.

**The fill job.** A service beside the enricher runner. It asks for hook events that have no `agent_event` (a partial index), in bounded batches, and sets the projection by the decorator's rule with a write conditional on the field still being absent. It runs again on an interval after a pass finds nothing left. On a clued server it runs inside `server run` against its own store, so no `sessionapi` route is needed. Clued Cloud starts it from its own wiring. `mind-palace session migrate agent-events` runs one pass on a local store and reports progress.

### Effect on plan 0033 (Codex capture)

| Story | What changes |
|---|---|
| 0219-dul | The payload translator becomes the Codex adapter, with the patch parser. |
| 0227-zy3 | Registration becomes the Go installer. |
| 0231-9nr | The guard rework is in this design. |
| 0222-7wb | Ingest stores raw + projection. |
| 0220-52i | The hook-event half is done here. |
| 0230-5y5 | Prime for Codex becomes the prime listener with Codex's encode and budget. |

These stories are updated to point here once this design is approved. 0033's transcript stories (0217, 0218, 0223–0225) wait on 0236-td7.

### Implementation split

Two `impl` plans, each linking this design as `parent`, written when the design is approved.

**Plan 1, the hook library.** Stored data only gains fields.

- `mind-palace/agenthook` (event, response, registry, dispatcher, context budget), the Claude Code and Codex adapters with attribution and licence checks, and the conformance suite.
- First of all: the `os.Chdir` calls removed from `guardDirs` and status-review.
- The listeners: capture, write-guard (reworked to file operations), peer-guard, stop-guard, status-review, prime, and remote-mode context warming.
- `hook run`, the old subcommands removed, the `event-relay` wrapper, `session-start` delivering `SessionStart` in both modes, and the two benchmarks (synchronous wall time per event, the background path).
- The generated Claude Code `hooks/hooks.json`; the Codex installer (with the trust table), check and uninstall.
- Hook events stored as today plus `clued_agent` and `agent_event`: the projection, its schema and the store decorator in `capturing()`. Codex events are captured with their projection, but the readers do not serve them yet.
- The event protocol's `agent_event` addition: `agent-event.json`, the generated copies in each hook type's schema, goldens, `docs/events/asyncapi.yaml` and PROTOCOL.md.
- A clued-cloud change: its store wrapped with the decorator.
- Carries 0033's stories 0219-dul, 0227-zy3, 0230-5y5, 0231-9nr and the capture half of 0222-7wb.
- Only the Codex installer is gated on 0033 step 1.2 (what Codex's trust hash covers).

**Plan 2, the projection and its readers.** Depends on plan 1.

- The fill job and the indexes.
- The readers, queries and enrichers listed above, on both stores under `sessiontest`. Its first task repeats the grep for Claude Code hook fields (`tool_input`, `tool_name`, `hook_event_name`, `tool_response`, `tool_use_id`) and settles any file the list above misses.
- `file-tracker-v2` and `edit-diff-stats-v2`; the old two removed.
- The typed rows for `/file-events` and `/bash-events`, their capability, and the version error in `remotesession`.
- The daemon's warm trigger reading `agent_event.kind`.
- PROTOCOL.md for the routes and the capability.
- A clued-cloud change: start the fill job, and upgrade Clued Cloud before the client release that needs the capability.
- Release order: the fill job first, the readers once it has passed over the store. On a large store that is two releases.
- Carries the rest of 0222-7wb and the hook-event half of 0220-52i.

Until both plans are written, stories 0219, 0220, 0222, 0227, 0230 and 0231 should not be started from plan 0033 as they stand.

### Error Handling

- **A listener error, timeout or panic:** that listener gives no answer, a line goes to the hook log (never stdout), and the reply names the listener in its user-facing message. The dispatcher still prints a valid reply and exits 0.
- **An undecodable payload or unknown agent:** the agent's no-opinion reply.
- **Background capture failure:** the WAL locally, as today; remotely, the relay's own WAL.
- **The binary unavailable:**
  - background events: the `event-relay` wrapper's WAL fallback;
  - synchronous events: no answer, as a missing binary gives today.
- **A Codex install that cannot write:** the original file is left as it was, and the error names the file.
- **The fill job:** a failed batch ends the pass, and the next pass resumes from the cursor. An event whose payload the adapter cannot decode gets kind `other` with its native name, so it is not scanned forever.

### Edge Cases

- **A Codex `apply_patch` touching several files:** one event with several `files[]` entries. The `call_id` stays unique, so `tool.pre` and `tool.post` still pair.
- **Payloads without a tool-call id:** the id is synthesized deterministically (`SynthesizeToolID`), so pre and post still pair.
- **Claude Code `Stop` hooks:** stop-guard's synchronous entry is never async; Claude cowork drops async `Stop` hooks (quirk #1). Capture on `agent.stop` rides the async entry and may be dropped under cowork, as it is today.
- **Codex `SessionEnd` and `Interrupt`:** the 1 s timeout means background work detaches before doing anything.
- **Stop loops:** stop-guard keeps today's rule, reading `Event.StopActive`.
- **Events from a newer agent version:** unknown fields stay in `Raw`, and an unknown event name is kind `other`.
- **The user's own Codex entries:** a hand-edited clued entry is reported as `modified` or `foreign`, never silently replaced. User entries inserted before clued's group shift its position and lose trust; `check` reports `untrusted`, and `register-hooks --codex` writes the trust table again for the new positions.
- **A `config.toml` that does not parse, or is missing:** a missing file is created with clued's state tables only; one that does not parse is left untouched, the hooks are still registered, and `check` reports `untrusted` with `/hooks` as the next step.
- **An older daemon writing to a shared MongoDB:**
  - its events have no projection until any newer process's fill job passes, then appear in every reader;
  - its enrichers keep writing the old enrichment names, which no new reader reads;
  - the v2 enrichers enrich its events from the raw payload either way.
- **A newer client writing to an older server:** the server stores `agent_event` as one more field, and its readers still use the raw fields.
- **A newer client reading from an older server:** `file_history`, peers and command search report that the server is too old, naming both versions.
- **An older client reading from a newer server:** not supported. Its file history and command search break until the plugin updates, which it does at the next release.
- **A listener still running at its deadline:** it contributes no answer. The next listener starts, the reply is written, and the process exits with the late one.
- **`SessionStart` when the daemon does not come up:** `session-start` stops waiting after its existing bound and the capture listener appends the event to the WAL, as for any other event.

## Considerations

- **Security:**
  - **Hook payloads** arrive from the agent the user runs, as today. Paths in them are validated inline at each point of use.
  - **The projection** carries no prompt or tool content except the shell command, which passes through the redactor with the rest of the document and is cleared by `WithoutContent` and `PurgeContent`.
  - **The per-file edit text** stays in memory.
  - **Copied code** is reviewed line by line like any other code. No network, subprocess or MCP-inventory code is copied.
  - **The Codex installer** writes only clued-marked entries, under the safe-write rules. It marks only those entries as trusted in Codex's trust table, which skips Codex's own review of them: setup says so, the hash is of the entry clued just wrote, and `uninstall` takes the trust back out.
  - **A failed guard** is named to the user in the reply, never only in a log.
  - **The fill job** is started only by the daemon, the server and a local command; no HTTP route starts it.
  - **Licensing:** MIT attribution, as decided above.
- **Performance:**
  - **Synchronous Claude Code tool hooks** start a process only when some listener's matcher matches.
  - **Dependencies** are opened only by the listeners that need them.
  - **A `tool.pre` reaching write-guard and peer-guard** saves a process start but runs the two one after the other, where Claude Code overlaps them today. A benchmark compares wall time per event against the current subcommands, for `PreToolUse` and `SessionStart`; an event must not get slower.
  - **The background path in local mode** is bash, jq and curl today, with no shim. The wrapper adds the shim and a Go start to each of 28 events: about 100 ms for the shim's locate and about 170 ms for shim plus Go start (five runs each on 2026-12-22, one machine; today's path was not timed). Plan 1 benchmarks both. If the new path is materially slower, the wrapper keeps the curl post to the daemon for capture and starts `hook run --background` only for events another background listener wants.
  - **Codex** costs one process per event, plus a detached child only when a background listener applies.
  - **The fill job** is batched, runs in the background, and costs one indexed query (a partial index on a missing `agent_event`) when nothing is missing. Concurrent passes can duplicate work only during the first fill.

## Testing

- **Adapter conformance (`agenthooktest`):**
  - Payloads decode to golden events: agenthooks' 12 Claude Code and 5 Codex recorded payloads, plus the fixtures recorded for 0208-8fw.
  - Every response kind encodes to golden replies per agent, including lowering ask to deny on Codex.
  - Codex's no-opinion reply is empty stdout.
  - `DefinitionHash` matches upstream's test vectors, plus the three added events.
  - The patch parser handles add, update (with each hunk's context kept apart from its change), delete, move, and a `..` path (returned as written, for callers to validate).
  - write-guard allows a Codex body edit whose context lines touch the H1 or the front matter, and denies one whose removed or inserted lines do.
  - The shell argv rule is tested.
- **The dispatcher:**
  - the merge rule, priority order and context budget;
  - per-listener deadlines and panic recovery;
  - a failing listener leaves the others' answers unchanged;
  - background listeners never affect stdout;
  - the exit code is always 0;
  - `CLUED_NO_CAPTURE`;
  - a reply that only adds context carries no permission decision, on both agents;
  - a failed listener is named in the user-facing message;
  - a 16 MiB payload is accepted;
  - no listener changes the working directory (the guard and status-review tests run from a directory other than the one the payload names).
- **Registration:**
  - The generated `hooks/hooks.json` matches the checked-in file, and `hooks_layout_test` still finds each hook once.
  - The Codex installer:
    - is idempotent (a second run is byte-identical);
    - keeps the user's own entries;
    - writes through a symlink;
    - leaves the original on failure;
    - produces commands identical across two plugin roots;
    - reports foreign, modified and untrusted entries;
    - writes a trust table Codex accepts (the hashes match upstream's vectors) for its own entries only, and leaves a `config.toml` with comments, other tables and the user's own `hooks.state` entries byte-identical elsewhere;
    - writes the trust table again after its entries change position;
    - removes its state tables on uninstall;
    - leaves a `config.toml` that does not parse untouched.
- **Listeners:**
  - The existing guard, prime, peer-guard and status-review tests run through `hook run --agent claude-code`, with today's inputs and expected outputs unchanged.
  - The same tests run again with Codex payloads: an `apply_patch` that creates, edits, deletes and moves a managed document, and shell argv commands.
- **Storage:**
  - `sessiontest` gains:
    - **decorator cases:** agent events, clued's records, a missing `clued_agent`, a metadata-only Codex patch that keeps its paths in the projection, and a secret in a command or path inside `agent_event` that the redactor masks;
    - **fill-job cases:** existing events, an event inserted without a projection after the first pass (an older writer), an undecodable payload, and two jobs running at once writing each event once.
  - The v2 enrichers enrich events stored without a projection.
  - The remote routes:
    - typed rows with the capability;
    - the version error for a newer client against an older server.
  - `file_history` keeps reads, globs and listings: the existing `query.Files` tests pass unchanged.
  - Readers' tests run on Claude Code and Codex events through the projection.
  - Mongo variants run when `MIND_PALACE_TEST_MONGODB_URI` is set.
  - Each schema gets its golden, per the catalogue rule.
  - Every hook type's schema carries the same `agent_event` definition as `agent-event.json`.
- **Plugin (`go test ./plugin/`):** the `event-relay` wrapper in local and remote mode, including the WAL fallback when the binary is missing, a `SessionStart` stored once in local mode (daemon already up, and started by the hook) and once in remote mode, and a benchmark of the wrapper against the current relay.
- **Manual:** `scripts/verify-prime.sh` still passes with real `claude -p` sessions. A Codex end-to-end check joins 0233-2so.

## Scope

**In scope:**

- `mind-palace/agenthook`: event, response, registry, dispatcher, projection decorator, schema, and the conformance suite.
- The Claude Code and Codex adapters adapted from agenthooks v0.7.7, with attribution and licence checks.
- `hook run` (the old subcommands removed) and the `event-relay` wrapper.
- The generated Claude Code `hooks/hooks.json`, and Codex install / check / uninstall in Go with the stable launcher and Codex's trust table.
- The listeners: capture, write-guard (reworked to file operations), peer-guard, stop-guard, status-review, prime, and remote-mode context warming.
- The `agent_event` projection, the fill job (including the two enrichments), and the hook-event readers listed above.
- Documentation: PROTOCOL.md (sections 2 and 4), `docs/events/asyncapi.yaml`, the event catalogue schemas, `docs/agents.md`, and the README's hook section (which says `SessionStart` is not relayed).

**Out of scope:**

- **Transcript readers and an agent-neutral transcript model** — story 0236-td7.
- **Agents beyond Claude Code and Codex** — the adapter interface and conformance suite make each a separate change; revisit importing agenthooks then.
- **Codex on native Windows** — plan 0031-qi8.
- **OpenCode / OpenClaw-style in-process plugins** (agenthooks' serve mode) — no current agent needs them.
- **A neutral CloudEvents type set** (`cloud.clued.agent.<kind>`) — the additive schema change covers current consumers.
- **An upstream PR exporting agenthooks' `Decode` / `Encode`** — an optional follow-up.
- **Codex rollout (transcript) capture** — plan 0033's transcript stories, after 0236-td7.

## Open Questions

- [x] **Should `hook install --agent codex` also write Codex's trust table?** Yes: for its own entries only, removed on uninstall (see Decisions). — Robbie, 2026-12-22
- [x] **Does a detached background child survive Codex's 1 s `SessionEnd` / `Interrupt` timeout** on macOS and Linux (process group, stdin hand-off)? — builder, with story 0209-tdt — On Linux with codex-cli 0.179.0, yes when started with `setsid nohup … </dev/null`: Codex kills the hook and its process group at the timeout, so a plain `&` child dies and a `setsid` child survives (observed for both events; macOS not tested). See `mind-palace/session/agents/codex/testdata/README.md`.
- [x] **What do Codex's `Interrupt`, `PreModelRequest` and `PostModelRequest` payloads look like?** Confirm from recorded fixtures before mapping them. — builder, with story 0208-8fw — Recorded from codex-cli 0.179.0 under `mind-palace/session/agents/codex/testdata/hooks/` (`h-interrupt` for `Interrupt`; every scenario for the model requests: `kind` is `sampling` or `foreground_compaction`, and `PostModelRequest` adds `token_usage` and `response_id`).
- [ ] **What is Claude Code's current cap on a hook's `additionalContext`?** Verify before setting the budget. — builder
- [x] **Should `SessionStart` be captured in local mode?** Yes: `session-start` delivers it through `hook run --background` once the daemon is up (see Decisions). — Robbie, 2026-12-22
- [x] **Keep allow and ask in the response type with no listener using them?** Yes, both are kept (see Decisions). — Robbie, 2026-12-22
- [ ] **Can the fill job write a top-level `agent_event` through the enricher plumbing** (`UnenrichedAfter` and `SetEnrichment` write under `enrichments.<name>`), or does it need one generic pair of store operations (scan events missing a field, set a field)? New operations join `sessiontest`. — builder, plan 2
- [ ] **How large is `hook_events` on Clued Cloud**, and how long do the first pass and the index builds take there? It decides whether the fill job and the readers ship in one release or two. — builder, plan 2
- [x] **How long is the compatibility window for the legacy `/file-events` and `/bash-events` shape?** None: Robbie is the only user and breaking changes are allowed. — Robbie, 2026-12-22
- [x] **Does the copied decoder impose a payload cap of its own below the daemon's 16 MiB?** No: agenthooks' `maxPayloadBytes` is 32 MiB, and the dispatcher's own cap is 16 MiB. — second builder check, 2026-12-22
- [ ] **How is `config.toml` edited without disturbing the rest of it?** A text-level edit of clued's own tables checked by a parse, or a TOML library that keeps comments and order (a new dependency, which `go-licenses check` must pass). — builder, plan 1

