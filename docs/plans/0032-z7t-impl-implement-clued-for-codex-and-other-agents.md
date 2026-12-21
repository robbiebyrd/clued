---
id: 0032-z7t
title: 'Implement clued for other agents: MCP, skills and agent identity'
type: impl
status: complete
priority: "3"
created: "2026-12-21T14:48:15.073Z"
updated: "2026-12-21T16:23:15.935Z"
completed: "2026-12-21T16:23:15.935Z"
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
  specs:
    - docs/plans/0030-nrn-dsgn-clued-for-codex-and-other-agents-through-open-standards.md
  plans:
    - ["0030-nrn", "parent"]
progress:
  "2":
    status: complete
  "2.1":
    status: complete
  "2.2":
    status: complete
  "2.3":
    status: complete
  "2.4":
    status: complete
  "3":
    status: complete
  "3.1":
    status: complete
  "3.2":
    status: complete
  "3.3":
    status: complete
  "5":
    status: complete
  "5.1":
    status: complete
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# Implement clued for other agents: MCP, skills and agent identity

## Summary

**Goal:** Ship the agent-neutral half of plan 0030-nrn: clued's MCP servers and skills documented and packaged for any agent, sessions that record which agent produced them, and the reserved Codex capture settings.

**Problem:** clued only works inside Claude Code; other agents have no documented way in, and the session model cannot say which agent a session came from.

**Approach:** Agent-neutral MCP instructions, Agent Skills in place of slash commands, a portable root `plugin.json`, `docs/agents.md`, then `agent` on sessions through both stores, the server and the tools. Codex session capture, hooks, setup, prime, guards and restore moved to plan 0033-tlp, which keeps this plan's section numbers for them.

---

# Part 2 — Implementation

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Spec:** `docs/plans/0030-nrn-dsgn-clued-for-codex-and-other-agents-through-open-standards.md` (read it with this plan).

**Architecture:** Layers 1 and 2 of the design (MCP and skills) need no Codex facts. `Session.Agent` is added so later Codex capture (plan 0033-tlp) has a place to record the agent, with Claude Code sessions stored exactly as before (no key written).

**Tech Stack:** Go 1.26 (`mind-palace/`), bash + `jq`, MongoDB and in-memory session stores, `httptest` for the remote adapters.

**Moved to 0033-tlp:** Phase 1 (verify Codex), Phase 4 (translator), 5.2–5.5 (capture wiring), Phase 6 (Codex hooks, launcher, setup), Phase 7 (prime, guards, restore), Phase 8 (end to end and Codex docs).

**Changed during execution (rulings in the ledger):** the four slash commands were deleted rather than kept as pointers (a skill shadows a same-named command); there is no root `mcp.json` and no `.agents/plugins/marketplace.json` (a cwd-relative command is a binary-planting risk, and Codex loads `hooks/hooks.json` from a plugin that names no `hooks`), both return only through 0033-tlp 1.3; `remotesession.Capabilities(ctx, *remote.Client)` is the single entry point; `query.FindSessions` post-filters on the agent for old servers.

## Constraints

- Claude Code is unchanged: its hooks (`hooks/hooks.json`), stored transcript lines, stored hook events and session documents are byte-for-byte what they are today; every existing Claude Code fixture and golden passes untouched.
- Codex capture is opt-in: with `codexCapture` false nothing reads, watches or tails under the Codex root.
- Every entrypoint change is documented in PROTOCOL.md in the same commit; CLAUDE.md's layout table names new packages.
- `test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...` passes after every task; commits are signed off (`git commit -s`, `Signed-off-by: Robbie Byrd <me@robbiebyrd.com>` plus the `Co-Authored-By:` trailer).
- Plans and stories change only through the `plan_*` / `story_*` tools.

## Files

| File | Change | Responsibility |
|---|---|---|
| `mind-palace/session/model.go` | modify | `Session.Agent`, `AgentName()`, `Capabilities` |
| `mind-palace/session/store.go` | modify | `SessionQuery.Agents` |
| `mind-palace/session/config.go` | modify | `CodexCapture`, `CodexSessionsDir` (reserved) |
| `mind-palace/session/memsession/`, `mind-palace/session/mongosession/` | modify | store and filter `agent` |
| `mind-palace/server/sessionapi/` | modify | `agent` stored and filtered, capabilities route |
| `mind-palace/session/remotesession/` | modify | `Capabilities` |
| `mind-palace/session/query/`, `mind-palace/cli/session.go` | modify | agent filter and field, post-filter |
| `mind-palace/session/sessionmcp/sessionmcp.go` | modify | agent-neutral instructions, `agent` filter |
| `skills/` | modify | Agent Skills for setup, uninstall, prime, remember; generalized text |
| `commands/` | delete | Superseded by the skills |
| `plugin.json` | create | Portable manifest (agent-plugins.org) with `extensions.com.openai` |
| `scripts/release-plan.sh`, `.github/workflows/mind-palace.yml` | modify | bump and check the root manifest too |
| `docs/agents.md` | create | Any-agent MCP setup and snippets |
| `PROTOCOL.md` | modify | agent field, filter, capabilities, reserved config keys |

## Phase 2: Open-standard layers (any agent)

### 2.1: Agent-neutral MCP instructions

**Files:**
- Modify: `mind-palace/session/sessionmcp/sessionmcp.go`
- Test: `mind-palace/session/sessionmcp/context_tools_test.go`

**Depends on:** none

- [ ] **Step 1: Write the failing test** — `TestInstructionsAreAgentNeutral`: `sessionmcp.Instructions`, `RemoteInstructions` and every tool description contain no "Claude Code sessions" / "Claude Code session"; descriptions of `get_limits` and the telemetry part of `get_session_context` still name Claude Code where the source is Claude Code only.
- [ ] **Step 2: Run it and see it fail** — `cd mind-palace && go test ./session/sessionmcp -run TestInstructionsAreAgentNeutral`
- [ ] **Step 3: Reword** — "agent sessions (Claude Code, Codex)"; keep every tool name the existing `TestInstructionsNameTheContextTools` checks.
- [ ] **Step 4: Run the package tests** — `cd mind-palace && go test ./session/sessionmcp`
- [ ] **Step 5: Commit**

### 2.2: Skills as Agent Skills

**Files:**
- Create: `skills/clued-setup/SKILL.md`
- Create: `skills/clued-uninstall/SKILL.md`
- Create: `skills/clued-prime/SKILL.md`
- Create: `skills/clued-remember/SKILL.md`
- Modify: `skills/clued-context/SKILL.md`
- Modify: `skills/plan-storage/SKILL.md`
- Modify: `commands/clued-setup.md`
- Modify: `commands/clued-uninstall.md`
- Modify: `commands/clued-prime.md`
- Modify: `commands/clued-remember.md`
- Delete: `skills/clued-setup.md`
- Test: `mind-palace/plugin/skills_test.go`

**Depends on:** none

- [ ] **Step 1: Write the failing test** — `TestSkillsAreAgentSkills`: every `skills/*` entry is a folder with `SKILL.md` whose front matter has exactly `name` (equal to the folder name) and a non-empty `description`; no loose `skills/*.md`; the four commands each have a skill of the same name.
- [ ] **Step 2: Run it and see it fail** — `cd mind-palace && go test ./plugin -run TestSkillsAreAgentSkills`
- [ ] **Step 3: Write the skills** — Each skill's body runs the same script or `mind-palace` command its slash command runs; the command files keep working and point at the skill text rather than duplicating it where Claude Code allows. Mark Claude Code-only parts (plan mode, `/hooks` vs Claude settings) as such in `plan-storage` and `clued-context`.
- [ ] **Step 4: Run the plugin tests and the strict validation** — `cd mind-palace && go test ./plugin && cd .. && claude plugin validate . --strict`
- [ ] **Step 5: Commit**

### 2.3: Portable manifests and marketplace

**Files:**
- Create: `plugin.json`
- Create: `mcp.json`
- Create: `.agents/plugins/marketplace.json`
- Modify: `scripts/release-plan.sh`
- Modify: `.github/workflows/mind-palace.yml`
- Test: `mind-palace/plugin/license_test.go`
- Test: `mind-palace/plugin/manifest_test.go`

**Depends on:** none

- [ ] **Step 1: Write the failing test** — `TestManifestVersionsAgree` extended: `plugin.json`, `.claude-plugin/plugin.json` and both marketplaces carry the same version; `TestPortableManifest`: `plugin.json` has `$schema` `https://agent-plugins.org/schemas/1.0.0/plugin.schema.json`, `name` `clued`, `extensions.com.openai` without a `hooks` key; `mcp.json`'s `mcpServers` match `.mcp.json`'s two servers (same args).
- [ ] **Step 2: Run it and see it fail** — `cd mind-palace && go test ./plugin -run 'TestManifestVersionsAgree|TestPortableManifest'`
- [ ] **Step 3: Write the manifests** — `mcp.json` server commands relative to the plugin root as Phase 1 found Codex expands them; marketplace entry `source: {source: local, path: ./}`, `policy.installation: AVAILABLE`.
- [ ] **Step 4: Release bump** — `scripts/release-plan.sh` and the release job bump `plugin.json` and `.agents/plugins/marketplace.json` with the existing two.
- [ ] **Step 5: Run the plugin tests and strict validation** — `cd mind-palace && go test ./plugin && cd .. && claude plugin validate . --strict`
- [ ] **Step 6: Commit**

### 2.4: Any-agent setup docs

**Files:**
- Create: `docs/agents.md`
- Modify: `README.md`

**Depends on:** none

- [ ] **Step 1: Write `docs/agents.md`** — Install the release binary by hand (download `mind-palace_<os>_<arch>` and `SHA256SUMS` from the release, verify, put on PATH); then MCP snippets for Codex `config.toml` (`[mcp_servers.clued]`, `[mcp_servers.mind-palace]`), Cursor (`.cursor/mcp.json`), Gemini CLI (`settings.json` `mcpServers`), VS Code/Copilot (`.vscode/mcp.json`) and generic stdio; what works without capture.
- [ ] **Step 2: Check each snippet's format against the agent's current docs** — Context7 or the vendor page; note the date read in the doc.
- [ ] **Step 3: Link it from README** — A short "Other agents" section.
- [ ] **Step 4: Commit**

## Phase 3: Agent identity and the server

### 3.1: `Session.Agent` and the filter

**Files:**
- Modify: `mind-palace/session/model.go`
- Modify: `mind-palace/session/store.go`
- Modify: `mind-palace/session/memsession/`
- Modify: `mind-palace/session/mongosession/`
- Test: `mind-palace/session/sessiontest/sessiontest.go`

**Depends on:** none

**Interfaces:**
- Produces: `Session.Agent string` (`json:"agent,omitempty" bson:"agent,omitempty"`); `const session.AgentClaudeCode = "claude-code"`, `session.AgentCodex = "codex"`; `func (s Session) AgentName() string` (empty → `claude-code`); `SessionQuery.Agents []string` (`json:"agents,omitempty"`; `claude-code` matches sessions with no agent).

- [ ] **Step 1: Write the failing conformance case** — `sessiontest`: upsert one session without agent and one with `codex`; `Agents: ["codex"]` returns only the second, `Agents: ["claude-code"]` only the first, empty returns both; the first session's stored document has no `agent` key.
- [ ] **Step 2: Run it and see it fail** — `cd mind-palace && go test ./session/memsession ./session/mongosession`
- [ ] **Step 3: Implement in both stores** — Mongo: `claude-code` → `{agent: {$in: [null, "claude-code"]}}`-style match, no new index unless the explain shows a scan on the account index.
- [ ] **Step 4: Run with Mongo** — `cd mind-palace && MIND_PALACE_TEST_MONGODB_URI=mongodb://127.0.0.1:27017 go test -race ./session/...`
- [ ] **Step 5: Commit**

### 3.2: Server: stored, filtered, advertised

**Files:**
- Modify: `mind-palace/server/sessionapi/`
- Modify: `mind-palace/session/remotesession/`
- Modify: `PROTOCOL.md`
- Test: `mind-palace/server/sessionapi/`
- Test: `mind-palace/session/remotesession/`

**Depends on:** 3.1

**Interfaces:**
- Produces: `GET /api/v1/session/capabilities` → `{"agent": true}`; `func (s *remotesession.Store) Capabilities(ctx) (sessionapi.Capabilities, error)`; `var remotesession.ErrNoAgentSupport` returned when the route answers 404.

- [ ] **Step 1: Write the failing tests** — The remote conformance run passes the 3.1 case; `Capabilities` against the server returns `Agent: true`; against an `httptest` server answering 404 returns `ErrNoAgentSupport`.
- [ ] **Step 2: Run them and see them fail** — `cd mind-palace && go test ./server/sessionapi ./session/remotesession`
- [ ] **Step 3: Implement the route and client** — Authenticated like the other session routes.
- [ ] **Step 4: Document in PROTOCOL.md** — The field, the `agents` filter, the capabilities route.
- [ ] **Step 5: Run and commit** — `cd mind-palace && go test -race ./server/... ./session/...`

### 3.3: Agent in tools and CLI

**Files:**
- Modify: `mind-palace/session/sessionmcp/sessionmcp.go`
- Modify: `mind-palace/cli/session.go`
- Modify: `mind-palace/session/query/`
- Test: `mind-palace/session/sessionmcp/`
- Test: `mind-palace/cli/`

**Depends on:** 3.1

- [ ] **Step 1: Write the failing tests** — `find_sessions` takes `agent` (`claude-code` | `codex`) and each result carries `agent` (from `AgentName()`); `get_session_context` and the peers report show it; `mind-palace session find --agent codex` filters.
- [ ] **Step 2: Run them and see them fail**
- [ ] **Step 3: Implement**
- [ ] **Step 4: Run and commit** — `cd mind-palace && go test ./session/... ./cli/...`

## Phase 5: Capture settings

### 5.1: Config

**Files:**
- Modify: `mind-palace/session/config.go`
- Modify: `mind-palace/session/configfile.go`
- Modify: `PROTOCOL.md`
- Test: `mind-palace/session/config_test.go`

**Depends on:** none

**Interfaces:**
- Produces: `Config.CodexCapture bool` (`json:"codexCapture"`, env `CLUED_CODEX_CAPTURE`); `Config.CodexSessionsDir string` (`json:"codexSessionsDir"`, env `CLUED_CODEX_SESSIONS_DIR`, default `$CODEX_HOME/sessions`, `CODEX_HOME` default `~/.codex`, `~` expanded).

- [ ] **Step 1: Write the failing tests** — Defaults, env overrides, `CODEX_HOME` honoured, existing keys round-trip unchanged.
- [ ] **Step 2: Run, implement, run, commit**

## Acceptance Criteria

- [ ] Any MCP agent can run both clued MCP servers from `docs/agents.md`; Codex, Cursor, Gemini CLI and VS Code snippets checked against their current docs.
- [ ] Every skill is an Agent Skill; the four commands have skills; `claude plugin validate . --strict` passes with the root `plugin.json` present.
- [ ] All manifest versions agree (`.claude-plugin/plugin.json`, the root `plugin.json`, `.claude-plugin/marketplace.json`) and the release bumps them together.
- [ ] Sessions carry `agent` through both stores, the server and the tools; Claude Code sessions are stored byte-for-byte as before; an old server cannot make an agent filter return the wrong sessions.
- [ ] No root `mcp.json` and no Codex marketplace entry ship until plan 0033-tlp section 1.3 proves them safe.

## Self-Review

| Requirement | Delivered by |
|---|---|
| Layer 1: MCP for any agent | 2.1, 2.4 |
| Layer 2: skills and packaging | 2.2, 2.3 |
| Agent identity | 3.1, 3.2, 3.3 |
| Codex settings, read later by 0033-tlp | 5.1 |
| Review focus: a repository planting the binary through a relative command | 2.3 (no root `mcp.json`), 2.2 (absolute plugin root for other agents) |
| Review focus: Codex loading Claude Code's hooks from a plugin install | 2.3 (no marketplace entry) |
| Review focus: new client against an old server | 3.2, 3.3 (post-filter) |

## Next Steps

1. Merge the pull request; the release publishes the skills, the root manifest and the agent field.
2. Bump Clued Cloud's pin so the server advertises `agent`.
3. Continue with plan 0033-tlp once a Codex login is available.
