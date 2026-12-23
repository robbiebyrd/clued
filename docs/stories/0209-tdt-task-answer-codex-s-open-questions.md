---
id: 0209-tdt
title: Answer Codex's open questions
purpose: Fix the Codex facts the design depends on before any product code uses them.
type: task
status: complete
priority: "3"
created: "2026-12-21T14:50:32.187Z"
updated: "2026-12-22T17:32:23.783Z"
started: "2026-12-22T16:26:10.081Z"
completed: "2026-12-22T17:20:00.167Z"
tags:
  - codex
  - spike
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
  specs:
    - docs/plans/0030-nrn-dsgn-clued-for-codex-and-other-agents-through-open-standards.md
    - docs/plans/0032-z7t-impl-implement-clued-for-codex-and-other-agents.md
  plans:
    - ["0033-tlp", "included", ["1.2", "1.3"]]
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# Answer Codex's open questions

## Problem Statement

Plan 0030-nrn rests on facts the docs do not give: what Codex's hook trust hash covers, the rollout layout and record types, subagent transcript location, whether one session spans several rollout files, what `codex resume` needs, and what Codex sets in hook and MCP environments (`CLAUDE_PLUGIN_DATA`). A wrong guess on the trust hash would silently stop capture after every release.

## Steps

### 1: Trust hash

Edit a hook entry four ways (command, timeout, matcher, the file behind an unchanged command) and record which make Codex skip it until `/hooks` review.

### 2: Rollout, resume and environment facts

Per plan 0032-z7t section 1.2 steps 2-4, recorded in the testdata README.

### 3: Record on the design plan

Tick 0030-nrn's open questions and add the answers to its Current State with `plan_update`. If the trust hash covers anything the launcher cannot hold stable, stop and raise it with Robbie before Phase 6.

## Acceptance Criteria

- [x] [MANUAL] The testdata README answers every question of plan 0032-z7t section 1.2
- [x] [MANUAL] Plan 0030-nrn's open questions are ticked and its Current State carries the findings
- [~] Root mcp.json added only with a plugin-root-anchored command form Codex is shown to expand (never cwd-relative), with a test that requires the anchored form
- [x] Codex's hook discovery recorded for an installed plugin (root plugin.json, .claude-plugin manifests): whether it loads hooks/hooks.json by default and whether an explicit extensions.com.openai.hooks value with no hooks is accepted; .agents/plugins/marketplace.json returns only with a test proving Codex cannot load Claude Code's hooks

## Work Log

### 2026-12-22T16:59:23.352Z - Trust hash (observed in /hooks + recomputed exactly from source discovery.rs hook_hash): sha256 of sorted JSON {event_name, matcher, hooks:[normalized handler: command as written, timeout, async, statusMessage, onFailure...]}. Editing command, timeout or matcher needs re-review; editing the script's content does not; key is <abs hooks.json>:<event>:<group>:<handler>, so reordering invalidates. Plugin hooks add trusted_content_hash over every file of the installed plugin: any plugin file change skips its hooks.

### 2026-12-22T16:59:24.543Z - Rollouts: $CODEX_HOME/sessions/YYYY/MM/DD/rollout-<ts>-<uuidv7>.jsonl, lines {timestamp, ordinal, type, payload}. Resume and compaction append to the same file; fork writes a new file with history_base {thread_id, end_ordinal_exclusive, end_byte_offset} (paginated history, parent not copied); subagents get their own file (agent_transcript_path in SubagentStop). Shell/patch run in code mode: structured data is in event_msg item_completed CommandExecution/FileChange.

### 2026-12-22T16:59:25.865Z - Resume: with the rollout moved away, codex resume <id> fails (no rollout found) and the picker hides it though the state_5.sqlite threads row stays; put back byte-identical at the same path, both work again with no DB change. The picker lists only interactive (cli) sessions.

### 2026-12-22T16:59:27.093Z - Environment: user hooks run via $SHELL -lc in the session cwd with no CODEX_* or PLUGIN_* variables; plugin hooks get PLUGIN_ROOT/CLAUDE_PLUGIN_ROOT/PLUGIN_DATA/CLAUDE_PLUGIN_DATA. MCP servers get an allow-listed env (HOME, PATH, USER, ...), plugin MCP adds PLUGIN_ROOT/PLUGIN_DATA; no session id or rollout path reaches an MCP server. Tool names: Bash and apply_patch, tool_input {command: ...}.

### 2026-12-22T16:59:27.563Z - Detached child: SessionEnd and Interrupt hooks are killed (with their process group) at the 1 s timeout; a plain background child dies, a setsid nohup child with stdin handed off survives and wrote its marker 5 s later (observed for both events).

### 2026-12-22T16:59:27.959Z - Plugin packaging: with a root Agent Plugins plugin.json, hooks/hooks.json is not loaded unless extensions.com.openai.hooks names it; empty values ([], {}, "") are accepted and load nothing; a .claude-plugin/plugin.json beside it changes nothing, but alone it makes a legacy plugin that does load hooks/hooks.json. Agent Plugins mcp.json needs $schema and type; command must be bare or ./ (resolved against the plugin root); ${PLUGIN_ROOT} expands only in args/env/cwd, ${CLAUDE_PLUGIN_ROOT} never.

### 2026-12-22T17:03:48.087Z - Review (controller): the testdata README answers every question of section 1.2 (trust hash, rollouts, resume, environment, detached child, MCP and session). Not established: whether rollout file names use local time (the machine runs in UTC), restoring at a path other than the database's, SessionEnd reasons other than 'other', automatic compaction. Findings recorded on 0030-nrn (Current State, open questions ticked) and on 0036-how (two open questions answered, trust-hash note). Packaging facts for 1.3 recorded; 1.3's implementation (criteria 3 and 4) follows.

### 2026-12-22T17:13:48.023Z - Codex plugin packaging back (6d65750): plugin.json extensions.com.openai.hooks=[], root mcp.json (./scripts/clued, Agent Plugins $schema, type stdio), .agents/plugins/marketplace.json (clued@clued); manifest tests require them. Real check with codex-cli 0.179.0 from the worktree: /hooks 0 installed for every event, /mcp clued connected (28 tools) and mind-palace connected (54 tools); removed after, ~/.codex/config.toml byte-identical. Found: plugin MCP servers run with cwd = the plugin cache folder, so plan/story tools see the plugin's own copy, not the user's repo (documented in docs/agents.md).

### 2026-12-22T17:14:56.322Z - Review (controller) of 6d65750: the packaging works as built (0 hooks; clued 28 tools and mind-palace 54 tools connected), but Codex starts plugin MCP servers with cwd = the plugin cache copy and no session working directory or MCP roots, so plan_*, story_*, prime_context, render_context and the code tools act on the cached copy of clued instead of the user's repository (a plan write lands in the cache and, in remote mode, on the server under the cache's project). Criterion 3 waits on Robbie's decision on whether mcp.json ships.

### 2026-12-22T17:19:38.770Z - Section 1.3 decided (Robbie, 2026-12-22): the Codex plugin ships skills only. Commits 6d65750 and 1c4c728: plugin.json sets extensions.com.openai.hooks to [], .agents/plugins/marketplace.json returns (clued@clued), and no root mcp.json until story 0263-xg5 lets the servers work from the plugin folder. The manifest test requires the empty hooks value, the root plugin.json (so Codex never treats .claude-plugin as a legacy manifest that loads hooks/hooks.json) and the absence of mcp.json. Real install from the worktree with codex-cli 0.179.0: /hooks showed 0 hooks for every event.

### 2026-12-22T17:32:23.783Z - Delivered in pull request https://github.com/robbiebyrd/clued/pull/94.
