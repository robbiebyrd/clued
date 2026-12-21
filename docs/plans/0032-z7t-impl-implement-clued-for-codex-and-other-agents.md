---
id: 0032-z7t
title: Implement clued for Codex and other agents
type: impl
status: in_progress
priority: "3"
created: "2026-12-21T14:48:15.073Z"
updated: "2026-12-21T15:55:52.585Z"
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
  "1":
    status: pending
  "1.1":
    status: pending
  "1.2":
    status: pending
  "2":
    status: pending
  "2.1":
    status: complete
  "2.2":
    status: complete
  "2.3":
    status: complete
  "2.4":
    status: complete
  "3":
    status: pending
  "3.1":
    status: complete
  "3.2":
    status: complete
  "3.3":
    status: complete
  "4":
    status: pending
  "4.1":
    status: pending
  "4.2":
    status: pending
  "4.3":
    status: pending
  "4.4":
    status: pending
  "5":
    status: pending
  "5.1":
    status: complete
  "5.2":
    status: pending
  "5.3":
    status: pending
  "5.4":
    status: pending
  "5.5":
    status: pending
  "6":
    status: pending
  "6.1":
    status: pending
  "6.2":
    status: pending
  "6.3":
    status: pending
  "6.4":
    status: pending
  "7":
    status: pending
  "7.1":
    status: pending
  "7.2":
    status: pending
  "7.3":
    status: pending
  "8":
    status: pending
  "8.1":
    status: pending
  "8.2":
    status: pending
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# Implement clued for Codex and other agents

## Summary

**Goal:** Ship plan 0030-nrn: clued's MCP servers and skills documented and packaged for any agent, and Codex CLI on macOS and Linux captured, restored, primed and guarded like Claude Code.

**Problem:** clued only works inside Claude Code; Codex sessions never reach the store and other agents have no documented way in.

**Approach:** Verify Codex's undocumented behaviour first with a pinned Codex CLI and recorded fixtures, ship the agent-neutral layers, add `agent` to sessions, then a Codex translator (`session/agents/codex`) wired into ingest, the daemon, catch-up, backfill and restore, with hooks registered in `~/.codex/hooks.json` through a stable launcher.

---

# Part 2 — Implementation

**Architecture:** > **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Spec:** `docs/plans/0030-nrn-dsgn-clued-for-codex-and-other-agents-through-open-standards.md` (read it with this plan).

Codex data enters through the same paths as Claude Code data (hook event → `session/ingest` → store; transcript file → daemon tailer or `session/catchup` → store). At each entry point an `agent` decides whether the record passes through `session/agents/codex` first. The translator returns a Claude Code-shaped `session.Doc` with the original under `codex`; nothing downstream of the store changes. Phase 1 is a spike that fixes the facts Phases 4–7 depend on; Phases 2 and 3 do not depend on it and may run in parallel with it.

**Tech Stack:** Go 1.26 (`mind-palace/`), bash + `jq` hooks, Codex CLI pinned in Phase 1, MongoDB and in-memory session stores, `httptest` for the remote adapters.

## Constraints

- Claude Code is unchanged: its hooks (`hooks/hooks.json`), stored transcript lines, stored hook events and session documents are byte-for-byte what they are today; every existing Claude Code fixture and golden passes untouched.
- Codex sets `CLAUDE_PLUGIN_DATA` / `CLAUDE_PLUGIN_ROOT` for its own plugin folders: every hook path run for Codex resolves clued's data folder as `~/.claude/plugins/data/clued` (or `CLUED_*` overrides), never from `CLAUDE_PLUGIN_DATA`.
- Codex capture is opt-in: with `codexCapture` false nothing reads, watches or tails under the Codex root.
- Stored Codex lines and hook events keep the untouched original record under the key `codex`; redaction (`session/redact`) runs over the whole stored value including `codex`.
- Every Codex stored line carries `clued_translator` = `codex.TranslatorVersion` (an int, starting at 1).
- Fixtures under `testdata/` are recorded with the pinned Codex version and redacted before commit; no real tokens, paths of other users or prompt text beyond the scripted sessions.
- Paths from hook payloads are validated inline (`filepath.IsLocal` / `filepath.Clean` + prefix) at the point of use.
- Every entrypoint change is documented in PROTOCOL.md in the same commit; CLAUDE.md's layout table names new packages.
- `test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...` passes after every task; commits are signed off (`git commit -s`, `Signed-off-by: Robbie Byrd <me@robbiebyrd.com>` plus the `Co-Authored-By:` trailer).
- Plans and stories change only through the `plan_*` / `story_*` tools.

## Files

| File | Change | Responsibility |
|---|---|---|
| `mind-palace/session/agents/codex/` | create | Translator: rollout records and hook payloads to stored shapes, usage deltas, limits, apply_patch parsing, rollout naming |
| `mind-palace/session/agents/codex/testdata/` | create | Recorded, redacted Codex rollouts and hook payloads, goldens, README with the pinned Codex version and findings |
| `mind-palace/session/model.go` | modify | `Session.Agent` |
| `mind-palace/session/store.go` | modify | `SessionQuery.Agents` |
| `mind-palace/session/config.go` | modify | `CodexCapture`, `CodexSessionsDir` |
| `mind-palace/session/usage.go` | modify | OpenAI model prices |
| `mind-palace/session/ingest/ingest.go` | modify | agent from `clued_agent`, Codex event translation, ProjectPath from cwd |
| `mind-palace/session/daemon/daemon.go` | modify | Codex root accepted, translated tail, rollout watch, skipped-hook detection |
| `mind-palace/session/catchup/catchup.go` | modify | Codex root accepted, translated push |
| `mind-palace/session/backfill/backfill.go` | modify | walk the Codex root |
| `mind-palace/session/restore/restore.go` | modify | Codex rollout restore |
| `mind-palace/server/sessionapi/` | modify | `agent` stored and filtered, capabilities route |
| `mind-palace/session/remotesession/` | modify | `Capabilities` |
| `mind-palace/hookguard/` | modify | `apply_patch` and Codex shell tool |
| `mind-palace/session/sessionmcp/sessionmcp.go` | modify | agent-neutral instructions, `agent` filter, plugin-root-codex and daemon start |
| `hooks/codex-hooks.json` | create | The single source of the Codex hook set (launcher-relative commands) |
| `hooks/register-hooks` | modify | `--codex` / `--codex-off`: write and remove clued's entries in `~/.codex/hooks.json`; launcher `--agent codex` |
| `hooks/event-relay` | modify | `--agent codex` |
| `hooks/session-start` | modify | `--agent codex` |
| `hooks/check-setup` | modify | report Codex hooks not running |
| `hooks/uninstall` | modify | remove Codex hooks |
| `plugin.json` | create | Portable manifest (agent-plugins.org) with `extensions.com.openai` |
| `mcp.json` | create | Portable MCP server list |
| `.agents/plugins/marketplace.json` | create | Codex marketplace |
| `skills/` | modify | Agent Skills for setup, uninstall, prime, remember; generalized text |
| `scripts/release-plan.sh` | modify | bump the new manifests too |
| `scripts/verify-codex.sh` | create | Manual end-to-end check with real `codex exec` |
| `docs/agents.md` | create | Any-agent MCP setup and snippets |
| `docs/codex.md` | create | Codex setup, capture, hooks review, limits |
| `PROTOCOL.md` | modify | agent field, filter, capabilities, Codex hooks, flags |

## Phase 1: Verify Codex (spike)

### 1.1: Pin Codex and record fixtures

**Files:**
- Create: `mind-palace/session/agents/codex/testdata/README.md`
- Create: `mind-palace/session/agents/codex/testdata/rollouts/`
- Create: `mind-palace/session/agents/codex/testdata/hooks/`

**Depends on:** none

- [ ] **Step 1: Install a pinned Codex CLI** — Latest stable at the time; record the exact version in `testdata/README.md` and in `mise.toml` only if mise can pin it (otherwise the README is the source).
- [ ] **Step 2: Record scripted sessions with `codex exec`** — One each: plain prompt and reply; shell calls; an `apply_patch` touching two files; a subagent; a manual compaction; `codex resume` of an earlier session; a fork. Use a scratch repository. Copy the rollout files and, via a logging hook in `~/.codex/hooks.json` that tees stdin to a file, every hook payload.
- [ ] **Step 3: Redact and commit the fixtures** — Replace home paths with `/home/user`, usernames, hostnames, tokens, encrypted reasoning blobs (keep the key, shorten the value).
- [ ] **Step 4: Commit** — `git add mind-palace/session/agents/codex/testdata && git commit -s -m "codex: recorded fixtures for the pinned Codex CLI"`

### 1.2: Answer the open questions

**Files:**
- Modify: `mind-palace/session/agents/codex/testdata/README.md`

**Depends on:** 1.1

- [ ] **Step 1: Trust hash** — Edit one hook entry in `~/.codex/hooks.json` four ways (command string, timeout, matcher, the file the command points at while the string stays the same) and record which edits make Codex skip the hook until `/hooks` review. Also: does replacing the plugin folder change anything for hooks in `~/.codex/hooks.json`?
- [ ] **Step 2: Rollout facts** — Record: location and naming under `$CODEX_HOME/sessions`; every record type and `payload.type` seen; where subagent transcripts go (`agent_transcript_path`); whether resume, fork or compaction writes a new file under the same session id, or rewrites the old one.
- [ ] **Step 3: Resume facts** — Delete a session's rollout, write it back byte-identical, and record whether `codex resume <id>` and the picker find it; if not, what the state database (`sqlite_home`) needs.
- [ ] **Step 4: Environment facts** — Record what Codex sets in a hook's and an MCP server's environment (`CLAUDE_PLUGIN_DATA`, `PLUGIN_ROOT`, `CODEX_HOME`, cwd), the tool names Codex uses for shell and patch, and the exact `tool_input` shapes.
- [ ] **Step 5: Record the outcome on the design plan** — Tick 0030-nrn's open questions with `plan_setCheckbox` and append the answers to its Current State with `plan_update`. If the trust hash covers anything the launcher cannot hold stable, stop and bring it to Robbie before Phase 6.
- [ ] **Step 6: Commit** — `git commit -s -am "codex: findings from the pinned Codex CLI"`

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

## Phase 4: Codex translator

### 4.1: Rollout records

**Files:**
- Create: `mind-palace/session/agents/codex/translate.go`
- Create: `mind-palace/session/agents/codex/translate_test.go`
- Create: `mind-palace/session/agents/codex/testdata/golden/`

**Depends on:** 1.2

**Interfaces:**
- Produces: `const TranslatorVersion = 1`; `type State struct` (session id, cwd, branch, model, last cumulative usage, open turn); `func NewState(sessionID string) *State`; `func (s *State) Line(raw []byte) session.Doc` — never fails: a record it cannot read becomes `{"type": "clued-codex", "codex": <raw or {"raw": string}>, "clued_translator": 1}`.

- [ ] **Step 1: Write the golden test** — `TestTranslateGoldens`: for each fixture rollout, translate line by line and compare to `testdata/golden/<name>.jsonl` (`-update` flag rewrites). Plus `TestEveryLineKeepsTheOriginal`: for every translated line, `line["codex"]` re-marshals to the input record (JSON-equal), and `clued_translator == 1`. Plus `TestMalformedLine`: a truncated half line yields type `clued-codex` with `codex.raw` equal to the input.
- [ ] **Step 2: Run them and see them fail** — `cd mind-palace && go test ./session/agents/codex`
- [ ] **Step 3: Implement the mapping table from the 1.2 findings** — User and assistant messages → `type: user|assistant` with `message.content` blocks; reasoning → `thinking`; function/custom/shell calls → `tool_use` (`name` mapped: shell → `Bash` with `input.command` as one string, `apply_patch` → `Edit` with `input.file_path` of the first file and `input.codex_files` listing all, Codex name kept as `codex_tool`); outputs → `user` lines with `tool_result` (`tool_use_id` = Codex `call_id`); `uuid` = `<session>-<seq>`, `parentUuid` = previous message line's uuid; session meta, turn context, token counts, compaction → `clued-codex`. Write the table into `doc.go`.
- [ ] **Step 4: Review the goldens by hand, then run** — `cd mind-palace && go test ./session/agents/codex -update && git diff --stat && go test ./session/agents/codex`
- [ ] **Step 5: Commit**

### 4.2: Usage, prices and limits

**Files:**
- Create: `mind-palace/session/agents/codex/usage.go`
- Create: `mind-palace/session/agents/codex/usage_test.go`
- Modify: `mind-palace/session/usage.go`

**Depends on:** 4.1

**Interfaces:**
- Produces: `State.Line` puts the turn's usage delta on the last assistant line of the turn as `message.usage` {`input_tokens`, `cache_read_input_tokens`, `output_tokens`, `codex_reasoning_tokens`} and `message.model`; `func LimitsInput(rec session.Doc, st *State) (limits.Input, bool)` from a rate-limit snapshot.

- [ ] **Step 1: Write the failing tests** — Sum of `message.usage` over a fixture session equals the last cumulative token count in its rollout; a resumed session does not count the pre-resume totals twice; `LimitsInput` maps the primary and secondary windows to `rate_limits.five_hour` / `seven_day`-equivalent keys `session/limits` reads (names from the 1.2 findings) and `limits.Due` stores the first sample; `query` usage for a Codex fixture with a priced model gives a non-nil cost, an unknown model gives tokens and nil cost.
- [ ] **Step 2: Run them and see them fail**
- [ ] **Step 3: Implement** — OpenAI list prices for the Codex models seen in the fixtures added to `DefaultModelPrices` with a comment naming the source page and the date read (fetch it, do not recall it).
- [ ] **Step 4: Run and commit** — `cd mind-palace && go test ./session/...`

### 4.3: Hook payloads

**Files:**
- Create: `mind-palace/session/agents/codex/hooks.go`
- Create: `mind-palace/session/agents/codex/hooks_test.go`
- Create: `mind-palace/session/agents/codex/patch.go`
- Create: `mind-palace/session/agents/codex/patch_test.go`

**Depends on:** 1.2

**Interfaces:**
- Produces: `func Event(ev session.Doc) []session.Doc` — one Claude Code-shaped hook event per input, or one per patched file for an `apply_patch` tool event; each keeps `codex` (the payload) and `clued_agent: "codex"`. `func PatchFiles(patch string) []PatchFile` with `PatchFile{Path, Op string}` (`add`, `update`, `delete`, `move`).

- [ ] **Step 1: Write the failing tests** — Each recorded hook payload translates to a golden; a shell `PostToolUse` becomes `tool_name: Bash`, `tool_input.command` string; an `apply_patch` touching two files becomes two `Edit` events with `tool_input.file_path` each and the same `tool_use_id`; `PatchFiles` handles add, update, delete, move and a patch with `..` in a path (returned as written; callers validate).
- [ ] **Step 2: Run them and see them fail**
- [ ] **Step 3: Implement**
- [ ] **Step 4: Run and commit** — `cd mind-palace && go test ./session/agents/codex`

### 4.4: Readers on translated data

**Files:**
- Test: `mind-palace/session/enrichers/codex_test.go`
- Test: `mind-palace/session/render/codex_test.go`
- Test: `mind-palace/session/query/codex_test.go`
- Test: `mind-palace/session/mongosession/codex_test.go`
- Test: `mind-palace/cli/hook_relay_test.go`

**Depends on:** 4.1, 4.2, 4.3

- [ ] **Step 1: Write the tests** — Load a translated fixture session into the memory store (and Mongo when the env var is set) and assert: activities list the prompt, reply, shell commands and edits; `search_commands` finds the shell command; `file_history` lists both patched files; render to Markdown includes the reply text; digest and the budget report count the session; `codeSyncRequest` fires for the patch event; `livestate` reaches `waiting` after `Stop`; the peers snapshot lists the patched files.
- [ ] **Step 2: Run them** — Any failure is fixed in the translator (4.1/4.3), not in the reader, unless the reader has a Claude Code assumption that is a bug for Claude Code too. — `cd mind-palace && go test ./session/... ./cli/...`
- [ ] **Step 3: Commit**

## Phase 5: Capture wiring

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

### 5.2: Ingest

**Files:**
- Modify: `mind-palace/session/ingest/ingest.go`
- Test: `mind-palace/session/ingest/ingest_test.go`

**Depends on:** 3.1, 4.3, 5.1

**Interfaces:**
- Consumes: `codex.Event`, `session.AgentCodex`
- Produces: `Tracked.Agent string`; Codex sessions upserted with `Agent: codex` and `ProjectPath` = cwd with every `/` and `.` replaced by `-` (Claude Code's naming; check against an existing `~/.claude/projects` entry).

- [ ] **Step 1: Write the failing tests** — An event with `clued_agent: codex` stores the translated events (originals under `codex`) and a session with `agent: codex` and the derived `project_path`; an event without `clued_agent` is stored exactly as today (compare to a golden of today's output).
- [ ] **Step 2: Run, implement, run, commit** — `cd mind-palace && go test ./session/ingest`

### 5.3: Daemon

**Files:**
- Create: `mind-palace/session/daemon/codex.go`
- Modify: `mind-palace/session/daemon/daemon.go`
- Modify: `mind-palace/session/daemon/warm.go`
- Test: `mind-palace/session/daemon/codex_test.go`

**Depends on:** 4.1, 5.2

**Interfaces:**
- Produces: `trackSession` accepts paths under `CodexSessionsDir` when `CodexCapture` and the tracked agent is `codex`; `tailTranscript` takes a per-line transform (identity for Claude Code, `codex.State.Line` for Codex); `func (d *Daemon) watchCodexRoot() (stop func())` tails rollouts modified in the last 24 h and new ones; daemon state `codexHooksMissing []string` (session ids) exposed on `GET /health` as `X-Clued-Codex-Hooks: missing` and in `session status`.

- [ ] **Step 1: Write the failing tests** — (a) with `CodexCapture` false, a Codex event naming a rollout is tracked but nothing under the Codex root is opened (use a root the test makes unreadable to catch reads); (b) with it true, the rollout's lines are stored translated with `seq` = line number; (c) a rollout appearing with no hook event is tailed by the watch and, after the grace period (a test override of 1 minute), its session is listed as missing hooks; a later hook event clears it; (d) a `transcript_path` with `..` or a symlink escaping the root is refused; (e) a Claude Code session's stored lines are identical to today's (golden); (f) `SubagentStop` with `agent_transcript_path` stores translated `SubagentLine`s.
- [ ] **Step 2: Run them and see them fail** — `cd mind-palace && go test ./session/daemon -run Codex`
- [ ] **Step 3: Implement**
- [ ] **Step 4: Run the daemon package and the race detector** — `cd mind-palace && go test -race ./session/daemon`
- [ ] **Step 5: Commit**

### 5.4: Remote: relay and catch-up

**Files:**
- Modify: `mind-palace/session/catchup/catchup.go`
- Modify: `mind-palace/cli/hook_relay.go`
- Test: `mind-palace/session/catchup/catchup_test.go`
- Test: `mind-palace/plugin/remote_test.go`

**Depends on:** 3.2, 5.2

- [ ] **Step 1: Write the failing tests** — `catchup.Paths` gains `CodexSessionsDir` and `Agent`; a Codex relay pushes translated lines; rollouts under the Codex root newer than the relay's last run are pushed and logged once; a server whose capabilities lack `agent` makes the relay push nothing for Codex, record the refusal in catch-up state and exit 0; Claude Code relays unaffected.
- [ ] **Step 2: Run, implement, run, commit** — `cd mind-palace && go test ./session/catchup ./cli ./plugin`

### 5.5: Backfill and several files per session

**Files:**
- Modify: `mind-palace/session/backfill/backfill.go`
- Modify: `mind-palace/cli/session.go`
- Test: `mind-palace/session/backfill/backfill_test.go`

**Depends on:** 1.2, 5.3

- [ ] **Step 1: Fix the key for multi-file sessions from 1.2** — If 1.2 found several rollout files per session id: record on the session `codex_files: [{name, first_seq, lines}]` and store each file's lines at `first_seq + line number` (first_seq of a new file = previous end); if not, record the finding and keep `seq` = line number. Decide before writing data; write the rule into `session/agents/codex/doc.go`.
- [ ] **Step 2: Write the failing tests** — `mind-palace session backfill --codex` imports the fixture root with every line present once (count equals the fixture's line count, rerun adds nothing); a resumed fixture session keeps both files' lines.
- [ ] **Step 3: Run, implement, run, commit** — `cd mind-palace && go test ./session/backfill ./session/daemon`

## Phase 6: Codex hooks, launcher and setup

### 6.1: Launcher and data folder

**Files:**
- Modify: `hooks/register-hooks`
- Modify: `hooks/event-relay`
- Modify: `hooks/session-start`
- Modify: `hooks/check-setup`
- Test: `mind-palace/plugin/register_hooks_test.go`
- Test: `mind-palace/plugin/event_relay_test.go`

**Depends on:** 1.2

**Interfaces:**
- Produces: Launcher `<data>/bin/clued-hook [--agent codex] <hook> [args]`: with `--agent codex` it reads `<data>/plugin-root-codex` and passes `--agent codex` on; `event-relay --agent codex` adds `clued_agent: "codex"` to the body; every hook resolves `<data>` as `~/.claude/plugins/data/clued` when `--agent codex`, ignoring `CLAUDE_PLUGIN_DATA`.

- [ ] **Step 1: Write the failing tests** — With `CLAUDE_PLUGIN_DATA=/tmp/x/codex-data`, `event-relay --agent codex` writes its WAL under `$HOME/.claude/plugins/data/clued`, not under `/tmp/x`; the launcher with `--agent codex` runs the hook of `plugin-root-codex`; a `plugin-root-codex` naming a missing folder exits 0 and writes nothing; Claude Code's launcher behaviour and `plugin-root` unchanged.
- [ ] **Step 2: Run, implement, run, commit** — `cd mind-palace && go test ./plugin`

### 6.2: `~/.codex/hooks.json` registration

**Files:**
- Create: `hooks/codex-hooks.json`
- Modify: `hooks/register-hooks`
- Modify: `hooks/uninstall`
- Modify: `hooks/lib/settings.sh`
- Test: `mind-palace/plugin/codex_hooks_test.go`
- Test: `mind-palace/plugin/hooks_layout_test.go`

**Depends on:** 6.1

**Interfaces:**
- Produces: `register-hooks --codex` merges `hooks/codex-hooks.json` (commands written as `@LAUNCHER@ --agent codex …`, replaced by the launcher path) into `$CODEX_HOME/hooks.json`; clued's entries are recognised by the launcher path in their command; `register-hooks --codex-off` and `uninstall` remove only those. `SessionStart`'s entry carries `additionalContextLimit` sized from 7.1.

- [ ] **Step 1: Write the failing tests** — Registers each of the 14 events exactly once plus the guard and prime entries; a user's own hook in the file survives register and remove; running register twice leaves the file byte-identical; a symlinked `hooks.json` is written through; a `jq` failure leaves the original file; the commands are identical between two plugin roots (the stability rule); `hooks/hooks.json` is untouched.
- [ ] **Step 2: Run, implement, run, commit** — `cd mind-palace && go test ./plugin`

### 6.3: MCP server keeps Codex current

**Files:**
- Create: `mind-palace/session/agents/codex/install.go`
- Modify: `mind-palace/session/sessionmcp/sessionmcp.go`
- Modify: `mind-palace/cli/session.go`
- Test: `mind-palace/session/agents/codex/install_test.go`
- Test: `mind-palace/plugin/mcp_tools_test.go`

**Depends on:** 5.1, 6.1

**Interfaces:**
- Produces: `func codex.EnsureCurrent(cfg session.Config, pluginRoot string, startDaemon func() error) error` — writes `plugin-root-codex` atomically when `pluginRoot` is a Codex plugin folder (under `$CODEX_HOME/plugins/cache/`), and when `CodexCapture` is on in local mode starts the daemon if none answers, or replaces one whose `/health` version is older than `remote.Version`.

- [ ] **Step 1: Write the failing tests** — Started from a Codex plugin folder: pointer written; started from Claude Code's plugin folder: pointer untouched; capture off: no daemon start; an older daemon replaced, a newer one left; a pointer naming a pruned folder repaired.
- [ ] **Step 2: Run, implement, run, commit** — `cd mind-palace && go test ./session/agents/codex ./plugin`

### 6.4: Setup, status and uninstall for Codex

**Files:**
- Modify: `skills/clued-setup/SKILL.md`
- Modify: `skills/clued-uninstall/SKILL.md`
- Modify: `hooks/check-setup`
- Modify: `mind-palace/cli/session.go`
- Test: `mind-palace/plugin/check_setup_test.go`
- Test: `mind-palace/plugin/uninstall_test.go`

**Depends on:** 5.3, 5.5, 6.2, 6.3

- [ ] **Step 1: Write the failing tests** — `check-setup` prints the Codex-hooks-missing line when the daemon reports it; `mind-palace session status` shows Codex capture on/off and missing hooks; uninstall removes clued's Codex hooks and `plugin-root-codex`.
- [ ] **Step 2: Update the setup skill** — For Codex: set `codexCapture: true` (0600 config), run `register-hooks --codex`, offer `session backfill --codex`, tell the user to review the hooks once with `/hooks`, and that a release that changes the hook set will say so.
- [ ] **Step 3: Run, implement, run, commit** — `cd mind-palace && go test ./plugin ./cli`

## Phase 7: Prime, guards and restore

### 7.1: Prime for Codex

**Files:**
- Modify: `mind-palace/cli/hook_prime.go`
- Test: `mind-palace/cli/hook_prime_session_test.go`

**Depends on:** 6.2

- [ ] **Step 1: Write the failing tests** — `hook prime --agent codex` on a Codex `SessionStart` payload prints `hookSpecificOutput.additionalContext` with the report; a report larger than the configured limit drops whole sections by the existing budgets, never cutting mid-section; the Claude Code output is unchanged.
- [ ] **Step 2: Measure the report on this repository and set `additionalContextLimit` in `hooks/codex-hooks.json` to fit it with headroom**
- [ ] **Step 3: Run, implement, run, commit** — `cd mind-palace && go test ./cli`

### 7.2: Guards on Codex tools

**Files:**
- Modify: `mind-palace/hookguard/write.go`
- Modify: `mind-palace/hookguard/peerguard.go`
- Modify: `mind-palace/cli/hook.go`
- Test: `mind-palace/hookguard/codex_test.go`

**Depends on:** 4.3

- [ ] **Step 1: Write the failing tests** — A Codex `PreToolUse` `apply_patch` adding a file under `docs/plans` is denied with the same reason as a Claude Code `Write`; an update inside a plan's body is allowed; a patch touching a file a live peer edited gets the peer warning as `additionalContext`; a shell command that `rm`s under `docs/stories` is denied; `stop-guard` and `status-review` accept Codex's `Stop` payload; Claude Code inputs give byte-identical decisions (existing tests).
- [ ] **Step 2: Run, implement, run, commit** — Reuse `codex.PatchFiles`; validate each path inline. — `cd mind-palace && go test ./hookguard ./cli`

### 7.3: Restore Codex sessions

**Files:**
- Create: `mind-palace/session/agents/codex/rollout.go`
- Modify: `mind-palace/session/restore/restore.go`
- Modify: `mind-palace/session/sessionmcp/sessionmcp.go`
- Test: `mind-palace/session/restore/codex_test.go`

**Depends on:** 5.5

**Interfaces:**
- Produces: `restore.Args.CodexSessionsDir`; for a session with `agent: codex`, `restore.Session` writes each rollout file from the `codex` originals under `<CodexSessionsDir>/YYYY/MM/DD/<original name>` and returns `Result.ResumeCommand` = `codex resume <id>`.

- [ ] **Step 1: Write the failing tests** — Round trip: backfill a fixture rollout, restore into an empty root, the file is byte-identical to the fixture (JSON lines compared byte for byte); a multi-file session restores every file; a stored line without `codex` fails the restore with a clear error, never a partial file.
- [ ] **Step 2: Apply the 1.2 resume finding** — If `codex resume` needs the state database, do what 1.2 recorded; otherwise nothing more.
- [ ] **Step 3: Run, implement, run, commit** — `cd mind-palace && go test ./session/restore ./session/sessionmcp`

## Phase 8: End to end and documentation

### 8.1: verify-codex.sh

**Files:**
- Create: `scripts/verify-codex.sh`
- Modify: `mind-palace/plugin/verify_prime_test.go`

**Depends on:** 6.4, 7.1, 7.2, 7.3

- [ ] **Step 1: Write the script** — Like `scripts/verify-prime.sh`: with a scratch config and the pinned Codex, run `codex exec` sessions and check capture (lines, hook events, agent), prime injected, a write-guard denial, restore + `codex resume`, capture after a simulated plugin upgrade (new plugin folder, old one deleted), and the missing-hooks report when the hooks are removed from review. Gated by `CLUED_VERIFY_CODEX=1` in a Go test.
- [ ] **Step 2: Run it once and record the output in the PR**
- [ ] **Step 3: Confirm the Codex IDE extension** — One session from the IDE extension on macOS or Linux is captured; record the result in `docs/codex.md` either way.
- [ ] **Step 4: Commit**

### 8.2: Documentation

**Files:**
- Create: `docs/codex.md`
- Modify: `README.md`
- Modify: `PROTOCOL.md`
- Modify: `.claude/CLAUDE.md`

**Depends on:** none

- [ ] **Step 1: Write `docs/codex.md`** — Install from the marketplace, setup, the one-time `/hooks` review and when it is needed again, what is captured, limits, restore, troubleshooting (missing hooks).
- [ ] **Step 2: PROTOCOL.md** — `--agent codex` on every hook and the launcher, `register-hooks --codex`/`--codex-off`, `codexCapture`, `codexSessionsDir`, `session backfill --codex`, `X-Clued-Codex-Hooks`, the stored `codex` and `clued_translator` keys, the `clued-codex` line type.
- [ ] **Step 3: CLAUDE.md** — Layout rows for `session/agents/codex`, `hooks/codex-hooks.json`, `docs/agents.md`, `docs/codex.md`, the new manifests, `scripts/verify-codex.sh`.
- [ ] **Step 4: Commit**

## Acceptance Criteria

- [ ] Any MCP agent can run both clued MCP servers from `docs/agents.md`; Codex, Cursor, Gemini CLI and VS Code snippets checked against their current docs.
- [ ] Every skill is an Agent Skill; the four commands have skills; `claude plugin validate . --strict` passes with the root `plugin.json` present.
- [ ] Codex installs clued from `.agents/plugins/marketplace.json`; all manifest versions agree and the release bumps them together.
- [ ] With `codexCapture` on, a Codex CLI session on macOS or Linux is stored with `agent: codex`, translated transcript lines, subagent lines and hook events, each keeping the original under `codex`; usage and limits appear in `usage`, `get_limits` and the budget report.
- [ ] Activities, search, file history, render/export, digest, memory notes, peers and code sync work on Codex sessions without reader changes.
- [ ] A restored Codex session resumes with `codex resume`.
- [ ] Codex sessions are primed at start; write-guard and peer-guard act on `apply_patch` and shell calls; stop-guard runs on Codex's Stop.
- [ ] A release does not stop Codex capture (verified by `verify-codex.sh`'s upgrade step); skipped hooks are reported by `check-setup` and `session status`.
- [ ] With `codexCapture` off, or for Claude Code sessions, nothing differs from today (goldens unchanged).
- [ ] An old server refuses Codex capture with a message naming the version needed.

## Self-Review

| Requirement | Delivered by |
|---|---|
| Layer 1: MCP for any agent | 2.1, 2.4 |
| Layer 2: skills and packaging | 2.2, 2.3 |
| Agent identity | 3.1, 3.3, 5.2, 6.1 |
| Codex hooks and the launcher | 1.2 (trust hash), 6.1, 6.2, 6.3 |
| Capture and translation | 4.1–4.4, 5.1–5.5 |
| Skipped-hook detection | 5.3, 5.4, 6.4 |
| Restore | 7.3 |
| Prime and guards | 7.1, 7.2 |
| Server and version skew | 3.2, 5.4 |
| Review focus: Codex's CLAUDE_PLUGIN_DATA pointing clued at Codex's folder | 6.1, Step 1 |
| Review focus: half-written or malformed rollout line | 4.1, Step 1 (TestMalformedLine) |
| Review focus: Codex installed, capture off | 5.3, Step 1 (a) |
| Review focus: transcript_path escaping the Codex root | 5.3, Step 1 (d) |
| Review focus: plugin upgrade prunes the folder plugin-root-codex names | 6.1, Step 1; 6.3, Step 1; 8.1 |

**Placeholder scan:** Steps that depend on Codex facts name the 1.2 finding they use (mapping table, limits keys, multi-file key, resume, `mcp.json` path expansion) instead of guessing them; the prices are fetched, not recalled.
**Residual risk:** The rollout format is undocumented and may change with any Codex release; the translator version and kept originals allow re-translation, but a format change still needs a translator release. If 1.2 finds the trust hash covers the launcher file's content or path, Phase 6 needs a design change first.

## Next Steps

1. Create one story per section with `story_create` and link it with `story_addPlanLink`.
2. Phase 1 first; Phases 2 and 3 may run alongside it.
3. After the release, bump Clued Cloud's pin so the server advertises `agent`.
