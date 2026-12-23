---
id: 0033-tlp
title: Implement Codex session capture, hooks and setup
type: impl
status: in_progress
priority: "3"
created: "2026-12-21T16:19:16.974Z"
updated: "2026-12-23T12:19:33.592Z"
tags:
  - codex
  - capture
  - hooks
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
    - ["0032-z7t", "depends"]
progress:
  "1":
    status: complete
  "1.1":
    status: complete
  "1.2":
    status: complete
  "1.3":
    status: complete
  "4":
    status: in_progress
  "4.1":
    status: in_progress
  "4.2":
    status: in_progress
  "4.3":
    status: complete
  "4.4":
    status: blocked
  "5":
    status: in_progress
  "5.2":
    status: complete
  "5.3":
    status: blocked
  "5.4":
    status: blocked
  "5.5":
    status: blocked
  "6":
    status: complete
  "6.1":
    status: rejected
  "6.2":
    status: complete
  "6.3":
    status: complete
  "6.4":
    status: complete
  "7":
    status: in_progress
  "7.1":
    status: complete
  "7.2":
    status: complete
  "7.3":
    status: blocked
  "8":
    status: blocked
  "8.1":
    status: blocked
  "8.2":
    status: blocked
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
  - 59c992dc-7e02-4959-a73e-087c3c15b1de
---

# Implement Codex session capture, hooks and setup

## Summary

**Goal:** Codex CLI on macOS and Linux captured, restored, primed and guarded like Claude Code, as plan 0030-nrn's Layer 3 describes.

**Problem:** Plan 0032-z7t shipped the agent-neutral layers (MCP for any agent, Agent Skills, the portable manifest, `Session.Agent`, the server's capabilities route, the reserved `codexCapture` keys), but Codex sessions still never reach the store, and Codex cannot install clued as a plugin safely.

**Approach:** Verify Codex's undocumented behaviour first with the pinned Codex CLI and recorded fixtures, then a Codex translator (`session/agents/codex`) wired into ingest, the daemon, catch-up, backfill and restore, with hooks registered in `~/.codex/hooks.json` through a stable launcher. Section numbers are kept from 0032-z7t so its stories (0208, 0209, 0217–0220, 0222–0234) and the execution ledger still match.

---

# Part 2 — Implementation

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Spec:** `docs/plans/0030-nrn-dsgn-clued-for-codex-and-other-agents-through-open-standards.md` (read it with this plan).

**Architecture:** Codex data enters through the same paths as Claude Code data (hook event → `session/ingest` → store; transcript file → daemon tailer or `session/catchup` → store). At each entry point an `agent` decides whether the record passes through `session/agents/codex` first. The translator returns a Claude Code-shaped `session.Doc` with the original under `codex`; nothing downstream of the store changes. Phase 1 is a spike that fixes the facts Phases 4–7 depend on.

**Tech Stack:** Go 1.26 (`mind-palace/`), bash + `jq` hooks, Codex CLI 0.179.0 (`@openai/codex`, installed 2026-12-21; recorded in Phase 1), MongoDB and in-memory session stores, `httptest` for the remote adapters.

## Built by 0032-z7t (consume, do not rebuild)

- `session.Session.Agent` (`agent,omitempty`), `session.AgentClaudeCode`, `session.AgentCodex`, `Session.AgentName()` (empty → `claude-code`), `SessionQuery.Agents` (`claude-code` matches sessions with no agent); a later upsert without an agent keeps the stored one (`sessiontest` pins it).
- `GET /api/v1/session/capabilities` → `{"agent": true}`; the client is `remotesession.Capabilities(ctx, *remote.Client) (session.Capabilities, error)`, which returns an error wrapping `remotesession.ErrNoAgentSupport` (with the URL that answered) on 404.
- `query.FindSessions` post-filters on the agent so an old server that ignores `agents` cannot return the wrong sessions.
- `Config.CodexCapture` (`codexCapture`, `CLUED_CODEX_CAPTURE`, default false) and `Config.CodexSessionsDir` (`codexSessionsDir`, `CLUED_CODEX_SESSIONS_DIR`, default `$CODEX_HOME/sessions`); PROTOCOL.md marks both reserved until this plan reads them.
- Agent Skills under `skills/`; the root `plugin.json` (no `hooks`); `docs/agents.md`. There is deliberately no root `mcp.json` and no `.agents/plugins/marketplace.json` (see Constraints).

## Constraints

- Claude Code is unchanged: its hooks (`hooks/hooks.json`), stored transcript lines, stored hook events and session documents are byte-for-byte what they are today; every existing Claude Code fixture and golden passes untouched.
- Codex sets `CLAUDE_PLUGIN_DATA` / `CLAUDE_PLUGIN_ROOT` for its own plugin folders: every hook path run for Codex resolves clued's data folder as `~/.claude/plugins/data/clued` (or `CLUED_*` overrides), never from `CLAUDE_PLUGIN_DATA`.
- Codex capture is opt-in: with `codexCapture` false nothing reads, watches or tails under the Codex root.
- A Codex plugin install must never load Claude Code's `hooks/hooks.json` (Codex discovers it by default when the manifest names no `hooks`). `.agents/plugins/marketplace.json` and a root `mcp.json` return only with tests proving that, and with a command form anchored to the plugin folder (never resolved against the session's working directory).
- No path a repository controls ever selects the binary: hooks and skills for Codex run the launcher or an absolute plugin root, never a cwd-relative path.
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
| `mind-palace/session/agents/codex/` | create | Translator: rollout records and hook payloads to stored shapes, usage deltas, limits, apply_patch parsing, rollout naming, install pointer |
| `mind-palace/session/agents/codex/testdata/` | create | Recorded, redacted Codex rollouts and hook payloads, goldens, README with the pinned Codex version and findings |
| `mind-palace/session/usage.go` | modify | OpenAI model prices |
| `mind-palace/session/ingest/ingest.go` | modify | agent from `clued_agent`, Codex event translation, ProjectPath from cwd |
| `mind-palace/session/daemon/` | modify | Codex root accepted, translated tail, rollout watch, skipped-hook detection |
| `mind-palace/session/catchup/catchup.go` | modify | Codex root accepted, translated push, capabilities check |
| `mind-palace/session/backfill/backfill.go` | modify | walk the Codex root |
| `mind-palace/session/restore/restore.go` | modify | Codex rollout restore |
| `mind-palace/hookguard/` | modify | `apply_patch` and Codex shell tool |
| `mind-palace/session/sessionmcp/sessionmcp.go` | modify | plugin-root-codex and daemon start |
| `hooks/codex-hooks.json` | create | The single source of the Codex hook set (launcher-relative commands) |
| `hooks/register-hooks` | modify | `--codex` / `--codex-off`: write and remove clued's entries in `~/.codex/hooks.json`; launcher `--agent codex` |
| `hooks/event-relay`, `hooks/session-start`, `hooks/check-setup`, `hooks/uninstall` | modify | `--agent codex`, report and remove Codex hooks |
| `mcp.json`, `.agents/plugins/marketplace.json` | create (conditional) | Only after 1.2 proves an anchored command form and that Codex cannot load `hooks/hooks.json` |
| `skills/clued-setup`, `skills/clued-uninstall` | modify | Codex setup and removal |
| `scripts/verify-codex.sh` | create | Manual end-to-end check with real `codex exec` |
| `docs/codex.md` | create | Codex setup, capture, hooks review, limits |
| `PROTOCOL.md` | modify | Codex hooks, flags, stored keys; un-reserve `codexCapture` / `codexSessionsDir` |

## Phase 1: Verify Codex (spike)

### 1.1: Pin Codex and record fixtures

**Files:**
- Create: `mind-palace/session/agents/codex/testdata/README.md`
- Create: `mind-palace/session/agents/codex/testdata/rollouts/`
- Create: `mind-palace/session/agents/codex/testdata/hooks/`

**Depends on:** none

- [x] **Step 1: Install a pinned Codex CLI** — Latest stable at the time; record the exact version in `testdata/README.md` and in `mise.toml` only if mise can pin it (otherwise the README is the source).
- [x] **Step 2: Record scripted sessions with `codex exec`** — One each: plain prompt and reply; shell calls; an `apply_patch` touching two files; a subagent; a manual compaction; `codex resume` of an earlier session; a fork. Use a scratch repository. Copy the rollout files and, via a logging hook in `~/.codex/hooks.json` that tees stdin to a file, every hook payload.
- [x] **Step 3: Redact and commit the fixtures** — Replace home paths with `/home/user`, usernames, hostnames, tokens, encrypted reasoning blobs (keep the key, shorten the value).
- [x] **Step 4: Commit** — `git add mind-palace/session/agents/codex/testdata && git commit -s -m "codex: recorded fixtures for the pinned Codex CLI"`

### 1.2: Answer the open questions

**Files:**
- Modify: `mind-palace/session/agents/codex/testdata/README.md`

**Depends on:** 1.1

- [x] **Step 1: Trust hash** — Edit one hook entry in `~/.codex/hooks.json` four ways (command string, timeout, matcher, the file the command points at while the string stays the same) and record which edits make Codex skip the hook until `/hooks` review. Also: does replacing the plugin folder change anything for hooks in `~/.codex/hooks.json`?
- [x] **Step 2: Rollout facts** — Record: location and naming under `$CODEX_HOME/sessions`; every record type and `payload.type` seen; where subagent transcripts go (`agent_transcript_path`); whether resume, fork or compaction writes a new file under the same session id, or rewrites the old one.
- [x] **Step 3: Resume facts** — Delete a session's rollout, write it back byte-identical, and record whether `codex resume <id>` and the picker find it; if not, what the state database (`sqlite_home`) needs.
- [x] **Step 4: Environment facts** — Record what Codex sets in a hook's and an MCP server's environment (`CLAUDE_PLUGIN_DATA`, `PLUGIN_ROOT`, `CODEX_HOME`, cwd), the tool names Codex uses for shell and patch, and the exact `tool_input` shapes.
- [x] **Step 5: Record the outcome on the design plan** — Tick 0030-nrn's open questions with `plan_setCheckbox` and append the answers to its Current State with `plan_update`. If the trust hash covers anything the launcher cannot hold stable, stop and bring it to Robbie before Phase 6.
- [x] **Step 6: Commit** — `git commit -s -am "codex: findings from the pinned Codex CLI"`

### 1.3: Codex plugin packaging returns, or stays out

**Files:**
- Create (conditional): `mcp.json`, `.agents/plugins/marketplace.json`
- Modify: `plugin.json`, `mind-palace/plugin/manifest_test.go`, `docs/agents.md`, CI path filters, `scripts/release-plan.sh`, `.claude/CLAUDE.md`

**Depends on:** 1.2

- [x] **Step 1: Hook discovery** — With the pinned Codex, install the plugin from a local marketplace in a scratch `CODEX_HOME` and record: does Codex offer `hooks/hooks.json` when `extensions.com.openai` names no `hooks`; does it read `.claude-plugin/plugin.json` or `.claude-plugin/marketplace.json` as compatibility manifests; is an explicit `extensions.com.openai.hooks` naming a file with no hooks accepted, and does it stop default discovery.
- [x] **Step 2: MCP command form** — Record which command form in a plugin's `mcp.json` Codex anchors to the plugin folder (a plugin-root variable or a documented base directory), never the session's cwd.
- [x] **Step 3: Decide** — If both are proven safe: add the explicit no-hooks value, `mcp.json` with the anchored form and `.agents/plugins/marketplace.json`, with tests that require the anchored form and the explicit `hooks` value, invert the "must not exist" assertions, add them back to version agreement, CI path filters and the release bump, and update `docs/agents.md`. If not: record why in the testdata README and on 0030-nrn, keep them out, and tell Robbie.
- [x] **Step 4: Commit**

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

`5.1` (config keys) shipped in 0032-z7t. Read `CodexSessionsDir` with `CODEX_HOME` relative or a bare `~` handled (resolve against the home folder, never the daemon's cwd).

### 5.2: Ingest

**Files:**
- Modify: `mind-palace/session/ingest/ingest.go`
- Test: `mind-palace/session/ingest/ingest_test.go`

**Depends on:** 4.3 (and 0032-z7t 3.1, 5.1)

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

**Depends on:** 5.2 (and 0032-z7t 3.2)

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

**Depends on:** 6.1 (and 0032-z7t 5.1)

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
- Modify: `README.md`, `PROTOCOL.md`, `.claude/CLAUDE.md`, `docs/agents.md`

**Depends on:** 1.3, 6.4

- [ ] **Step 1: Write `docs/codex.md`** — Install (from the marketplace if 1.3 brought it back, otherwise the manual route in `docs/agents.md`), setup, the one-time `/hooks` review and when it is needed again, what is captured, limits, restore, troubleshooting (missing hooks).
- [ ] **Step 2: PROTOCOL.md** — `--agent codex` on every hook and the launcher, `register-hooks --codex`/`--codex-off`, `codexCapture` and `codexSessionsDir` no longer reserved, `session backfill --codex`, `X-Clued-Codex-Hooks`, the stored `codex` and `clued_translator` keys, the `clued-codex` line type; `export_session` / `forget_session` descriptions cover Codex files.
- [ ] **Step 3: CLAUDE.md** — Layout rows for `session/agents/codex`, `hooks/codex-hooks.json`, `docs/codex.md`, `scripts/verify-codex.sh`, and the manifests if 1.3 added them.
- [ ] **Step 4: docs/agents.md** — Link the Codex MCP config to a Codex docs page (not a source file); point Codex users at `docs/codex.md`.
- [ ] **Step 5: Commit**

## Acceptance Criteria

- [ ] With `codexCapture` on, a Codex CLI session on macOS or Linux is stored with `agent: codex`, translated transcript lines, subagent lines and hook events, each keeping the original under `codex`; usage and limits appear in `usage`, `get_limits` and the budget report.
- [ ] Activities, search, file history, render/export, digest, memory notes, peers and code sync work on Codex sessions without reader changes.
- [ ] A restored Codex session resumes with `codex resume`.
- [ ] Codex sessions are primed at start; write-guard and peer-guard act on `apply_patch` and shell calls; stop-guard runs on Codex's Stop.
- [ ] A release does not stop Codex capture (verified by `verify-codex.sh`'s upgrade step); skipped hooks are reported by `check-setup` and `session status`.
- [ ] With `codexCapture` off, or for Claude Code sessions, nothing differs from today (goldens unchanged).
- [ ] An old server refuses Codex capture with a message naming the version needed.
- [ ] A Codex plugin install never loads Claude Code's `hooks/hooks.json`; the Codex marketplace entry and `mcp.json` exist only if 1.3 proved them safe, with tests.

## Self-Review

| Requirement | Delivered by |
|---|---|
| Codex facts (trust hash, rollouts, resume, environment, packaging) | 1.1, 1.2, 1.3 |
| Agent identity on Codex data | 5.2, 6.1 |
| Codex hooks and the launcher | 1.2 (trust hash), 6.1, 6.2, 6.3 |
| Capture and translation | 4.1–4.4, 5.2–5.5 |
| Skipped-hook detection | 5.3, 5.4, 6.4 |
| Restore | 7.3 |
| Prime and guards | 7.1, 7.2 |
| Server and version skew | 5.4 (capabilities from 0032-z7t) |
| Review focus: Codex's CLAUDE_PLUGIN_DATA pointing clued at Codex's folder | 6.1, Step 1 |
| Review focus: Codex loading Claude Code's hooks from a plugin install | 1.3 |
| Review focus: half-written or malformed rollout line | 4.1, Step 1 (TestMalformedLine) |
| Review focus: Codex installed, capture off | 5.3, Step 1 (a) |
| Review focus: transcript_path escaping the Codex root | 5.3, Step 1 (d) |
| Review focus: plugin upgrade prunes the folder plugin-root-codex names | 6.1, Step 1; 6.3, Step 1; 8.1 |

**Residual risk:** The rollout format is undocumented and may change with any Codex release; the translator version and kept originals allow re-translation, but a format change still needs a translator release. If 1.2 finds the trust hash covers the launcher file's content or path, Phase 6 needs a design change first.

## Next Steps

1. The stories exist (0208, 0209, 0217–0220, 0222–0234); link them to this plan with the same section numbers.
2. Phase 1 needs a logged-in Codex CLI (`codex login`).
3. After the release, bump Clued Cloud's pin so the server advertises `agent`.
