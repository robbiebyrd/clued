---
id: 0037-krm
title: 'Agent-neutral hooks, plan 1: the hook library, its listeners and registration'
type: impl
status: complete
priority: "2"
created: "2026-12-22T15:52:10.735Z"
updated: "2026-12-23T03:23:31.817Z"
completed: "2026-12-23T03:23:31.817Z"
tags:
  - hooks
  - codex
  - agenthook
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  web:
    agenthooks: https://github.com/speakeasy-api/agenthooks
  plans:
    - ["0036-how", "parent"]
    - ["0033-tlp", "blocks"]
progress:
  "1":
    status: complete
  "1.1":
    status: complete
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
  "4":
    status: complete
  "4.1":
    status: complete
  "4.2":
    status: complete
  "5":
    status: complete
  "5.1":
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
    status: in_progress
  "6.1":
    status: pending
  "6.2":
    status: complete
sessions:
  - 59c992dc-7e02-4959-a73e-087c3c15b1de
---

# Agent-neutral hooks, plan 1: the hook library, its listeners and registration

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

## Summary

**Goal:** Every hook clued serves runs as a listener behind `mind-palace hook run --agent <claude-code|codex> [--background]`. Claude Code's `hooks/hooks.json` is generated and Codex's hooks are installed (trusted) by Go, and every stored hook event gains `clued_agent` and an `agent_event` projection.

**Problem:** Design 0036-how is approved. Nothing builds it yet. Plan 0033's Codex stories 0219, 0227, 0230 and 0231, and the capture half of 0222, wait on it.

**Approach:**

- **Remove `os.Chdir` first.** It is removed from the two hooks that call it.
- **Build `agenthook`.** That is the neutral event, the response and merge, the registry and the dispatcher, plus two adapters copied from agenthooks v0.7.7 and a conformance suite.
- **Move each hook in as a listener.** Each of today's hooks becomes a listener, and the old subcommands are deleted.
- **Generate and install the registrations.** `hooks.json` is generated, and Codex gets an installer.
- **Add the projection.** It goes in as a store decorator in `capturing()`, together with its event-protocol schema.
- **Wrap Clued Cloud's store.** Its store is wrapped the same way.

---

# Part 2 — Implementation

**Spec:** design 0036-how (`docs/plans/0036-how-dsgn-agent-neutral-hook-events.md`). Read it with this plan. Every task implicitly includes its Decisions. Plan 2 (the fill job and the readers) is written separately.

**Architecture:**

- **`mind-palace/agenthook`** holds `Event`, `Response`, `Merge`, the context budget, `Registry` and `Dispatcher`. It depends only on the standard library.
- **Adapters** (`agenthook/claudecode`, `agenthook/codex`) implement `agenthook.Adapter`. `agenthook/adapters.Default()` returns both.
- **`agenthook/agentstore`** is the `session.Store` decorator that fills `agent_event`.
- **`agenthook/register`** writes Claude Code's `hooks.json` and installs, checks and removes Codex's entries and trust state.
- **Listeners** are thin functions in `cli/hook_listeners.go` over the logic that stays where it is (`hookguard`, `service`, `collect/prime`, `session/ingest`, `session/catchup`, `session/codesync`).
- **`cli.App.hookRegistry()`** builds the one registry. It feeds `hook run`, `hook generate` and `hook install`.

**Tech Stack:**

- Go 1.26 (module `github.com/robbiebyrd/clued/mind-palace`), cobra, bash and jq for the remaining hook scripts.
- Code copied (MIT) from `github.com/speakeasy-api/agenthooks@v0.7.7`, already in the module cache at `~/go/pkg/mod/github.com/speakeasy-api/agenthooks@v0.7.7`. It is never imported.
- One new dependency, `github.com/BurntSushi/toml` (MIT), used only to parse-check Codex's `config.toml` (see 5.2).

## Global Constraints

- **Work on a branch:** `agent-hooks`, merged by one pull request. Every push to main is a release, and this work must ship whole.
- **Commits:** signed off: `git commit -s`, with `Signed-off-by: Robbie Byrd <me@robbiebyrd.com>` and the `Co-Authored-By:` trailer.
- **Before each commit, from `mind-palace/`:** `test -z "$(gofmt -l .)" && go vet ./... && go build ./...` and the task's tests.
- **Before the pull request:** `go test -race ./...` with and without `MIND_PALACE_TEST_MONGODB_URI=mongodb://127.0.0.1:27017`.
- **Plans and stories:** never edit files under `docs/plans/` or `docs/stories/` by hand. Use the `plan_*` and `story_*` tools or `scripts/clued plan|story …`.
- **Paths from hook payloads** are validated inline where used (`filepath.IsLocal`, or `filepath.Clean` plus a prefix check) so CodeQL sees the guard.
- **Hook replies:** `hook run` always exits 0. Nothing but the encoded reply goes to stdout. Logs go to `<config dir>/hook.log`, which replaces `relay.log`: one timestamped line per problem, written like `relayLog`.
- **The payload cap** is `16 << 20` bytes (the daemon's `maxBodyBytes`), never lower.
- **Copied files:** each starts with `// Adapted from github.com/speakeasy-api/agenthooks v0.7.7 (<upstream file>), Copyright (c) 2026 Speakeasy, MIT licence; see LICENSE.agenthooks.`
- **The projection** is built from `map[string]any`, `[]any`, `string`, `int`, `float64` and `bool` only.
- **Kinds:**
  - Event kind strings are agenthooks' (`session.start`, `session.end`, `prompt.submitted`, `tool.pre`, `tool.post`, `tool.error`, `permission.request`, `agent.stop`, `subagent.start`, `subagent.stop`, `compact.pre`, `compact.post`, `notification`, `file.edited`, `model.request`, `model.response`, `other`), plus clued's `cwd.changed`, `worktree.create`, `worktree.remove`, `agent.stop_failure`, `agent.interrupt` and `permission.denied`.
  - Tool kinds: `shell`, `file.read`, `file.write`, `file.edit`, `search`, `fetch`, `task`, `mcp`, `other`.
  - File ops: `read`, `list`, `write`, `edit`, `delete`, `move`.
- **Fixed values:**
  - The Codex entry timeout is 10 s.
  - The context limit is 10 000 characters for both agents, once 2.2 Step 1 has confirmed Claude Code's.
- **Breaking changes are allowed.** No aliases for the removed subcommands.

## Review Focus

1. **A metadata-only capture (`captureContent: false`) of a shell call.** `agent_event.tool.command` must be dropped like `tool_input`, or the command leaks where the user asked for none. Tested in 6.1.
2. **A later listener change that pushes a Codex event's synchronous deadlines past the fixed 10 s entry timeout.** The build must fail rather than let Codex kill the hook. Tested in 5.1.
3. **A data folder whose path has a space or a quote** (for example `/Users/Jo Smith/…`). Codex's command must be quoted so it runs, and the same input must give the same `DefinitionHash` on every install. Tested in 5.1.
4. **Context cut at the budget in the middle of a multi-byte character.** The reply must stay valid UTF-8 JSON. Tested in 2.4.
5. **Re-running the installer when `config.toml` already holds a `[hooks.state."<key>"]` table for one of clued's keys,** written by Codex's own `/hooks` review. The table is replaced in place, never duplicated: a duplicate table makes the whole file invalid TOML and breaks Codex. Tested in 5.2.

## Files

| File | Change | Responsibility |
|---|---|---|
| `mind-palace/config/config.go` | modify | `LoadIn(dir, path)`: discovery from `dir`, relative directories anchored to it |
| `mind-palace/cli/cli.go`, `cli/palace.go`, `cli/hook.go` | modify | `initIn(ctx, dir)`, `guardDirs` without `os.Chdir`; the old subcommands removed |
| `mind-palace/agenthook/event.go` | create | `Event`, `Session`, `Subagent`, `Tool`, `MCPCall`, `FileOp`, `Hunk`, kinds, tool kinds, ops |
| `mind-palace/agenthook/response.go` | create | `Response`, `Permission`, `Answer`, `Merge`, `Capabilities`, `Lower`, `Cut` |
| `mind-palace/agenthook/budget.go` | create | `WithContextBudget`, `ContextBudget` |
| `mind-palace/agenthook/registry.go` | create | `Listener`, `Mode`, `Registry` |
| `mind-palace/agenthook/adapter.go` | create | `Adapter` interface |
| `mind-palace/agenthook/dispatch.go` | create | `Dispatcher.Run` |
| `mind-palace/agenthook/detach*.go` | create | Self-detach (copied from upstream `detach.go`, `detach_unix.go`, `detach_windows.go`) |
| `mind-palace/agenthook/projection.go` | create | `Projection(*Event) map[string]any` |
| `mind-palace/agenthook/agenthooktest/` | create | Conformance suite `Check(t, Suite)`, golden helpers |
| `mind-palace/agenthook/claudecode/` | create | Claude Code adapter, `LICENSE.agenthooks`, `UPSTREAM.md`, fixtures, goldens |
| `mind-palace/agenthook/codex/` | create | Codex adapter, patch parser, argv rule, `DefinitionHash`, `LICENSE.agenthooks`, `UPSTREAM.md`, fixtures, goldens |
| `mind-palace/agenthook/adapters/adapters.go` | create | `Default() map[string]agenthook.Adapter` |
| `mind-palace/agenthook/agentstore/` | create | `Wrap(session.Store, map[string]agenthook.Adapter) session.Store` |
| `mind-palace/agenthook/register/` | create | `ClaudeHooksJSON`, `CodexInstall`, `CodexCheck`, `CodexUninstall`, the trust table |
| `mind-palace/hookguard/write.go`, `peerguard.go`, `stop.go` | modify | Neutral inputs (`WriteCall`, `PeerCall`, `StopCall`) and neutral verdicts |
| `mind-palace/cli/hook_run.go` | create | `hook run`, `hook generate`, `hook install|check|uninstall` |
| `mind-palace/cli/hook_listeners.go` | create | `hookRegistry()` and every listener |
| `mind-palace/cli/hook_relay.go`, `hook_prime.go`, `hook_peer_guard.go` | modify | Bodies become listener functions; cobra commands removed |
| `mind-palace/cli/session.go` | modify | `capturing()` wraps `agentstore` outside `redact` |
| `mind-palace/session/store.go`, `memsession`, `mongosession` | modify | `WithoutContent` and `PurgeContent` drop `agent_event.tool.command`; `CluedRecordNames` |
| `mind-palace/events/schemas/v1/agent-event.json`, `hook.*.json`, `events/internal/genagentevent/` | create, modify | The projection's schema and the generator that copies it into every hook schema |
| `hooks/hooks.json` | modify (generated) | Generated by `go generate ./cli` |
| `hooks/event-relay`, `hooks/session-start`, `hooks/register-hooks`, `hooks/check-setup`, `hooks/uninstall` | modify | Wrapper, SessionStart delivery, `--codex`, check state, Codex removal |
| `NOTICE`, `mind-palace/NOTICE` | modify | Name agenthooks |
| `mind-palace/plugin/*_test.go` | modify | Hooks through `hook run`; wrapper; licence; layout |
| `PROTOCOL.md`, `docs/events/asyncapi.yaml`, `docs/agents.md`, `README.md`, `.claude/CLAUDE.md` | modify | Entry points, schema, agents, hook section, layout rows |
| `../clued-cloud/cloud/events.go` | modify | Wrap its store with `agentstore` |

## Phase 1: Groundwork

### 1.1: Load config and the palace from a directory, not the process's working directory

**Depends on:** none

**Files:**
- Modify: `mind-palace/config/config.go:303-385`, `mind-palace/cli/cli.go:197-215`, `mind-palace/cli/palace.go:65`, `mind-palace/cli/hook.go:99-142,198-268`
- Test: `mind-palace/config/config_test.go`, `mind-palace/cli/hook_test.go`

**Interfaces:**
- **Produces:**
  - `config.LoadIn(dir, path string) (*Config, error)`. It behaves like `Load`, except that discovery (`findDefaultConfig`) starts at `dir`, not `os.Getwd()`. When no file is found, the relative `Plans.Dir`, `Stories.Dir` and file-storage options are anchored to `dir`.
  - `Load(path)` becomes `LoadIn(cwd, path)`.
  - `(*App).initIn(ctx context.Context, dir string) error` opens the palace for `dir`. `init(ctx)` calls it with `workingDir()`.
  - `(*App).guardDirs(cwd string) hookguard.Dirs` no longer changes directory.
  - Later tasks rely on this: nothing on the hook path calls `os.Chdir`.

- [x] **Step 1: Write failing tests.**
  - `TestLoadInFindsConfigAboveDirWithoutChdir`: a temp home holding `a/mind-palace.config.yaml` (with `plans: {dir: p}`) and `a/b/`. `LoadIn("<home>/a/b", "")` returns `Plans.Dir == "<home>/a/p"`, and `os.Getwd()` is unchanged.
  - `TestLoadInAnchorsDefaultsToDir`: no config. `LoadIn(d, "")` gives `Plans.Dir == d+"/docs/plans"`.
  - In `cli/hook_test.go`, `TestGuardDirsDoesNotChdir` and `TestStatusReviewDoesNotChdir`: run with the process in `t.TempDir()` and a payload `cwd` naming another repo. Assert the reported dirs are under the payload's cwd and `os.Getwd()` is unchanged afterwards.
- [x] **Step 2: Run them and see them fail.**
  `cd mind-palace && go test ./config/ ./cli/ -run 'LoadIn|DoesNotChdir'`
- [x] **Step 3: Implement.**
  - `findDefaultConfig` takes the start dir.
  - `resolvePaths(dir)` also runs when no file was found.
  - `initIn` passes `dir` to `openPalace`.
  - In `guardDirs` and status-review, `config.LoadIn(cwd, a.configPath)` and `initIn(ctx, dir)` replace the `os.Chdir` blocks.
- [x] **Step 4: Run all `config` and `cli` tests and see them pass.**
  `go test ./config/ ./cli/`
- [x] **Step 5: Commit** `config, cli: load from a directory; no os.Chdir on the hook path`.

**Validation:** `go test ./config/ ./cli/ && ! grep -n "os.Chdir" cli/hook.go`

## Phase 2: The library

### 2.1: Event, response, merge, budget and registry

**Depends on:** none

**Files:**
- Create: `mind-palace/agenthook/{event,response,budget,registry,adapter}.go`
- Test: `mind-palace/agenthook/{response,registry}_test.go`

**Interfaces:**
- **Produces** (all in package `agenthook`):
  - **Basic types:**
    - `type Kind string` (constants `KindSessionStart` … `KindOther`, per Global Constraints).
    - `type ToolKind string` (`ToolShell` … `ToolOther`).
    - `type FileOpKind string` (`OpRead`, `OpList`, `OpWrite`, `OpEdit`, `OpDelete`, `OpMove`).
  - **The event:**
    - `type Hunk struct{ Before, Removed, Added, After []string }`
    - `type FileOp struct{ Path string; Op FileOpKind; From, Old, New string; Hunks []Hunk }`
    - `type MCPCall struct{ Server, Tool string }`
    - `type Tool struct{ CallID, Name string; Kind ToolKind; MCP *MCPCall; Input json.RawMessage; Files []FileOp; Command string; Output json.RawMessage; Error string }`
    - `type Session struct{ ID, TurnID, CWD, TranscriptPath, Model, PermissionMode, Source, Reason string }`
    - `type Subagent struct{ ID, Type string }`
    - `type Notification struct{ Type, Message string }`
    - `type Event struct{ Agent, Variant string; Kind Kind; NativeName string; Time time.Time; Session Session; Subagent *Subagent; Tool *Tool; Prompt, LastMessage string; Notification *Notification; CompactTrigger string; Usage map[string]any; StopActive bool; Raw json.RawMessage }`
  - **The response:**
    - `type Permission int` with `PermissionNone < PermissionAllow < PermissionAsk < PermissionDeny`. On `prompt.submitted`, deny blocks the prompt.
    - `type Response struct{ Permission Permission; Reason string; Context string; KeepGoing bool; KeepGoingReason string; Halt bool; HaltReason string; UserMessage string }`
    - `type Answer struct{ Listener string; Response Response }`
  - **Functions:**
    - `func Merge(answers []Answer) Response`
    - `type Capabilities map[Kind]Cap`, where `Cap` is a bit set of `CapDeny, CapAsk, CapAllow, CapAddContext, CapSystemMessage, CapStopAgent, CapContinueAgent`.
    - `func (c Capabilities) Lower(k Kind, r Response) (Response, []string)` returns what was dropped, for the log.
    - `func Cut(s string, limit int) string`
    - `func WithContextBudget(ctx context.Context, chars int) context.Context`
    - `func ContextBudget(ctx context.Context) int` (0 means none left).
  - **The registry:**
    - `type Mode int` (`Sync`, `Background`).
    - `type Listener struct{ Name string; Kinds []Kind; ToolKinds []ToolKind; NativeTools map[string][]string; Agents []string; Mode Mode; Priority int; Timeout time.Duration; SkipNoCapture bool; Handle func(context.Context, *Event) (Response, error); Observe func(context.Context, *Event) error }`
    - `type Registry struct` with `func (r *Registry) Add(l Listener) error`, `func (r *Registry) Select(ev *Event, mode Mode, noCapture bool) []Listener` and `func (r *Registry) All() []Listener`.
  - **The adapter interface:** `type Adapter interface{ Agent() string; Decode(payload []byte, now time.Time) (*Event, error); Encode(ev *Event, r Response) ([]byte, error); NoOpinion(ev *Event) []byte; Capabilities() Capabilities; ContextLimit() int; NativeEvents() []string; KindOf(native string) Kind; ToolNames(k ToolKind) []string }`.

- [x] **Step 1: Write failing tests.**
  - **`TestMergeStrictestPermissionWins`:** answers allow, deny("a"), ask, deny("b") give deny with reason "a".
  - **`TestMergeContextInOrder`:** context "x" then "y" gives "x\n\ny".
  - **`TestMergeHaltIsSticky`.**
  - **`TestMergeKeepGoingWins`:** one KeepGoing among none.
  - **`TestMergeNoDecisionForContextOnly`:** context-only answers give `PermissionNone`.
  - **`TestLowerAskToDenyWithoutCapAsk`:** reason kept. Separately, a context on a kind without `CapAddContext` is dropped and reported.
  - **`TestCutMarksAndKeepsRunes`:** `Cut(strings.Repeat("é", 50), 21)` is valid UTF-8, no longer than 21 bytes, and ends with the marker `"\n[clued: cut]"`. `Cut("short", 100) == "short"`. This is Review Focus 4.
  - **`TestBudgetRoundTrip`.**
  - **Registry:**
    - `Add` rejects a duplicate name, a `Sync` listener without `Handle`, a `Background` one without `Observe`, and `Timeout <= 0`.
    - `Select` filters by kind, tool kind or native tool name (for the event's agent), and agent. It skips `SkipNoCapture` listeners when `noCapture` is set, and orders by `Priority`, then add order.
- [x] **Step 2: Run them and see them fail.**
  `go test ./agenthook/`
- [x] **Step 3: Implement.**
  - `Merge`:
    - permission is the maximum; reason is taken from the first answer holding that maximum;
    - contexts are joined with a blank line;
    - `KeepGoing` and `Halt` are ORed, each reason taken from the first;
    - `UserMessage`s are joined with a newline.
  - `Cut` cuts at the last rune boundary that leaves room for the marker.
- [x] **Step 4: Run them and see them pass.**
  `go test ./agenthook/`
- [x] **Step 5: Commit** `agenthook: neutral event, response, merge, budget, registry`.

### 2.2: Conformance suite and the Claude Code adapter (copied)

**Depends on:** 2.1

**Files:**
- Create:
  - `mind-palace/agenthook/agenthooktest/suite.go`
  - `mind-palace/agenthook/claudecode/{codec.go,tools.go,capability.go,matcher.go,LICENSE.agenthooks,UPSTREAM.md}`
  - `mind-palace/agenthook/claudecode/testdata/{payloads,events,replies}/`
- Modify: `NOTICE`, `mind-palace/NOTICE`, `mind-palace/plugin/license_test.go`
- Test: `mind-palace/agenthook/claudecode/claudecode_test.go`

**Interfaces:**
- **Consumes:** 2.1's types.
- **Produces:**
  - **The suite:**
    - `agenthooktest.Suite{ Adapter agenthook.Adapter; Dir string; Update bool }`
    - `agenthooktest.Check(t *testing.T, s Suite)`. For each `Dir/payloads/*.json`, `Decode` must equal `Dir/events/<name>.json` (the event as JSON, `Raw` omitted). For each `Dir/replies/<case>.json` (`{"payload": "<name>", "response": {...}, "want": <bytes as string>}`), `Encode` must equal `want`. Re-decoding `Raw` must give the same event.
    - `-update` rewrites the goldens.
  - **The adapter:**
    - `claudecode.New() agenthook.Adapter` (agent `"claude-code"`).
    - `claudecode.ContextLimit = 10000`.
    - `claudecode.NativeEvents()` returns the 29 event names `hooks/hooks.json` registers today, in its current order.
    - `KindOf` maps per upstream `codec_claudecode.go`, plus `CwdChanged`→`cwd.changed`, `WorktreeCreate`→`worktree.create`, `WorktreeRemove`→`worktree.remove`, `StopFailure`→`agent.stop_failure`, `PermissionDenied`→`permission.denied`, `FileChanged`→`file.edited`; everything else is `other`.

- [x] **Step 1: Verify Claude Code's hook `additionalContext` cap.**
  - Ask the claude-code-guide agent: "What is the maximum length of `additionalContext` (and hook output added to context) that Claude Code accepts from a hook, and what happens above it?"
  - If it is not 10 000 characters, set `claudecode.ContextLimit` to the answer.
  - Record the answer and its source with `scripts/clued plan update` in this section's notes, and tick the design's open question with `plan_setCheckbox`.
  - **Answer (2026-12-22):** 10 000 characters, so `claudecode.ContextLimit` stays 10000. Source: https://code.claude.com/docs/en/hooks.md, "JSON output": "A hook's `additionalContext`, `systemMessage`, and `initialUserMessage` strings, and its plain stdout, are capped at 10,000 characters." Each string is measured on its own; over the cap (PreCompact stdout excepted) Claude Code saves the output to a file in the session directory and shows its path with a preview of the first 2,000 characters. Read through a summarising fetch, so confirm against the page itself in the final pass.
- [x] **Step 2: Copy the fixtures and write the failing test.**
  - Copy upstream `agenthookstest/fixtures/claude/*.json` (12 files) to `testdata/payloads/`.
  - Add recorded payloads for `PostToolUse` of `Write`, `Edit`, `MultiEdit`, `NotebookEdit`, `Read`, `Glob` and `LS`, and for `CwdChanged`, `FileChanged` and `StopFailure`, taken from a local capture (`mind-palace session` store or `~/.claude/projects` hook logs), with paths replaced by `/repo/...`.
  - `TestClaudeCodeConformance` calls `agenthooktest.Check(t, Suite{Adapter: claudecode.New(), Dir: "testdata"})`.
  - Reply cases:
    - deny on `tool.pre` → `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"r"}}`;
    - context only on `tool.pre` → `hookSpecificOutput.additionalContext`, with **no** `permissionDecision` key;
    - context on `session.start`;
    - `KeepGoing` on `agent.stop` → `{"decision":"block","reason":"r"}`;
    - `Halt` → `{"continue":false,"stopReason":"r"}`;
    - `UserMessage` → `systemMessage`;
    - no opinion → empty output.
  - Assertions on decoded files:
    - `Write` → one `FileOp{Op: write, New: content}`;
    - `Edit` → `FileOp{Op: edit, Old: old_string, New: new_string}` with no hunks;
    - `MultiEdit` → one edit op per entry of `edits`;
    - `NotebookEdit` → op edit on `notebook_path`;
    - `Read` → op read;
    - `Glob`/`LS` → op list on `path`, or `file_path` when present.
  - Fill `Command` from `tool_input.command`.
  - When `tool_use_id` is absent, `CallID` comes from `SynthesizeToolID`.
- [x] **Step 3: Run it and see it fail.**
  `go test ./agenthook/claudecode/`
- [x] **Step 4: Adapt the upstream code.**
  - Sources: `codec.go`, `codec_claudecode.go`, `CanonicalToolFor`, `ParseMCPName` and `SynthesizeToolID` from `event.go`, the Claude Code row of `capability.go`, and `matcher.go`'s compiler.
  - Produce `agenthook` types instead of upstream's, with the attribution header in each file.
  - Turn quirk entries #1 (cowork drops async Stop) and the others that apply to Claude Code into comments beside the code.
  - `ToolNames(file.edit)` returns `Edit, MultiEdit, NotebookEdit`.
  - Write `LICENSE.agenthooks` (upstream `LICENSE`, verbatim).
  - Write `UPSTREAM.md`: version, files taken, and what changed.
- [x] **Step 5: Run it, then refresh the goldens once and read them.**
  `go test ./agenthook/claudecode/ -update`
  Read every golden by eye, then run again without `-update` and see it pass.
- [x] **Step 6: Licence checks.**
  - Add to both NOTICE files (kept byte-identical) a paragraph naming agenthooks v0.7.7 (MIT, Copyright (c) 2026 Speakeasy) and the two adapter folders.
  - Add `TestCopiedCodeAttribution` to `plugin/license_test.go`. It asserts:
    - every `.go` file under `agenthook/claudecode/` and `agenthook/codex/` that `UPSTREAM.md` lists starts with the header;
    - each folder holds `LICENSE.agenthooks` equal to upstream's MIT text and an `UPSTREAM.md`;
    - both NOTICE files name agenthooks.
  Run `go test ./plugin/ -run 'License|Notice|Copied'`.
- [x] **Step 7: Commit** `agenthook: conformance suite and the Claude Code adapter (from agenthooks v0.7.7, MIT)`.

### 2.3: The Codex adapter: patches, argv, extra events, trust hash

**Depends on:** 2.2

**Files:**
- Create: `mind-palace/agenthook/codex/{codec.go,patch.go,argv.go,capability.go,trust.go,LICENSE.agenthooks,UPSTREAM.md}` and `testdata/`
- Test: `mind-palace/agenthook/codex/{codex_test.go,patch_test.go,argv_test.go,trust_test.go}`

**Interfaces:**
- **Consumes:** 2.1, and 2.2's suite.
- **Produces:**
  - **The adapter:**
    - `codex.New() agenthook.Adapter` (agent `"codex"`).
    - `codex.ContextLimit = 10000`.
    - `codex.NativeEvents()` returns the 14 events: the 11 upstream ones, plus `Interrupt`, `PreModelRequest` and `PostModelRequest`.
  - **The patch parser:** `codex.ParsePatch(patch string) ([]agenthook.FileOp, error)`. `*** Add File: p` gives op write with `New` = the added lines. `*** Update File: p` gives op edit with `Hunks`. `*** Delete File: p` gives op delete. `*** Move to: q` under an update gives op move with `From: p, Path: q`, plus its hunks. Paths are returned as written.
  - **The argv rule:** `codex.CommandString(argv []string) string`.
  - **The trust hash:**
    - `codex.DefinitionHash(event, matcher, command string, timeoutSeconds int) string`.
    - `codex.EventLabel(event string) string`, adding `interrupt`, `pre_model_request` and `post_model_request`.
  - **Capabilities:** Codex has no `CapAsk`, so `Lower` turns ask into deny. Its no-opinion reply is empty stdout.

- [x] **Step 1: Write failing tests.**
  - **Conformance:** `TestCodexConformance` runs `agenthooktest.Check` over upstream `agenthookstest/fixtures/codex/*.json` (5 files), plus the fixtures from story 0208-8fw when recorded.
  - **Interim fixtures:** until 0208-8fw records them, hand-written `Interrupt`, `PreModelRequest` and `PostModelRequest` payloads, each marked `"_fixture": "assumed"` and listed in `UPSTREAM.md` as unverified.
  - **Reply cases:**
    - deny;
    - context only (no decision key);
    - ask lowered to deny with the reason kept;
    - `KeepGoing` on Stop;
    - no opinion = empty.
  - **`TestParsePatch`:**
    - add;
    - update with two hunks, each hunk's `Before`/`After` context kept apart from `Removed`/`Added`;
    - delete;
    - update with move;
    - one patch touching three files gives three ops;
    - `../x` returned as written;
    - malformed input (no `*** Begin Patch`) returns an error, which `Decode` turns into a tool with no files and `Kind` `file.edit`.
  - **`TestCommandString`:**
    - `["bash","-lc","ls -la"]` → `ls -la`;
    - `["zsh","-c","echo hi"]` → `echo hi`;
    - `["git","commit","-m","a b"]` → `git commit -m 'a b'`;
    - `["sh"]` → `sh`.
  - **`TestDefinitionHashUpstreamVectors`:** copy upstream `install/trust_test.go`'s vectors (if absent, compute three with upstream's function as the oracle at test-writing time and paste the strings).
  - **`TestEventLabelCoversAllNativeEvents`:** every `NativeEvents()` entry has a label.
- [x] **Step 2: Run them and see them fail.**
  `go test ./agenthook/codex/`
- [x] **Step 3: Implement.**
  - Adapt `codec_codex.go`, Codex's `capability.go` row and `install/trust.go`, with headers.
  - `apply_patch` calls (`tool_name` `apply_patch`, or `shell` whose command is an `apply_patch` heredoc, as upstream detects) fill `Files` from `ParsePatch`.
  - Shell tools fill `Command` from `CommandString`.
  - Map `Interrupt` → `agent.interrupt`, `PreModelRequest` → `model.request`, `PostModelRequest` → `model.response` (with `Usage` from the payload's usage object).
  - Write `LICENSE.agenthooks` and `UPSTREAM.md`.
- [x] **Step 4: Run them and see them pass.**
  `go test ./agenthook/codex/ -update`, read the goldens, then run `go test ./agenthook/... ./plugin/ -run 'Codex|Copied'`.
- [x] **Step 5: Commit** `agenthook: Codex adapter with patch parser, argv rule, trust hash (from agenthooks v0.7.7, MIT)`.

### 2.4: The dispatcher

**Depends on:** 2.3

**Files:**
- Create:
  - `mind-palace/agenthook/dispatch.go`
  - `mind-palace/agenthook/detach.go`, `detach_unix.go`, `detach_windows.go` (adapted from upstream, with headers)
  - `mind-palace/agenthook/adapters/adapters.go`
- Test: `mind-palace/agenthook/dispatch_test.go`

**Interfaces:**
- **Consumes:** 2.1–2.3.
- **Produces:**
  - `type Dispatcher struct{ Registry *Registry; Adapters map[string]Adapter; Log func(string); NoCapture bool; Detach func(agent string, payload []byte) error; Now func() time.Time }`
  - `func (d *Dispatcher) Run(ctx context.Context, agent string, background bool, stdin io.Reader, stdout io.Writer)`, which never fails.
  - `const MaxPayload = 16 << 20`
  - `func DetachSelf(args []string, payload []byte) error` starts `os.Executable()` with `args` in a new session or process group, with stdin from `payload` and stdout/stderr to the null device, and does not wait.
  - `adapters.Default() map[string]agenthook.Adapter`
- **Behaviour of `Run`:**
  1. **Read:** read at most `MaxPayload+1` bytes. Over the cap, or undecodable, or an unknown agent: log, write the adapter's `NoOpinion` (nothing for an unknown agent), and return.
  2. **Background run** (`background=true`): run the `Background` listeners sequentially, each under its `Timeout` with panics recovered. Write nothing to stdout.
  3. **Synchronous run:**
     - Run the `Sync` listeners in order. Each gets `WithContextBudget(ctx, limit - used)`, its own `context.WithTimeout`, and a goroutine with `recover`.
     - A listener that is past its deadline or panics, or that returns an error, contributes no answer. It is logged and named in `UserMessage` as `clued: <name> did not answer (<timeout|error|panic>); see <hook log>`.
     - Each answer's `Context` is `Cut` to the budget left before merging.
     - Then `Merge`, `Lower`, `Encode`, and one write to stdout.
  4. **Codex detach:** if the agent is `codex` and any `Background` listener selects the event, call `Detach("codex", payload)` after the write. The child runs `hook run --agent codex --background`.

- [x] **Step 1: Write failing tests,** using a fake adapter whose `Encode` returns the merged response as JSON.
  - **Ordering and budget:**
    - `TestRunsSyncListenersInPriorityOrderWithBudget`: two listeners record the budget they saw. The second sees the limit minus the first's context length.
    - `TestBudgetCutsContextAtLimit`.
  - **Contained failures:**
    - `TestTimedOutListenerIsNamedAndOthersStand`: one sleeps past a 50 ms timeout, the other denies. The reply holds deny, plus a `UserMessage` naming the sleeper.
    - `TestPanicRecovered`.
    - `TestErrorListenerContributesNothing`.
  - **Background and stdout:**
    - `TestBackgroundNeverWritesStdout`.
    - `TestCodexDetachesOnlyWhenABackgroundListenerApplies`, with a fake `Detach` counting calls.
  - **Capture and payloads:**
    - `TestNoCaptureSkipsMarkedListeners`.
    - `TestUndecodableAndUnknownAgentGiveNoOpinion`.
    - `TestAcceptsSixteenMiBPayload`: a decodable payload of exactly `MaxPayload` bytes reaches its listener.
  - **`TestNoListenerChangesWorkingDirectory`:** a listener that calls `os.Getwd` sees the process's directory before and after, and the dispatcher never calls `os.Chdir`. This is a static check: `go vet`-style grep in the test over `agenthook/*.go` for `os.Chdir`.
- [x] **Step 2: Run them and see them fail.**
  `go test -race ./agenthook/`
- [x] **Step 3: Implement** `dispatch.go`, the detach files and `adapters.Default()`.
- [x] **Step 4: Run them and see them pass.**
  `go test -race ./agenthook/...`
- [x] **Step 5: Commit** `agenthook: dispatcher with ordered listeners, budget, contained failures, self-detach`.

## Phase 3: Guard logic on neutral input

### 3.1: write-guard on file operations and edit text

**Depends on:** 2.3

**Files:**
- Modify: `mind-palace/hookguard/write.go`
- Test: `mind-palace/hookguard/write_test.go`, `mind-palace/hookguard/write_codex_test.go` (create)

**Interfaces:**
- **Consumes:** `agenthook.FileOp`, `agenthook.Hunk`; the 2.2 and 2.3 adapters (tests only).
- **Produces:**
  - `type WriteCall struct{ Cwd, Tool string; PlanMode string /* "enter" | "exit" | "" */; Files []agenthook.FileOp; Command string }`
  - `type Verdict struct{ Deny bool; Reason, Context string }`
  - `func CheckWrite(c WriteCall, dirs Dirs) *Verdict`
  - `WriteInput`, `PreToolDecision`, `PreToolOutput` and `CheckWriteJSON` are deleted. `protectedEdit`, `protectedRanges`, `checkBash` and `checkStoryCommit` stay.
- **Rules per op:**
  - `write`: today's `Write` rule (create or overwrite).
  - `edit` without `Hunks`: today's `Edit` rule on `Old`.
  - `edit` with `Hunks`: locate each hunk in the file on disk by `Before`+`Removed`+`After`. The changed span is the `Removed` lines, or the insertion point between `Before` and `After` when only `Added`. Deny when the span meets `protectedRanges`.
  - `delete` or `move` (either end) of a managed document, or anywhere under `docs/superpowers/plans`: deny, with the reason the shell rule gives today.
  - `PlanMode` adds today's plan-mode context.
  - `Command` goes through `checkBash`.

- [x] **Step 1: Convert the existing tests.**
  - Every `hookguard/write_test.go` case that built a `WriteInput` now decodes the same Claude Code payload with `claudecode.New().Decode`, maps it with the helper `writeCallFor(ev)` (copied into the test file from 3.2's listener mapping), and asserts the **same** deny or allow and the same reason text.
  - No expected string changes. That is the proof that Claude Code behaviour is unchanged.
- [x] **Step 2: Write failing Codex tests** in `write_codex_test.go`, using a temp `docs/plans/0001-abc-impl-x.md` with front matter, H1 and a body:
  - an `apply_patch` adding a new plan file → deny;
  - an update whose hunk context (`Before`) includes the H1 line but whose `Removed`/`Added` touch only body lines → allowed;
  - an update whose `Removed` line is the H1 → deny;
  - an add-only hunk inserted directly after the front matter's closing `---` → deny (the insertion point meets the front matter);
  - a delete of the plan → deny;
  - a move of the plan → deny;
  - a patch touching `README.md` and the plan's body → allowed;
  - a shell argv `["bash","-lc","rm docs/plans/0001-abc-impl-x.md"]` → deny.
- [x] **Step 3: Run them and see them fail.**
  `go test ./hookguard/ -run Write`
- [x] **Step 4: Implement `CheckWrite` over `WriteCall`.**
  Hunk location: search the file's lines for the first index where `Before` (then `Removed`, then `After`) match in sequence. A hunk that cannot be located is denied with the reason `patch does not match <path>; edit it with plan_update`, since a non-matching patch cannot be proven safe.
- [x] **Step 5: Run them and see them pass.**
  `go test ./hookguard/`
- [x] **Step 6: Commit** `hookguard: write-guard on neutral file operations; Codex patch hunks checked by changed span`.

### 3.2: peer-guard and stop-guard on neutral input

**Depends on:** 2.1

**Files:**
- Modify: `mind-palace/hookguard/peerguard.go`, `mind-palace/hookguard/stop.go`
- Test: `mind-palace/hookguard/peerguard_test.go`, `mind-palace/hookguard/stop_test.go`

**Interfaces:**
- **Produces:**
  - `type PeerCall struct{ SessionID, AgentID, AgentType, Cwd string; Paths []string }`
  - `func (g *PeerGuard) CheckPeers(ctx context.Context, c PeerCall) string`, which returns the context, or "".
  - `type StopCall struct{ Active bool; LastMessage, TranscriptPath, Cwd string }` (fields as `StopInput` has them today, renamed).
  - `func CheckStop(c StopCall) *StopVerdict`, with `type StopVerdict struct{ Reason string }`.
  - `PeerInput`, `StopInput`, `CheckStopJSON` and the Claude-shaped `Decision` are deleted.
- [x] **Step 1: Convert the existing tests** to build `PeerCall` and `StopCall`, with the same expected context and reason strings.
  Add `TestPeerGuardWarnsForEveryFileOfACodexPatch`: two paths, one edited by a peer, gives a warning naming that one.
- [x] **Step 2: Run them, implement, and run again.**
  `go test ./hookguard/`
- [x] **Step 3: Commit** `hookguard: peer-guard and stop-guard on neutral input`.

## Phase 4: Storage and protocol

### 4.1: The projection and the store decorator

**Depends on:** 2.3

**Files:**
- Create: `mind-palace/agenthook/projection.go`, `mind-palace/agenthook/agentstore/store.go`
- Modify:
  - `mind-palace/session/store.go` (`CluedRecordNames`; `WithoutContent` drops `agent_event.tool.command`)
  - `mind-palace/session/memsession/*.go` and `mind-palace/session/mongosession/*.go` (`PurgeContent` clears it too)
  - `mind-palace/session/sessiontest/sessiontest.go`
- Test: `mind-palace/agenthook/projection_test.go`, `mind-palace/agenthook/agentstore/store_test.go`

**Interfaces:**
- **Produces:**
  - `func Projection(ev *Event) map[string]any`. It returns `{"v":1, "agent", "kind", "native", "session":{"id","turn_id","cwd","model","permission_mode","source"}, "subagent":{"id","type"}, "tool":{"call_id","name","kind","mcp":{"server","tool"}, "command", "files":[]any{map[string]any{"path","op","from"}}}}`, with empty values and empty objects omitted.
  - `const AgentClued = "clued"`
  - `var session.CluedRecordNames = []string{LimitsEventName, ModelChangedEventName, StateChangedEventName, MemoryEventName, "ContextCollected"}`, with a test asserting the last equals `snapshot.EventName`.
  - `func agentstore.Wrap(inner session.Store, adapters map[string]agenthook.Adapter) session.Store`. It overrides only `InsertHookEvent`:
    - When `agent_event` is absent: if `hook_event_name` is in `CluedRecordNames`, set `{"v":1,"agent":"clued","kind":"other","native":<name>}`.
    - Otherwise, decode the document with `adapters[clued_agent or "claude-code"]` and set `Projection`.
    - A decode failure sets kind `other` with the native name.
    - It always calls the inner insert.

- [x] **Step 1: Write failing tests.**
  - **`TestProjectionHoldsNoContent`:**
    - A Claude `PostToolUse` `Edit`, a `UserPromptSubmit` with a prompt and a `Notification` are projected, and the JSON of each projection does not contain the prompt, `old_string`, `new_string`, the notification text or `transcript_path`.
    - `TestProjectionTypesAreWalkable` walks every value and asserts its type is one of the allowed set.
  - **In `sessiontest`, run by both stores:**
    - **Decorator cases:**
      - a Claude event gets `agent_event.kind`;
      - a `MemorySaved` record gets agent `clued`;
      - a document without `clued_agent` is treated as `claude-code`;
      - a Codex `apply_patch` event inserted through `redact.FromConfig` (metadata-only) keeps `agent_event.tool.files[].path`.
    - **Command handling (Review Focus 1):**
      - metadata-only capture of a shell call stores no `agent_event.tool.command`;
      - `PurgeContent` removes it from a stored event;
      - a secret (`ghp_` token) in a command inside `agent_event` is masked by the redactor.
- [x] **Step 2: Run them and see them fail.**
  `go test ./agenthook/... ./session/...`
- [x] **Step 3: Implement** `Projection`, `agentstore.Wrap`, `CluedRecordNames`, and the `WithoutContent` and `PurgeContent` changes in both stores.
- [x] **Step 4: Run them and see them pass,** with MongoDB too.
  `go test ./agenthook/... ./session/... && MIND_PALACE_TEST_MONGODB_URI=mongodb://127.0.0.1:27017 go test ./session/mongosession/`
- [x] **Step 5: Commit** `agenthook: agent_event projection and the store decorator; metadata-only drops the command`.

### 4.2: The event protocol's `agent_event`, and the decorator wired into `capturing()`

**Depends on:** 4.1

**Files:**
- Create:
  - `mind-palace/events/schemas/v1/agent-event.json`
  - `mind-palace/events/internal/genagentevent/main.go`
  - `mind-palace/events/agentevent_test.go`
- Modify:
  - `mind-palace/events/schemas/v1/hook.*.json` (generated)
  - `mind-palace/events/testdata/golden/hook.*`
  - `docs/events/asyncapi.yaml`
  - `PROTOCOL.md` (7.15 and the stored-event section)
  - `mind-palace/cli/session.go:167`
- Test: `mind-palace/events/agentevent_test.go`, `mind-palace/cli/session_test.go`

**Interfaces:**
- **Consumes:** 4.1's `Projection` keys.
- **Produces:**
  - `agent-event.json`: the projection as a JSON Schema object with `"additionalProperties": false` at each level. Its `description` table maps fields to OTel GenAI names (`session.id`→`gen_ai.conversation.id`, `subagent.id`→`gen_ai.agent.id`, `tool.name`→`gen_ai.tool.name`, `tool.call_id`→`gen_ai.tool.call.id`, `session.model`→`gen_ai.request.model`).
  - Each `hook.*.json` gets `properties.agent_event` equal to it, written by `//go:generate go run ./internal/genagentevent` in `events/schemas.go`.
  - `capturing()` returns `agentstore.Wrap(redact(sessionevents(store)), adapters.Default())`.
- [x] **Step 1: Write failing tests.**
  - `TestHookSchemasCarryAgentEvent`: every `hook.*.json` has `properties.agent_event` deep-equal to `agent-event.json`.
  - `TestProjectionValidatesAgainstSchema`: 4.1's projections of every 2.2/2.3 fixture validate.
  - `TestCapturingProjects`: an insert through `capturing(memsession.New(), cfg, nil)` stores `agent_event`.
- [x] **Step 2: Run them and see them fail.**
  `go test ./events/ ./cli/ -run 'AgentEvent|Projects'`
- [x] **Step 3: Implement, generate and refresh the goldens.**
  - Write the schema and the generator.
  - Run `go generate ./events/`.
  - Refresh the hook goldens with the package's update flag, and check that the diffs only add `agent_event`.
  - Add `agent_event` to every hook message payload in `asyncapi.yaml`, and the row to PROTOCOL.md.
  - Wire `capturing()`.
- [x] **Step 4: Run them and see them pass.**
  `go test ./events/... ./cli/`
- [x] **Step 5: Commit** `events: agent_event in every hook schema; capturing() projects on insert`.

## Phase 5: Listeners and `hook run`

### 5.1: The listener registry, `hook run`, and the old subcommands removed

**Depends on:** 1.1, 2.4, 3.1, 3.2, 4.2

**Files:**
- Create: `mind-palace/cli/hook_run.go`, `mind-palace/cli/hook_listeners.go`, `mind-palace/plugin/hook_bench_test.go`
- Modify:
  - `mind-palace/cli/hook.go`, `hook_prime.go`, `hook_peer_guard.go`, `hook_relay.go`
  - `mind-palace/cli/hook_test.go`, `hook_peer_guard_test.go`, `hook_prime_session_test.go`, `hook_relay_test.go`
- Test: the files above, plus `mind-palace/cli/hook_run_test.go`

**Interfaces:**
- **Consumes:** 1.1, 2.1–2.4, 3.1, 3.2.
- **Produces:**
  - `func (a *App) hookRegistry() *agenthook.Registry` with these listeners (name, mode, kinds, priority, timeout, `SkipNoCapture`):

    | Name | Mode | Kinds | Tools | Priority | Timeout | SkipNoCapture |
    |---|---|---|---|---|---|---|
    | `write-guard` | sync | `tool.pre` | `file.write`, `file.edit`, `shell`; Claude `EnterPlanMode`, `ExitPlanMode` | 10 | 2 s | no |
    | `peer-guard` | sync | `tool.pre` | `file.write`, `file.edit` | 20 | 1 s | yes |
    | `stop-guard` | sync | `agent.stop` | | 10 | 2 s | yes |
    | `status-review` | sync | `session.start`, `prompt.submitted` | | 10 | 3 s | yes |
    | `prime` | sync | `session.start` | | 20 | 4 s | yes |
    | `capture` | background | every kind | | 0 | 10 s | yes |
    | `context-warm` | background | `session.start`, `prompt.submitted`, `tool.post` (file-changing tool kinds), `file.edited`, `agent.stop`, `cwd.changed` | | 10 | 3 s | yes |

    `context-warm` returns at once in local mode.
  - **Listener behaviour:**
    - **status-review** keeps `--every 30m` as an internal rule on `prompt.submitted` only (`dueFor`/`markReviewed`).
    - **prime** passes `ContextBudget(ctx)` where `--max-chars` went (`cappedText(body, budget-len(header))`), so `defaultPrimeChars` goes.
    - **capture:**
      - Local mode: post the body plus `clued_agent` to the daemon (`postToDaemon`, which falls back to `wal.Append`). On `session.end` and `compact.pre`, start `session memory run` detached with the same flags `event-relay` uses today.
      - Remote mode: `a.relay`'s body minus warming, with `clued_agent` added and its session-id check kept.
    - **context-warm** is `relayWarm`.
  - **The command:** `mind-palace hook run --agent <a> [--background] [--config <file>]`. It wires a `Dispatcher` whose `Log` writes `<config dir>/hook.log` and whose `Detach` calls `agenthook.DetachSelf([]string{"hook","run","--agent",a,"--background"}, payload)`.
  - **What `hook` keeps:** `run`, `status`, and 5.3's `generate` and 5.4's `install|check|uninstall`.
- [x] **Step 1: Record the baseline before removing anything.**
  - Write `plugin/hook_bench_test.go` (runs only with `CLUED_BENCH_HOOKS=1`). For a `PreToolUse` `Edit` payload and a `SessionStart` payload, it times 20 runs each of:
    - **old:** `$CLUED_BENCH_OLD_BIN hook write-guard` and `hook peer-guard` started together, wall time of the slower; and `status-review` with `prime` the same way;
    - **new:** `hook run --agent claude-code`.
  - It reports medians.
  - Build the old binary from `main` into the scratchpad (`git -C .. worktree add <tmp> main && cd <tmp>/mind-palace && go build -o <tmp>/mp-old ./cmd/mind-palace`), and record its medians now in this section's notes.
- [x] **Step 2: Move the existing tests to `hook run`.**
  - Every test in `cli/hook_test.go`, `hook_peer_guard_test.go`, `hook_prime_session_test.go` and `hook_relay_test.go` now runs `hook run --agent claude-code` (or `--background` for relay cases) with the same stdin.
  - Expected stdout is the same, or the merged equivalent where two hooks now answer one event (for example SessionStart: status review's context, a blank line, then prime's).
  - Add `TestHookRunCodex`: an `apply_patch` creating a plan through `hook run --agent codex` prints a deny in Codex's shape; a SessionStart prints prime's context.
- [x] **Step 3: Run them and see them fail.**
  `go test ./cli/ -run Hook`
- [x] **Step 4: Implement `hook_listeners.go` and `hook_run.go`.**
  - Move the bodies of the old `RunE`s into listener functions.
  - Delete `hookWriteGuardCmd`, `hookStopGuardCmd`, `hookStatusReviewCmd`, `hookRelayCmd`, `hookPrimeCmd`, `hookPeerGuardCmd`, `noCaptureSkips` and `skipInEngineRuns`; `SkipNoCapture` replaces the last two.
  - Rename `relay.log` to `hook.log` in code and in docs (`grep -rn relay.log`).
- [x] **Step 5: Run them and see them pass.**
  `go test -race ./cli/ ./hookguard/ ./agenthook/...`
- [x] **Step 6: Measure.**
  - Run the benchmark with `CLUED_BENCH_OLD_BIN` set. Record both medians in this section's notes.
  - If `hook run`'s median for an event exceeds the old one by more than 10 ms, add `Parallel bool` to `Listener` for listeners that return no context (stop-guard). If `PreToolUse` is still slower, stop and bring the numbers to Robbie before going on: the design leaves no further fallback for two context-adding guards.
  - **Medians (2026-12-22, 20 runs, repeated 3 times; old binary built from main at `ecaf38d`):**
    - PreToolUse `Edit`: old process pair about 40.6 ms, `hook run` about 42 ms (+0.7 to +2.2 ms, inside the 10 ms threshold).
    - SessionStart: old pair about 1.085 s, `hook run` about 1.10 s (+18 to +27 ms; status-review now runs before prime instead of beside it). Both return context, so `Parallel` does not apply. Ruling by the controller: accept (about 2%); Robbie accepted the numbers on 2026-12-23.
- [x] **Step 7: Commit** `cli: hook run with the listener registry; old hook subcommands removed`.

### 5.2: The `event-relay` wrapper, SessionStart delivery, and the background benchmark

**Depends on:** 5.1

**Files:**
- Modify: `hooks/event-relay`, `hooks/session-start`
- Modify (tests): `mind-palace/plugin/event_relay_test.go`, `mind-palace/plugin/session_start_test.go`, `mind-palace/plugin/hook_bench_test.go`

**Interfaces:**
- **Consumes:** 5.1's `hook run --agent claude-code --background`.
- **Produces:**
  - `hooks/event-relay`:
    - keeps the `CLUED_NO_CAPTURE` exit and the `CLUED_MEMORY=off` stamping;
    - pipes the body to `"$PLUGIN_ROOT/scripts/clued" hook run --agent claude-code --background`;
    - if that exits non-zero or the shim cannot run (no binary yet), appends the body to the WAL (as today) and exits 0.
  - `run_memory`, `post_event` and the `hook relay` branch go.
  - `hooks/session-start`:
    - remote mode pipes the payload to `hook run --agent claude-code --background` (detached, as today) instead of `hook relay`;
    - local mode pipes it the same way after `daemon_ok` succeeds, or after the existing wait bound expires (the capture listener's WAL fallback then keeps it).
- [x] **Step 1: Write failing plugin tests.**
  - `TestEventRelayWrapperPostsThroughHookRun`, in local mode with a socket daemon from `socktest`: the event reaches the daemon with `clued_agent: "claude-code"`.
  - `TestEventRelayWrapperFallsBackToWALWithoutBinary`: shim locate fails, so the WAL holds the body.
  - `TestSessionStartStoredOnceLocal`: two cases, daemon already up and daemon started by the hook. Exactly one `SessionStart` reaches the daemon.
  - `TestSessionStartStoredOnceRemote`: against the in-test clued server.
- [x] **Step 2: Run them and see them fail.**
  `go test ./plugin/ -run 'EventRelay|SessionStart'`
- [x] **Step 3: Edit the two scripts.**
- [x] **Step 4: Run them and see them pass.**
  `go test ./plugin/`
- [x] **Step 5: Benchmark the background path.**
  - Add the background case to `hook_bench_test.go`: today's `event-relay` from `main` against the wrapper, on a `PostToolUse` payload, 20 runs, medians.
  - Record both numbers in this section's notes.
  - If the wrapper's median exceeds today's by more than 50 ms: in local mode the wrapper keeps the curl post to the daemon and calls `hook run --background` only for `SessionEnd` and `PreCompact` (the memory engine) and for events where `hook generate --list-background local` names a listener other than `capture`. Write a test for that branch.
  - **Medians (2026-12-22, PostToolUse, 20 runs, three repeats; baseline is local `main` at 708b701, whose `event-relay` is still the curl version):** old 182.0, 179.4, 181.2 ms; wrapper 182.6, 165.7, 169.7 ms. The wrapper is never more than about 1 ms slower, so the 50 ms fallback was not needed.
- [x] **Step 6: Commit** `hooks: event-relay wraps hook run --background; SessionStart captured in both modes`.

### 5.3: Generated `hooks/hooks.json`

**Depends on:** 5.1

**Files:**
- Create: `mind-palace/agenthook/register/claude.go`, `mind-palace/agenthook/register/claude_test.go`
- Modify:
  - `mind-palace/cli/hook_run.go` (`hook generate`)
  - `hooks/hooks.json`
  - `mind-palace/plugin/hooks_json_test.go`, `hooks_layout_test.go`, `register_hooks_test.go`, `uninstall_test.go`
- Test: `mind-palace/cli/hook_generate_test.go`

**Interfaces:**
- **Produces:**
  - `type StaticEntry struct{ Event, Matcher, Command string; Async bool; Timeout int }`
  - `func register.ClaudeHooksJSON(reg *agenthook.Registry, ad agenthook.Adapter, statics []StaticEntry) ([]byte, error)`. The output:
    - is two-space-indented JSON ending in a newline, with events in `ad.NativeEvents()` order;
    - per event: the statics first; then one sync entry when any sync listener applies, with a matcher that is the union of the listeners' `ToolNames` and native names, in declaration order, `|`-joined, omitted when a listener has no tool filter, and with `timeout` = ceil(sum of the listeners' `Timeout` seconds) + 2; then one `{"async": true}` `event-relay` entry, except on `SessionStart`.
  - `mind-palace hook generate --agent claude-code [--out file]` prints it.
  - `//go:generate go run ../cmd/mind-palace hook generate --agent claude-code --out ../../hooks/hooks.json` in `cli/hook_run.go`.
  - Statics: `SessionStart` `check-setup` (sync), and `SessionStart` `session-start` (async).
- [x] **Step 1: Write failing tests.**
  - `TestHooksJSONIsGenerated` compares `hook generate` with the checked-in `../../hooks/hooks.json`. Its failure message says to run `go generate ./cli`.
  - `TestClaudeMatcherIsUnionOfToolKinds`: `PreToolUse`'s matcher is `Write|Edit|MultiEdit|NotebookEdit|Bash|EnterPlanMode|ExitPlanMode`.
  - Update `hooks_json_test.go`'s four tests to expect `hook run --agent claude-code` where they expected the old subcommands. Keep their intent: write-guard blocking on PreToolUse, stop-guard synchronous on Stop, status review on SessionStart and prompts.
  - `hooks_layout_test.go`'s `TestNoDuplicateRegistration` and `TestHooksJSONRunsPeerGuardOnceBeforeFileEdits` assert one sync entry per event.
  - In `register_hooks_test.go` and `uninstall_test.go`, the settings mirror and its removal recognise the `hook run` command. The jq pattern in `register-hooks` already matches `/(bin|scripts)/clued"? (hook |…)`.
- [x] **Step 2: Run them and see them fail.**
  `go test ./cli/ ./plugin/ -run 'HooksJSON|Generate|Layout|Duplicate|RegisterHooks|Uninstall'`
- [x] **Step 3: Implement and generate.**
  Implement, then run `go generate ./cli`, and read the `hooks/hooks.json` diff: only the four synchronous commands change and `timeout`s appear.
- [x] **Step 4: Run them and see them pass.**
  `go test ./cli/ ./plugin/`
- [x] **Step 5: Commit** `hooks: hooks.json generated from the listener registry`.

### 5.4: Codex install, check and uninstall (`hooks.json`)

**Depends on:** 5.3

**Gate:** 0033 step 1.2 confirmed what Codex's trust hash covers. If it has not, build this section and mark it blocked before merging.

**Files:**
- Create: `mind-palace/agenthook/register/codex.go`, `mind-palace/agenthook/register/safewrite.go`
- Modify: `mind-palace/cli/hook_run.go`, `hooks/register-hooks`, `hooks/uninstall`
- Test: `mind-palace/agenthook/register/codex_test.go`, `mind-palace/plugin/register_hooks_test.go`

**Interfaces:**
- **Produces:**
  - `type CodexOptions struct{ HooksFile, ConfigToml, RecordFile, Launcher string }`.
    - Defaults: `$CODEX_HOME` or `~/.codex` for the first two; `<clued config dir>/codex-hooks.json` for the record; `<data>/bin/clued-hook` for the launcher.
  - `type CheckState string`: `ok`, `missing`, `outdated`, `untrusted`, `modified`, `foreign`.
  - `type CheckResult struct{ Event string; State CheckState; Reason, Next string }`
  - `func CodexInstall(reg *agenthook.Registry, opts CodexOptions) error`
  - `func CodexCheck(reg *agenthook.Registry, opts CodexOptions) ([]CheckResult, error)`
  - `func CodexUninstall(opts CodexOptions) error`
  - `const CodexEntryTimeout = 10`
  - The entry command is `shellQuote(Launcher) + " hook run --agent codex"`.
  - `SessionStart`'s entry carries `"additionalContextLimit": codex.ContextLimit`.
  - `func WriteFileSafely(path string, data []byte) error`: mode kept, symlink written through, temp file plus rename in the target's directory, the original untouched on any error.
  - The record (JSON, 0600) lists, per entry it wrote: `event`, group index, handler index, `DefinitionHash` and the state key.
  - CLI: `mind-palace hook install|check|uninstall --agent codex`.
  - `register-hooks --codex` runs `"$CLUED" hook install --agent codex` and prints that the hooks were registered as trusted.
  - `hooks/uninstall` runs `hook uninstall --agent codex` when the record exists.
- [x] **Step 1: Write failing tests,** each in a temp `CODEX_HOME`.
  - **Idempotence and ownership:**
    - `TestCodexInstallIdempotent`: the second run gives byte-identical files.
    - `TestCodexInstallKeepsUserEntriesFirst`: a user `PreToolUse` entry stays first, and clued's group follows.
    - `TestCodexReportsForeignAndModified`: a clued-launcher entry not in the record is `foreign`; a recorded entry whose command was edited is `modified`.
  - **Safe writes:**
    - `TestCodexWritesThroughSymlink`.
    - `TestCodexLeavesOriginalOnFailure`: the directory is made read-only, and the file is unchanged with an error naming it.
  - **Stable commands (Review Focus 3):** `TestCodexCommandsStableAcrossPluginRoots`. Two installs with different plugin roots write the same commands. A launcher path containing a space and a `'` runs (`sh -c` of the command executes a stub launcher), and gives the same hash twice.
  - **The timeout (Review Focus 2):** `TestCodexEntryTimeoutCoversDeadlines` asserts that for each Codex event the sum of its sync listeners' `Timeout`s from `cli`'s real registry is at most `CodexEntryTimeout - 1` s. It lives in `cli`, since it needs `hookRegistry()`.
  - **Uninstall:** `TestCodexUninstallRemovesOnlyOurs`.
- [x] **Step 2: Run them and see them fail.**
  `go test ./agenthook/register/ ./cli/ -run Codex`
- [x] **Step 3: Implement.**
  Do not write the trust table yet; 5.5 adds it. `check` reports `untrusted` for every entry until then.
- [x] **Step 4: Run them and see them pass.**
  `go test ./agenthook/register/ ./cli/ ./plugin/`
- [x] **Step 5: Commit** `register: Codex hooks install, check and uninstall in Go`.

### 5.5: Codex's trust table in `config.toml`, and where the check is reported

**Depends on:** 5.4

**Files:**
- Create: `mind-palace/agenthook/register/trust.go`
- Modify:
  - `mind-palace/go.mod` (`github.com/BurntSushi/toml`)
  - `hooks/check-setup`
  - `mind-palace/collect/ctxsource/` (the `CLUED` section source)
  - `skills/clued-setup/SKILL.md`
- Test: `mind-palace/agenthook/register/trust_test.go`

**Interfaces:**
- **Produces:**
  - `func setTrust(toml []byte, entries []TrustEntry) ([]byte, error)` and `func removeTrust(toml []byte, keys []string) ([]byte, error)`, with `type TrustEntry struct{ Key, Hash string }`.
    - The key is `<abs hooks.json>:<codex.EventLabel(event)>:<group idx>:<handler idx>`.
    - Text-level edits: a table `[hooks.state."<key>"]` followed by `trusted_hash = "<hash>"`.
    - An existing table with that exact header is replaced in place, from its header to the next `[` header or EOF. A missing one is appended at EOF after one blank line.
    - Every other byte is left as it was.
    - The result must parse with `toml.Decode`, else an error.
    - An input that does not parse is returned unchanged, with `ErrTomlUnparsable`.
  - `CodexInstall` calls `setTrust`. `CodexUninstall` calls `removeTrust`.
  - `CodexCheck` reads the table back: a hash differing from `DefinitionHash` is `untrusted` with next step `/hooks`; an entry at a new position is `untrusted` with next step `register-hooks --codex`.
  - `check-setup` prints `hook check --agent codex`'s non-ok lines when Codex is installed (`command -v codex`).
  - The prime report's `CLUED` section adds `codex hooks: <state> (<next step>)`.
- [x] **Step 1: Write failing tests.**
  - `TestSetTrustKeepsRestByteIdentical`: the input has comments, other tables, a user `[hooks.state."/x:stop:0:0"]` and CRLF line endings. Every byte outside clued's tables is unchanged.
  - `TestSetTrustReplacesExistingTableInPlace`: the input already holds clued's key with another hash. The output holds the header exactly once, with the new hash, at the same place (Review Focus 5).
  - `TestSetTrustLeavesUnparsableUntouched`.
  - `TestMissingConfigTomlCreated`: holds only clued's tables, mode 0600.
  - `TestTrustRewrittenAfterPositionChange`: a user entry inserted before clued's group gives `untrusted`; a reinstall writes the new keys and removes the stale ones.
  - `TestUninstallRemovesTrustTables`.
  - `TestTrustHashesMatchVectors`.
- [x] **Step 2: Run them and see them fail.**
  `go test ./agenthook/register/ -run Trust`
- [x] **Step 3: Implement,** then add the dependency (`go get github.com/BurntSushi/toml@latest && go mod tidy`) and check licences: `go run github.com/google/go-licenses@latest check ./...` passes.
- [x] **Step 4: Run them and see them pass.**
  `go test ./agenthook/register/ ./collect/... ./plugin/ -run 'Trust|CheckSetup|Codex'`
- [x] **Step 5: Update `/clued-setup`'s Codex steps** to say the hooks are registered as trusted and how to review them (`/hooks` in Codex).
- [x] **Step 6: Commit** `register: write Codex's trust table for clued's own entries; report hook state`.

## Phase 6: Clued Cloud, documentation and the 0033 stories

### 6.1: Clued Cloud wraps its store with the decorator

**Depends on:** 6.2 (it pins the release that 6.2's pull request produces)

**Files:**
- Modify: `../clued-cloud/cloud/events.go:35`, `../clued-cloud/go.mod`
- Test: `../clued-cloud/cloud/events_test.go`

**Interfaces:**
- **Consumes:** `agentstore.Wrap`, `adapters.Default()`, from the clued release that ships this plan.
- [x] **Step 1: Read `../clued-cloud/CLAUDE.md`** and follow its branch, test and release rules for the steps below.
- [x] **Step 2: Write a failing test.** In `TestCloudStoreProjectsHookEvents`, an insert through the cloud's wrapped store stores `agent_event`.
- [x] **Step 3: Change the chain.**
  Make it `agentstore.Wrap(redact(capture(sessionevents(base))), adapters.Default())`, outermost as in `capturing()`.
  Bump the `mind-palace` pin to the release commit (`go get github.com/robbiebyrd/clued/mind-palace@<release tag>`).
- [x] **Step 4: Run the cloud's tests and see them pass.**
  Commit with sign-off.

### 6.2: Documentation, the manual checks, and plan 0033's stories

**Depends on:** 5.2, 5.5

**Files:**
- Modify:
  - `PROTOCOL.md` (section 2, hooks: `hook run`, the listener table, exit codes, `hook.log`; section 4, CLI: `hook generate|install|check|uninstall`; the removed subcommands)
  - `docs/agents.md` (Codex hooks: install, trust, check)
  - `README.md` ("Where the hooks are registered", and SessionStart now captured locally)
  - `mind-palace/README.md` (package map: `agenthook`)
  - `.claude/CLAUDE.md` (layout rows for `agenthook/`; Conventions: hooks the binary serves are listeners behind `hook run`, `hooks.json` is generated)
  - `docs/context-templates.md`, `docs/server.md`, `skills/plan-storage/SKILL.md`, `scripts/verify-prime.sh` (references to `hook write-guard` or `hook prime`)
- [x] **Step 1: Update every reference.**
  `grep -rn "hook write-guard\|hook peer-guard\|hook stop-guard\|hook status-review\|hook prime\|hook relay\|relay.log" --include=*.md --include=*.sh --include=*.json . | grep -v "docs/plans\|docs/stories\|docs/superpowers"` prints nothing afterwards.
- [x] **Step 2: Run the manual checks and record them in this section's notes.**
  - `scripts/verify-prime.sh` passed on 2026-12-23 against main at v1.2.49 (Claude Code 2.1.357): A plugin, B settings, C upgrade and D resume each ran the hook once, the model saw the report, one copy (recorded on 0252-cr2).
  - Live session (2026-12-23, plugin 1.2.49 installed, Claude Code 2.1.357, haiku, a scratch repository): the `Write` of `docs/plans/x.md` was denied with the guard's message naming `plan_create`, and the session on Clued Cloud holds one `SessionStart` among its 11 hook events, every one carrying `agent_event` (session 1aa10e1b; recorded on 0252-cr2).
  - Run `scripts/verify-prime.sh`: the prime report reaches the model once.
  - Run one real Claude Code session in this repository with the dev checkout. A `Write` to `docs/plans/x.md` is denied, and the session's `SessionStart` is stored once (`mind-palace session find`).
- [x] **Step 3: Update plan 0033's stories.**
  - Add a link to this plan to 0219-dul, 0222-7wb (capture half), 0227-zy3, 0230-5y5 and 0231-9nr, with `story_addPlanLink` (relation `included`).
  - Append a work-log line to each with `story_appendWorkLog`: "Carried out by plan 1 of design 0036-how (<this plan's id>)".
  - Do the same for 0220-52i, pointing at plan 2 when it exists.
- [x] **Step 4: Run the full suite** with and without MongoDB, then open the pull request.
  `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./... && MIND_PALACE_TEST_MONGODB_URI=mongodb://127.0.0.1:27017 go test -race ./...`

## Acceptance Criteria

- [x] `mind-palace hook run --agent claude-code` serves write-guard, peer-guard, stop-guard, status review and prime with today's outputs. `--background` captures in both modes.
- [x] `mind-palace hook run --agent codex` denies a patch that creates, deletes or moves a managed document or changes its front matter or H1. It allows a body edit whose context lines touch them, and adds prime's context on SessionStart.
- [x] The old `hook write-guard|peer-guard|stop-guard|status-review|prime|relay` subcommands are gone. `hook status` remains.
- [x] `hooks/hooks.json` is generated, and `go test ./cli` fails when it is stale.
- [x] `hook install --agent codex` registers trusted, matcher-less entries with a 10 s timeout, keeps the user's entries and `config.toml` bytes, and `check` and `uninstall` behave as designed.
- [x] Every stored hook event carries `clued_agent` (hook-run captures) and `agent_event`. Metadata-only capture stores no `agent_event.tool.command`.
- [x] Every hook schema carries `agent_event`, and the goldens, asyncapi and PROTOCOL.md agree.
- [x] Copied code carries its MIT notice, `LICENSE.agenthooks` and `UPSTREAM.md`, and NOTICE names it. `plugin/license_test.go` checks all of it.
- [x] Benchmarks recorded. No synchronous event is more than 10 ms slower than before, or Robbie accepted the numbers. Robbie accepted SessionStart's +18 to +27 ms (about 2%) on 2026-12-23; story 0264-a8r trims the prime report.
- [x] `SessionStart` is stored once per session in local and remote mode.
- [x] Clued Cloud's store projects hook events. (clued-cloud #56, v0.2.32, 2026-12-23: capabilities agentEvents 1; typed rows for events sent after the rollout.)
- [x] `go test -race ./...` passes with and without MongoDB, and gofmt and vet are clean.

Notes (2026-12-23): checked by the suites on main at v1.2.49 (#97; CI at a08ffee, 0d3117d and 821c298) and on Clued Cloud v0.2.32 (every stored hook event carries `agent_event`). `SessionStart` stored once is proven by the plugin tests in both modes (0247-omx); the live-session check is 0252-cr2's. The benchmark criterion waits on Robbie's acceptance of SessionStart's +18 to +27 ms (section 5.1 Step 6) or on story 0264-a8r, which trims the prime report.

## Self-Review

**Coverage:**

| Requirement (design 0036-how) | Delivered by |
|---|---|
| `os.Chdir` removed before listeners move in-process | 1.1 |
| Neutral event, response, `All` merge, ask lowered to deny on Codex, context-only carries no decision | 2.1, 2.2 Step 2, 2.3 Step 1 |
| Adapters copied with attribution; licence checks | 2.2, 2.3 |
| Conformance suite | 2.2 |
| Dispatcher: priority, budget, deadlines, panics, failed listener named, exit 0, 16 MiB, self-detach | 2.4 |
| Guards on file ops; Codex hunks by changed span; delete and move; argv rule | 2.3, 3.1, 3.2 |
| Listeners incl. remote-only warming; `CLUED_NO_CAPTURE` | 5.1 |
| Context budget per agent; prime trims with its existing cap | 2.1, 2.2 Step 1, 5.1 |
| Benchmarks (sync, background) with their fallbacks | 5.1 Step 6, 5.2 Step 5 |
| `event-relay` wrapper with WAL fallback; SessionStart in both modes | 5.2 |
| Old subcommands removed | 5.1, 6.2 |
| Generated `hooks.json` with staleness test | 5.3 |
| Codex install, check, uninstall; ownership; safe writes; trust table; check reported | 5.4, 5.5 |
| Projection, decorator outside redact, walkable types, clued's own records | 4.1, 4.2 |
| Event protocol `agent_event` (generated copies) | 4.2 |
| Clued Cloud wraps its store | 6.1 |
| Docs and 0033 stories | 6.2 |

**My calls** (not in the design):

- `hook.log` replaces `relay.log`.
- `BurntSushi/toml` for parse checks only, with text-level edits. This answers the design's open question.
- `agentstore` is a subpackage, because the decorator needs the adapters and `agenthook` must not import them.
- `CluedRecordNames` includes `ContextCollected` (snapshots).
- Listener timeouts and priorities are as in 5.1's table.
- A hunk that cannot be located is denied.
- The SessionStart status review and prime contexts are joined with a blank line.
- `WithoutContent` and `PurgeContent` drop `agent_event.tool.command` in this plan, not plan 2 as the design's table has it: metadata-only capture would otherwise store commands from the first release (Review Focus 1).
- Remote mode already warms today (`relayWarm`). The `context-warm` listener moves that code rather than adding warming. The design's "remote mode gets no warming" predates `relayWarm`.

**Placeholder scan:** No TBDs. Three values are verified in-plan before use:

- Claude Code's context cap (2.2 Step 1).
- The Codex extra-event payloads (fixtures marked assumed until 0208-8fw).
- The old-binary baseline (5.1 Step 1).

**Residual risk:**

- Whether a detached child survives Codex's 1 s `SessionEnd` timeout is still open (0209-tdt). Until verified, Codex capture of `SessionEnd`/`Interrupt` may be lost.
- Two context-adding guards running in sequence may make `PreToolUse` slower than today. 5.1 Step 6 stops for Robbie's decision rather than guessing.
- The Codex trust hash may change in a later Codex. `check` cannot see that: it compares the table with clued's own hash, so it catches drift and edits, not a disagreement with Codex's algorithm (final review I-3). The proof is Codex's `/hooks` showing clued's entries Active without a review (story 0250-xbu, criterion 3), to be repeated after a Codex upgrade.

## Next Steps

1. Plan 2 (the fill job, indexes, readers, v2 enrichers, typed remote rows), written next.
2. Story 0209-tdt: verify Codex hook discovery and detached children. Story 0208-8fw: record Codex's `Interrupt` and model-request payloads, then replace the assumed fixtures.
