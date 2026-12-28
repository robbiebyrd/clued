# Codex CLI fixtures

Real recordings from the OpenAI Codex CLI, for the Codex agent adapter (plan
0033-tlp, stories 0208-8fw and 0209-tdt). Nothing here is written by hand
except `environment/plugin-hook-env.txt` (transcribed from a hook's log, see
below) and `synthetic.txt`; `environment/mcp-tools-call.json` was redacted by
hand (section 6), and `golden/` is computed.

## Pinned version

**codex-cli 0.179.0** (`codex --version`), source tag `rust-v0.179.0` of
github.com/openai/codex. This README is the source of the pin: the recording
machine ran Codex's standalone install
(`~/.codex/packages/standalone/releases/0.179.0-x86_64-unknown-linux-musl`,
first on PATH); an npm global of the same version under mise's Node also
existed. `mise.toml` does not pin it: mise cannot pin an npm global cleanly,
and the standalone install updates itself (`codex update`, feature
`daemon_updates`). Re-record when moving the pin.

Model: `gpt-6-luna` with `model_reasoning_effort=low` (the cheapest model the
account listed). OS: Linux x86_64, `TZ` = UTC.

## Layout

| Path | What |
|---|---|
| `rollouts/<scenario>/` | The rollout file(s) Codex wrote under `$CODEX_HOME/sessions/YYYY/MM/DD/`, redacted, file names kept |
| `hooks/<scenario>/NN-<Event>.json` | Every hook payload Codex sent on stdin, in arrival order (pretty-printed by the redaction) |
| `environment/` | What a hook process and an MCP server process see (env, cwd, argv), the MCP `initialize` params, and one `tools/call` with its `_meta` (`mcp-tools-call.json`, see section 6) |
| `redact.sh` | The redaction that turned the raw recordings into these files |
| `synthetic.txt` | Invented rollout lines for what no recording showed when they were written, in the shape Codex's source gives them. Section 7 says which of them a recording shows by now; those stay, because a test of one rule reads them. The comment before a line names it and, for a new shape, the source file under `codex-rs/` |
| `golden/` | The neutral record (`session/agentline`) of every line of `rollouts/` and `synthetic.txt`, written by `go test ./session/agents/codex -run TestGoldenRecords -update` |

Scenarios `a` to `i` (2026-12-22, all in a scratch git repository, `/tmp/scratch/codex-scratch`):

| Scenario | Session id(s) | How it was made |
|---|---|---|
| `a-plain` | `01a29e97-953d-7812-9df1-ab437bcfe0f7` | `codex exec --json "Reply with the single word: pong"`; the rollout is the file as it was before `f-resume` appended to it (its first 95227 raw bytes, checked by sha256) |
| `b-shell` | `01a29e97-d3eb-7fe2-9e26-6f17e92bd2ae` | `codex exec -s workspace-write -c approval_policy="never"`, three shell commands (`ls`, `cat notes.txt`, `git status --short`) |
| `c-apply-patch` | `01a29e98-132d-7ca3-bbbf-b1104825bf28` | one `apply_patch`: update `calc.py`, add `hello.txt`, delete `notes.txt`, move `README.md` to `docs/README.md` (the model also ran two shell reads first) |
| `d-subagent` | parent `01a29e9a-2fda-7690-8e3c-979d499c38ee`, child `01a29e9a-399d-74a1-ac0c-986c28ea9345` | `codex exec --subagents`, "spawn exactly one subagent…" (`spawn_agent` + `wait_agent`) |
| `e-compact` | `01a29e9b-15d2-7462-84c3-3ec21e74dc41` | TUI in tmux: one prompt, `/compact`, one more prompt, `/quit` |
| `f-resume` | `01a29e97-953d-7812-9df1-ab437bcfe0f7` | `codex exec resume <a-plain id> "Reply with the single word: again"` (the whole file: a-plain plus the appended turn) |
| `g-fork` | fork `01a29e9a-ac38-7c41-9e06-cf02024ccf8a` of `b-shell` | `codex exec fork <b-shell id> "…forked"`; the directory also holds a copy of the parent (b-shell) rollout so the fork can be stitched |
| `h-interrupt` | `01a29e9c-6e69-7712-8fa0-48b574c922db` | TUI in tmux: the prompt runs `sleep 30`, Ctrl-C mid-turn, then `/quit` |
| `i-env-mcp` | `01a29e9d-6ac0-72e2-85bf-2d6696518673` | `codex exec` under `env -i` with a stdio MCP server registered; the model called its tool, which `exec` refused (approval needed), so this holds the `PermissionRequest` payload and an MCP `PreToolUse` |

For these, hooks were registered in `~/.codex/hooks.json` for all 14 events of
0.179.0 with one logging command each and the runs used
`--dangerously-bypass-hook-trust`, except the trust experiments, which used
the real `/hooks` review.

Scenarios `j` to `v` (2026-12-23) are rollouts only, each in a scratch
repository of its own (a few invented files, a 16x16 `pebble.png`, and a
`slow.sh` that prints `start` and, 8 s later, `end`). No hook was registered.

| Scenario | Session id(s) | How it was made |
|---|---|---|
| `j-reasoning` | `01a2a344-203e-7711-bc35-38c9093d68cd` | `codex exec`, a counting puzzle at effort `high` with `model_reasoning_summary=detailed` and `show_raw_agent_reasoning=true` |
| `k-image` | `01a2a344-c68c-7ce0-be7f-96b47cbc767d` | `codex exec -i pebble.png`; then a script calls `view_image` on the same file. The repository has an `AGENTS.md` |
| `l-api-error` | model `01a2a344-d6aa-7ae2-9446-75e67adbc40a`, network `01a2a347-8eae-7e31-8b05-1fe1351e5808` | `-m no-such-model`; a custom provider at a closed local port without retries |
| `m-running` | `01a2a346-c4e2-7f42-9518-ec683f1d6533` | `slow.sh` twice: a command that outlives its call (`write_stdin` waits for it), and a script that outlives its own (`wait`) |
| `n-mcp` | `01a2a347-44f2-7bb2-9f97-e9e0a0fa7932` | scripts call a small local stdio MCP server whose tools are approved: `add`, `picture` (text and image), `weigh` (`isError`) |
| `o-refused` | `01a2a349-412b-72c0-836a-3922f9d2a46c` | TUI in tmux: `! ls colours.txt`, then a command that wants to leave the sandbox, refused with Esc, then one more prompt |
| `p-policy` | script `01a2a347-acdd-7561-80fe-aa3aa643b019`, direct `01a2a348-ca75-7313-ba62-f797f7565c89` | `approval_policy=never`, a read-only sandbox and a rule that forbids `cat colours.txt`: commands and a patch the policy refuses, a patch that does not fit |
| `q-direct` | `01a2a348-130d-74a3-aa03-5c687df1f04f` | direct mode (below): commands (one fails, one runs on), a patch, `view_image`, `tool_search`, an MCP call |
| `r-web-search` | hosted `01a2a348-9d7c-77d1-8745-fa08e8736052`, script `01a2a348-f985-7eb1-a240-14a7f65388de` | the provider's own search; a script's search, page and find in page. Both only of `example.com` and `iana.org` |
| `s-revert` | `01a2a34a-6bdd-7f51-95fc-a58e67e735c2`, two files (the second has the rollout id `01a2a34a-d004-7671-92bd-3f0a6a886275`) | TUI in tmux: "Say one.", "Say two.", Esc Esc Enter to take the second turn back, "Say three." |
| `t-legacy` | script `01a2a34b-9b90-7840-bae2-56d44ccc6fd2`, direct `01a2a34c-1cc9-7043-951a-dfff9240f9fd` | `codex app-server` over stdio, `thread/start` with `historyMode: "legacy"`: commands, a patch, MCP calls, a picture, a web page, reasoning |
| `u-declined` | direct `01a2a34e-10bc-7372-aa57-a47e909cb2b9`, script `01a2a34e-4723-7fb0-9e7f-9ef922bad7b9` | `codex app-server`: the client declines a command, a patch and an MCP call, answers a dynamic tool (`stock`) and, in the first, a question |
| `v-script-tools` | `01a2a34e-9700-78c2-a3e6-c3a5bab60703` | `codex exec`: a script that throws, the model's `clock.sleep`, `wait` with `terminate`, and a command still running when the session ends |

Direct mode, in which the model calls `exec_command` and `apply_patch`
itself, is not a setting: `gpt-6-luna` has `tool_mode: "code_mode_only"` in
the model catalog. The runs used `-c model_catalog_json=<file>` with a copy
of its entry that says `"direct"`, and for the hosted search also
`"use_responses_lite": false`. `codex exec` and the TUI write only the
paginated history; the legacy one takes the app server.

## How the fixtures were made

1. Back up `~/.codex/config.toml`; write `~/.codex/hooks.json` with one group
   per event, handler `<logger> <EventName>`; the logger tees stdin to
   `<log>/<timestamp>-<Event>.json` and prints nothing.
2. Run each scenario (`codex exec … </dev/null`: stdin must be closed or
   `exec` waits for it), or drive the TUI through tmux (`send-keys`,
   `capture-pane`) for compaction and interrupt.
3. Copy the rollout(s) and the hook payloads, numbered by arrival.
4. `REDACT_SCRATCH=<scratch folder> ./redact.sh <raw dir> <this dir>`.
5. Check: `grep -rIl -e "$HOME" -e "$USER" -e "$(hostname)" .` and greps for
   e-mail shapes, `eyJ`, `sk-`, the account ids and `gAAAAA` find nothing
   outside `redact.sh` and this list, but for two that are no secret: the
   namespace `com.robbiebyrd.clued` in `golden/`, and `sk-` in the word
   `task-…` of Codex's own texts.
6. Remove `hooks.json`, restore `config.toml` byte for byte (sha256 checked).

For `j` to `v` nothing in `~/.codex` was edited: every setting was a `-c`
option or an environment variable. A short `model_instructions_file` took the
place of the long instructions; skills, apps, plugins, memories, goals and
hooks were off (`--disable`), `history.persistence=none`, and
`CODEX_SQLITE_HOME` was a scratch folder. Search results of other sites were
not kept: a recording that had some was made again.

Redaction keeps session, thread, turn, call and request ids and every
timestamp. It replaces the scratch path with `/tmp/scratch`, `$HOME` with
`/home/user`, the user name with `user`, the host name with `host`,
`creator_user_id` with `user-REDACTED`, every `*account_id` with the zero
UUID, and `encrypted_content` values and Fernet blobs (`gAAAAA…`, such as the
encrypted `spawn_agent` message) with `"<redacted:encrypted>"`. Rollout lines
are re-serialized compactly in key order, which reproduces Codex's own
serialization byte for byte (checked on all 322 raw lines of `a` to `i` and
the 690 of `j` to `v`), so only redacted values change length. Because paths
got shorter, `history_base.end_byte_offset` of `g-fork` and `s-revert` is
recomputed against the redacted parent;
the original is kept as `end_byte_offset_unredacted` (that key is the
script's, not Codex's).

## Findings (codex-cli 0.179.0)

"Observed" means seen on this machine with 0.179.0. "From source" cites
`codex-rs/` at tag `rust-v0.179.0`.

### Hook events

Fourteen events (from source, `hooks/src/lib.rs` `HOOK_EVENT_NAMES`):
`PreModelRequest`, `PostModelRequest`, `PreToolUse`, `PermissionRequest`,
`PostToolUse`, `PreCompact`, `PostCompact`, `SessionStart`, `SessionEnd`,
`UserPromptSubmit`, `SubagentStart`, `SubagentStop`, `Stop`, `Interrupt`.
Every one of them fired in some scenario here (observed). Matchers are
honoured only for `PreToolUse`, `PermissionRequest`, `PostToolUse`,
`PreCompact`, `PostCompact`, `SessionStart`, `SessionEnd`, `SubagentStart`,
`SubagentStop` (from source, `HOOK_EVENT_NAMES_WITH_MATCHERS`); a matcher on
another event is ignored and does not change the trust hash (observed).

Payload facts (observed, see `hooks/`):

- Common fields: `session_id`, `transcript_path` (the rollout's absolute
  path), `cwd`, `hook_event_name`, `model`; most also `turn_id` and
  `permission_mode` (`default`, or `bypassPermissions` when approvals are
  `never`).
- `SessionStart.source`: `startup`, `resume` (f), `fork` (g), `compact` (e:
  a second `SessionStart` right after `PostCompact`). `SessionEnd.reason` was
  `other` in every case (exec end, TUI `/quit`).
- `PreModelRequest`/`PostModelRequest`: `kind` (`sampling`,
  `foreground_compaction`), `request_id`, `attempt_number`, `session_id`,
  `thread_id`, `turn_id`, `cwd`, `transcript_path`, `model`, and in a
  subagent `agent_id`/`agent_type`; Post adds `status` (`completed`),
  `error`, `token_usage` (input, cached input, cache write, output, reasoning
  output, total) and `response_id`. No `permission_mode`. One pair per model
  request, including the compaction request.
- `Interrupt`: `session_id`, `turn_id`, `transcript_path`, `cwd`, `model`,
  `permission_mode`; nothing about what was interrupted. After the interrupt
  neither `PostToolUse` (for the cut-off `sleep 30`) nor `Stop` fired.
- `Stop`: `stop_hook_active`, `last_assistant_message`.
- `PreCompact`/`PostCompact`: `trigger` (`manual`), no `permission_mode`.
- Subagents: `SubagentStart` has `agent_id` (the child thread id) and
  `agent_type` (`default`) with the child's `transcript_path`;
  `SubagentStop` has the parent's `transcript_path` plus
  `agent_transcript_path` (the child's rollout), `agent_id`, `agent_type`,
  `last_assistant_message`. Hooks fired inside the child carry
  `session_id` = the root (parent) session, `agent_id`/`agent_type`, and the
  child's `transcript_path`.
- Tool names and `tool_input` (PreToolUse/PostToolUse; PostToolUse adds
  `tool_response`, a string):
  - shell: `tool_name` `"Bash"`, `tool_input` `{"command": "<shell string>"}`;
    `tool_response` is the command's output.
  - patch: `tool_name` `"apply_patch"`, `tool_input`
    `{"command": "*** Begin Patch\n…*** End Patch"}`, plus top-level
    `tool_target_is_remote: false`; `tool_response` is
    `"Exit code: 0\nWall time: …\nOutput:\nSuccess. Updated the following files:\nA hello.txt\nM calc.py\nM docs/README.md\nD notes.txt\n"`.
  - MCP: `mcp__<server>__<tool>`, `tool_input` = the arguments object.
  - multi-agent tools: `collaborationspawn_agent`, `collaborationwait_agent`
    (namespace and name run together), `tool_input` = the call arguments
    (`task_name`, `fork_turns`, encrypted `message`; `timeout_ms`).
  - `tool_use_id`: `exec-<uuid>` for tools called from the model's code-mode
    `exec` script (shell, patch, MCP), `call_…` for direct function calls
    (`spawn_agent`, `wait_agent`). The `exec-<uuid>` id equals the `id` of
    the matching `item_completed` item (`CommandExecution`, `FileChange`,
    `McpToolCall`) in the rollout.
  - `exec` itself has no event, and no payload holds the script: the only
    place of its text is `payload.input` of the `custom_tool_call`, in the
    rollout of a subagent too. `session/redact` relies on that.
- `PermissionRequest` (i): `tool_name`, `tool_input`, no `tool_use_id`.

### 1. Trust hash

Observed: one `SessionStart` (matcher `startup`, `timeout: 5`) and one
`UserPromptSubmit` handler in `~/.codex/hooks.json`, trusted one by one in
the TUI `/hooks` review. `config.toml` then held:

```toml
[hooks.state."/home/user/.codex/hooks.json:session_start:0:0"]
trusted_hash = "sha256:958919bb…"
[hooks.state."/home/user/.codex/hooks.json:user_prompt_submit:0:0"]
trusted_hash = "sha256:a64468c2…"
```

Each edit below was made alone against the trusted file, then the TUI was
restarted (no model call) and its startup notice and `/hooks` table read:

| Edit | Result |
|---|---|
| (i) command string (`… SessionStart` → `… SessionStart extra`) | "1 hook is new or changed", SessionStart Active 0, Review 1: skipped until re-review |
| (ii) timeout 5 → 6 | same: needs re-review |
| (iii) matcher `startup` → `startup\|resume` | same: needs re-review |
| (iv) content of the script the command runs (command unchanged) | still trusted, Active 1 |
| insert a new group before the trusted one (reorder) | "2 hooks are new or changed": the moved hook (now index 1) and the new one both need review |
| reformat the JSON, add the default `timeout: 600` explicitly, add a matcher to `UserPromptSubmit` (no matcher support) | still trusted |
| revert to the trusted text | trusted again, no new review |

Runtime check (observed, one `codex exec` without the bypass): with (i) and
(iv) applied, the trusted `UserPromptSubmit` ran the changed script and the
modified `SessionStart` did not run. `exec` printed no warning about the
skipped hook.

What the hash covers (from source, and recomputed to match both observed
values): `hooks/src/engine/discovery.rs` `hook_hash` (line 1108) serializes
`{"event_name": <snake label>, "matcher": <matcher, omitted when absent or
ignored for the event>, "hooks": [<normalized handler>]}` and
`config/src/fingerprint.rs` `version_for_toml` (line 56) takes SHA-256 of
its JSON with keys sorted and no whitespace. The normalized command handler
is `{"type":"command","command":<string as written, before ${VAR} expansion>,"timeout":<seconds; default 600, SessionEnd/Interrupt default 1 clamped to 1..3>,"async":<bool>}`
plus `statusMessage`, `onFailure`, `includeWorkspaceRoots` and
`additionalContextLimit` when set (`commandWindows` is dropped):

```python
import hashlib, json
def hook_hash(event_label, matcher, handler):
    g = {"event_name": event_label, "hooks": [handler]}
    if matcher is not None:
        g["matcher"] = matcher
    return "sha256:" + hashlib.sha256(json.dumps(g, sort_keys=True, separators=(",", ":")).encode()).hexdigest()
hook_hash("session_start", "startup", {"type": "command", "command": "<abs>/probe.sh SessionStart", "timeout": 5, "async": False})
```

So the hash covers event, matcher, command string, timeout, async, status
message, failure policy, workspace-roots flag and context limit; it does not
cover the script the command points at, the JSON formatting or the file's
location. The state key is
`<absolute hooks.json path>:<event snake label>:<group index>:<handler index>`
(`hooks/src/lib.rs` `hook_key`, line 126), so reordering or inserting groups
or handlers invalidates trust by moving keys.

Hooks in a plugin differ (observed with a throwaway plugin, see Plugin
packaging): the key is `<plugin>@<marketplace>:<hooks file relative path>:<event>:<g>:<h>`
(for example `cluedprobe@cluedprobe-market:hooks/hooks.json:session_start:0:0`),
`trusted_hash` is the same declaration hash (computed on the unexpanded
`${CLAUDE_PLUGIN_ROOT}/…` command), and a second value
`trusted_content_hash` is a SHA-256 fingerprint of every file of the
installed plugin folder (`hooks/src/engine/plugin_fingerprint.rs`: relative
names, sizes and bytes, skipping `__pycache__`, `.venv`, `*.pyc`,
`*.egg-info`; also recomputed to match). Reinstalling identical content kept
trust; appending a comment to a non-hook file of the installed plugin made
the startup notice report "2 hooks are new or changed", and a `codex exec`
then ran neither plugin hook. Moving or replacing a plugin folder therefore
matters for plugin hooks (any content change), but not for hooks in
`~/.codex/hooks.json`, unless the move changes a command string that names
the folder.

### 2. Rollout facts

Observed:

- Location and name: `$CODEX_HOME/sessions/YYYY/MM/DD/rollout-YYYY-MM-DDTHH-MM-SS-<thread id>.jsonl`;
  thread ids are UUIDv7 (`01a29e97-…`). The machine ran in UTC, so whether
  the name uses local time is not established here.
- Every line: `{"timestamp", "ordinal", "type", "payload"}` (`response_item`
  lines add `metadata`). `ordinal` is a per-thread sequence number that
  continues across resume; a fork file starts at the parent's cut-off.
- Top-level `type`s seen: `session_meta`, `event_msg`, `response_item`,
  `turn_context`, `world_state`, `token_usage_record`, `compacted`,
  `inter_agent_communication_metadata`.
- `event_msg` `payload.type`s: `task_started`, `task_complete`,
  `turn_aborted` (`reason: "interrupted"`), `token_count` (with
  `rate_limits`), `thread_settings_applied`, `item_completed`. Items in
  `item_completed`: `UserMessage`, `AgentMessage`, `CommandExecution`
  (`command` argv `["/bin/bash","-lc",…]`, `cwd` as a `file://` URI,
  `parsed_cmd`, `aggregated_output`, `exit_code`, `duration`), `FileChange`
  (`changes` keyed by absolute path: `add` with `content`, `delete` with
  `content`, `update` with `unified_diff` and `move_path`), `McpToolCall`,
  `CollabAgentToolCall`, `SubAgentActivity` (`agent_thread_id`,
  `agent_path`), `ContextCompaction`.
- `response_item` `payload.type`s: `message` (roles developer, user,
  assistant), `additional_tools`, `configuration_update`, `custom_tool_call`
  / `custom_tool_call_output`, `function_call` / `function_call_output`,
  `agent_message`. No `reasoning` item in `a` to `i`, at effort low; no `local_shell_call`.
- Tools run in code mode: shell and patch calls appear in `response_item` as
  a `custom_tool_call` named `exec` whose `input` is JavaScript
  (`await tools.exec_command({cmd:"ls"})`, `await tools.apply_patch(patch)`).
  The structured record of what ran is the `item_completed`
  `CommandExecution` / `FileChange` / `McpToolCall` event, not the response
  item. Multi-agent tools are plain `function_call`s
  (`namespace: "collaboration"`, `name: "spawn_agent"`).
- `session_meta` carries `session_id` (root session) and `id` (this thread),
  `cwd`, `originator` (`codex_exec`, `codex-tui`), `cli_version`, `source`
  (`exec`, `cli`, or `{"subagent":{"thread_spawn":{…}}}`), `thread_source`
  (`user`, `subagent`), `history_mode: "paginated"`, `base_instructions`,
  `creator_user_id`, `creator_account_id`, and for forks `forked_from_id`,
  `forked_from_ordinal_exclusive`, `history_base`.
- Subagents: each child has its own rollout file in the same day folder. Its
  path reaches hooks as `SubagentStart.transcript_path` and
  `SubagentStop.agent_transcript_path`; the parent rollout links the child
  only through `SubAgentActivity.agent_thread_id` and the
  `CollabAgentToolCall`. With `fork_turns: "all"` the child file is a full
  copy: ordinal 0 is the child's `session_meta` (`id` child, `session_id`
  parent, `forked_from_id` parent), ordinal 1 is the parent's `session_meta`,
  then the parent's history up to the spawn, closed by a synthetic
  `turn_aborted` (`interrupted`) for the parent's turn, then the child's own
  turn. State DB: `thread_spawn_edges(parent, child, status)`.
- Resume (`exec resume`) appends to the same file: the first 95227 bytes
  were unchanged (sha256), no new `session_meta`, ordinals continue.
- Compaction (`/compact`) appends to the same file: a `compacted` record
  (`replacement_history`, `retained_context`, `window_number`,
  `window_id`/`previous_window_id`/`first_window_id`,
  `compaction_response_id`, `resume_metadata`; `encrypted_content` inside
  the history), then a fresh `world_state` and `turn_context`. Nothing is
  rewritten.
- Fork writes a new file with a new id and does not copy the parent
  ("paginated thread history"). The fork's first line is its `session_meta`
  at `ordinal` 34 with `history_base: {"thread_id": <parent>,
  "end_ordinal_exclusive": 34, "end_byte_offset": <bytes of the parent
  file>}`; the parent file is untouched. A reader must stitch the parent's
  first `end_byte_offset` bytes (ordinals `< end_ordinal_exclusive`) in
  front of the fork file.
- `codex migrate-rollouts --verbose` (report only) called all 12 new
  rollouts "already paginated": 0.179.0 writes paginated history directly;
  the command migrates older rollouts.

### 3. Resume facts

Observed with the a-plain session (an `exec` session) and the e-compact
session (a TUI session):

- Rollout moved away: `codex resume <id>` fails with
  `thread/resume failed: no rollout found for thread id <id>`; the TUI picker
  (`codex resume --all`) no longer lists the session. The `threads` row stays
  in the state DB.
- Put back byte-identical at the same path (a fresh `cp`: new inode and
  mtime): `codex resume <id>` opens it with its history, and the picker
  lists it again. Nothing in the DB has to change.
- The picker lists only interactive sessions (source `cli`); `exec`
  sessions never appear there but resume by id.
- State DB `$CODEX_HOME/state_5.sqlite` (read with Python's `sqlite3`,
  read-only), table `threads`: `id`, `rollout_path` (absolute),
  `created_at[_ms]`, `updated_at[_ms]`, `source`, `cwd`, `title`, `preview`,
  `first_user_message`, `history_mode` (`paginated`), `archived`,
  `agent_path`, `agent_nickname`, `thread_source`, `creator_user_id`,
  `creator_account_id`, `attached_thread_parent_id`, among others; also
  `thread_spawn_edges`, `rollout_migration_state`,
  `rollout_migration_skipped_rollouts`. Not tested: restoring a rollout at a
  path other than `rollout_path`.

### 4. Environment facts

Observed (`environment/`; runs under `env -i HOME PATH USER SHELL LANG` so
nothing leaked in from the parent):

- User hooks (`~/.codex/hooks.json`): run as `$SHELL -lc '<command>'` (a
  login shell; from source `hooks/src/engine/command_runner.rs`
  `build_command`, line 456) in the session cwd, in a new session and
  process group. Env = the parent env (Codex's shell snapshot) and nothing
  Codex-specific: no `CODEX_HOME`, no `CODEX_*`, no `CLAUDE_PLUGIN_*` or
  `PLUGIN_*`, no session id. Codex prepends two entries to `PATH`:
  `$CODEX_HOME/tmp/arg0-linux/codex-arg0…` and the release's `codex-path`.
- Plugin hooks additionally get `PLUGIN_ROOT` and `CLAUDE_PLUGIN_ROOT` (the
  installed plugin folder, `$CODEX_HOME/plugins/cache/<marketplace>/<plugin>/<version>`),
  `PLUGIN_DATA` and `CLAUDE_PLUGIN_DATA`
  (`$CODEX_HOME/plugins/data/agent-plugins/<sha256>`), set in the process
  env and expanded in the command string (`${PLUGIN_ROOT}` and
  `${CLAUDE_PLUGIN_ROOT}` both work; the TUI shows the expanded command).
  cwd is still the session cwd.
- MCP servers from `config.toml`: env is an allow-list (`HOME`, `LOGNAME`,
  `PATH`, `SHELL`, `USER`, `LANG`, `LC_ALL`, `TERM`, `TMPDIR`, `TZ`; from
  source `rmcp-client/src/utils.rs` line 163) plus the server's configured
  `env`; cwd = the session cwd when none is configured. Started at session
  start. `initialize.clientInfo` =
  `{"name":"codex-mcp-client","title":"Codex","version":"0.179.0"}`.
- Plugin MCP servers (Agent Plugins `mcp.json`): the same allow-list plus
  `PLUGIN_ROOT` and `PLUGIN_DATA` (not `CLAUDE_PLUGIN_*`); cwd = the plugin
  root.
- Tool names for shell and patch: `Bash` and `apply_patch` (see Hook
  events).

### 5. Detached child after SessionEnd / Interrupt

Observed: a second handler on `Interrupt` and on `SessionEnd` started two
children and then slept 3 s. Codex killed the hook at the 1 s timeout (TUI:
"Hook failed — hook timed out after 1s"; the hook never logged the end of
its sleep). The child started with `( sleep 5; … ) &` died with it. The child
started with `setsid nohup … </dev/null >/dev/null 2>&1 &` wrote its marker
5 s later, for both events. From source: hooks are spawned with
`ProcessMode::NewSession` and the process group is killed on timeout
(`command_runner.rs` lines 522 and 408); `SessionEnd`/`Interrupt` default to
1 s and clamp at 3 s (`hooks/src/events/session_end.rs`). A hook that must
outlive the timeout has to leave the hook's process group (`setsid`) and
hand off stdin.

### 6. Can an MCP server find the session?

Not at startup (observed): neither the MCP server's env nor its `initialize`
params carry a session id, thread id, rollout path or `CODEX_HOME`; cwd is
the session cwd (config servers) or the plugin root (plugin servers).

Per tool call, yes (observed 2026-12-22, story 0263-xg5, with a throwaway
plugin MCP server in a scratch repository): every `tools/call` carries
`params._meta` with `x-codex-turn-metadata` (`session_id`, `thread_id`,
`turn_id`, `model`, `workspaces` keyed by absolute git root, `codex_version`,
…), `plugin_id`, `sessionId`, `threadId`; and, because the server advertised
the experimental capability `codex/sandbox-state` in `initialize`,
`codex/sandbox-state` (and the deprecated `codex/sandbox-state-meta`) with
`sandboxCwd`, a `file://` URI of the turn's working directory.
`environment/mcp-tools-call.json` is that call as the probe server logged it
(its `cwd` key is the server's working directory, added by the probe, not
part of the request), redacted by hand: the scratch repository is
`/work/repo` and `$HOME` is `/home/user`. `mind-palace/mcprepo` reads it
(the servers choose the repository per call from it). With
`mcp_connection_sharing` on by default, one server process may also serve
several sessions. A remote-mode catch-up in the MCP server would have to find
the rollout itself (for example the newest `threads` row for its cwd in
`state_5.sqlite`, or a hook that records `transcript_path`).

### 7. What the recordings of 2026-12-23 show

Observed, unless it says otherwise:

- Reasoning: the item `Reasoning` (`summary_text`, `raw_content`) comes just
  before the `reasoning` response item with the same summary. Either may be
  empty. `raw_content` was always `[]`, also with
  `show_raw_agent_reasoning=true`.
- A prompt with a picture is four parts: `<image name=[Image #1] path="…">`,
  the `input_image`, `</image>`, the text; the item has a `local_image`.
- An API error is on `task_complete` only: `error.codex_error_info` is a name
  (`"model_not_found"`) or an object
  (`{"http_connection_failed":{"http_status_code":null}}`). Such a turn has
  no `token_count` and no `token_usage_record`.
- A command that runs on: the call's output has `Process running with session
  ID …` (in a script, JSON with `session_id`). Its item comes when it ends,
  which can be between the lines of other calls, or after `task_complete`
  with `status: "failed"` and `exit_code: -1` when Codex killed it. A script
  that runs on answers `Script running with cell ID …`; its rest is the
  output of a `function_call` named `wait`.
- MCP in direct mode: the output is one text
  (`Wall time: … seconds\nOutput:\n{…}`) for a structured result, otherwise a
  list whose first part ends at `Output:` without a line break. Only the item
  says that the tool failed (`status: "failed"`, `isError`).
- Who refused shows in the text only. The user in the TUI (Esc): the item is
  `declined`, the output `aborted by user after 10.6s`, and the turn is
  aborted. A client that declines: the item is `declined` too, the output
  `… Rejected(\"rejected by user\")` or `patch rejected by user`; an MCP call
  is `failed` with `user rejected MCP tool call`. The policy: an output and
  no item at all.
- In a script a refusal is an exception. A script that does not catch it
  fails (`Script failed … Script error:`), so of a command the *policy*
  refused, that text is the only trace.
- Web: a script's search is an `Extension` item with `action` (`search`,
  `openPage`, `findInPage`) and `results` (title, address, snippet); the
  legacy event writes `open_page`. The hosted search gives no results. For a
  page known from an earlier search (`findInPage` with a `ref_id`) the
  action's `url` is null and only `results[0].url` has the address. When
  Codex migrates a legacy rollout, `web_search_end` becomes a `WebSearch` item
  with the same id, action and results, not an `Extension` item (from source,
  `legacy_event.rs`; the feature is off by default in 0.179.0). A script's
  search is told from the copy of a hosted one by its id, `exec-…`.
- Taking turns back (`thread/revert`) starts a second file with the same
  thread id, `rollout-<time>-<thread id>_<rollout id>.jsonl`. Its first line
  is a `session_meta` whose `history_base` names the thread itself; ordinals
  go on from `end_ordinal_exclusive` (19), so they overlap those of the turns
  taken back, which stay in the first file. No line says how many turns that
  were. Codex's usage total goes on from the kept part. `thread_rolled_back`
  is not written by 0.179.0 (from source).
- The legacy history has no `ordinal` and no `item_completed`; it has
  `user_message`, `agent_message`, `agent_reasoning` (one per part),
  `patch_apply_end`, `mcp_tool_call_end` and `web_search_end` instead, without
  times. For a command or a picture of a script it has nothing.

The adapter's rules against the recordings (tests: `TestGoldenRecords` and
the whole-rollout tests in `readers_test.go`). Three rules changed:

- The address of a script's page comes from the result when the action has
  none (`TestAddressOfAPage`).
- What a script's web search found (`results`), and the page it opened, is
  the `output` of the action, one text in Codex's order: for each hit
  `title (address)`, below it the snippet as one line, and an empty line
  between hits. Without hits `output` is `[]`. The stored form has none of it
  (`TestHitsOfAWebSearch`, `TestHitsOfTheRecordings`, `TestStoredHoldsNoText`).
- `view_image` is a `file_read` whoever calls it
  (`TestPictureTheModelLookedAt`). Called by a script, the `ImageView` item is
  the whole action, with the full path and result kind `read` (k-image).
  Called by the model itself (q-direct), the call has the path as the model
  wrote it, often relative, and the item adds the full path to the same
  `action_id`, as items do for a command and a patch. A reader that lists the
  files read joins the two by that id and takes the later path.

What the neutral record still tells unevenly: the result kind of the model's
own `view_image` is `text`, not `read`. The output line holds only the picture
and does not name the tool, and a client's own tool can answer with a picture
alone as well. The item cannot give the kind, because the facts of the output
line replace those of an earlier one. The legacy history has no such item, so
there the path stays as the model wrote it (no recording has such a call).

Shown by a recording since then: summaries and their copies; a picture in a
prompt; instructions and environment in one message; an API error by name
and by kind; running commands and scripts, `write_stdin`, `wait`; the model's
own command, patch, MCP call and tool search, with item and output joined; a
patch that does not fit; a script that throws; MCP results with text, image
and error; refusals by the user, by the policy and of an MCP call; a command
the user typed; a dynamic tool, nested and direct; `request_user_input` and
`retained_context`; web search, page and find in page; the hosted search and
its copy; `clock.sleep` of the model; the second file of a thread; in the
legacy mode replies, summaries, a patch, MCP calls and an opened page.

Still from source only:

- texts and messages: raw reasoning, links and sound in a prompt, a goal the
  user set, messages without `content_item_kinds`, an asynchronous message to
  the user and its copy, a hook's prompt, a compaction summary as a message;
- calls: a command a hook blocked, one that did not start, one on Windows, a
  call Codex does not know, `Script terminated`, `local_shell_call`, a patch
  for one of several environments, a nested patch that failed, a nested
  pause, picture generation in every form, `close_agent` and the older agent
  tools, an output without a call, a hosted page or find in page;
- the legacy mode: raw reasoning, a refused MCP call, a declined patch, a
  subagent's start, a generated picture, the copy of a hosted search, a
  script's search in a rollout migrated from it;
- turns and settings: the usage limit, an HTTP status in an error, a turn
  another one replaced, `thread_rolled_back`, granular approvals, cache
  writes;
- everything of versions before 0.179.0.

### Plugin packaging

Observed with a throwaway local marketplace
(`.agents/plugins/marketplace.json`; plugin `cluedprobe` with a root
`plugin.json` whose `$schema` is
`https://agent-plugins.org/schemas/1.0.0/plugin.schema.json`, plus
`hooks/hooks.json`, `mcp.json` and `.mcp.json`), installed with
`codex plugin marketplace add <dir>` and
`codex plugin add cluedprobe@cluedprobe-market` (copied to
`$CODEX_HOME/plugins/cache/cluedprobe-market/cluedprobe/0.0.1`), checked in
the TUI's `/hooks` and `/mcp` and in Codex's log DB (`logs_2.sqlite`), then
removed:

- Root `plugin.json` naming no hooks: `hooks/hooks.json` is **not** loaded
  (0 hooks, while the same plugin's MCP servers were connected). From
  source: only legacy manifests discover `hooks/hooks.json` by default
  (`core-plugins/src/loader.rs` line 1246).
- `"extensions": {"com.openai": {"hooks": "./hooks/hooks.json"}}` loads both
  hooks (they then need review). `"hooks": []`, `{}`, `""` and an empty
  `"com.openai": {}` are all accepted without a warning and load no hooks;
  since nothing is discovered without a declaration, an empty value changes
  nothing.
- A `.claude-plugin/plugin.json` (with `"hooks": "./hooks/hooks.json"`) next to
  the root `plugin.json`: no change, the root manifest wins (from source,
  `utils/plugins/src/plugin_namespace.rs` `find_plugin_manifest_path`,
  line 38). A `.codex-plugin/plugin.json` overlay with `hooks` next to the
  root manifest also loads no hooks (the root manifest must opt in itself;
  `plugin-materialization/src/agent_plugin_manifest.rs` line 195).
- Without the root `plugin.json` (only `.claude-plugin/plugin.json`, with or
  without a `hooks` field) the plugin is "legacy": `hooks/hooks.json` **is**
  discovered by default, and `.mcp.json` (not `mcp.json`) is read.
- Agent Plugins MCP file: `mcp.json` at the plugin root by default (from
  source, `agent_plugin_manifest.rs` line 170); `.mcp.json` is ignored for
  such a plugin. It must have
  `"$schema": "https://agent-plugins.org/schemas/1.0.0/mcp.schema.json"`
  (without it the whole file is rejected: "missing field `$schema`") and each
  server needs `"type": "stdio"` (or `streamable-http`).
- MCP `command`: a bare name (looked up on PATH) or a `./` path, resolved
  against the plugin root (`./bin/mcp.sh` ran `<plugin root>/bin/mcp.sh`).
  `bin/mcp.sh`, `${PLUGIN_ROOT}/bin/mcp.sh` and
  `${CLAUDE_PLUGIN_ROOT}/bin/mcp.sh` are each rejected: "Agent Plugins stdio
  command must be a bare executable name or a contained `./` path". In
  `args` (and `env`, `cwd`) `${PLUGIN_ROOT}` and `${PLUGIN_DATA}` are
  expanded; `${CLAUDE_PLUGIN_ROOT}` is passed through literally. The server
  runs with cwd = plugin root.
- A legacy `.mcp.json` with `"command": "./bin/mcp.sh"` failed to start
  (`No such file or directory`): legacy configs get no plugin-root
  resolution (from source, only `codex-mcp/src/agent_plugin_config.rs`
  expands placeholders).

### Other things noticed

- `codex exec` reads stdin until EOF even when a prompt is given ("Reading
  additional input from stdin"): run it with `</dev/null`.
- `codex plugin list` did not finish within 60 s, even with stdin closed (not
  needed here).
- `exec` with `approval_policy="never"` fails MCP tool calls that need
  approval ("MCP tool call requires approval, but approval policy is never").
- TUI sessions quit before any prompt (the trust experiments) never reached
  `sessions/` or the `threads` table.
