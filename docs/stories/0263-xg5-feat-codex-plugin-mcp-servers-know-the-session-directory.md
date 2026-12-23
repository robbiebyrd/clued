---
id: 0263-xg5
title: Codex plugin MCP servers know the session's directory
purpose: Let the Codex plugin carry clued's MCP servers without them acting on the plugin's cached copy instead of the user's repository.
type: feat
status: complete
priority: "3"
created: "2026-12-22T17:16:04.442Z"
updated: "2026-12-23T06:19:00.739Z"
started: "2026-12-23T03:05:48.410Z"
completed: "2026-12-23T05:08:22.536Z"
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
  web:
    pull-request: https://github.com/robbiebyrd/clued/pull/104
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
    status: complete
  "4":
    status: complete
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

- [x] [MANUAL] A Codex session in a repository other than clued, with clued installed as a Codex plugin, lists that repository's plans with `plan_list` and primes it with `prime_context`
- [x] No tool that depends on the repository acts on the plugin's cached copy: it uses the session's repository or refuses with an error that says how to fix it (test)
- [x] Root `mcp.json` is present with `./scripts/clued` commands and the manifest test requires the anchored form

## Work Log

### 2026-12-22T18:26:05.315Z - Step 1 started. Codex 0.179.0 is the latest release (npm). Its recorded initialize params carry no roots capability. Codex's source (main) shows another way in: a server that advertises the experimental capability codex/sandbox-state receives _meta["codex/sandbox-state"].sandboxCwd (the turn's cwd) on every tools/call (codex-rs/codex-mcp/src/sandbox_metadata.rs, core/src/mcp_tool_call.rs augment_mcp_tool_request_meta_with_sandbox_state). Checking it on 0.179.0 with a plugin MCP server.

### 2026-12-22T18:27:57.111Z - Step 1 answered, observed on codex-cli 0.179.0 with a throwaway plugin MCP server (one exec run in a scratch repository; plugin removed, ~/.codex/config.toml byte-identical afterwards). The server still starts with cwd = the plugin cache copy, but every tools/call carries params._meta with: x-codex-turn-metadata {session_id, thread_id, turn_id, model, workspaces: {<abs git root>: {latest_git_commit_hash, has_changes}}, codex_version} (no capability needed), plugin_id, sessionId, threadId; and, because the server advertised the experimental capability codex/sandbox-state, codex/sandbox-state.sandboxCwd = file://<the session's working directory> (also under the deprecated codex/sandbox-state-meta). So the servers can learn the repository per call; step 2's fallback design is not needed. Tool calls in exec need approval: they were cancelled under the default policy and refused under approval_policy=never.

### 2026-12-22T18:29:53.501Z - Decided (Robbie, 2026-12-22): both MCP servers choose the repository per tool call. They advertise the experimental capability codex/sandbox-state and take, in order, _meta["codex/sandbox-state"].sandboxCwd (a file:// URI), the single key of _meta["x-codex-turn-metadata"].workspaces, then their own working directory. A server running inside a Codex plugin cache with neither refuses repository tools with an error that names config.toml. Claude Code is unchanged. Build it after plan 0037-krm's agent-hooks branch reaches main: it needs story 0237-kdn (config and palace loaded from a directory without os.Chdir), complete there but not on main. Step 2 (a fallback design) is skipped because step 1 found the metadata.

### 2026-12-23T03:05:42.051Z - Unblocked: plan 0037-krm (#97, with 0237-kdn's config.LoadIn and App.initIn) and plan 0038-vw4 (#98, #99) are on main (v1.2.49). Step 3 started on branch feat/codex-continue.

### 2026-12-23T03:05:48.758Z - Started with force: plan 0037-krm stays in progress only for 0252-cr2's manual checks; the code this story needs (0237-kdn) is on main.

### 2026-12-23T03:42:36.450Z - Step 3 done in e26dc35, da5f56c, dc8097a (per-call repository from Codex's _meta in both servers, codex/sandbox-state advertised, refusal in a plugin cache, palace cache keyed by config source, plans/stories dirs, git root and server project; root mcp.json restored). Task review: spec compliant, approved, no Critical or Important findings; go test -race ./... passed (109 packages).

### 2026-12-23T03:42:36.902Z - Step 4, real check on codex-cli 0.179.0 (plugin installed from a local marketplace copy of the branch, scratch repository with one plan, removed afterwards; ~/.codex/config.toml identical to its backup): prime_context described the scratch repository (cwd and project_path of the session, server cwd in the plugin cache). plan_list was NOT offered: Codex caps the MCP tool specs of all agent plugins at 64,000 bytes in total and 8,000 per tool (core/src/mcp_tool_exposure.rs, MAX_AGENT_PLUGIN_MCP_TOTAL_BYTES), and hides the tools past the cap. clued's session server came first and the mind-palace tools were all hidden. With the session server removed from the cached mcp.json, plan_list returned the scratch repository's plan (so the per-call repository works), but only 43 of mind-palace's 54 core tools were visible: Codex counts about 1,500 bytes per tool, roughly the server instructions on top of each tool's name, description and schema. Criterion 1 is open until clued's plugin tools fit the cap.

### 2026-12-23T03:47:56.255Z - Decided (Robbie, 2026-12-23): fit Codex's cap by trimming every tool description, schema and the server instructions for all clients (Claude Code too), keeping every tool. Codex 0.179.0's accounting (core/src/tools/handlers/mcp.rs, tools/src/mcp_tool.rs): each agent-plugin tool's spec is a namespace {name, description = the server's instructions cut to 1,000 bytes, tools: [the function: name, description cut to 1,000 bytes plus the plugin note, parameters]}; the specs of all agent-plugin tools together may hold 64,000 bytes, one at most 8,000, and tools past the cap are hidden.

### 2026-12-23T04:42:44.115Z - Step 4 re-run after the trim (745640b, b84c4b2, 84bbd0b; TestCodexPluginToolBudget counts 54,647 of the 56,000 bytes it allows; Codex's cap is 64,000) on codex-cli 0.179.0, plugin from a local marketplace copy of the branch in a scratch repository: Codex showed all 28 clued and all 54 mind-palace tools; plan_list returned the scratch repository's plan 0001-00q and prime_context reported cwd and project_path of the scratch repository, while both servers ran in the plugin cache. Plugin and marketplace removed afterwards; ~/.codex/config.toml identical to its backup.

### 2026-12-23T05:08:20.625Z - Trim reviewed (two findings rounds; re-review approved): fix round 1 (07971ee, fcd5e3c) restored two facts and made TestCodexPluginToolBudget an upper bound of Codex 0.179.0's count (55,973 of 56,000 with the environment-qualified names; about 54,800 with Codex's default naming, cap 64,000). Criterion 1 checked on the build before fix round 1 (text only changed since, still under the cap). go test -race ./... passed (109 packages); the MongoDB suites run in CI.

### 2026-12-23T06:04:07.501Z - Rebuilt on main after the documentation restructure (2026-12-23): branch feat/codex-mcp-repo carries the reviewed code commits of feat/codex-continue, docs moved into the new layout; tests pass (race, MongoDB suites, plugin).

### 2026-12-23T06:04:51.620Z - PR #104 opened (2026-12-23): https://github.com/robbiebyrd/clued/pull/104

### 2026-12-23T06:19:00.738Z - PR #104 merged (2026-12-23).
