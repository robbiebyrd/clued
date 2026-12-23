---
id: 0030-nrn
title: clued for Codex and other agents through open standards
type: dsgn
status: complete
priority: "3"
created: "2026-12-21T14:44:18.065Z"
updated: "2026-12-23T15:55:20.670Z"
completed: "2026-12-23T15:55:20.670Z"
tags:
  - codex
  - agents
  - mcp
  - skills
  - capture
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
  - 7d27cf17-fb92-477e-b060-e69bfbeb42bb
---

# clued for Codex and other agents through open standards

## Summary

**Goal:** clued works from any AI coding agent through the open standards that exist (MCP for tools, Agent Skills and the portable plugin manifest for instructions and packaging), and Codex CLI on macOS and Linux gets everything Claude Code gets, session capture included.

**Problem:** clued is a Claude Code plugin: its manifest, hooks, slash commands, transcript capture (`~/.claude/projects`), restore and guards all assume Claude Code, so a user of Codex, Cursor, Gemini CLI or Copilot cannot use it, and sessions from those agents never reach the store.

**Approach:** Three layers. Layer 1: the two MCP servers, documented for any MCP agent. Layer 2: skills as Agent Skills and a root `plugin.json` on the `agent-plugins.org` schema with a Codex block. Layer 3, Codex only: hooks registered in `~/.codex/hooks.json` through a stable launcher, and Codex rollout lines stored as Codex wrote them, with a neutral record beside each line (design 0041-he5). Hook events get a neutral projection (design 0036-how).

---

# Part 1 — Design

## Current State

**Codex (official docs, learn.chatgpt.com, fetched 2026-12-21).**

- *Hooks.* 14 events: `SessionStart` (`source`: startup, resume, clear, compact, fork), `SessionEnd` (`reason`), `UserPromptSubmit` (`turn_id`, `prompt`), `PreToolUse` / `PostToolUse` (`turn_id`, `tool_name`, `tool_use_id`, `tool_input`, `tool_response`; shell and `apply_patch` input under `tool_input.command`), `PermissionRequest`, `PreCompact`, `PostCompact`, `Stop` (`turn_id`, `stop_hook_active`, `last_assistant_message`), `SubagentStart` / `SubagentStop` (`agent_id`, `agent_type`; stop adds `agent_transcript_path`), `PreModelRequest` / `PostModelRequest` (`token_usage` on post), `Interrupt`. Every payload has `session_id`, `transcript_path`, `cwd`, `hook_event_name`, `model`. Output JSON matches Claude Code's (`hookSpecificOutput.permissionDecision: deny`, `additionalContext`, `decision: block`). `additionalContext` is capped by the hook key `additionalContextLimit` (default 2500 tokens). Hooks live in `~/.codex/hooks.json`, `.codex/hooks.json`, inline in `config.toml`, or a plugin's `hooks/hooks.json`; on by default. A non-managed hook runs only after a trust review (`/hooks`), and an edited hook is skipped silently until reviewed again. `SessionEnd` and `Interrupt` time out after 1 s (max 3). Hook entries take `command_windows`.
- *Plugins.* Root `plugin.json` against `https://agent-plugins.org/schemas/1.0.0/plugin.schema.json`, `mcp.json`, `skills/<name>/SKILL.md`, `hooks/hooks.json`, Codex options under `extensions.com.openai`. Hooks get `PLUGIN_ROOT` / `PLUGIN_DATA` and, for compatibility, `CLAUDE_PLUGIN_ROOT` / `CLAUDE_PLUGIN_DATA`. Installed copies live in `~/.codex/plugins/cache/<marketplace>/<plugin>/<version>/`. Marketplace at `.agents/plugins/marketplace.json`; Codex also reads `.claude-plugin/marketplace.json`.
- *Skills.* Discovered from `.agents/skills` (cwd up to the repository root), `~/.agents/skills` and a plugin's `skills/`; front matter `name`, `description`.
- *Not in the docs, verified first against real files:* the rollout location (`$CODEX_HOME/sessions/YYYY/MM/DD/rollout-*.jsonl` is the known layout), its record types (`session_meta`, `turn_context`, `response_item` with `message` / `reasoning` / `function_call` / `function_call_output` / `custom_tool_call`, `event_msg` with `token_count` carrying usage and `rate_limits`, `compacted`), where subagent transcripts go, whether one session can span several rollout files, whether `codex resume` finds a rollout its state database (`sqlite_home`) does not list, and what a hook's trust hash covers.

**Codex 0.179.0, observed (2026-12-22, plan 0033-tlp 1.1-1.3; fixtures and evidence in `mind-palace/session/agents/codex/testdata/README.md`).**

- *Trust hash.* `trusted_hash` is sha256 of the sorted compact JSON of the hook's event name, matcher (when the event honours one) and normalized handler: the command string as written (before `${VAR}` expansion), timeout (default filled in), async, statusMessage, onFailure, includeWorkspaceRoots, additionalContextLimit. Editing the command, timeout or matcher needs `/hooks` review again; changing the content of the script the command names does not, so a stable launcher path keeps capture running across releases. The state key is `<abs hooks.json>:<event>:<group>:<handler>`: reordering or inserting entries invalidates trust. An untrusted hook is skipped silently. Plugin hooks add `trusted_content_hash` over every file of the installed plugin, so any plugin update stops them until review: hooks belong in `~/.codex/hooks.json`, not in the plugin.
- *Rollouts.* `$CODEX_HOME/sessions/YYYY/MM/DD/rollout-<ts>-<uuidv7>.jsonl`, lines `{timestamp, ordinal, type, payload}`; types `session_meta`, `event_msg`, `response_item`, `turn_context`, `world_state`, `token_usage_record`, `compacted`, `inter_agent_communication_metadata`. Resume and compaction append to the same file. A fork writes a new file whose `session_meta.history_base {thread_id, end_ordinal_exclusive, end_byte_offset}` points into the parent instead of copying it, so readers stitch the parent's prefix in front. A subagent has its own file, named by `SubagentStop.agent_transcript_path`. Shell and patch calls run in "code mode": the `response_item` is a JS `exec` custom tool call, and the structured data is in `event_msg item_completed` (CommandExecution, FileChange) with ids equal to the hooks' `tool_use_id`.
- *Resume.* With the rollout moved away, `codex resume <id>` fails ("no rollout found") and the picker hides the session though the `threads` row in `state_5.sqlite` stays; a byte-identical copy back at the same path restores both with no database change. The picker lists interactive sessions only.
- *Environment.* User hooks (`~/.codex/hooks.json`) run through `$SHELL -lc` in the session cwd with no `CODEX_*`, `CODEX_HOME`, `PLUGIN_*` or session id in the environment (the payload carries the session). Plugin hooks get `PLUGIN_ROOT`, `CLAUDE_PLUGIN_ROOT`, `PLUGIN_DATA`, `CLAUDE_PLUGIN_DATA`. MCP servers get an allow-listed environment; plugin MCP servers also `PLUGIN_ROOT` and `PLUGIN_DATA`, with cwd the plugin root. Shell is tool `Bash` and patch `apply_patch`, both with `tool_input {"command": …}`; MCP tools are `mcp__<server>__<tool>`. A hook is killed with its process group at its timeout (1 s for `SessionEnd` and `Interrupt`); a `setsid nohup … </dev/null` child survives, a plain `&` child does not.
- *Plugin packaging (corrects the Plugins bullet above).* A root `plugin.json` that names no hooks does not load `hooks/hooks.json`; `extensions.com.openai.hooks` set to an empty value is accepted and loads nothing. A `.claude-plugin/plugin.json` beside the root manifest changes nothing; alone, it makes a legacy plugin that does load `hooks/hooks.json` and `.mcp.json`. The plugin MCP file is `mcp.json` with a required `$schema` and `type` per server; `command` must be a bare name or a `./` path resolved against the plugin root (never the cwd), `${PLUGIN_ROOT}` in `command` is rejected, and `${PLUGIN_ROOT}` / `${PLUGIN_DATA}` are expanded only in args, env and cwd.

- *MCP tool calls (observed 2026-12-22, story 0263-xg5).* A server's environment and `initialize` say nothing about the session, but every `tools/call` carries `params._meta`: `x-codex-turn-metadata` (`session_id`, `turn_id`, `model`, `workspaces` keyed by absolute git root, `codex_version`), `plugin_id`, `sessionId`, and, for a server that advertises the experimental capability `codex/sandbox-state`, `codex/sandbox-state.sandboxCwd`: a `file://` URI of the session's working directory. A plugin MCP server can therefore choose the repository per call though it starts in the plugin cache.

**clued today.**

- Capture is driven by hook events: `hooks/event-relay` posts to the daemon's socket (local) or runs `mind-palace hook relay` (remote). `session/ingest` tracks the session from `session_id` and `transcript_path`; the daemon (`session/daemon/daemon.go`, `trackSession`) tails the transcript only under `ProjectsDir` (`~/.claude/projects`); `session/catchup` applies the same prefix rule; `session/backfill` walks `ProjectsDir`.
- `TranscriptLine.Line` is `any`. 17 non-test files read Claude Code's line shapes (`session/enrichers/*`, `session/render`, `session/digest`, `session/text.go`, `session/query/budget_report.go`, `session/mongosession`, …). Stored hook events are read by Claude Code tool name too: `mongosession.BashEvents` (`search_commands`), `FileEvents` (`file_history`), the `file-tracker` and `edit-diff-stats` enrichers, `codeSyncRequest` in `cli/hook_relay.go`, `livestate`, the peers snapshot.
- `session/restore` writes under `ProjectsDir`. `hookguard` matches `Write`, `Edit`, `MultiEdit`, `NotebookEdit`, `Bash`.
- Only Claude Code's `hooks/session-start` rewrites `<data>/plugin-root` (read by the launcher `<data>/bin/clued-hook`) and starts the daemon.
- Per-machine config at `~/.claude/plugins/data/clued/config.json`. MCP instructions say "Claude Code sessions".

## Decisions

- **Three layers: MCP (any agent), Agent Skills and the portable plugin manifest (any agent), and session capture plus every other non-standard piece for Codex only.** — Robbie's call: adhere to the open standards so many agents can use clued, and build adapters only for Codex where no standard exists.
- **Capture: store each Codex line as written, with a neutral record beside it.** — Replaced (2026-12-23) by design 0041-he5, which the owner approved. This plan first chose approach A: translate each Codex record at capture into Claude Code's shape. Now readers decode the original line through one adapter per agent, and restore writes the original text.
- **Codex surfaces: the Codex CLI on macOS and Linux only.** — Robbie's call. Windows has its own design plan; Codex cloud tasks would need a hook-free remote capture path.
- **Codex hooks are registered in `~/.codex/hooks.json` through the stable launcher, never by the plugin.** — Codex skips a changed hook until it is re-reviewed, and clued releases on every push to main into a new versioned plugin folder. A command that never changes keeps capture running across releases; registering in one place keeps hooks from running twice. (Proposed; depends on what the trust hash covers, verified first.)
- **Codex's launcher reads its own pointer, `<data>/plugin-root-codex`, which the `clued` MCP server (started by Codex every session, no hook review) and Codex's `SessionStart` hook keep current. The MCP server also starts the daemon in local mode when Codex capture is on. One daemon per machine; the newest release wins.** — A Codex-only user has no Claude Code session-start to update the pointer or start the daemon, and a skipped hook cannot do it. A separate pointer keeps the two installs from overwriting each other and leaves Claude Code's session-start untouched. (Proposed.)
- **One config folder and daemon for both agents under `~/.claude/plugins/data/clued/`.** — A machine with both agents shares one daemon, socket, WAL and config; no existing key moves. The folder is created when only Codex is installed. (Proposed.)
- **Codex capture is opt-in (`codexCapture: true`, set by setup for Codex). Importing existing Codex sessions is offered at setup, not automatic.** — A Claude Code user who also has Codex installed must see no change, and nothing is captured that the user did not turn on. (Proposed.)
- **Hook events are stored as written, with the projection `agent_event` beside them.** — Replaced by design 0036-how, which is built: readers use the projection, not Claude Code's tool names.
- **One stored line per rollout record, `seq` = its line number; in a session with several rollout files each file starts where the previous one ended.** — Keeps dedup, cursors and restore 1:1 with the file, and prevents silent drops if line numbers collide across files. The key is settled by "Which Codex file goes where" in design 0041-he5: files are placed by their first line, and the session lists them in `rollout_files`.
- **The tool calls of both agents map to ATIF's kinds (`shell_command`, `file_write`, `file_read`, …); each tool keeps its own name.** — Replaced by design 0041-he5: readers key on the kind, not on Claude Code's tool names.
- **`ProjectPath` of a Codex session is derived from its `cwd` in Claude Code's `~/.claude/projects` naming.** — A repository's Claude Code and Codex sessions group together. (Proposed.)
- **Claude Code sessions keep no `agent` field (read as `claude-code`); Codex sessions carry `agent: codex`. A remote client whose server does not advertise `agent` in its capabilities refuses Codex capture.** — Claude Code documents do not change; an old server, which drops unknown fields, cannot mislabel Codex sessions as Claude Code. Design 0041-he5 extends this to lines: a Codex line names its agent, and a server must advertise `transcriptLines: 1` before a client sends it one.

### Rejected alternatives

- **B. Store Codex lines raw and teach each reader both formats.** — All 17 line readers and the hook-event readers change, and each future agent multiplies that work. Partly taken up by design 0041-he5: lines are stored raw, but only one adapter per agent knows its format, and the readers change once.
- **C. Capture Codex through its OpenTelemetry export only.** — No transcripts: no restore, no full-text search, no activities; gives up clued's core value.
- **Register Codex hooks in the plugin (`extensions.com.openai.hooks`).** — The hooked command would live in a per-release folder, so every release could trip Codex's trust review and silently stop capture.

## Design

### Layer 1: MCP for any agent

- The `clued` and `mind-palace` servers are unchanged in behaviour; their instructions and tool descriptions say "agent sessions" and name Claude Code or Codex where a feature is specific (status-line limits, Claude Code's OpenTelemetry events).
- A documented setup for agents without clued's plugin: install the release binary (the shim's download exposed as a command, or documented `curl` + checksum steps; builder's call), then one MCP config snippet per agent for `mind-palace session mcp` and `mind-palace mcp --no-session-tools --tools core`: Codex `config.toml`, Cursor, Gemini CLI, VS Code/Copilot, and a generic stdio entry.
- Without capture, such an agent still sees sessions captured by Claude Code and Codex on the same store, and plans, stories and the code graph work fully.

### Layer 2: skills and packaging

- `skills/clued-context` and `skills/plan-storage` stay Agent Skills; their text names MCP tools and labels Claude Code-only parts (plan mode, the write guard's tool names) as such.
- The four slash commands stay for Claude Code; each also becomes an Agent Skill (`clued-setup`, `clued-uninstall`, `clued-prime`, `clued-remember`) running the same script. The loose `skills/clued-setup.md` becomes `skills/clued-setup/SKILL.md`.
- A root `plugin.json` on the `agent-plugins.org` schema with an `extensions.com.openai` block (no hooks), a root `mcp.json`, and `.agents/plugins/marketplace.json`. `.claude-plugin/*` and `.mcp.json` stay. The release job bumps every manifest's version; `go test ./plugin/` checks they agree; `claude plugin validate . --strict` keeps passing.

### Agent identity

- `session.Session.Agent` (`codex`; empty reads as `claude-code`). `SessionQuery`, `find_sessions` and the CLI filter on it; summaries, activities and the peers report show it.
- Codex hook entries name the agent (`clued-hook --agent codex …`); the relay adds `clued_agent` to the event body. Nothing guesses the agent from a payload.

### Codex hooks and the launcher

- **Verified first:** what Codex's trust hash covers (command, plugin root, file, matcher, timeout), before any other Codex work.
- `register-hooks --codex` writes the hook set to `~/.codex/hooks.json` through `hooks/lib/settings.sh`'s safe-write rules, marked as clued's so only its own entries are rewritten; uninstall removes them. The set: the 14 events through `event-relay --agent codex`, `session-start --agent codex`, `hook prime`, `hook write-guard`, `hook stop-guard`, `hook peer-guard`, all through `<data>/bin/clued-hook --agent codex`, which reads `<data>/plugin-root-codex`. The set is generated from one source; `go test ./plugin/` checks each event is registered once. Setup tells the user to review them once with `/hooks`.
- A release that changes the hook set is deliberate: its notes and `check-setup` say a re-review is needed.
- The `clued` MCP server writes `plugin-root-codex` from its own plugin root when Codex starts it, and starts the daemon in local mode when `codexCapture` is on (the same start, lock and pid rules as `session-start`). A running daemon from an older release is replaced; a newer one is left.
- `SessionEnd` (1 s): the relay posts and returns; memory runs detached as today.

### Capture

Design 0041-he5 holds the details; plans 0042-xa0 and 0033-tlp build it.

- With `codexCapture` on, the daemon, `session/catchup` and `session/backfill` accept transcripts under the Codex sessions root (`codexSessionsDir`, default `$CODEX_HOME/sessions`, `CODEX_HOME` defaulting to `~/.codex`) with the same cleaned-prefix rule as `ProjectsDir`.
- The daemon also watches the Codex sessions root for new and growing rollouts and tails them, so a skipped hook loses no transcript.
- An adapter (`session/agents/codex`): one rollout line in, one neutral record out, with no state between lines. The stored line holds `line` as Codex wrote it, `agent: codex`, its exact text in `original`, and `agent_line`, the short form of the record, which the store computes. `seq` is the line number, counted on over the files of a thread. A record type without a counterpart is a line without events. Nothing stored needs a version to be read again: readers decode the line with the adapter they have.
- Each rollout file is placed by its first line, not by a hook's session id: a subagent's hooks and file carry the root's id.
- Hook events: stored as written with `agent_event` (design 0036-how). Claude Code events are stored exactly as today.
- Usage: from the rollout's `token_usage_record`, one per model request, and only those of the line's own thread. OpenAI model prices join the price table; an unknown model counts tokens with no cost.
- Limits: rate-limit snapshots in the rollout become `LimitsSampled` events under `session/limits`' rules.
- Subagents: a subagent's file is stored as `SubagentLine`s of the root session, keyed by its own thread id.
- Redaction masks `line` and, in the text itself, `original`; the record is made from the masked line. Remote mode's `hook relay` and catch-up push `line`, `agent`, `cwd` and `original`; the server computes its own record.

### Skipped-hook detection

- When the daemon sees a Codex rollout that no Codex hook event named within the session's first minute, it records that Codex hooks are not running. `check-setup` (Claude Code), `mind-palace session status`, the `clued-setup` skill and the prime report's `CLUED` section say so and give the fix (`/hooks`, or `register-hooks --codex`).
- Remote mode (no daemon): `hook relay` notes rollouts under the Codex root newer than its last run and catch-up pushes them; the builder decides whether the `clued` MCP server also runs that catch-up.

### Restore

- `restore_session` / `session restore` on a Codex session write the lines' `original` text in `seq` order to the rollout files under the Codex sessions root, under their recorded names: every file of the thread and its subagents, and the missing parents of a fork. They print the `codex resume` command. An existing file is never overwritten. A session whose text was masked is restored with a notice; restore refuses when a line has no original text. `codex resume` needs no change to the state database (Current State).

### Prime and guards

- `hook prime --agent codex` answers Codex's `SessionStart` with `additionalContext`; the hook entry sets `additionalContextLimit` to fit the report; if a cap remains, sections are dropped by their existing budgets, never cut mid-section.
- `hookguard` learns `apply_patch` (paths parsed from `tool_input.command`) for `write-guard` and `peer-guard`, and the shell tool for `write-guard`'s shell rules; decisions use `hookSpecificOutput.permissionDecision`. `stop-guard` and `status-review` run on Codex's `Stop`.

### Server and version skew

- `server/sessionapi` stores and filters on `agent` and advertises it in capabilities; PROTOCOL.md documents the field, the filter and the capability. Clued Cloud picks it up with its usual pin bump after the release.

### Error Handling

- A line of an unknown rollout record type is stored as written, without events, and its type is logged once; never dropped.
- An adapter failure on one line stores the line without events and continues.
- A transcript path outside both roots is refused and logged, as today.
- An old server without the capability `transcriptLines: 1`: Codex capture is refused with a message naming the server version needed; Claude Code capture is unaffected.

### Edge Cases

- A session resumed or forked into a new rollout file under the same `session_id`.
- A compaction rewriting history.
- Claude Code and Codex running at once in one repository (peers, peer-guard across agents).
- Codex installed but `codexCapture` off: nothing changes.
- The plugin updated by Codex and the old version folder pruned before the MCP server runs.
- `CODEX_HOME` set to a non-default folder.

## Considerations

- **Security:** - The `original` text is masked in place and must agree with the masked line, or it is dropped; nothing Codex wrote reaches the store unredacted.
- The Codex root prefix check uses the same cleaned-prefix rule as `ProjectsDir` (no symlink or `..` escapes); paths from hook payloads are validated inline (`filepath.IsLocal` / `Clean` + prefix) where used.
- `~/.codex/hooks.json` writes follow `hooks/lib/settings.sh` (mode kept, symlink written through, nothing left on failure) and touch only clued's entries.
- Capture is opt-in; no Codex session is read before the user turns it on.
- **Performance:** - The daemon's watch of the Codex root uses the existing poll tailer; only rollouts of the last day are watched for growth after start, older ones only on backfill.
- The adapter works per line, in memory, with no extra store round trips.

## Testing

- Real Codex rollouts recorded with a pinned Codex CLI version (plain session, shell and `apply_patch` calls, a subagent, a compaction, a resume, a fork), redacted, in `testdata/`; goldens of their neutral records.
- `sessiontest` and the existing reader tests run over Codex lines read through the adapter as well as Claude Code lines; Claude Code fixtures and goldens unchanged.
- `go test ./plugin/` runs `event-relay --agent codex`, `session-start --agent codex`, `register-hooks --codex` and the launcher in local and remote mode, checks the Codex hook set and the manifests' versions.
- `hookguard` tests for `apply_patch` and the Codex shell tool.
- A manual `scripts/verify-codex.sh` (like `verify-prime.sh`) runs real `codex exec` sessions and checks capture, prime, guards, restore + `codex resume`, and capture surviving a plugin upgrade.

## Scope

**In scope:**

- MCP setup docs and snippets for any MCP agent
- Agent Skills for every skill and slash command
- Root `plugin.json` (agent-plugins.org) with a Codex block, `mcp.json`, `.agents/plugins/marketplace.json`
- Codex CLI on macOS and Linux: hooks, capture (transcripts, subagents, hook events, usage, limits), restore, prime, guards, setup and uninstall
- `agent` on sessions and on transcript lines, its filter, the server capabilities

**Out of scope:**

- Codex on native Windows — its own design plan
- Codex cloud tasks — needs a hook-free remote capture path
- The Codex IDE extension as a promise — expected to work through the same `~/.codex`; one recorded session confirms it
- Capture for agents other than Claude Code and Codex — no open standard for capture; layers 1 and 2 only
- Codex OpenTelemetry export into clued's OTLP receiver — the rollout gives usage and limits
- A Codex-backed memory engine — the default `extract` engine works on Codex lines read through the adapter
- Restoring a session into the other agent — not asked for
- OpenAI's public plugin directory — plugins with lifecycle hooks are not eligible

## Open Questions

- [x] What does Codex's hook trust hash cover? (Verified first; decides whether the stable launcher keeps capture running across releases.) — builder — The hook's event, matcher and handler settings with the command as written, not the script's content: a stable launcher keeps trust across releases (Current State, Codex 0.179.0).
- [x] Rollout layout and record types, subagent transcript location, several files per session, and what `codex resume` needs, from recorded fixtures. — builder — Answered in Current State (Codex 0.179.0): one file per session, appended on resume and compaction; forks and subagents get their own files; resume needs the rollout back at its recorded path.
- [x] Should the `clued` MCP server run remote-mode catch-up of Codex rollouts? — builder — No: its environment and initialize params name neither the session nor the rollout, so catch-up stays with the hooks. (Each tools/call's `_meta` does carry the session id and the working directory; see Current State. That is enough to choose the repository per call, not to run catch-up between calls.)


