---
id: 0263-xg5
title: Codex plugin MCP servers know the session's directory
purpose: Let the Codex plugin carry clued's MCP servers without them acting on the plugin's cached copy instead of the user's repository.
type: feat
status: in_progress
priority: "3"
created: "2026-12-22T17:16:04.442Z"
updated: "2026-12-23T03:05:48.758Z"
started: "2026-12-23T03:05:48.410Z"
tags:
  - codex
  - mcp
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
      - mcp.json
      - mind-palace/plugin/manifest_test.go
      - docs/agents.md
  specs:
    - mind-palace/session/agents/codex/testdata/README.md
  stories:
    - ["0209-tdt", "included"]
    - ["0237-kdn", "depends"]
  plans:
    - ["0033-tlp", "included"]
    - ["0037-krm", "depends"]
progress:
  "1":
    status: complete
  "2":
    status: rejected
  "3":
    status: in_progress
  "4":
    status: pending
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# Codex plugin MCP servers know the session's directory

## Problem Statement

Codex 0.179.0 starts a plugin's MCP servers with the working directory set to the installed plugin copy (`~/.codex/plugins/cache/<marketplace>/<plugin>/<version>`) and tells them nothing about the session: no working directory in the environment, no MCP roots in `initialize`. clued's servers take the repository from their working directory, so `plan_*`, `story_*`, `prime_context`, `render_context` and the `code_*` tools act on the cached copy of clued. Observed in story 0209-tdt's real install check: `plan list` in the cache folder returned clued's own plans.

**Impact:** Until this is fixed the Codex plugin ships without a root `mcp.json` (Robbie's decision, 2026-12-22): Codex users register the two servers in `~/.codex/config.toml`, where they start in the session's directory. A plugin `mcp.json` today would write plans and stories into the cache and, in remote mode, onto the server under the cache's project.

## Steps

### 1: Find what Codex offers

Check whether a later Codex release passes MCP roots, a session working directory or a project path to plugin MCP servers (changelog, `rmcp-client` source, a recorded `initialize`). If it does, use it and skip step 2.

### 2: Choose the repository without the working directory

Otherwise decide how the servers learn the repository: an explicit `cwd`/`repository` argument on every tool that depends on it, MCP roots when a client sends them, or a refusal with a clear error when started inside a plugin cache. Record the choice on plan 0030-nrn.

### 3: Ship mcp.json again

Add the root `mcp.json` (`$schema`, `type: stdio`, `command: ./scripts/clued`) and turn the manifest test's "must not exist" assertion back into the anchored-form requirements of commit 6d65750, plus the CI path filters, release-plan and release-job checks.

### 4: Real check

Install clued from a local marketplace into a pinned Codex, open a session in another repository, and confirm `plan_list` and `prime_context` describe that repository.

## Acceptance Criteria

- [ ] [MANUAL] A Codex session in a repository other than clued, with clued installed as a Codex plugin, lists that repository's plans with `plan_list` and primes it with `prime_context`
- [ ] No tool that depends on the repository acts on the plugin's cached copy: it uses the session's repository or refuses with an error that says how to fix it (test)
- [ ] Root `mcp.json` is present with `./scripts/clued` commands and the manifest test requires the anchored form

## Work Log

### 2026-12-22T18:26:05.315Z - Step 1 started. Codex 0.179.0 is the latest release (npm). Its recorded initialize params carry no roots capability. Codex's source (main) shows another way in: a server that advertises the experimental capability codex/sandbox-state receives _meta["codex/sandbox-state"].sandboxCwd (the turn's cwd) on every tools/call (codex-rs/codex-mcp/src/sandbox_metadata.rs, core/src/mcp_tool_call.rs augment_mcp_tool_request_meta_with_sandbox_state). Checking it on 0.179.0 with a plugin MCP server.

### 2026-12-22T18:27:57.111Z - Step 1 answered, observed on codex-cli 0.179.0 with a throwaway plugin MCP server (one exec run in a scratch repository; plugin removed, ~/.codex/config.toml byte-identical afterwards). The server still starts with cwd = the plugin cache copy, but every tools/call carries params._meta with: x-codex-turn-metadata {session_id, thread_id, turn_id, model, workspaces: {<abs git root>: {latest_git_commit_hash, has_changes}}, codex_version} (no capability needed), plugin_id, sessionId, threadId; and, because the server advertised the experimental capability codex/sandbox-state, codex/sandbox-state.sandboxCwd = file://<the session's working directory> (also under the deprecated codex/sandbox-state-meta). So the servers can learn the repository per call; step 2's fallback design is not needed. Tool calls in exec need approval: they were cancelled under the default policy and refused under approval_policy=never.

### 2026-12-22T18:29:53.501Z - Decided (Robbie, 2026-12-22): both MCP servers choose the repository per tool call. They advertise the experimental capability codex/sandbox-state and take, in order, _meta["codex/sandbox-state"].sandboxCwd (a file:// URI), the single key of _meta["x-codex-turn-metadata"].workspaces, then their own working directory. A server running inside a Codex plugin cache with neither refuses repository tools with an error that names config.toml. Claude Code is unchanged. Build it after plan 0037-krm's agent-hooks branch reaches main: it needs story 0237-kdn (config and palace loaded from a directory without os.Chdir), complete there but not on main. Step 2 (a fallback design) is skipped because step 1 found the metadata.

### 2026-12-23T03:05:42.051Z - Unblocked: plan 0037-krm (#97, with 0237-kdn's config.LoadIn and App.initIn) and plan 0038-vw4 (#98, #99) are on main (v1.2.49). Step 3 started on branch feat/codex-continue.

### 2026-12-23T03:05:48.758Z - Started with force: plan 0037-krm stays in progress only for 0252-cr2's manual checks; the code this story needs (0237-kdn) is on main.
