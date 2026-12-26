---
id: 0041-he5
title: 'Agent-neutral transcripts: ATIF records beside the original line'
type: dsgn
status: complete
priority: "2"
created: "2026-12-23T07:30:33.860Z"
updated: "2026-12-26T09:43:39.067Z"
completed: "2026-12-26T09:43:39.067Z"
tags:
  - agents
  - codex
  - capture
  - transcripts
  - design
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  plans:
    - ["0030-nrn", "parent"]
    - ["0036-how", "included"]
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# Agent-neutral transcripts: ATIF records beside the original line

## Summary

**Goal:** Every feature that shows, searches or counts a transcript (timeline, search, usage, digest, memory notes, render, checks) reads one neutral form. Claude Code output stays exactly as it is, Codex sessions work in the same features, and a new agent needs one adapter.

**Problem:** 41 readers in clued, and two in Clued Cloud, parse or copy Claude Code's line shape. Plan 0030 would have translated Codex into that shape, which makes a private format of one agent the schema for all of them. Anthropic calls it internal and says it changes between versions ([docs](https://code.claude.com/docs/en/sessions)).

**Approach:** 

1. **The original line stays untouched** and is the source of truth.
2. **An adapter per agent** turns one line into a neutral record that uses ATIF v2.0's names. It needs no other line.
3. **Go readers decode the line through the adapter** when they read it.
4. **A small copy of the record, without the text, is stored beside the line** as `agent_line`.
5. **Codex lines also keep their exact text** in `original`, because restore needs the bytes.
6. **Readers move first, Codex capture is switched on last.** Each step ships alone and is proved by unchanged Claude Code output.

**What it costs:** 20 of the 41 readers change before Codex lines are captured, plus the memory extractor and Clued Cloud's page and export. Eight more stay as they are, because nothing uses their results. Stored Claude Code lines grow by about 3 to 4%. Codex lines grow by 37% compressed (83% uncompressed), nearly all of it `original`.

**The main decision for the owner** is whether the stored copy may leave out text the line already holds (Open Questions, 1).

---

# Part 1 — Design

## Current State

**Evidence marks.** **[C]** checked in code, fixtures or a specification. **[M]** measured or run with a throwaway prototype. **[J]** judgement. Unmarked text describes the proposal. Code paths are relative to `mind-palace/` at commit 502bf27, and Clued Cloud's to its repository at c580eee. ATIF is [harbor-framework/atif](https://github.com/harbor-framework/atif) at `8fae0850`, `spec/v2.0/`; SPEC is its `SPEC.md`. Codex source is tag `rust-v0.179.0`, under `codex-rs/`. "Row n" is a row of the reader table at the end of Design.

- **Stored line:** `{session_id, seq, line, account_id, host, redacted}`, plus `created_at` and `enrichments`. It does not name its agent; only the session does **[C `session/model.go:35, :48-68`]**.
- **`seq`** counts a file's complete, non-blank lines from 0. A line is stored by upsert under `{session_id, seq}`, so a second file for the same session would overwrite the first **[C `session/daemon/daemon.go:538`, `session/mongosession/mongosession.go:1366-1381`]**.
- **Six enrichments carry most features:** `activity-kind`, `tool-result-detail`, `usage`, `error-flag`, `search-text` and `system-record`. Eight others are stored and read by nobody **[C searched in this module, Clued Cloud and the VSCode extension]**.
- **Three MongoDB readers use raw paths:** `LastModelBefore`, the hourly counts and `Activities` **[C `session/mongosession/mongosession.go:749, :1515, :1349`]**.
- **All writes pass three store methods:** `UpsertTranscriptLines`, `UpsertSubagentLine`, `UpsertSubagentLines`.
- **The redactor masks only `Line`** **[C `session/redact/store.go:219-275`]**. Metadata-only capture drops lines entirely.
- **Hook events already work this way:** design 0036 stores `agent_event`, facts without content, and enrichers decode the raw event through the adapter.

**Six Codex facts shape the design** (fixtures: codex-cli 0.179.0, 11 files, 318 lines):

1. **Text is recorded twice**, once as `response_item` and once as an event.
2. **Injected context has role `user`.** Only `content_item_kinds` tells it apart.
3. **The model's `exec` call and the commands it runs share no id.** The command item holds call and result together.
4. **`input_tokens` includes cached tokens.** Claude Code's does not.
5. **A subagent's file and hooks carry the root's session id.** In the fixture 7 of the child's hooks name the root's `session_id` with the child's `transcript_path` **[C `testdata/hooks/d-subagent` 08, 09, 12-16]**.
6. **One thread can have several files.** `thread/revert` keeps the thread id and starts a new file that refers to the old one, which stays as it was **[C `thread-store/src/local/revert_thread.rs:15-18`, `rollout/src/recorder.rs:102-110`]**.

## Decisions

- **ATIF v2.0's event names, stored beside the untouched line.** — The owner's decision (2026-12-23). ATIF is built for coding-agent logs and documents both Claude Code and Codex. Its v2.0 was final only on 2026-12-18, so clued writes its own small Go types from the names and imports no ATIF module.
- **Readers use `Decode(agent, seq, line)`; the stored record holds facts, not text.** — Without text wins over a full copy **[J]**, for these reasons:
  - Readers run current logic at once. They never wait for old lines to be filled, and they work against an older server that returns only `line`. As in 0036, enrichers match on the decoded line, never on the stored record.
  - A second copy of the text would need its own purge, masking and rewrite after each mapping fix.
  - It is the pattern of `agent_event`.
  - Size is not the reason: full text would add 7.7% compressed to Claude Code lines, against 3.3% **[M]**.

  No reader needs the stored `events` today; the MongoDB readers need only the header. They are stored because the owner chose neutral records beside the line, and they cost little.
- **The record is computed from its own line only. No conversion state is stored or carried.** — State would need a document per file, ordering rules and a rebuild path **[J]**. Without it, 23 of 318 fixture lines come out differently, and none fails **[M]**:

  | Lines | What is missing | Effect |
  |---|---|---|
  | 12 | The link from a nested command to its `exec` call | None today: no reader uses the link |
  | 7 | Knowing that the script printed the command's output again | Search and rendering show that text twice |
  | 4 | Knowing that the line is the parent's history copied into a subagent file | Seen in subagent views only: enrichers never read subagent lines |

  If a reader needs these facts, a pure `Fold(lines)` over a whole session can supply them later, with no change to stored data.
- **A result is an ATIF action update on its own line; a line that holds both gives one complete action.** — Claude Code writes call and result on two lines, and a Codex nested item is both at once. ATIF joins by `action_id` and allows partial entries **[C SPEC:1143-1154]**. In real files 17,844 of 17,844 results found their call **[M]**. Readers follow one rule: *pair by `action_id`; an action that already holds a result needs no second line.*
- **A Codex file is placed by its first line, never by the session id of a hook.** — Hooks and the file of a subagent carry the root's id, so storing by that id would put the child's lines over the parent's. Where each file goes is in "Which Codex file goes where".
- **clued's own facts live in the ATIF extension `com.robbiebyrd.clued`.** — The prefix is already in use **[C `server/stack/stack.go:87`]**. MongoDB 7 stores the dotted key in the upsert clued uses, but cannot query below it **[M]**, so nothing queried goes there. A field is added only for a named reader. A fact that only an export would need is read from the original line.
- **Extensions are written so that ATIF's merge rules cannot lose them.** — A later event replaces a whole extension namespace, and an unnamed environment replaces the whole list **[C SPEC:1031, :1167, :1169]**. So:
  - On actions only results carry an extension, never calls.
  - Every `environments` entry has the constant name `main`, so entries merge. With it, folding kept git and sandbox facts in 11 of 11 fixture files; without it, in none **[M]**.
  - clued's session fields come from separate lines (title, mode, pull request). An exporter folds them itself and writes one `session` event.
- **Text the harness wrote has source `system`, marked `injected {role, kinds}`.** — A new reader that ignores the mark will then not mistake it for a prompt. This covers Claude Code's `isMeta` lines and compaction summaries, and Codex's injected context. One helper gives today's readers the role to show (see "Shown role").
- **`input_tokens` includes cache reads and writes, as ATIF requires [C SPEC:814].** — One meaning for both agents. Readers subtract.
- **The provider's response id is always `metrics.response_id`.** — One place gives one reader path.
- **For Codex, `response_item` is the only source of conversation text.** — It is the one record kept in both history modes **[C `rollout/src/policy.rs:94, :141`]**, so the rule never asks which mode a file is in. Exceptions are in the mapping.
- **Codex usage comes from `token_usage_record`, and only from the line's own thread.** — It is per response, needs no state and includes compaction requests. Sums match Codex's own totals in 11 of 11 files **[M]**. A fork made by copying writes the parent's records into the child's file **[C `core/src/session/mod.rs:2092-2150`]**. Each record names its thread, so the usage reader skips those of another thread.
- **Injected Codex text is not cut by the adapter; `search-text` indexes the first 1,024 characters of each injected part.** — Harness text would otherwise crowd search. Claude Code has no `kinds`, so its search text is unchanged. The limit is **[J]**.
- **`api-request-blob` lines keep today's behaviour.** — They are copies of requests, and readers that ignore the line type count them again. Giving them no event would change output, which the owner ruled out. So the adapter decodes them, and `native` lets a reader skip them. Dropping the copies is Open Question 3.
- **Readers whose result nobody uses stay on the original line.** — Eight enrichers (rows 10, 11, 15, 17, 18, 22, 24, 26) have no consumer. Moving them would risk Claude Code output for no feature. Each gets one guard: it does not match a line that has `agent` set. The line is then marked skipped, and `RequeueSkipped` can put it back if they move later. Without the guard, those that match every line would store an empty result for good.
- **A line names its agent in a new field `agent`; absent means Claude Code.** — It follows `Session.Agent`. Guessing from the shape fails on lines such as `{"raw": …}`, and asking the session costs a read per batch.
- **Codex lines store `original`, their exact text after masking.** — Go writes keys sorted, so 0 of 318 fixture lines come back unchanged from `line` **[M]**. Codex also refuses a fork whose parent file is shorter than the recorded byte offset **[C `thread-store/src/local/rollout_lineage.rs:485-515`]**. It must be stored from the first captured line, because it cannot be added later.
- **Old lines get no stored record now.** — No reader needs it, since Go readers decode the line. Rewriting every stored line is the most expensive and riskiest part of the work, for no visible effect. New lines have their record from the first release. A later story fills the rest when a query first needs it.
- **The converter never fails.** — An unknown or damaged record gives a header, no events and a note. The caller counts notes and logs the type once, never the content.

### Rejected alternatives

- **Translate Codex into Claude Code's shape (0030, approach A)** — Ruled out by the owner.
- **Replace the original line with the neutral record** — Restore and recomputing would be impossible.
- **Teach each reader both formats (0030, approach B)** — Every new agent would touch every reader.
- **Store the full record** — See the second decision. It stays possible later: only `events` grows.
- **Store only a header** — Meets every reader today, but is not the neutral record the owner asked for.
- **Compute the record as an enricher** — Runs late, is not redone when a line is rewritten, and its sweeps hold up new lines.
- **Compute it inside the MongoDB store** — Breaks 0036's rule that a store persists what it is given.
- **Trust the client's record on the server** — The server drops unknown fields, and older clients send none.
- **Let the server look up a session's folder for `excludePaths`** — An excluded session is never stored, so the server could not tell "excluded" from "not known yet". The client sends the folder instead.
- **ACP, OTel GenAI, OpenAI Responses or Anthropic Messages as the vocabulary** — ACP has no times; OTel needs a span tree; the other two describe one vendor's request.
- **Import an existing ATIF converter** — Those surveyed skip `item_completed` for Codex and most of `toolUseResult` for Claude Code.

## Design

### The neutral record

`Decode` returns this. Fields marked **S** are also stored in `agent_line`.

**Header**

| Field | | Meaning |
|---|---|---|
| `v` | S | Version of this agent's adapter, from 1 |
| `agent` | S | `claude-code` or `codex`; always present here |
| `native` | S | The line's own type, parts joined by `:`, such as `system:turn_duration` or `event_msg:item_completed:CommandExecution`. For Claude Code it equals the label `activity-kind` prints today |
| `model` | S | Only when the line names a real model: never `<synthetic>`, never on a copied request |
| `cwd` | S | Only when the line names one, as a plain path. For Codex: `session_meta`, `turn_context` and each command |
| `timestamp`, `session_id` | | As written; may be absent. In a Codex subagent file `session_id` is the root's |
| `thread_id` | | Codex: the thread a `session_meta` or `token_usage_record` names |
| `side_thread` | | Claude Code's `isSidechain` |
| `agent_version`, `entrypoint` | | Client version and how it was started |
| `events` | S | Zero or more events, in block order |

**Event.** Exactly one of `session`, `trajectory`, `step`, `action` (ATIF's payloads) or `extension` (clued facts that are none of these).

| Field | Stored part |
|---|---|
| `session`: `title` | nothing |
| `trajectory`: `agent {version, model {name, reasoning_effort}}`, `environments[0] {name: main, cwd, vcs, sandbox}`, `parent_trajectory_id`, `parent_reason` | nothing |
| `step.source`: `user`, `agent`, `system` | all |
| `step.content[]`: `{type: text, text}`, `{type: reasoning, reasoning {text, summarized}}`, `{type: action, action_id}`, media `{type, source {media_type, digest or uri}}`, `{type: data, data {type}}` | `type`, `action_id` |
| `step.actions[]` and `action`: `action_id`, `name`, `arguments`, `output[]`, `errored`, `error {code, message}`, `approval {decision, authority, reason}`, `start_time`, `end_time`, `canonical` | `action_id`, `name`, `errored`, `canonical.type`, exit code |
| `step.metrics`: `input_tokens`, `output_tokens`, `cache_read_tokens`, `cache_write_tokens`, `reasoning_tokens`, `response_id` | all |
| `step.compaction`: `trigger`, `tokens_before`, `tokens_after`, `summary` | nothing |
| `step.error {code, message}`, `step.stop_reason` | `stop_reason` |

**ATIF's closed rules**, which the adapters must follow **[C checked against the three schema files]**:

- `canonical` is `{type, reason, <type>: {…}}`, except that an MCP tool is `{type: mcp_tool, mcp: {server_name, tool_name}}`.
- `file_write.operation` is `create`, `edit` or `append`. Claude Code's `update` becomes `edit`.
- Media carries a `digest`, or a `uri` for a link; never the bytes.
- `approval` needs an `authority`: `user` when the user declined, `policy` for the other refusals of Claude Code.
- A withheld or empty text is left out, not written as `""`. Most `thinking` blocks are such: the reasoning part then has no `text`.

One exception is ours: a result line always has `output`, even as an empty list, because readers tell a result by it.

**Fields of the extension `com.robbiebyrd.clued`**

| On | Field | For rows |
|---|---|---|
| `step.metrics` | `cache_write_1h_tokens` | 27 |
| `step` | `injected {role, kinds}` (stored) | 9, 12, 21, 38 |
| `step` | `string_content`: the message was a plain string | 13 |
| `step.error` | `retry` | 23 |
| `session` | `title_kind`, `slug`, `permission_mode`, `pr_link`, `worktree` | 2 |
| `action` | `result_kind` (`edit`, `write`, `bash`, `read`, `task`, `text`, `other`), `stdout` and `text` when they differ from `output`, `stderr`, `interrupted`, `description`, `status`, `total_lines`, `keys` | 25 |
| `extension` event | `turn_duration_ms`; `hook_count`, `hook_error`; `rolled_back_turns`; `text` of a line that is not a message | 9, 21, 23, 35 |

Patch hunks need no extension. The `@@` headers in `file_write.diff` give them back, with 0 differences on 214 real patches **[M]**.

**The stored form is not a valid ATIF document**, and does not claim to be. In the full record, given ids and times, each event passes ATIF's schema: 0 errors in 66,714 Claude Code records and 186 of 186 Codex events **[M]**. That is a check of single events, not of a whole export.

**Example.** The result line of an `Edit`, decoded, and what is stored of it:

```json
{"v":1,"agent":"claude-code","native":"user","timestamp":"2026-12-23T10:00:04Z","session_id":"s1","cwd":"/repo",
 "events":[{"action":{"action_id":"toolu_1","output":[{"type":"text","text":"The file /repo/a.go has been updated."}],
  "canonical":{"type":"file_write","file_write":{"path":"/repo/a.go","operation":"edit","diff":"@@ -10,1 +10,1 @@\n-b\n+c\n","lines_added":1,"lines_deleted":1}},
  "extensions":{"com.robbiebyrd.clued":{"result_kind":"edit"}}}}]}

{"v":1,"agent":"claude-code","native":"user","cwd":"/repo",
 "events":[{"action":{"action_id":"toolu_1","canonical":{"type":"file_write"}}}]}
```

### Reading rules shared by the readers

**Shown role.** One helper:

| Step | Shown as |
|---|---|
| No `injected` | Its source (`agent` as `assistant`) |
| `injected` without `kinds` (Claude Code) | `injected.role`, so `user` as today |
| `injected` with `kinds` (Codex) | `system`; the timeline shows `other` with the label `injected` |

**Text of a step** is its text parts plus `compaction.summary`. `error-flag` looks at the text parts only, and not at a message that was a plain string, as today.

**Row of the timeline.** `activity-kind` takes the first case that fits:

1. A copied request: `other`, with `native` as label.
2. An event with `turn_duration_ms`: `turn`.
3. A step with `compaction` and no `injected`: `compaction`. A `system` step with `error`: `api_error`.
4. A step with content: its first part decides, as today.
5. An action with a name, so a call: `bash` (or `commit`), `edit`, `read`, `task` or `tool`, from `canonical.type`. If the action also holds its result, the row carries `is_error`, and `tool-result-detail` on the same line holds the rest.
6. An action without a name but with `output`: `result`.
7. Anything else: `other`, with `native` as label, the number of rolled-back turns as detail if there is one, and **no** tool id.

Case 7 matters for Codex. Its "subagent started" item updates a call before the output arrives. Without a tool id, neither the digest, the memory extractor nor the checks take it for the result **[C `session/digest/report.go:159-164`, `session/summary/extract.go:73`]**.

**Result detail.** `tool-result-detail` matches a line whose action has `result_kind`. Claude Code's adapter sets it when the line has a structured result, as today. The Codex adapter sets it on every result.

### Mapping: Claude Code

| Line | Events |
|---|---|
| `assistant` | One `step {source: agent}` with `content`, `actions` and `metrics`. Model `<synthetic>`: no `model`, no `metrics`. `stop_reason` is not mapped: no reader uses it |
| `user`, string or `text` blocks | `step {source: user}` |
| the same with `isMeta` | `step {source: system}`, `injected {role: user}` |
| the same with `isCompactSummary` | `step {source: system, compaction {summary}}`, `injected {role: user}` |
| `user`, `tool_result` | One `action` update per block; `toolUseResult` goes on the first |
| `user`, mixed blocks | Events in block order |
| `system:compact_boundary` | `step {source: system, compaction}`. Trigger `auto` becomes ATIF's `limit`; readers print `auto` again |
| `system:api_error` | `step {source: system, error}` |
| `system:turn_duration`, `system:stop_hook_summary` | `extension` |
| other `system` with `content` | `step {source: system}` |
| `custom-title`, `ai-title`, `slug`, `permission-mode`, `mode`, `pr-link`, `worktree-state` | `session` |
| `queue-operation`, `summary`, any other type with a string `content` or `summary` | `extension {text}`; both joined, as today |
| `api-request-blob` | Its `message`, decoded like a message, without `model` and `metrics`. Role `system` gives `step {source: system}` |
| everything else, such as `attachment`, unknown types and `{"raw": …}` | None |

A `system` line keeps its own `content` as text in every case, because search reads it today.

**Blocks:** `text`, `thinking` and `redacted_thinking` (reasoning), `tool_use` (an `action` part plus an entry in `actions`), `image` and `document` (media), any other as `data`.

**Tool name to canonical kind**

| Tool | Kind |
|---|---|
| `Bash` | `shell_command`. A result text `Exit code N` sets `exit_code`; `tool-result-detail` prints it only for `result_kind: bash`, as today |
| `Write`, `Edit`, `MultiEdit`, `NotebookEdit` | `file_write` |
| `Read` / `Grep` / `Glob` | `file_read` / `file_search` / `file_list` |
| `Task`, `Agent` | `subagent`; the call's `description` goes in `canonical.reason` |
| any other, `LS` included | None; name and arguments remain, and the timeline shows a plain tool, as today |

Kinds for MCP, search, fetch, skill and task tools can wait for a reader or an export.

### Mapping: Codex

| Record | Events |
|---|---|
| `session_meta`, the file's first line | `trajectory`: version, folder, git, parent with reason `subagent` or `fork`. Fills the header's `cwd` and `thread_id`. Later ones are the parent's copy: none |
| `turn_context` | `trajectory`: model, effort, folder, sandbox. Fills the header's `model` and `cwd` |
| `token_usage_record` | `step {source: agent, metrics}`; header `model` and `thread_id` |
| `compacted` | `step {source: system, compaction {summary}}`. The replacement history is not copied |
| `response_item` `message`, assistant | `step {source: agent}`. None for `metadata.compaction_output` and for copies marked `codex:code-mode-delivery:v1:` |
| … `message`, user, parts of kind `user.*` or the person's media | `step {source: user}` |
| … `message`, user (other parts) or developer; `agent_message` | `step {source: system}`, `injected {role, kinds}` |
| … `reasoning` | `step {source: agent}`, reasoning parts; none if only encrypted |
| … `custom_tool_call`, `function_call` | `action` with parsed arguments and a kind from the table below |
| … `custom_tool_call_output`, `function_call_output` | `action` update; `errored` from Codex's own failure texts, `exit_code` from its `Process exited with code N` or `Exit code: N`. Without a call id: a `system` step |
| … `local_shell_call`, `web_search_call`, `image_generation_call`, `tool_search_*` | `action` with the matching kind |
| `item_completed` `CommandExecution` | One complete `action` `exec_command`: `shell_command {command, cwd, exit_code}`, output, times. Header `cwd` |
| … `FileChange` | One complete `action` `apply_patch`: `file_write`, `file_delete` or `file_move`; several files as `multi`, sorted by path |
| … `McpToolCall` | One complete `action` `mcp__<server>__<tool>` with `canonical.mcp` |
| … `SubAgentActivity` started; `CollabAgentToolCall` | Update of the spawn call (`subagent.trajectory_id`); of the wait call. Neither has `output` |
| … `AgentMessage` with `delivery: async`; `Reasoning` raw text | Emitted: they have no `response_item` twin |
| … other text items; the legacy text events | None: twins |
| legacy `patch_apply_end`, `mcp_tool_call_end` | As the matching item |
| `task_complete`, `turn_aborted` | `step {source: agent, stop_reason}` (`completed`, `errored` or `cancelled`), and `extension {turn_duration_ms}` when the record has a duration |
| `thread_rolled_back` | `extension {rolled_back_turns}` |
| `world_state`, `task_started`, `token_count`, settings, tool definitions and other harness records | None. `token_count` still feeds the limits reader from the original line |
| any other type | None, with a note |

**Codex tool name to canonical kind.** In direct and legacy mode the call line is the only place that says what a tool does.

| Tool | Kind |
|---|---|
| `exec` | `script_exec {language: javascript}` |
| `exec_command`, `shell` | `shell_command`, command and folder from the arguments |
| `apply_patch` | `file_write`, or `multi`; files from the parser the hook adapter already has (`agenthook/codex/patch.go`) |
| `spawn_agent` / `wait_agent` / `close_agent` | `subagent` / `message_read {wait: true}` / `task_stop` |
| `write_stdin` / `request_user_input` | `shell_send_input` / `elicitation` |
| any other | None; name and arguments remain |

- **Commands are argv lists.** All 10 in the fixtures are `["/bin/bash", "-lc", "…"]` with a `file://` folder **[C]**. If argv is a shell, `-c`, `-lc` or `-Command`, and a script, `command` is the script; otherwise argv is joined with shell quoting. `file://` folders become plain paths. Without this no check would be recognised.
- **Ids:** a nested item keeps its `exec-` id, which is what hooks report as `tool_use_id`. An item whose id is the model's own call id updates that call and leaves its output to the call's output line. A command the user typed has no model call and stays complete.
- **Refusals:** `error.code: declined`, which `error-flag` counts as rejected, like `approval.decision: rejected`. It is set for `status: declined`, and for MCP calls whose error is one of Codex's refusal texts. An MCP item has no declined status; the one refusal in the fixtures is a `failed` MCP call **[C `protocol/src/items.rs:544-548`, `core/src/mcp_tool_call.rs:376-391, :2801`]**. The texts are one list in the adapter, as for Claude Code.
- **No `content_item_kinds`** (older versions): use the text markers Codex itself uses, such as `<environment_context>`.
- **Several files in one patch:** the timeline names the first file; `tool-result-detail` joins the diffs and sums the lines **[J]**.

**Known limits**

- Usage exists only from Codex 0.153.0 on.
- Legacy history mode has no command items. The command comes from the call and the exit code from the output's text.
- A fork made by copying repeats the parent's conversation in search and timeline. Its usage is not counted twice.
- Turns that were rolled back or reverted stay visible, for Claude Code's rewinds too, as today.
- Rules for reasoning, images, API errors and legacy mode follow Codex's source, not recordings (Open Question 5).

### Which Codex file goes where

Capture reads a rollout's first line before it stores anything. An unfinished first line is waited for.

1. **Thread or subagent.** If `payload.id` differs from `payload.session_id`, or `source` names a subagent, the file's lines are `SubagentLine{session_id: root, subagent_id: payload.id}`. Otherwise they are the transcript of `payload.id`. The daemon tracks Codex by file, not by session id, and never takes the path in a hook with `agent_id` for the root's transcript. A fork attached to its root shares the root's session id and is stored the same way **[J]**.
2. **Several files of one thread.** The session records `rollout_files: [{thread_id, name, first_seq, head}]`; `head` is a hash of the file's first line. Files are taken in the order of the time in their names. A new file starts at the previous file's last `seq` + 1, so `seq` is `first_seq` plus the line number. The previous file can no longer change **[C `revert_thread.rs:15-18`]**, so it is stored to its end first.
3. **A rewritten file.** Codex can migrate a legacy rollout in place: by hand with `codex migrate-rollouts`, or in the background behind a feature that is off by default **[C `thread-store/src/local/rollout_migration.rs:1-10`, `features/src/lib.rs:1687`]**. The first line then changes. When `head` differs, or a file is shorter than what was read, nothing more is stored. `session status` and backfill name the session. `session forget` plus a new backfill repairs the transcript, but the session's stored hook events are lost. Replacing the lines automatically can wait.

The daemon, catch-up and backfill share this code. Catch-up keeps its offset per file.

### Where it is computed and stored

New package `agentline`, laid out like `agenthook`:

- **`agentline/`**: the types, `Decode`, the shared reading rules, and the function that reduces a record to its stored form. The helpers `LineText`, `LineModel`, `LineTime` and `ResultText` move here from `session`, which `agentline` imports.
- **`agentline/claudecode/`, `agentline/codex/`**: the adapters.
- **`agentline/linestore/`**: the store decorator.

```
daemon, relay, backfill, import, server:  agentstore( redact( linestore( sessionevents( base ))))
Clued Cloud, in setupEvents:              linestore around its sessionevents store
```

- **Inside the redactor**, so the record is made from the masked line. `agentstore` sits outside because hook events lose fields under metadata-only capture. Lines are dropped whole there, so that reason does not apply.
- **The server computes it again.** The Go field is tagged `json:"-"` and never crosses the wire.
- **No new write method.** Clued Cloud's wrappers embed `session.Store`; a new method would bypass its capture policy unnoticed.
- **A failure or panic stores the line without events.** Conversion never blocks a write.

**Fields on `transcript_lines` and `subagent_lines`**

| Field | On | On the wire |
|---|---|---|
| `agent` | Codex lines only | yes |
| `agent_line` | every line written from now on | no |
| `original` | Codex lines only | on write, and on one new read route |
| `original_bytes` | Codex lines whose length masking changed | the same |
| `cwd` (not stored) | Codex lines only | on write |

- **`line`, `agent`, `agent_line`, `original` and `original_bytes` are one unit.** Every upsert, on all three methods and both stores, sets those present and removes those absent. Otherwise a line rewritten without `original`, for example after a new mask pattern, would keep the unmasked text.
- **`original_bytes`** is the length before the first masking. A store that masks again keeps the value it received.
- **`cwd`** is the folder the session was in at that line: the first line's, then each `turn_context`'s. The redactor checks it for every batch, so `excludePaths` works after a server restart and with several replicas. A server refuses a Codex line without it.

**Outputs stay the same.** Both stores leave `agent_line`, `original` and `original_bytes` out of every read that returns whole lines: `TranscriptLines`, `SubagentLines`, `FullSession`, `ErrorLines` and the `session_full` view. `ErrorLines` also returns `agent`, which its reader needs to decode.

**MongoDB readers**

- **`LastModelBefore`** reads `agent_line.model`, or the raw path for a line without a record or `agent`.
- **`Activities`** also reads `agent_line.cwd`.
- **Hourly counts** do not change: both agents write a top-level `timestamp`.

**Size limits**

- `original` goes with a line only while the request for that one line stays under 12 MiB as encoded JSON **[J]**. The server accepts 16 MiB **[C `server/sessionapi/sessionapi.go:85`]**, and encoding can triple HTML text: 5.4 MiB of command output became 18 MiB with `original` **[M]**.
- Catch-up, backfill and import batches get the 4 MiB limit of subagent batches; today they count only lines.
- A single line refused as too large is sent once more without `original` and `agent_line`. Refused again, it is counted and skipped, so the rest of the session still arrives.

### Versions, and old lines

- **One version per adapter.** A Codex fix never touches Claude Code lines.
- **At release nothing is rewritten or enriched again.** Claude Code results are equal, and no Codex line exists yet.
- **Filling old lines and recomputing after a mapping fix is a later story**, opened when a query first needs `agent_line` on old lines or a fix must reach stored enrichments. It follows `agentstore.Filler` and must meet these conditions:
  - Clear or replace an enrichment only where the recomputed record differs, not on every new version. A normal write stores the writer's version, so two program versions on one database would otherwise undo each other in a loop.
  - Replace values in place. Removed ones leave usage, search and timeline until the loop returns, which at a safe pace is days for a large store.
  - Keep a computed `embedding`, but clear `embedding_skipped` and `embedding_failed`.
  - Skip and log a document whose write fails; end the pass only on a connection error.
  - Plan for twice the collection's disk space. A test fill of 212,720 lines took 88 s and grew the files from 203 to 378 MB **[M]**. The size of Clued Cloud's collections is not known.

### Restore and export

- **Claude Code:** unchanged. Restore, JSONL and zip export write `line`, as today.
- **Codex restore** writes `original`, line by line, to `<codexSessionsDir>/YYYY/MM/DD/<recorded name>` and prints `codex resume <id>`. Joining the stored texts gave all 11 fixture files back byte for byte **[M]**. The rules:
  - **Every file** of the thread and its subagents is written. Without its database Codex opens the newest file of a thread **[C `rollout/src/list.rs:1536`]**.
  - **Missing ancestors too.** Codex cannot open a fork without its parent's file **[C `rollout_lineage.rs:257`]**. Restore follows `history_base` and also writes each ancestor that is not on disk.
  - **Check first, then write.** All lines are read and checked, then written to a temporary file in the same folder and renamed.
  - **An existing file is never overwritten**, plain or as `.jsonl.zst`. If its content is the same, nothing happens; if not, restore refuses and names it.
  - **It also refuses, naming the cause,** when a line has no `original`, an ancestor was never captured, or masking changed the length of a file that another one refers to. Rewriting those offsets from `original_bytes` can wait.
- **Codex JSONL and zip export** use `original` too. Exports are masked by default even when capture is not, so a masked export passes `original` through the same text masker as capture, with the same comparison to the masked `line`. If a line fails that, the export writes the masked `line` instead and reports it. Unmasked text is never written.
- **Import** sends the session's folder as `cwd` and copies `agent`, `original`, `original_bytes` and the session's agent and `rollout_files`; today it drops what it does not know **[C `session/export/export.go:298-344`]**.
- **Clued Cloud's account export** reads whole lines, so the hidden `original` would be missing from it without notice **[C `export/export.go:252, :292, :322`]**. It adds `original` and `original_bytes` on Codex lines in both formats.

**ATIF export is not part of this work, and is not small.** It reads the original lines as well as the record, and must supply:

- the envelope, event ids, and times for lines without one;
- clued's `extension` events as extension records, and one folded `session` event;
- for Claude Code, the event-level `response_id`, `stop_reason` in ATIF's words, and `trajectory` events when version, model or folder change;
- `branch` events for Codex rollbacks (`num_turns`) and Claude Code rewinds (`parentUuid`), and a fork's branch point;
- for Codex, the usage of a compaction on the compaction step, matched by `compaction_response_id`. As a separate event it would replace the previous reply's tokens; with this rule folded totals match in 11 of 11 fixture files **[M]**;
- parent links of nested commands, from `Fold`;
- `queued_command` attachments, some of which a person typed; and no copied requests.

Its test folds the export and compares token totals with the agent's own.

### Mixed versions

One new capability, `transcriptLines: 1`: the server stores `agent` and `original`, computes records and serves the original text. **The host program switches it on**, as an option of the session API. The module cannot know whether a host has added the decorator, and Clued Cloud builds its own store chain.

| Case | Result |
|---|---|
| Older client, new server | Works; responses are the same |
| New client, older server, Claude Code | Works; the client decodes lines itself |
| New client, older server, Codex | Refused with `ErrServerTooOld` before sending. The server would otherwise drop `agent` and treat the lines as Claude Code |
| Old and new server replicas during a deploy or rollback | The write response says how many originals the server received; an old one says nothing. The client goes on only when the number matches, otherwise it sends the batch again later. Lines the server then drops by policy still count, so an excluded session is not sent forever |
| Older daemon on a shared MongoDB | Its enrichers would store wrong results for Codex lines, so upgrade every machine before turning on `codexCapture`. Repair as for a rewritten file: `session forget`, then backfill |
| Two adapter versions on one MongoDB | The last writer's record stays. No reader depends on it |

PROTOCOL.md changes in the same commits: the capability, the fields, the route, the write response and `rollout_files`.

### Order of the readers

Numbers are rows of the reader table. Each step can be released alone.

| Step | Story | Contents | Proof |
|---|---|---|---|
| 0 | A | Golden outputs of the current release over Claude Code lines. The module has no recorded transcript **[C]**, so synthetic ones are written for every known shape | The goldens do not change in steps 1 to 5 |
| 1 | B, C | Types, Claude Code adapter, line fields, decorator, hidden outputs. No reader changes | Mapping goldens, the schema check, `sessiontest` |
| 2 | D | Enrichers 9, 12, 13, 19, 21, 23, 25, 27; the guard on the other eight | Goldens; old and new readers compared; hand-written actions with call and result on one line |
| 3 | E | Queries and output: 5, 35-38, and the memory extractor | The same |
| 4 | F | Store and capture side: 1-3, 28, 30, 31, 33 | `sessiontest` on both stores with half the lines lacking a record |
| 5 | H, G | `original`, its route, export and import; then Clued Cloud | Byte comparison of the fixtures; Clued Cloud's own goldens |
| 6 | 0217, 0218, 0220 | Codex adapter (can start after B), usage and limits, every reader on the Codex fixtures | Goldens of the fixtures |
| 7 | 0223-0225 | Codex capture, with row 6 | An excluded folder stores nothing; no file overwrites another |
| 8 | 0232-0234 | Codex restore, end-to-end check, documentation | Byte comparison, `codex resume` |

Steps 2 to 4 come before 7 for a reason: an enricher marks a line it does not know as skipped for good **[C `session/enrich/loop.go:251-258`]**.

### Effect on plan 0030

| Section | Change |
|---|---|
| Summary, Approach, layer 3 | "Translated at capture into the shape clued already stores" becomes "stored as written, with a neutral record beside it" |
| Decisions: capture approach A | Replaced by this design |
| Decisions: hook events translated like transcript lines | Already replaced by 0036 |
| Decisions: one stored line per record | Stays. The open key question is settled by "Which Codex file goes where" |
| Decisions: Codex tools map to Claude Code tool names | Replaced: both map to ATIF kinds |
| Decisions: `agent` on sessions | Extended to lines, with the capability `transcriptLines` |
| Rejected alternatives: B, store raw and teach each reader both formats | Partly taken up: lines are stored raw, but each format is known to one adapter only |
| Design: capture and translation, restore; Error Handling | `codex` and `clued_translator` go. `line`, `original` and `agent_line` take their place. An unknown record is a line without events |
| Considerations, Testing, Scope | "Translated lines" becomes "Codex lines read through the adapter" |

### Effect on plan 0033

| Section | Change |
|---|---|
| Architecture, Files | No translator in the write path; `restore.go` writes `original` |
| Constraints | Two go: originals under `codex`, and `clued_translator`. One is reworded: Claude Code lines keep `line` byte for byte and gain `agent_line` |
| 4.1 | Becomes the Codex adapter: `Decode` for one line, no `State`. Goldens hold neutral records |
| 4.2 | Usage from `token_usage_record`. Test: the sum equals the thread total, minus the parent's for a fork, also when the fork holds a copy. Prices and limits as planned; limits read `token_count` from the original line |
| 4.3 | Done; no change |
| 4.4 | Readers run on raw Codex lines. A failure is fixed in the reader or the adapter |
| 5.3 | No per-line transform. The daemon places each file by its first line and sets `agent`, `cwd` and `original`. Case (b): lines stored as written. Case (e): `line` identical, `agent_line` added. Case (f) keys subagents by thread id. `warm.go` learns the rollout names, the Codex root and the session's folder as fallback |
| 5.4 | Pushes `line`, `agent`, `cwd` and `original`, with an offset per file. Refused below `transcriptLines: 1` |
| 5.5 | Step 1 stays: several files per thread as described here. Backfill also places subagent files, reports rewritten files, and reports `.jsonl.zst` files as skipped: Codex can compress old rollouts **[C `rollout/src/compression.rs:26-47`]**, though the feature is off by default |
| 7.3 | Restores `original` for every file and missing ancestors; refusals as above |
| 8.1 | Adds: usage equals Codex's totals, and no unknown records |
| 8.2 | Documents the fields, the capability and the upgrade order instead of `codex`, `clued_translator` and `clued-codex` |
| Acceptance criteria 1 and 2, residual risk | Reworded: no translated lines, and readers do change |

### Implementation split

One new `impl` plan with this design as parent carries stories A to H. 0033 depends on it and keeps its own stories, rewritten.

| Story | Contents | Depends on |
|---|---|---|
| **A** Claude Code goldens | Step 0 | nothing |
| **B** Neutral types and the Claude Code adapter | `agentline`, `claudecode`, mapping goldens, schema check | A |
| **C** Store the record | `agent` and `cwd`, decorator, fields written as one unit, hidden fields | B |
| **D** Enrichers | Step 2, in two pull requests; the comparison of old and new readers | B |
| **E** Queries and output | Step 3 | D |
| **F** Store and capture-side readers | Step 4, `excludePaths` by the new `cwd` included | C |
| **H** Original text | `original`, masking in the text, `original_bytes`, the read route, the size limits, Codex export and import with a round trip, the capability as an option | C |
| **G** Clued Cloud | Decorator, page, account export, capability on. Deployed before the client release that captures Codex | C, E, H |

**Existing stories**

| Story | After approval | What changes |
|---|---|---|
| 0217 | **Rewrite.** Starts after B | "Codex adapter". Goldens hold records; no `State`, no `TranslatorVersion`. Needs the recordings of Open Question 5 |
| 0218 | **Rewrite.** Prices and limits can start at once; usage after 0217 and D | "Turn deltas on the closing assistant line" goes |
| 0220 | **Rewrite.** After 0217, D, E and F | "Readers on Codex data": raw fixtures through every reader. Its title and "without changes" go |
| 0223 | **Rewrite in part.** After 0220 and H | No transform. Placing files by their first line; row 6. The skipped-hook watch stays |
| 0224 | **Rewrite in part.** After 0223 and G | Lines as written, `original`, the new capability, an offset per file |
| 0225 | **Rewrite in part.** After 0223 | Several files per thread stay; subagent, rewritten and compressed files added |
| 0232 | **Rewrite in part.** After 0225 | From `original`; adds ancestors, existing files and a masked line |
| 0233 | Keep; last | Two added checks |
| 0234 | Keep; last | Section 2 names the new fields, capability and route |

**At once after approval:** A, and the price and limits half of 0218. Then B, which opens C, D and 0217 side by side.

**What can wait:** filling old lines and recomputing, the eight unused enrichers, further canonical kinds, `Fold`, ATIF export, branches for rolled-back turns, enriching subagent lines, reading `.jsonl.zst`, usage for Codex before 0.153.0, replacing migrated files automatically, rewriting fork offsets, Codex files in JSONL import, and removing the raw branch of `LastModelBefore`.

### Reader table

"Needs" uses the neutral names; `timestamp`, `cwd` and `model` are header fields. **Raw** means the reader stays on the original line. **Time** means it needs only `line.timestamp`, which both agents have, so it stays as it is. "Copies" are `api-request-blob` lines.

| # | Reader | Needs | Step |
|---|---|---|---|
| 1 | `modeltrack` `Lines` | `model`, `timestamp` | 4 |
| 2 | `sidecar` `Meta`, `Tracker` | `session.title`; clued `title_kind`, `slug`, `permission_mode`, `pr_link`, `worktree`; `entrypoint`, `agent_version` | 4 |
| 3 | `redact/store.go` `lineCwd` | header `cwd`, and the `cwd` sent with a Codex line | 4 |
| 4 | `redact` `Redactor.Value` | every string of the line | Raw |
| 5 | `sessionevents/transcript.go` excerpts | For a line that holds a message, copies included: text, reasoning, action name, arguments, output. For any other line, and when that gives no text: today's fallback to the raw `content`, `text`, `summary`, `raw`. The event's type stays the line's `type` | 3 |
| 6 | `daemon/warm.go` `transcriptCwd` | Raw for Claude Code. For Codex `cwd`, else the session's folder | 7 for Codex |
| 7 | `linetime.go` `TranscriptSpan` | `timestamp` | Time |
| 8 | `export` `bundleFromJSONL` | `sessionId`, `cwd`, `timestamp` | Raw; Codex later |
| 9 | enricher `activity-kind` | The rules above: `native`, shown role, content in order; action id, name, `arguments`, `canonical` with `reason`, `output`, `errored`; `compaction`, `error`; clued `turn_duration_ms`, `rolled_back_turns` | 2 |
| 10 | enricher `attachment-extractor` | No consumer | Raw, guarded |
| 11 | enricher `code-language-detector` | No consumer | Raw, guarded |
| 12 | enricher `embedding` | `native` (skips copies), `source`, `injected` (skips it, except a compaction summary), text | 2 |
| 13 | enricher `error-flag` | `native`; `output`, `errored`, `approval`, `error.code`, action id; text; clued `string_content`. Reads copies | 2 |
| 14 | enricher `file-snapshot-extractor` | Claude Code only | Raw |
| 15 | enricher `hook-linker` | No consumer | Raw, guarded |
| 16 | enricher `intent-classifier` | `display` (prompt history, never on a transcript line) | Raw |
| 17 | enricher `line-classifier` | No consumer | Raw, guarded |
| 18 | enricher `message-stats` | No consumer | Raw, guarded |
| 19 | enricher `model` | `model`; else row 28 or 31 | 2 |
| 20 | enricher `privacy-redact` | whole line | Raw |
| 21 | enricher `search-text` (`LineText`) | text, `injected`, action name, `arguments`, `output`; clued `text`. Reads copies | 2 |
| 22 | enricher `skill-detector` | No consumer | Raw, guarded |
| 23 | enricher `system-record` | `native`, text, `compaction`, `error` with clued `retry`; clued `turn_duration_ms`, `hook_count`, `hook_error` | 2 |
| 24 | enricher `thinking-stats` | No consumer | Raw, guarded |
| 25 | enricher `tool-result-detail` | action id, `output`; `file_write` path, diff and line counts; `shell_command.exit_code`; `file_read` range; `subagent.trajectory_id`; clued result fields | 2 |
| 26 | enricher `tool-use-summary` | No consumer | Raw, guarded |
| 27 | enricher `usage` | `model`, `metrics` with `response_id` and clued `cache_write_1h_tokens`, `timestamp`; the line's `seq` when there is no id; `thread_id`, to skip another thread's record | 2 |
| 28 | `mongosession` `LastModelBefore` | `agent_line.model` | 4 |
| 29 | `mongosession` `hourCounts` | `timestamp` | Time |
| 30 | `mongosession` `Activities` | `timestamp`, `agent_line.cwd` | 4 |
| 31 | `memsession` `LastModelBefore` | `model` | 4 |
| 32 | `memsession` `hourCounts` | `timestamp` | Time |
| 33 | `memsession` `Activities` | `timestamp`, `cwd` | 4 |
| 34 | `query/activities.go` `activityOf` | `timestamp`; rows 9 and 25 | Time |
| 35 | `query/files.go` `FindErrors` | `timestamp`; as row 21 | 3 |
| 36 | `query/verify.go` `Verification` | `cwd`, `timestamp`, `exit_code`; a call and result on one line | 3 |
| 37 | `query/budget_report.go` `newestRequest` | `source`, `side_thread`, `model`, `metrics`, `timestamp`, `thread_id` as row 27 | 3 |
| 38 | `render` `Build` | `native` (skips copies), shown role, `timestamp`, text, action name, `arguments`, `canonical`, `output`, `errored`. Leaves out `system` steps, except Claude Code's compaction summary | 3 |
| 39 | `otel` trace builder | `timestamp`; row 27 | Time |
| 40 | `export` `WriteJSONL`, zip | whole line; `original` for Codex | Raw; 5 for Codex |
| 41 | `restore` transcript and subagents | whole line; `original` for Codex | Raw; 8 for Codex |
| — | Clued Cloud `web/render.go` `lineViews` | shown role (`isMeta` lines show as `user` today), `native` (to go on leaving out `system:*` records), `timestamp`, text, action name, `arguments`, `output`, `subagent.trajectory_id`. Shows copies, as today | 5 |
| — | Clued Cloud `export/export.go` | whole line; `original` for Codex | 5 |

**Readers of enrichments only** follow rows 9, 13, 21, 23, 25 and 27: usage totals, search, rejected tool uses, turn statistics, digest and memory notes. Only the memory extractor (`summary/extract.go`) changes, to accept a call and its result on one line. The digest (`digest/report.go`) does not change, but is tested with the subagent fixture.

**Whole-line pass-through, no fields read:** `get_lines`, `get_session_context`, `get_full_session`, `read_transcript` and the session API's line routes. They keep their output because the new fields are hidden; only `agent` appears, on Codex lines.

### Error Handling

- **A line that is not JSON** is stored as `{"raw": …}`, as today, with a header and no events.
- **A value of the wrong type, or a tool block without an id,** drops that event, not the line. 3,804 randomly damaged Codex lines raised no error in the prototype, but 66 gave invalid events **[M]**. The Go adapters decode into types to prevent that.
- **An unknown `agent`** gives a header with that name and no events. It is never read as Claude Code.
- **`original` that does not decode to the masked `line`** is dropped, and restore later names that line.
- **A Codex file that cannot be placed** (a first line that is not `session_meta`) is not stored, and is reported.
- **A failed restore** leaves no file behind and changes no existing one.

### Edge Cases

- **Late results:** a command can finish after its script's output, or after the turn was aborted. The action is complete by itself.
- **Forks** hold a reference to the parent in paginated mode, and a copy of it when made from legacy history. Reading parent and fork as one conversation can wait.
- **A daemon started while a subagent runs** may see the child's file first. The first line places it, and the root's file is tracked when a hook or the folder watch names it.
- **Subagent files** can start with the parent's history. A line marked `inherited_user_message` gives no events. In the fixture four other copied lines slip through, into subagent views only.
- **A turn the parent aborted, copied into a subagent file,** has no duration, so it gives no `turn` row.
- **Forked `Skill` in Claude Code:** its result has an agent id, so the result's kind is `subagent` while its call has none. The kind stays on the result's line.
- **Going back to the previous release:** data stays readable, but whole-line outputs then show the new fields.

## Considerations

- **Security:** 
  - **Redaction.** `agent_line` is made from the masked line. `original` is masked in the text itself: matching string values change, every other byte is copied. The result must decode to the masked `line`. The prototype agreed on 318 of 318 fixture lines carrying a secret, and on about 50,000 local lines **[M]**. Its first version missed a secret after a closed nested object, and only a written case caught that. The comparison and that case are both required.
  - **Export masks again.** Masking values of a stored document does not reach secrets inside `original`, where quotes are escaped, and a greedy pattern can break its JSON **[M]**. Export must use the text masker.
  - **Rewrites remove what they no longer write**, so a new mask pattern also takes effect on `original`.
  - **Excluded paths.** `excludePaths` reads a top-level `cwd` **[C `session/redact/store.go:147`]**, which Codex lines do not have, and remembers excluded sessions only in memory. Codex lines therefore carry their folder with each batch. This must be in place before Codex capture is on.
  - **Metadata-only capture** drops lines, so there is no record and no `original`.
  - **Purge, forget and retention** delete the line's document, and all its fields with it.
  - **Logs** name a record's type, never its content.
  - **The new read route** checks the token's account like the other line routes. It returns stored, masked text only.
  - **Paths** from a rollout are validated inline before restore writes to them.
- **Performance:** Decoding takes about 10 microseconds a line; masking `original` adds 1.0 to 1.2 ms to a Codex line **[M]**. No stored line is rewritten at release. The enrichment loop's reads leave out `original`.

## Testing

- **Same output:** the goldens of step 0, plus a test that runs each old reader on the line and the new one on the decoded record. The last commit of steps 2 and 3 removes the old readers and keeps the goldens. In the prototype 19 readers agreed on 136,119 real lines, all but the copied requests **[M]**.
- **Not covered by that run, so the goldens carry the proof:** copied requests with each role; compaction summaries as `system` steps; `{"raw": …}`, a top-level `text` and a list `content` in event excerpts; the MongoDB queries, OTel export, budget report and checks; and Clued Cloud's page with an `isMeta` line, a `system` line with content and a copied request.
- **Test literals:** some existing tests use shortened lines, such as an `assistant` line without `message.role`. No real line has that form. The literals get the missing field; their expected output does not change.
- **ATIF schema:** decoded records from both agents, completed with ids and times, are validated against the three pinned schema files. The module already has a JSON Schema library **[C `go.mod`]**.
- **Codex adapter:** goldens for all fixtures; no conversation text twice; injected text never `user`; damaged and unknown lines; a direct-mode and a legacy case where a command shows as `bash` with its exit code.
- **Codex readers:** a `go test` is found as a check with its folder and exit code, also when it ran in another folder; b-shell gives 1 turn of 6,084 ms; the refused MCP call of i-env-mcp counts as rejected; the digest shows what the subagent returned; usage equals the thread totals, also for a fork that holds a copy of its parent.
- **Codex files:** a daemon started between the fixture's subagent hooks 08 and 17, and a backfill of that folder, keep both files apart; two files of one thread are both stored and restored; a changed first line stops capture and is reported.
- **Excluded folder:** a fixture sent one line at a time without a hook event, and split over two store instances, stores nothing.
- **Storage (`sessiontest`, both stores):** the decorator on all three methods, hidden fields, a line rewritten without `original`, masking twice, `LastModelBefore` with half the lines lacking a record, a secret absent from `agent_line` and `original`.
- **Sizes:** an HTML-heavy line near the limit, and a line refused with and without `original`.
- **Export:** capture without masking, then a default export with an escaped quote, a `<private>` span and a greedy pattern: no secret, valid JSON. A zip round trip keeps every byte.
- **Versions:** each row of the mixed versions table.
- **Restore:** byte equality for every fixture, a masked line, a missing `original`, the fork into an empty folder with its parent, a parent never captured or changed in length, an existing file, and a failure in the middle.

## Scope

**In scope:**

- The neutral record and both adapters.
- `agent`, `agent_line`, `original` and `original_bytes`, the decorator and the capability.
- Moving the readers marked with a step in the reader table.
- Placing Codex files, and their export, import and restore.
- Clued Cloud's decorator, page and account export.
- The changes to 0030, 0033 and their stories.

**Out of scope:**

- Hook events — Done by 0036.
- Filling and recomputing stored lines — No reader needs it yet; the conditions for a later story are listed under "Versions, and old lines".
- ATIF import and export — A later story of its own; its requirements are listed under "Restore and export".
- Agents beyond Claude Code and Codex — Each is one adapter.
- Enriching subagent lines — Not done for Claude Code today either.
- Correcting known Claude Code miscounts — Open Question 3.

## Open Questions

- [x] **1. May the stored record leave out text the line already holds?** Recommended: **yes**. Readers get the full ATIF record by decoding the line. If you want the text stored too, only `events` grows (+7.7% instead of +3.3% compressed), and each mapping fix rewrites more. — owner
- [x] **2. May lines stored before this release stay without a stored record for now?** Recommended: **yes**. Every feature still reads them, because readers decode the line. Filling them rewrites the whole collection and can follow when a query needs it. — owner
- [x] **3. After the readers have moved, may three known Claude Code miscounts be corrected?** Recommended: **yes, each as its own small change with its own golden diff**, never inside this work.
  - Copied requests (`api-request-blob`) are searched and counted twice: 899 of 1,293 lines flagged as errors in the local files are such copies **[M]**.
  - Prompts stored as plain strings are not checked for error text, and count as 0 characters.
  - Refusals are found by text, although Claude Code now writes `permissionDecision`: 53 were missed and 11 wrongly marked in the local files **[M]**. — owner
- [x] **4. May a Codex session whose text was masked be restored?** Recommended: **yes, with a notice**, and a clear refusal when another file refers to a file whose length changed. Whether `codex resume` accepts a masked file is not tested. — owner
- [x] **5. May we record more Codex sessions with a logged-in CLI?** Recommended: **yes, before 0217 is closed**: visible reasoning, an image, an API error, a long-running script, a successful MCP call, a reverted thread and, if Codex can still write one, a legacy-mode session. — owner
