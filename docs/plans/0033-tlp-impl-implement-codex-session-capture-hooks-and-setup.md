---
id: 0033-tlp
title: Implement Codex session capture, hooks and setup
type: impl
status: complete
priority: "3"
created: "2026-12-21T16:19:16.974Z"
updated: "2026-12-26T09:43:36.731Z"
completed: "2026-12-26T09:43:36.731Z"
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
    - ["0042-xa0", "depends"]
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
    status: complete
  "4.1":
    status: complete
  "4.2":
    status: complete
  "4.3":
    status: complete
  "4.4":
    status: complete
  "5":
    status: complete
  "5.2":
    status: complete
  "5.3":
    status: complete
  "5.4":
    status: complete
  "5.5":
    status: complete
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
    status: complete
  "7.1":
    status: complete
  "7.2":
    status: complete
  "7.3":
    status: complete
  "8":
    status: complete
  "8.1":
    status: complete
  "8.2":
    status: complete
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
  - 59c992dc-7e02-4959-a73e-087c3c15b1de
---

# Implement Codex session capture, hooks and setup

## Summary

**Goal:** Codex CLI on macOS and Linux captured, restored, primed and guarded like Claude Code, as plan 0030-nrn's Layer 3 describes.

**Problem:** Plan 0032-z7t shipped the agent-neutral layers (MCP for any agent, Agent Skills, the portable manifest, `Session.Agent`, the server's capabilities route, the reserved `codexCapture` keys), but Codex sessions still never reach the store, and Codex cannot install clued as a plugin safely.

**Approach:** Verify Codex's undocumented behaviour first with the pinned Codex CLI and recorded fixtures, then a Codex adapter (`session/agents/codex`) that gives each rollout line a neutral record (design 0041-he5), and capture of the lines as Codex wrote them in the daemon, catch-up, backfill and restore, with hooks registered in `~/.codex/hooks.json` through a stable launcher. Section numbers are kept from 0032-z7t so its stories (0208, 0209, 0217–0220, 0222–0234) and the execution ledger still match.

---

# Part 2 — Implementation

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Spec:** `docs/plans/0030-nrn-dsgn-clued-for-codex-and-other-agents-through-open-standards.md` (read it with this plan). For everything about transcripts, design 0041-he5 replaces it, and plan 0042-xa0, which this plan depends on, moves the readers and stores the original text first. For hook events, design 0036-how replaces it.

**Architecture:** Codex data enters through the same paths as Claude Code data (hook event → `session/ingest` → store; transcript file → daemon tailer or `session/catchup` → store). Nothing in the write path translates a line: it is stored as written with `agent: codex` and its exact text in `original`, and the store decorator of plan 0042-xa0 adds the neutral record. Readers decode the line through the adapter in `session/agents/codex`. Each rollout file is placed by its first line, never by a hook's session id. Phase 1 is a spike that fixes the facts Phases 4–7 depend on.

**Tech Stack:** Go 1.26 (`mind-palace/`), bash + `jq` hooks, Codex CLI 0.179.0 (`@openai/codex`, installed 2026-12-21; recorded in Phase 1), MongoDB and in-memory session stores, `httptest` for the remote adapters.

## Built by 0032-z7t (consume, do not rebuild)

- `session.Session.Agent` (`agent,omitempty`), `session.AgentClaudeCode`, `session.AgentCodex`, `Session.AgentName()` (empty → `claude-code`), `SessionQuery.Agents` (`claude-code` matches sessions with no agent); a later upsert without an agent keeps the stored one (`sessiontest` pins it).
- `GET /api/v1/session/capabilities` → `{"agent": true}`; the client is `remotesession.Capabilities(ctx, *remote.Client) (session.Capabilities, error)`, which returns an error wrapping `remotesession.ErrNoAgentSupport` (with the URL that answered) on 404.
- `query.FindSessions` post-filters on the agent so an old server that ignores `agents` cannot return the wrong sessions.
- `Config.CodexCapture` (`codexCapture`, `CLUED_CODEX_CAPTURE`, default false) and `Config.CodexSessionsDir` (`codexSessionsDir`, `CLUED_CODEX_SESSIONS_DIR`, default `$CODEX_HOME/sessions`); PROTOCOL.md marks both reserved until this plan reads them.
- Agent Skills under `skills/`; the root `plugin.json` (no `hooks`); `docs/agents.md`. There is deliberately no root `mcp.json` and no `.agents/plugins/marketplace.json` (see Constraints).

## Constraints

- Claude Code is unchanged: its hooks (`hooks/hooks.json`), stored hook events and session documents are byte-for-byte what they are today. Its transcript lines keep `line` byte for byte and gain `agent_line`, which no output shows. Every existing Claude Code fixture and golden passes untouched.
- Codex sets `CLAUDE_PLUGIN_DATA` / `CLAUDE_PLUGIN_ROOT` for its own plugin folders: every hook path run for Codex resolves clued's data folder as `~/.claude/plugins/data/clued` (or `CLUED_*` overrides), never from `CLAUDE_PLUGIN_DATA`.
- Codex capture is opt-in: with `codexCapture` false nothing reads, watches or tails under the Codex root.
- A Codex plugin install must never load Claude Code's `hooks/hooks.json` (Codex discovers it by default when the manifest names no `hooks`). `.agents/plugins/marketplace.json` and a root `mcp.json` return only with tests proving that, and with a command form anchored to the plugin folder (never resolved against the session's working directory).
- No path a repository controls ever selects the binary: hooks and skills for Codex run the launcher or an absolute plugin root, never a cwd-relative path.
- Codex lines are stored as written: `line`, `agent`, `original` and the computed `agent_line` (design 0041-he5). Redaction masks `original` in the text itself, and both forms agree.
- Fixtures under `testdata/` are recorded with the pinned Codex version and redacted before commit; no real tokens, paths of other users or prompt text beyond the scripted sessions.
- Paths from hook payloads are validated inline (`filepath.IsLocal` / `filepath.Clean` + prefix) at the point of use.
- Every entrypoint change is documented in PROTOCOL.md in the same commit; CLAUDE.md's layout table names new packages.
- `test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...` passes after every task; commits are signed off (`git commit -s`, `Signed-off-by: Robbie Byrd <me@robbiebyrd.com>` plus the `Co-Authored-By:` trailer).
- Plans and stories change only through the `plan_*` / `story_*` tools.

## Files

| File | Change | Responsibility |
|---|---|---|
| `mind-palace/session/agents/codex/` | create | Adapter: one rollout line to its neutral record; limits; placing and naming of rollout files; install pointer |
| `mind-palace/session/agents/codex/testdata/` | create | Recorded, redacted Codex rollouts and hook payloads, goldens, README with the pinned Codex version and findings |
| `mind-palace/session/usage.go` | modify | OpenAI model prices |
| `mind-palace/session/ingest/ingest.go` | modify | The session's agent, and ProjectPath from cwd; hook events themselves are design 0036-how's |
| `mind-palace/session/daemon/` | modify | Codex root accepted, files placed by their first line and stored as written, limits samples, rollout watch, skipped-hook detection |
| `mind-palace/session/catchup/catchup.go` | modify | Codex root accepted, lines pushed as written with an offset per file, capabilities check |
| `mind-palace/session/backfill/backfill.go` | modify | walk the Codex root: threads, subagents, rewritten and compressed files |
| `mind-palace/session/restore/restore.go` | modify | Codex rollout restore from `original`, missing ancestors included |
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

## Phase 4: Codex adapter

### 4.1: Codex adapter

**Files:**
- Create: `mind-palace/session/agents/codex/codex.go`, `items.go`, `messages.go`, `tools.go`, `refusals.go`
- Create: `mind-palace/session/agents/codex/testdata/golden/`
- Test: `mind-palace/session/agents/codex/golden_test.go`, `readers_test.go`, `damage_test.go`

**Depends on:** 1.2, and the record types of 0291-y6w

**Interfaces:**
- Produces: `agentline.Decode("codex", seq, line)` gives the neutral record of one rollout line. There is no state between lines and no version of a translation in the store; the record's `v` names the adapter's version. A line it cannot read gives a header, no events and a note.

- [x] **Step 1: The mapping** — Every row of "Mapping: Codex" in design 0041-he5 and its rules for argv commands, ids, refusals and older versions (0217-mo2, PR #125).
- [x] **Step 2: Goldens** — Neutral records of the recorded rollouts, ATIF's schemas, damaged and unknown lines, no conversation text twice, injected text never the person's, usage equal to Codex's own totals.
- [x] **Step 3: More recordings** — Visible reasoning, an image, an API error, a long-running script, a successful MCP call, a reverted thread and, if Codex can still write one, a legacy-mode session. The owner allowed them (open question 5 of design 0041-he5).

### 4.2: Usage, prices and limits

**Files:**
- Create: `mind-palace/session/agents/codex/limits.go`
- Create: `mind-palace/session/agents/codex/limits_test.go`
- Modify: `mind-palace/session/usage.go`
- Test: `mind-palace/session/query/codex_usage_test.go`

**Depends on:** 4.1, and section 2.1 of plan 0042-xa0 (the usage enricher)

**Interfaces:**
- Produces: `func codex.LimitsInput(rec session.Doc) (limits.Input, bool)` maps a `token_count` record, read from the original line. Usage comes from `token_usage_record`, one per model request, through the enricher.

- [x] **Step 1: Prices** — OpenAI list prices in `DefaultModelPrices` with a comment naming the source page and the date read (PR #123).
- [x] **Step 2: Limits** — The primary and secondary windows as the `five_hour` and `seven_day` keys `session/limits` reads (PR #123).
- [x] **Step 3: Write the failing usage tests** — For every recorded rollout the sum equals Codex's own thread total, minus the parent's for a fork, also when the fork holds a copy of its parent's records; usage is one entry per request, so no sum over requests is charged the long-prompt price; a priced model gives a cost, an unknown model gives tokens and no cost.
- [x] **Step 4: Run, fix, run and commit** — `cd mind-palace && go test ./session/...`

### 4.3: Hook payloads

**Files:**
- Create: `mind-palace/session/agents/codex/hooks.go`
- Create: `mind-palace/session/agents/codex/hooks_test.go`
- Create: `mind-palace/session/agents/codex/patch.go`
- Create: `mind-palace/session/agents/codex/patch_test.go`

**Depends on:** 1.2

**Interfaces:**
- Produces: `func Event(ev session.Doc) []session.Doc` — one Claude Code-shaped hook event per input, or one per patched file for an `apply_patch` tool event; each keeps `codex` (the payload) and `clued_agent: "codex"`. `func PatchFiles(patch string) []PatchFile` with `PatchFile{Path, Op string}` (`add`, `update`, `delete`, `move`).

- [x] **Step 1: Write the failing tests** — Each recorded hook payload translates to a golden; a shell `PostToolUse` becomes `tool_name: Bash`, `tool_input.command` string; an `apply_patch` touching two files becomes two `Edit` events with `tool_input.file_path` each and the same `tool_use_id`; `PatchFiles` handles add, update, delete, move and a patch with `..` in a path (returned as written; callers validate).
- [x] **Step 2: Run them and see them fail**
- [x] **Step 3: Implement**
- [x] **Step 4: Run and commit** — `cd mind-palace && go test ./session/agents/codex`

### 4.4: Readers on Codex data

**Files:**
- Test: `mind-palace/session/transcriptgolden/codex_test.go`
- Test: `mind-palace/session/transcriptgolden/testdata/codex/`

**Depends on:** 4.1, and sections 2.1 to 4.1 of plan 0042-xa0. The hook-event readers are done (plan 0038-vw4).

- [x] **Step 1: Write the tests** — Load every recorded rollout as Codex wrote it, main thread and subagents, into the memory store (and Mongo when the env var is set), run the enrichers, and keep the output of each transcript reader as a golden. Assert by name: a `go test` is a check with its folder and exit code, also when it ran in another folder; b-shell gives 1 turn of 6,084 ms; the refused MCP call of i-env-mcp counts as rejected; the digest shows what the subagent returned; no injected text is the person's and none makes an error.
- [x] **Step 2: Run them** — A failure is fixed in the reader or in the adapter, whichever is wrong; the Claude Code goldens stay as they are. — `cd mind-palace && go test ./session/... ./cli/...`
- [x] **Step 3: Commit**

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

- [x] **Step 1: Write the failing tests** — An event with `clued_agent: codex` stores the translated events (originals under `codex`) and a session with `agent: codex` and the derived `project_path`; an event without `clued_agent` is stored exactly as today (compare to a golden of today's output).
- [x] **Step 2: Run, implement, run, commit** — `cd mind-palace && go test ./session/ingest`

### 5.3: Daemon

**Files:**
- Create: `mind-palace/session/agents/codex/rollout.go`
- Create: `mind-palace/session/daemon/codex.go`
- Modify: `mind-palace/session/daemon/daemon.go`
- Modify: `mind-palace/session/daemon/warm.go`
- Test: `mind-palace/session/agents/codex/rollout_test.go`
- Test: `mind-palace/session/daemon/codex_test.go`

**Depends on:** 4.4, 5.2, and phase 5 of plan 0042-xa0 (`original`, `rollout_files`)

**Interfaces:**
- Produces: in `session/agents/codex`, shared with 5.4 and 5.5, the code that places a rollout by its first line as "Which Codex file goes where" in design 0041-he5 says: thread or subagent, the first `seq` of each file of a thread, and whether a file was rewritten. No line is transformed. The same shared code picks the `token_count` line for a limits sample (`codex.LimitsInput`) and fills in session, folder and model; the daemon and 5.4 store it, backfill does not. The daemon tracks Codex by file, sets `agent`, `cwd` (the first line's folder, then each `turn_context`'s) and `original`, and writes `rollout_files`. `func (d *Daemon) watchCodexRoot() (stop func())` tails rollouts modified in the last 24 h and new ones; daemon state `codexHooksMissing []string` (session ids) exposed on `GET /health` as `X-Clued-Codex-Hooks: missing` and in `session status`.

- [x] **Step 1: Write the failing tests** — (a) with `CodexCapture` false, a Codex event naming a rollout is tracked but nothing under the Codex root is opened (use a root the test makes unreadable to catch reads); (b) with it true, the rollout's lines are stored as written, with `original`, and `seq` = the file's `first_seq` + line number; (c) a rollout appearing with no hook event is tailed by the watch and, after the grace period (a test override of 1 minute), its session is listed as missing hooks; a later hook event clears it; (d) a `transcript_path` with `..` or a symlink escaping the root is refused; (e) a Claude Code session's `line` is identical to today's (golden) and `agent_line` is added; (f) a subagent's file is stored as `SubagentLine`s keyed by its thread id, also when the daemon starts between two hooks of the recorded subagent, and a hook with `agent_id` never names the root's transcript; (g) a second file of one thread starts at the previous file's last `seq` + 1, after that file is stored to its end; (h) a file whose first line changed, or that became shorter, stores nothing more and is named by `session status`; (i) an excluded folder stores nothing, also without a hook event; an unfinished first line is waited for, and one that is no `session_meta` stores nothing and is reported; (j) a `token_count` line gives a limits sample under the rules of `limits.Due`: the newest one of what was just read, and none when it is older than `limits.Heartbeat`, because a sample is stored with the time it arrives.
- [x] **Step 2: Run them and see them fail** — `cd mind-palace && go test ./session/daemon ./session/agents/codex`
- [x] **Step 3: Implement** — `transcriptCwd` in `warm.go` also accepts rollout names under the Codex root and reads the rollout's `cwd`; the session's folder is the fallback.
- [x] **Step 4: Run the daemon package and the race detector** — `cd mind-palace && go test -race ./session/daemon`
- [x] **Step 5: Commit**

### 5.4: Remote: relay and catch-up

**Files:**
- Modify: `mind-palace/session/catchup/catchup.go`
- Modify: `mind-palace/cli/hook_relay.go`
- Test: `mind-palace/session/catchup/catchup_test.go`
- Test: `mind-palace/plugin/remote_test.go`

**Depends on:** 5.2, 5.3, and phase 6 of plan 0042-xa0 (Clued Cloud is deployed with the capability first)

- [x] **Step 1: Write the failing tests** — `catchup.Paths` gains `CodexSessionsDir` and `Agent`; a Codex relay pushes `line`, `agent`, `cwd` and `original`, and its state holds an offset per file; the offset moves only when the server names as many originals as were sent; rollouts under the Codex root newer than the relay's last run are pushed and logged once; a server below the capability `transcriptLines: 1` makes the relay push nothing for Codex, record the refusal in catch-up state and exit 0, and it is asked again on a later run; a `token_count` line gives a limits sample on the server, as in 5.3 (j), because no daemon runs in remote mode; Claude Code relays unaffected.
- [x] **Step 2: Run, implement, run, commit** — Catch-up returns the limits input in its report, and `hook_relay.go` stores it with the ingest service it already has, with the state file `hook status` uses for `limits.Due`. — `cd mind-palace && go test ./session/catchup ./cli ./plugin`

### 5.5: Backfill and several files per session

**Files:**
- Modify: `mind-palace/session/backfill/backfill.go`
- Modify: `mind-palace/cli/session.go`
- Test: `mind-palace/session/backfill/backfill_test.go`

**Depends on:** 1.2, 5.3

- [x] **Step 1: Several files per thread** — A thread can have several files: a revert keeps the thread id and starts a new one. Record on the session `rollout_files: [{thread_id, name, first_seq, head}]` and store each file's lines at `first_seq` + line number, with the code of 5.3. Files are taken in the order of the time in their names. Write the rule into the package comment of `session/agents/codex`.
- [x] **Step 2: Write the failing tests** — `mind-palace session backfill --codex` imports the fixture root with every line present once (count equals the fixture's line count, rerun adds nothing); a subagent's file goes under its root session; two files of one thread are both kept; a rewritten file is reported and left alone; a `.jsonl.zst` file is reported as skipped, because Codex can compress old rollouts.
- [x] **Step 3: Run, implement, run, commit** — `cd mind-palace && go test ./session/backfill ./session/daemon`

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

- [~] **Step 1: Write the failing tests** — With `CLAUDE_PLUGIN_DATA=/tmp/x/codex-data`, `event-relay --agent codex` writes its WAL under `$HOME/.claude/plugins/data/clued`, not under `/tmp/x`; the launcher with `--agent codex` runs the hook of `plugin-root-codex`; a `plugin-root-codex` naming a missing folder exits 0 and writes nothing; Claude Code's launcher behaviour and `plugin-root` unchanged.
- [~] **Step 2: Run, implement, run, commit** — `cd mind-palace && go test ./plugin`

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

- [x] **Step 1: Write the failing tests** — Registers each of the 14 events exactly once plus the guard and prime entries; a user's own hook in the file survives register and remove; running register twice leaves the file byte-identical; a symlinked `hooks.json` is written through; a `jq` failure leaves the original file; the commands are identical between two plugin roots (the stability rule); `hooks/hooks.json` is untouched.
- [x] **Step 2: Run, implement, run, commit** — `cd mind-palace && go test ./plugin`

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

- [x] **Step 1: Write the failing tests** — Started from a Codex plugin folder: pointer written; started from Claude Code's plugin folder: pointer untouched; capture off: no daemon start; an older daemon replaced, a newer one left; a pointer naming a pruned folder repaired.
- [x] **Step 2: Run, implement, run, commit** — `cd mind-palace && go test ./session/agents/codex ./plugin`

### 6.4: Setup, status and uninstall for Codex

**Files:**
- Modify: `skills/clued-setup/SKILL.md`
- Modify: `skills/clued-uninstall/SKILL.md`
- Modify: `hooks/check-setup`
- Modify: `mind-palace/cli/session.go`
- Test: `mind-palace/plugin/check_setup_test.go`
- Test: `mind-palace/plugin/uninstall_test.go`

**Depends on:** 5.3, 5.5, 6.2, 6.3

- [x] **Step 1: Write the failing tests** — `check-setup` prints the Codex-hooks-missing line when the daemon reports it; `mind-palace session status` shows Codex capture on/off and missing hooks; uninstall removes clued's Codex hooks and `plugin-root-codex`.
- [x] **Step 2: Update the setup skill** — For Codex: set `codexCapture: true` (0600 config), run `register-hooks --codex`, offer `session backfill --codex`, tell the user to review the hooks once with `/hooks`, and that a release that changes the hook set will say so.
- [x] **Step 3: Run, implement, run, commit** — `cd mind-palace && go test ./plugin ./cli`

## Phase 7: Prime, guards and restore

### 7.1: Prime for Codex

**Files:**
- Modify: `mind-palace/cli/hook_prime.go`
- Test: `mind-palace/cli/hook_prime_session_test.go`

**Depends on:** 6.2

- [x] **Step 1: Write the failing tests** — `hook prime --agent codex` on a Codex `SessionStart` payload prints `hookSpecificOutput.additionalContext` with the report; a report larger than the configured limit drops whole sections by the existing budgets, never cutting mid-section; the Claude Code output is unchanged.
- [x] **Step 2: Measure the report on this repository and set `additionalContextLimit` in `hooks/codex-hooks.json` to fit it with headroom**
- [x] **Step 3: Run, implement, run, commit** — `cd mind-palace && go test ./cli`

### 7.2: Guards on Codex tools

**Files:**
- Modify: `mind-palace/hookguard/write.go`
- Modify: `mind-palace/hookguard/peerguard.go`
- Modify: `mind-palace/cli/hook.go`
- Test: `mind-palace/hookguard/codex_test.go`

**Depends on:** 4.3

- [x] **Step 1: Write the failing tests** — A Codex `PreToolUse` `apply_patch` adding a file under `docs/plans` is denied with the same reason as a Claude Code `Write`; an update inside a plan's body is allowed; a patch touching a file a live peer edited gets the peer warning as `additionalContext`; a shell command that `rm`s under `docs/stories` is denied; `stop-guard` and `status-review` accept Codex's `Stop` payload; Claude Code inputs give byte-identical decisions (existing tests).
- [x] **Step 2: Run, implement, run, commit** — Reuse `codex.PatchFiles`; validate each path inline. — `cd mind-palace && go test ./hookguard ./cli`

### 7.3: Restore Codex sessions

**Files:**
- Modify: `mind-palace/session/agents/codex/rollout.go`
- Modify: `mind-palace/session/restore/restore.go`
- Modify: `mind-palace/session/sessionmcp/sessionmcp.go`
- Test: `mind-palace/session/restore/codex_test.go`

**Depends on:** 5.5

**Interfaces:**
- Produces: `restore.Args.CodexSessionsDir`; for a session with `agent: codex`, `restore.Session` writes every rollout file of the thread and its subagents, and each missing ancestor that `history_base` names, from the lines' `original` under `<CodexSessionsDir>/YYYY/MM/DD/<recorded name>`. It returns `Result.ResumeCommand` = `codex resume <id>`, and a notice when the text was masked.

- [x] **Step 1: Write the failing tests** — Round trip: backfill a fixture rollout, restore into an empty root, the file is byte-identical to the fixture; a multi-file session restores every file; a fork restored into an empty folder brings its parent; a masked session is restored with a notice. Refused, with the cause named: a line without `original`, an ancestor never captured, a file whose masking changed its length while another file refers to it, an existing file (plain or `.jsonl.zst`) with other content. An existing file with the same content changes nothing. A failure in the middle leaves no file behind.
- [x] **Step 2: Check first, then write** — All lines are read and checked, then written to a temporary file in the same folder and renamed. 1.2 found that `codex resume` needs no change to the state database.
- [x] **Step 3: Run, implement, run, commit** — `cd mind-palace && go test ./session/restore ./session/sessionmcp`

## Phase 8: End to end and documentation

### 8.1: verify-codex.sh

**Files:**
- Create: `scripts/verify-codex.sh`
- Modify: `mind-palace/plugin/verify_prime_test.go`

**Depends on:** 6.4, 7.1, 7.2, 7.3

- [x] **Step 1: Write the script** — Like `scripts/verify-prime.sh`: with a scratch config and the pinned Codex, run `codex exec` sessions and check capture (lines, hook events, agent), prime injected, a write-guard denial, restore + `codex resume`, capture after a simulated plugin upgrade (new plugin folder, old one deleted), and the missing-hooks report when the hooks are removed from review. Gated by `CLUED_VERIFY_CODEX=1` in a Go test.
  It also checks that the stored usage equals Codex's own totals and that no line of the run is of an unknown type: the Go test reads the stored lines of the run, decodes each with `agentline.Decode` and expects no notes.
- [x] **Step 2: Run it once and record the output in the PR**
- [ ] **Step 3: Confirm the Codex IDE extension** — One session from the IDE extension on macOS or Linux is captured; record the result in `docs/codex.md` either way.
- [x] **Step 4: Commit**

### 8.2: Documentation

**Files:**
- Create: `docs/codex.md`
- Modify: `README.md`, `PROTOCOL.md`, `.claude/CLAUDE.md`, `docs/agents.md`

**Depends on:** 1.3, 6.4

- [x] **Step 1: Write `docs/codex.md`** — Install (from the marketplace if 1.3 brought it back, otherwise the manual route in `docs/agents.md`), setup, the one-time `/hooks` review and when it is needed again, what is captured, limits, restore (also of a masked session), the upgrade order, troubleshooting (missing hooks, a rewritten rollout).
- [x] **Step 2: PROTOCOL.md** — `--agent codex` on every hook and the launcher, `register-hooks --codex`/`--codex-off`, `codexCapture` and `codexSessionsDir` no longer reserved, `session backfill --codex`, `X-Clued-Codex-Hooks`, `rollout_files` as capture writes it, and the upgrade order: the server first, then every machine that shares a MongoDB, then `codexCapture`. The line fields, the capability `transcriptLines` and the route of the originals are documented by plan 0042-xa0; check that they are complete; `export_session` / `forget_session` descriptions cover Codex files.
- [x] **Step 3: CLAUDE.md** — Layout rows for `session/agents/codex`, `hooks/codex-hooks.json`, `docs/codex.md`, `scripts/verify-codex.sh`, and the manifests if 1.3 added them.
- [x] **Step 4: docs/agents.md** — Link the Codex MCP config to a Codex docs page (not a source file); point Codex users at `docs/codex.md`.
- [x] **Step 5: Commit**

## Acceptance Criteria

- [x] With `codexCapture` on, a Codex CLI session on macOS or Linux is stored with `agent: codex`: transcript and subagent lines as Codex wrote them, with their exact text and a neutral record, and hook events; usage and limits appear in `usage`, `get_limits` and the budget report.
- [x] Activities, search, file history, render/export, digest, memory notes, peers and code sync work on Codex sessions through the neutral record, and Claude Code output stays as it is.
- [x] A restored Codex session resumes with `codex resume`.
- [x] Codex sessions are primed at start; write-guard and peer-guard act on `apply_patch` and shell calls; stop-guard runs on Codex's Stop.
- [x] A release does not stop Codex capture (verified by `verify-codex.sh`'s upgrade step); skipped hooks are reported by `check-setup` and `session status`.
- [x] With `codexCapture` off, or for Claude Code sessions, nothing differs from today (goldens unchanged).
- [x] Codex lines are not sent to a server without `transcriptLines: 1`; the message names the version needed.
- [x] A Codex plugin install never loads Claude Code's `hooks/hooks.json`; the Codex marketplace entry and `mcp.json` exist only if 1.3 proved them safe, with tests.

## Self-Review

| Requirement | Delivered by |
|---|---|
| Codex facts (trust hash, rollouts, resume, environment, packaging) | 1.1, 1.2, 1.3 |
| Agent identity on Codex data | 5.2, 6.1 |
| Codex hooks and the launcher | 1.2 (trust hash), 6.1, 6.2, 6.3 |
| Capture, and the adapter that reads the lines | 4.1–4.4, 5.2–5.5 |
| Skipped-hook detection | 5.3, 5.4, 6.4 |
| Restore | 7.3 |
| Prime and guards | 7.1, 7.2 |
| Server and version skew | 5.4 (the capability of plan 0042-xa0) |
| Review focus: Codex's CLAUDE_PLUGIN_DATA pointing clued at Codex's folder | 6.1, Step 1 |
| Review focus: Codex loading Claude Code's hooks from a plugin install | 1.3 |
| Review focus: half-written or malformed rollout line | 4.1, Step 2; 5.3, Step 1 (i) |
| Review focus: Codex installed, capture off | 5.3, Step 1 (a) |
| Review focus: transcript_path escaping the Codex root | 5.3, Step 1 (d) |
| Review focus: plugin upgrade prunes the folder plugin-root-codex names | 6.1, Step 1; 6.3, Step 1; 8.1 |

**Residual risk:** The rollout format is undocumented and may change with any Codex release; lines are stored as written and decoded when they are read, so a fixed adapter also reads the lines already stored, but a format change still needs a release. Enrichments made before the fix stay until they are recomputed. If 1.2 finds the trust hash covers the launcher file's content or path, Phase 6 needs a design change first.

## Next Steps

1. The stories exist (0208, 0209, 0217–0220, 0222–0234); link them to this plan with the same section numbers.
2. Phase 1 needs a logged-in Codex CLI (`codex login`).
3. Plan 0042-xa0 first: its readers, the original text and Clued Cloud's deployment come before any Codex capture (5.3 to 5.5).
