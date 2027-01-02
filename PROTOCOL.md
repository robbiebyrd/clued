# clued protocol reference

This document describes every entrypoint of clued and the contract each one
speaks: the Claude Code hooks, the `scripts/clued` shim, the capture daemon,
the two MCP servers, the clued server's HTTPS API (session transport, store
transport, code transport, code graph reads, plan and story service API,
WebSocket, MCP over HTTP), the remote
client rules, the `mind-palace` command line and the document model the
plan and story services share. It is written from the code; a file reference
such as `server/clued.go` means `mind-palace/server/clued.go`.

Contents

1. [Conventions](#1-conventions)
2. [Claude Code hooks](#2-claude-code-hooks)
3. [The shim: `scripts/clued`](#3-the-shim-scriptsclued)
4. [The capture daemon (local mode)](#4-the-capture-daemon-local-mode)
5. [Memory events](#5-memory-events)
6. [MCP servers over stdio](#6-mcp-servers-over-stdio)
7. [The clued server (HTTPS)](#7-the-clued-server-https)
8. [The remote client](#8-the-remote-client)
9. [The command line](#9-the-command-line)
10. [The document model](#10-the-document-model)
11. [Configuration files](#11-configuration-files)

## 1. Conventions

### 1.1 The JSON envelope

Every HTTP endpoint of the clued server, every WebSocket reply and every CLI
command that prints JSON answers in one shape (`server/httpapi/httpapi.go`,
`WriteResult` and `WriteError`):

```json
{"ok": true, "result": …}
{"ok": true, "result": …, "warning": {"kind": "partial", "message": "…", "problems": […]}}
{"ok": false, "error": {"kind": "…", "message": "…", "problems": […]}}
```

`problems` is omitted when empty. HTTP bodies are indented JSON with
`Content-Type: application/json; charset=utf-8`. The hooks the binary serves
are the exception: they print the agent's own hook JSON, bare (section 2.6).

### 1.2 Error kinds

The plan and story services raise typed errors (`service/errors.go`). The
transports map the kind to an HTTP status, and the CLI maps it to an exit
code (`cli/cli.go`):

| Kind | HTTP | Exit | Meaning |
|---|---|---|---|
| `BadRequest` | 400 | 2 | Malformed input, unknown operation, oversize body |
| `ValidationError` | 400 | 3 | The document or front matter fails validation |
| `NotFound` | 404 | 4 | Unknown document, template or kind |
| `InvalidTransition` | 409 | 5 | The status change is not in the workflow |
| `ImmutableField` | 409 | 6 | A patch touched a managed field |
| `UnknownSection` | 400 | 7 | A plan section number has no progress entry |
| `LinkedPlan` | 409 | 8 | Deleting a plan other documents link to |
| `Conflict` | 409 | 9 | A write conflicts with the stored state |
| `StorageError` | 500 | 10 | The store failed (also any untyped error) |
| `IncompleteCriteria` | 409 | 11 | Completing a story with an open criterion |
| `UnknownStep` | 400 | 12 | A story step number has no progress entry |
| `UnknownCriterion` | 400 | 13 | No criterion at that position |
| `LinkedStory` | 409 | 14 | Deleting a story other documents link to |
| `BlockedByDependency` | 409 | 15 | Starting a document while a plan or story it `depends` on is unfinished, or completing it while also one whose `blocks` link names it is; `problems` lists them, `force` overrides |
| `UnknownCheckbox` | 400 | 16 | No checkbox at that index |

The transports of the clued server add lower-case kinds of their own:
`unauthorized` (401), `forbidden` (403), `invalid` (400), `not_found` (404),
`too_large` (413), `store` (502) and `partial` (a warning on a 200); the
code transport (section 7.12) adds `conflict` (409) and `quota` (413), and
the graph routes (section 7.14) `unavailable` (503). A client
that cannot decode an envelope at all reports kind `http` with the status.

### 1.3 Local and remote mode

The plugin runs in one of two modes, decided by the per-machine config file
`~/.claude/plugins/data/clued/config.json` (section 11.1): when `serverUrl`
is set (or `CLUED_SERVER_URL` is in the environment) the plugin is in remote
mode and every hook talks to a clued server over HTTPS; otherwise it is in
local mode and the hooks talk to a capture daemon on loopback that writes
to MongoDB. The bash hooks read the mode with
`jq -r '.serverUrl // empty'` and let `CLUED_SERVER_URL` override it.

## 2. Claude Code hooks

### 2.1 Registrations

`hooks/hooks.json` registers the plugin's hooks for 29 Claude Code events
(Claude Code loads a plugin's hooks from that path; commands quote
`"${CLAUDE_PLUGIN_ROOT}"`). Each hook is registered once, there or in the
settings mirror below, never both. Every
event but `SessionStart` runs `${CLAUDE_PLUGIN_ROOT}/hooks/event-relay`
asynchronously (`hooks/session-start` relays that one); these
events run more:

| Event | Commands, in order |
|---|---|
| `SessionStart` | `hooks/check-setup` (sync), `hooks/session-start` (async), `scripts/clued hook run --agent claude-code` (sync, timeout 30 s: the status review, what Clued Cloud sets for the repository, and the prime report) |
| `PreToolUse` | with matcher `Write|Edit|MultiEdit|NotebookEdit|Bash|EnterPlanMode|ExitPlanMode`: `scripts/clued hook run --agent claude-code` (sync, timeout 23 s: the write guard, then, for file writes and edits, the peer guard); `hooks/event-relay` (async) |
| `UserPromptSubmit` | `scripts/clued hook run --agent claude-code` (sync, timeout 24 s: the status review, at most once in 30 minutes per directory), `hooks/event-relay` (async) |
| `Stop` | `scripts/clued hook run --agent claude-code` (sync, timeout 22 s: the stop guard), `hooks/event-relay` (async) |
| `SessionEnd` | `hooks/event-relay` (async; it starts the memory run, section 2.2) |

The other events (`PostToolUse`, `PostToolUseFailure`, `PostToolBatch`,
`Notification`, `UserPromptExpansion`, `StopFailure`, `SubagentStart`,
`SubagentStop`, `PreCompact`, `PostCompact`, `PermissionRequest`,
`PermissionDenied`, `Setup`, `TeammateIdle`, `TaskCreated`, `TaskCompleted`,
`Elicitation`, `ElicitationResult`, `ConfigChange`, `WorktreeCreate`,
`WorktreeRemove`, `InstructionsLoaded`, `CwdChanged`, `FileChanged`) relay
only. The `hook run` entries set a timeout (listener deadlines plus 20 s); the others use Claude Code's default.

`hooks/register-hooks [--settings | --plugin] [--codex] [--quiet]` (`--codex` needs no `jq`) needs `jq` and
edits `${CLAUDE_CONFIG_DIR:-$HOME/.claude}/settings.json`, leaving non-clued
entries alone:

- Every run writes the launcher
  `${CLAUDE_PLUGIN_DATA:-$HOME/.claude/plugins/data/clued}/bin/clued-hook`
  and `plugin-root` (the plugin root it ran from) next to `bin/`. The
  launcher reads `plugin-root`, exports `CLAUDE_PLUGIN_DATA` and
  `CLAUDE_PLUGIN_ROOT`, and execs `<root>/hooks/<name>` for `event-relay`,
  `session-start` and `check-setup`, else `<root>/scripts/clued <args>`;
  it exits 0 when the root is gone. When `CLAUDE_PLUGIN_DATA` names another
  folder (Claude Code sets it, per plugin id, for hook processes), the same
  launcher and `plugin-root` are also written in clued's own data folder
  `$HOME/.claude/plugins/data/clued`, which Codex's entries run, so every
  session start refreshes them. A Codex session, too, repairs a stale
  `plugin-root` in that folder (6.5).
- `--codex`: runs `hook install --agent codex` with the launcher and record
  of clued's own data folder (`$HOME/.claude/plugins/data/clued/bin/clued-hook`,
  `…/codex-hooks.json`), whatever `CLAUDE_PLUGIN_DATA` is, and reads its
  result with `jq` (with `sed` when `jq` is missing, where a path holding a
  quote or a backslash comes out escaped). Only its standard output is read;
  its standard error, the shim's note of a download included, is passed on, or
  dropped with `--quiet`.
- No flag: a mirror written through the launcher is refreshed; any other
  clued entry (an older clued's mirror with absolute paths) is removed, and
  an empty `hooks` key is dropped.
- `--settings`: writes every `hooks/hooks.json` registration into
  `settings.json` with `"<launcher>" <name>` or `"<launcher>" <args>` as the
  command.
- `--plugin`: removes clued's entries.
- The status line (`statusLine`, section 9) is `"<launcher>" hook status`.
- Last, it runs `hooks/otlp-settings --keep` (below): a stale telemetry
  endpoint at the daemon's plain port moves to the daemon's HTTPS
  receiver; it is never removed.

It prints `clued: hooks are registered by the plugin (hooks/hooks.json); no
clued hook in <path>` or `clued: mirrored the plugin's hooks into <path>
through <launcher>` (nothing with `--quiet`) and exits 0.

Every write to `settings.json` (`register-hooks`, `otlp-settings`,
`settings-cleanup`) goes through `hooks/lib/settings.sh`: a symlinked file is
written through to its target (the link stays), the file keeps its mode,
nothing is written when the result is unchanged, and a file `jq` cannot
parse (or a rename that fails) leaves it as it was with no temp file behind.

`hooks/otlp-settings [--on | --off | --keep] [--quiet]` needs `jq` and edits
the `env` block of the same `settings.json`, leaving every other entry
alone; it points Claude Code's own OpenTelemetry export at the daemon's OTLP
receiver (section 4.1, section 7.10), which takes it over HTTPS only. A
value is the daemon's endpoint when it is `http://` on `port` or `https://`
on `otlpPort`, on `127.0.0.1`, `localhost` or `[::1]`, with or without
`/v1/logs`; a CA variable is clued's when its path, lower-cased with `\`
as `/`, ends in `/.claude/plugins/data/clued/otlp-tls/ca.pem` (so Windows
forms match too). `otlpPort` equal to `port` is read as the binary reads
it (section 11.1).

- `--on` (what `/clued-setup` runs; refused in remote mode, exit 1) runs
  `scripts/clued session otlp-env` (section 8; it makes the receiver's
  certificate), then:
  - when `OTEL_EXPORTER_OTLP_ENDPOINT` is unset or the daemon's, sets it to
    `https://127.0.0.1:<otlpPort>`, `OTEL_EXPORTER_OTLP_PROTOCOL` to
    `http/json` (an `http/protobuf` is kept), `OTEL_EXPORTER_OTLP_CERTIFICATE`
    to the CA (unless it names another file) and removes a logs endpoint
    that is the daemon's;
  - next to a collector of the user's own in `OTEL_EXPORTER_OTLP_ENDPOINT`,
    leaves it and routes the logs alone:
    `OTEL_EXPORTER_OTLP_LOGS_ENDPOINT=https://127.0.0.1:<otlpPort>/v1/logs`,
    `OTEL_EXPORTER_OTLP_LOGS_CERTIFICATE` (so the user's gRPC collector is
    not pinned to the clued CA) and, when the protocol in force is not
    HTTP, `OTEL_EXPORTER_OTLP_LOGS_PROTOCOL=http/json`. A logs endpoint of
    the user's own is not replaced: `--on` says so and exits 1;
  - sets `CLAUDE_CODE_ENABLE_TELEMETRY=1` and adds `otlp` to
    `OTEL_LOGS_EXPORTER` (unset or `none` becomes `otlp`; `console` becomes
    `console,otlp`);
  - removes a `NODE_EXTRA_CA_CERTS` that names clued's CA (clued 1.2.37
    wrote it; another file is the user's and stays). Claude Code's
    exporter does not read `NODE_EXTRA_CA_CERTS` from `settings.json`: the
    runtime has loaded its CAs by then (tested with Claude Code 2.1.352).
  Each key it changed is recorded, with the value it replaced, in
  `<config dir>/otlp-settings.json` (`0600`). Then, unless
  `CLUED_OTLP_TRUST=off`, it runs `scripts/clued session otlp-trust`
  (section 8), which puts the CA in the system's trust store, where the
  exporter reads it: it prints on stdout that the CA is trusted, or on
  stderr the commands left that need root, the stores it could not reach,
  or why the store does not accept the receiver yet; `check-setup` repeats
  it at each session start (section 2.4). Until then the export fails its
  handshake and nothing is sent. It exits 1 when the certificate cannot be
  made or `settings.json` is not valid JSON; a trust step that fails does
  not change the exit code.
- `--off` (what `hooks/uninstall` runs) puts back each recorded key whose
  value is still the one `--on` wrote (the value it replaced, or no key),
  leaves a key the user changed since, removes every endpoint that is the
  daemon's and every CA variable that is clued's, whoever wrote them, and
  drops an empty `env`. Then, for each signal (logs, metrics, traces) that
  a daemon endpoint it removed covered (the generic endpoint covers all
  three, the logs endpoint the logs), when its exporter
  (`OTEL_LOGS_EXPORTER`, `OTEL_METRICS_EXPORTER`, `OTEL_TRACES_EXPORTER`)
  names `otlp` and no endpoint is left for it (its own or the generic one),
  `otlp` is taken out, whoever set it (the key goes when nothing is left in
  it), so no export falls back to OTel's plain `http://localhost:4318`. A
  signal clued never gave an endpoint is left as it is. A record that does not parse is read as empty;
  the record is deleted only once `settings.json` was read and written (a
  file that is not JSON keeps it, for a later `--off`). When the CA file
  exists it then runs `session otlp-trust --remove` (unless
  `CLUED_OTLP_TRUST=off`), printing any root command left on stderr.
- `--keep` (the default; `register-hooks` runs it at every session start)
  changes nothing unless `OTEL_EXPORTER_OTLP_ENDPOINT` or
  `OTEL_EXPORTER_OTLP_LOGS_ENDPOINT` is at the daemon's plain port (the
  setting the docs gave before the receiver had TLS). That key alone moves
  to the HTTPS receiver (a logs endpoint keeps `/v1/logs`), and the
  matching certificate variable (`OTEL_EXPORTER_OTLP_CERTIFICATE` for the
  generic endpoint, `OTEL_EXPORTER_OTLP_LOGS_CERTIFICATE` for a logs
  endpoint alone) is added in local mode when the certificate can be made (whatever
  `CLAUDE_CODE_ENABLE_TELEMETRY` says), under the rules above; every other
  key stays as the user set it. `--keep` moves a stale endpoint to the
  daemon's HTTPS port; it never removes it, whatever
  `CLAUDE_CODE_ENABLE_TELEMETRY` says where the hook runs: the switch may
  be on only in another launch context (a terminal's shell, managed
  settings), and with no endpoint an export that is on there would go in
  plain HTTP to OTel's default `localhost:4318`, while a dormant HTTPS
  endpoint is harmless. In remote mode (no daemon runs) or when the
  certificate cannot be made it moves all the same, without the CA
  variables: an HTTPS endpoint that no trusted CA signs for fails closed. It says what it did on stderr, and
  "could not update" when `settings.json` cannot be written. Whether or
  not an endpoint is stale, it removes a `NODE_EXTRA_CA_CERTS` that names
  clued's CA. It never touches the system's trust store.

Changes reach Claude Code at the next session start. Exit 0 otherwise.
`scripts/verify-prime.sh [--claude <bin>] [--repo <dir>] [--keep]` runs real
`claude -p` sessions for configurations A (plugin), B (settings mirror), C
(upgrade from an older mirror) and D (A resumed) and prints `claude --version
| config | hook ran | context seen | copies`; it exits 0 when each shows one
prime report, 1 otherwise, 2 on a usage error and 3 without Claude
credentials.

### 2.2 `hooks/event-relay`

Reads the hook event JSON Claude Code writes on stdin and forwards it,
unchanged except that a session started with `CLUED_MEMORY=off` gets
`"clued_memory": "off"` added (with `jq`). It prints nothing. With
`CLUED_NO_CAPTURE=1` (a memory engine's own run) it reads stdin and exits 0
at once.

- Both modes: runs `scripts/clued hook run --agent claude-code --background`
  with the body on stdin and discards its output. The capture listener does
  the rest: in local mode `POST /event` over the daemon's Unix socket
  (section 4.1; nothing is ever posted to the TCP port, which another local
  user could bind while the daemon is down; Windows posts to
  `http://127.0.0.1:<port>/event`), bounded to 2 s, with the write-ahead log
  as its fallback; in remote mode the server, the transcript delta and the
  WAL replay; at `SessionEnd` and `PreCompact` the detached memory run
  (`SessionEnd`: `scripts/clued session memory run --session <session_id> --cwd <cwd> --quiet --delay 10s`, without `--cwd` when the event names no folder; `PreCompact`: the same with `--checkpoint` in place of `--delay 10s`; none when `memory.engine` or `CLUED_MEMORY_ENGINE` is `off` or the session has `CLUED_MEMORY=off`).
- If the shim cannot run (no binary yet) or `hook run` exits non-zero, the
  body is written to a new event file beside the write-ahead log,
  `<log>.<pid>-<random>.event`, and the hook exits 0 (section 4.2.1).
  The log is the one the binary uses (`walPath`, section 11.1):
  `CLUED_WAL_PATH`, else `walPath` from the config file (read with `jq`;
  without it, only the variable moves this fallback), else
  `~/.claude/plugins/data/clued/events.wal`. `CLUED_RELAY_MAX_TIME` is gone.
- Local mode in a Claude Code cloud container (`CLAUDE_CODE_REMOTE=true`):
  reads stdin and exits 0; nothing is posted or buffered (no daemon runs
  there, see 2.3).

The socket is `socketPath` from the config file (a leading `~/` expanded),
overridden by `CLUED_SOCKET_PATH`, default `daemon.sock` in the config
folder (`~/.claude/plugins/data/clued/daemon.sock`); a relative value is
ignored for the default, as the binary does. The port is `port`
(default 8085), overridden by `CLUED_PORT`.

### 2.3 `hooks/session-start`

Exits 0 at once, reading stdin, when `CLUED_NO_CAPTURE=1` (a memory
engine's own `claude -p`, section 5). Otherwise always runs
`hooks/register-hooks --quiet` in the background and, once (while
`~/.claude/plugins/data/clued/remember-listener-removed` is absent, which it
then writes), `hooks/remove-remember-listener`, then:

- Remote mode: reads stdin, pipes it to `scripts/clued hook run --agent
  claude-code --background` in the background, starts `scripts/clued session backfill` and
  `scripts/clued session config-pull --quiet` in the background, exits 0.
- Local mode: reads stdin. Rebuilds the binary when `devRepoPath` is
  set and restarts the daemon when the binary changed (the path of the
  running binary is kept in `~/.claude/plugins/data/clued/daemon.binary`),
  probes `GET /health` on the daemon's socket (section 2.2; the port on
  Windows) with a one-second timeout, starts `scripts/clued session daemon`
  with its output in `~/.claude/plugins/data/clued/daemon.log` when the
  probe fails and polls the health endpoint for three seconds, then pipes
  the payload to `scripts/clued hook run --agent claude-code --background`
  in the background (the capture listener posts it to the daemon, or to the
  write-ahead log when none answered) and runs `session backfill` in the
  background. An answer on the TCP port alone
  never counts as the daemon (another user's process may hold the port).
  With a changed binary the daemon is restarted: the hook stops the
  process `daemon.pid` next to the socket names (an older daemon without
  one: the process `lsof` finds listening on the port, unless it holds a
  `daemon.lock` open, which marks a daemon of another config that its own
  `daemon.pid` names), only after `ps -ww` (the whole command line,
  whatever `COLUMNS` says) shows it is a process of the user's whose
  command line ends in `/mind-palace session daemon`, waits up to 5 s for
  it to exit, and
  reports the restart only then. Nothing is ever stopped by name, so a
  daemon of another config or HOME is left alone (on Windows, with no pid
  file and no `ps -o`, nothing is restarted).
- Local mode in a Claude Code cloud container (`CLAUDE_CODE_REMOTE=true`):
  exits 0 after the two hooks above; no daemon is started, since the
  container is reclaimed with the session (`check-setup` asks for a server).

Codex has no such script: once its hooks are installed, the `daemon-start`
listener of its `SessionStart` (section 2.6) starts the daemon by the same
rules.

### 2.4 `hooks/check-setup`

Reads no stdin. Collects problems and prints one JSON object when there are
any, otherwise nothing:

```json
{"systemMessage": "<problems joined by '; '>"}
```

Problems: in a Claude Code cloud container (`CLAUDE_CODE_REMOTE=true`)
without a server, that clued needs Clued Cloud (`https://clued.cloud`) or a
clued server, best linked through `CLUED_SERVER_URL` and `CLUED_SERVER_KEY` (an
environment key, or `CLUED_SERVER_TOKEN`) in the environment's settings
(`run /clued-setup`); elsewhere a missing config
file while the environment names no server (`run /clued-setup`); the binary
cannot be located, and in remote mode the result of `scripts/clued --compact session
whoami`: a rejected token, an unreachable server (events keep buffering in
the WAL) or a token whose `projects` list covers neither `*` nor the
`project` of the same answer, the one the plan and story tools use in this
folder (section 7.2), with the `server token grant` command to fix it. An
answer without `project` (an older binary, a repository configuration that
does not load, or a git that does not answer in time or fails) gives no such warning. In local mode, when `settings.json` sends Claude Code's
telemetry to the daemon (a certificate variable names clued's CA),
`CLUED_OTLP_TRUST` is not `off`, `scripts/clued session otlp-trust --check`
reports `"trusted": false` and no `NODE_EXTRA_CA_CERTS` file in the
environment holds the clued CA, it says the telemetry is not sent, why, and
that `hooks/otlp-settings --on` trusts the CA. When the binary was located,
`codex` is on `PATH`, `jq` is installed and `register-hooks --codex` left its record
(`<data dir>/codex-hooks.json`), it runs `hook check --agent codex` and adds
one `clued: Codex hooks: <event> <state> (<reason>; <next step>)` problem per
entry that is not `ok`.

### 2.5 `hooks/remove-remember-listener`, `hooks/settings-cleanup` and `hooks/uninstall`

`remove-remember-listener` finds every claude-remember plugin root
(`CLUED_REMEMBER_ROOTS`, the `remember@*` entries of
`installed_plugins.json`, and the usual plugin cache directories) and
deletes `70-clued-ingest.sh` from its `hooks.d/after_save/` and
`hooks.d/after_consolidate/` directories when the file carries the line
`# Installed by the clued plugin (hooks/install-remember-listener)` that
older clued versions wrote into it; any other file is left alone. Prints
nothing, always exits 0.

`settings-cleanup` (no arguments) edits
`${CLAUDE_CONFIG_DIR:-~/.claude}/settings.json`: a `statusLine` that runs
clued's `hook status` gets back the command in `<data dir>/statusline.json`
(or is removed when there is none) and that file is deleted, printing
`clued: status line restored`; when `settings.json` cannot be written, that
file is kept and a note on stderr says the status line was not restored.
clued's hook entries (a mirror) are removed, printing `clued: removed clued
hooks from <path>`; a file without any is not rewritten. Without `jq` it changes
nothing and says so on stderr. It always exits 0. `uninstall` runs it, and
so does the `clued-uninstall` skill before it removes the data directory.

`uninstall [--keep-config] [--keep-mongo-binary] [--keep-server] [--purge-server]`
stops the daemon in local mode (when it answers on its socket, or an older
one on its port; the process `daemon.pid` or the port names, checked as in
section 2.3, never one found by name) and removes a socket
file a dead daemon left (a socket of the user's, never a symlink), stops the server stack under
`${CLUED_SERVER_DIR:-~/.clued-server}` with `docker compose down`, or with
its `down.sh` on Apple Containers (`--purge-server` also removes its
volume and directory, after `server trust --remove`; root steps it could not
run are printed and the CA is copied to `~/clued-server-ca.pem` for them),
removes the macOS launchd plist when present, runs
`remove-remember-listener`, always removes `catchup/`, `codesync/`,
`hook.log` (and the `relay.log` an older clued wrote), the context cache (`context/`), the peer guard's state
(`peers/`), the reviews of runs of `plan review` that nobody read (`plan-reviews/`), Claude Code's telemetry
settings that point at the daemon (`otlp-settings --off`) and the OTLP
receiver's certificate folder (`otlp-tls/`, printing `clued: removed the
OTLP receiver's certificate and CA`), the
memory run state (`memory/runs.json`, `memory/run-*.lock`), the old
`remember/` ingest state and the `remember-listener-removed` stamp from the
config directory, and removes the config directory
unless `--keep-config` is given. It also runs `settings-cleanup` (above), runs `hook uninstall --agent codex` when
`codex-hooks.json` exists (section 2.6), runs `agent-guide remove`
(section 9) when `agent-guide.json` exists, even with `--keep-config`
(printing `clued: removed clued's block from the AGENTS.md or CLAUDE.md files
the setup added it to:` and the `removed` and `deleted` files, one per line;
stderr names the `missing` ones, of which a moved copy still has the block,
and, when the command fails or there is no binary, the files that still have
it), removes the launcher
(`bin/clued-hook`, `plugin-root`; under `CLAUDE_PLUGIN_DATA` too) and removes
`~/mongodb` unless `--keep-mongo-binary` is given; `--keep-server` leaves the
server stack running. Its last two lines say that the plugin
itself is still installed (`/plugin uninstall clued@clued`) and
`clued: uninstall complete`; it always exits 0.

### 2.6 Hooks the binary serves

**`hook run --agent <claude-code|codex> [--background] [--config path]`**
is the one hook command of the binary. It reads the whole hook payload from
stdin (at most 16 MiB, the daemon's body limit; more is a problem, not a
payload), decodes it with the adapter of `--agent` (`agenthook/claudecode`,
`agenthook/codex`) into a neutral event (`session.start`, `tool.pre`,
`agent.stop`, …, with a tool kind and file operations for a tool call), builds
the configuration for the repository of the event, runs
the listeners that select it and prints the agent's encoded reply, never the
envelope. No decision means no output. It **always exits 0** and prints
nothing else to stdout: every problem (an unknown agent, an unreadable
payload, a listener that failed, timed out or panicked, a reply that could
not be encoded) is one line `<RFC3339> <text>` appended (mode 0600) to
`hook.log` next to the config file (`--config`, default
`~/.claude/plugins/data/clued/config.json`; `hook.log` replaces the `relay.log` of older versions);
a listener that did not answer also adds `clued: <listener> did not answer
(<timeout|error|panic>); see <hook.log>` as the reply's user message, and a
panic's value is never logged. The one exception is a panic inside
`write-guard`: it is logged the same way but answers with a denial, since
the guard's only failure mode is a bug and the call may be the one it
exists to stop. The listeners, by mode, priority (lower
answers first) and timeout:

| Listener | Mode | Events (tool kinds) | Priority | Timeout |
|---|---|---|---|---|
| `write-guard` | sync | `tool.pre` (`file.write`, `file.edit`, `shell`; Claude Code's `EnterPlanMode`, `ExitPlanMode`) | 10 | 2 s |
| `peer-guard` | sync | `tool.pre` (`file.write`, `file.edit`) | 20 | 1 s |
| `stop-guard` | sync | `agent.stop` | 10 | 2 s |
| `status-review` | sync | `session.start`, `prompt.submitted` | 10 | 3 s |
| `cloud-settings` | sync | `session.start`, `prompt.submitted` | 15 | 0.5 s |
| `prime` | sync | `session.start` | 20 | 4 s |
| `daemon-start` | background | `session.start` of Codex only | -10 | 15 s |
| `capture` | background | every event | 0 | 10 s |
| `context-warm` | background | `session.start`, `prompt.submitted`, `tool.post` (after a tool that writes, edits or runs a shell command), `file.edited`, `agent.stop`, `cwd.changed` | 10 | 3 s |
| `old-markers` | background | `session.start` | 15 | 10 s |
| `codex-long-try` | background | every event of Codex | 20 | 80 s |

Each call works in this order, with and without `--background`:

1. It loads the machine's own configuration (section 11.1) and decodes the
   payload. In remote mode `excludePaths` also gets the folders that Clued Cloud
   excludes in any checkout of this machine (section 8, "Excluded folders").
2. In remote mode it finds the repository of the event's `cwd` (of the
   process's working directory when there is none): its top folder and the slug
   of its project (section 7.2).
3. It renews the copy of what Clued Cloud sets for that repository, when one is
   due: at a `session.start` without `--background`, and with `--background`
   when the copy is missing, has no answer for this login or is stale. Section 8 says when
   that is, and when nothing is asked.
4. It builds the configuration: the defaults, the config file, the copy, the
   environment variables, later over earlier. Of a repository without a git
   origin (a slug from `remote.project` or from the folder's name) nothing of
   the copy applies without a yes to it for that checkout, which `session repo-settings --allow` records (section 9). A value that would let
   more be captured or sent than the machine's own is held back until the listener `cloud-settings` (below) has told the user of it. It applies from the next
   call on, and not to the event that told of it, in neither of its runs. More than 24
   hours after the server's last answer only the values that tighten and the
   joined lists apply. The folders that the copy excludes, also one that the machine's own `excludePaths` has, are kept for
   the other processes, and theirs are in this configuration too. An event from a folder
   that is gone has the configuration of the checkout that the folder was in, and without
   one that is still there the strictest one (section 8, "The strictest settings").
5. It runs the listeners. None of them reads the configuration before that.

Steps 2 to 4 have 2 s in all, in both runs, whatever holds them up: after that the
listeners run with the configuration of step 1, and what the steps still find
is not used. git and the server have the first 1.8 s of it, so that the copy on
disk is still used when the server does not answer. In local mode the steps do
nothing. Any other problem (the 2 s were over, git did not answer in time, the repository's `mind-palace.config.yaml`, or the file in its place, does not load, the
copy or the excluded folders cannot be read or written) is one `hook.log` line `repository settings session=<id>: <problem>`. A
panic there is logged without its value, and the listeners run.

Such a line is written once for a session, and again when its text changes, not for each hook: as long as the same line for the same
session is in the last 256 KiB of `hook.log`, no hook writes it again. The log is the only place where this is kept. The same holds for what the
capture has to say of data of another repository that waits (section 4.2.1; `a waiting event goes on waiting`, `a line of the transcript waits`). None of these
lines has a path of the config folder; a file there has its name below it. Two older kinds of line of the capture are not among them: `catch-up: <error>` and
`WAL flush: <error>` of a file below the config folder that cannot be read or written can have its path, and each hook writes them.

One such line is about no problem on this machine. When the server gave no answer about a repository, and this machine has none from before for this server and
login, the data goes out under the machine's own configuration (section 8, "When the data waits"), and the background run writes
`the server gave no answer about the settings of <slug>, and this machine has none from before; what a session captures there goes out under the machine's own settings`.
It does so as long as the last request brought no answer, also in the minute in which nobody asks again, and for each such repository whose data the hook sends, one line for a session.
Once the server answered no hook writes it, and the prime report has no such line any more. In a checkout that needs a yes and has none the data goes out under the machine's own configuration after the answer too, until there is a yes.
A refusal (401, 403 or 404 of the server) is an answer, and so is the 404 of a server without the route, also when a later request brings none: there is no line then. There is
none either in a folder that the configuration excludes, and with `CLUED_NO_CAPTURE=1`. A command writes no such line.

**A call that cannot tell its repository** is one in which these steps ended without the
repository of the event: git did not answer in time, the repository's
`mind-palace.config.yaml` does not load, the 2 s were over, the steps panicked, the
event names no folder and there is no working directory, its folder is gone and the
strictest settings cannot be told. So is a background run that was due to ask for the settings
of a repository without an answer here, and could not ask now for a reason that can pass, one in which the copy is there and cannot be read, or the folder `repositories` cannot and no answer came, one in which the copy has an answer that counts only with a yes for
the checkout while `repositories-allowed.json` cannot be read, and a call during which the login
changed (section 8, "When the data waits"). A folder in no repository, a repository without a copy or without the yes it needs, and a server that
does not answer are no such case. In such a call, and in one in which
`repositories-folders.json` cannot be read (section 8, "Excluded folders"):

- the synchronous listeners (the guards, `status-review` and `prime`) run, without the
  repository with the configuration of step 1, and `cloud-settings` tells and records nothing of the repository, nor of the folders that cannot be read;
- `capture` holds back, as when the server is away: it puts the event, with its
  account, host and time (and the folder of the call, when it names none: section 4.2.1),
  into the write-ahead log, and does nothing else. No session
  record, transcript line, rollout file, waiting event or trace is sent, no code is
  synced and no memory run starts;
- `context-warm`, `old-markers` and `codex-long-try` do nothing, so that the run sends
  nothing to the server and leaves what is kept of excluded sessions as it is;
- the one line of the problem ends, in the background run, in `; the capture waits until a hook can
  tell the repository`, or, for a file or a folder that cannot be read, in `; the capture waits until then`, after what ends it
  (section 8, "A file that cannot be read").

The next call that can tell its repository sends its event and the new lines of its
session, and then what waits (section 4.2.1). In local mode nothing is held back. A reason that can pass and does not, as a git
that never answers in time, has the data wait for as long; `hook.log` and the prime report say so.

**A lasting reason** is one that no later call ends by itself, and there are two: git cannot be run or fails in a repository (below), and the lock of
the copies or the number of the fetch cannot be written beside the config file, so that nobody can be asked. The second is one only when the file system says that there is
no permission, that it is read-only, that a part of the path is no folder or a folder is in the place of the file, that the name is too long, or that
links go in a loop. Any other error of the file system can pass (a full disk, too many open files, an interrupted call, an input or output error), and the data waits. Each call judges
this anew, and nothing keeps it. The data does not wait for a lasting reason. The event, the lines and files of its session and a waiting event from such a folder go out under the strictest settings (section 8), and a
command that stores or sends does not refuse. Where the strictest settings cannot be told, as a file cannot be read, the data waits
all the same, and the line names that file. The one line of the session says why, what ends it, and that until then the strictest settings apply:

| Reason | What ends it |
|---|---|
| `git cannot be started` | git on the `PATH` of the agent, and a user who may run it |
| `git refuses the owner of the folder <its last element>` | `git config --global --add safe.directory <folder>` |
| `git does not say whether the repository has an origin`, `git does not name the repository of the folder` | a git that does |
| `the folder of the clued config file cannot be written`; or `repositories.lock cannot be written`, `repositories.seq cannot be written`, when that file is there and is what is in the way | a folder, or that file, that can be written |

With a folder that cannot be written the copies that can be read still count, and one with an answer for the repository applies as
always; nothing is fetched or kept. An answer of the server that alone cannot be written is no lasting reason: the call that got it goes by it
(section 8, "When the data waits").

**No place to wait.** The write-ahead log has a rule of its own. When an event has to wait, for whatever reason, and that log cannot be written, for
whatever reason of the file system, also one that can pass, the event goes out under the strictest settings instead of being lost. The line is then `the write-ahead log cannot be written (<why>),
and data that has to wait goes out under the strictest settings on this machine instead`. It is lost only when these settings cannot be told or the login
changed during the call, and the line says so. When `hook.log` cannot be written either, there is no line.

**When git fails.** Only git's own word that there is no remote `origin` makes a repository one without an origin.
After any other failure in a repository it cannot be told whether there is one. That is a lasting reason (above) when git is not there or may not be run, and when git itself ended with an exit code. A git that does not answer in time, that a signal ended
(`git was ended before it answered`) or that could not be started for another reason, as no memory (`git could not be started this time`),
can work the next time, and the data waits. So these last:

- there is no git on the hook's `PATH`, or none that the user may run, or git refuses the owner of the folder;
- git does not accept the `.git`: an empty folder, or the broken link of a worktree or of a submodule;
- git names the top folder and then fails on the origin, as one that went away in between, or one too old for
  `git remote get-url` (before 2.7). The line is then `git does not say whether the repository has an origin`.

In the other cases it is `git does not name the repository of the folder`. So it is for a folder with a `.git` that git reads and
that has neither a working tree nor an origin, as the one above the worktrees of a bare repository without a remote.

In one case the project is known all the same: `remote.project` in the repository's `mind-palace.config.yaml` names it, and
`repositories-allowed.json` has a yes or a no for it in that top folder and for this login. The folder's name does not
count, whatever was decided for it, and neither do the folders in `repositories-folders.json`, since an origin can have been added or changed since.

A folder is in no repository when neither it nor one above it has a `.git` or is a bare repository. git need not work there, but
while it does not answer in time the data of such a folder waits too. In a bare repository the project is that of its origin.

Without `--background` the synchronous listeners run one after the other in
priority order, each under its timeout (`prime` collects its report from the
start of the run, beside `status-review`, and is cut and added at its turn,
so the order of the answers does not change); their answers are merged (the
strictest decision wins, contexts join with a blank line, cut to the agent's
limit of 10,000 characters, with a marker when cut) and lowered to what the
agent honours on that event. For Codex, whose hooks all run synchronously
under a fixed 10 s entry timeout, the synchronous timeouts of one event add
up to at most 10 s with the 2 s before the listeners (9.5 s at a `session.start`, 5.5 s at a `prompt.submitted`;
checked by a test), and a run whose event has background
listeners starts `hook run --agent codex --background` detached with the same
payload (and `--config` when given). With `--background` only the background
listeners run, in priority order, and nothing is printed (Claude Code's
`hooks/event-relay` runs it asynchronously). With `CLUED_NO_CAPTURE=1` (a
memory engine's own `claude -p`) every listener but `write-guard` is skipped.
The old per-hook subcommands (the write, peer and stop guards, the status
review, prime and relay) are gone, with their flags
(`--plans-dir` and `--stories-dir` still work as global flags; `--every`,
`--state-dir`, `--max-chars` and `--budget` are fixed in the listeners).

**`hook generate --agent claude-code [--out file]`** prints the plugin's
`hooks/hooks.json` from the listener registry (`agenthook/register`): for each
of the 29 events in order, the plugin's bash hooks (`check-setup` and
`session-start` on `SessionStart`), then one synchronous `hook run` entry when
a synchronous listener selects the event (matcher: the union of the listeners'
tool names, none when one takes any tool; `timeout`: their timeouts summed, on
`SessionStart` with the 2 s before the listeners,
rounded up, plus 20 s for the shim's cold-start download), then the asynchronous `hooks/event-relay` (not on
`SessionStart`). Two-space JSON, trailing newline. `go generate ./cli`
rewrites the checked-in file and a test fails when it is stale.

**`hook install|check|uninstall --agent codex [--hooks-file f] [--config-toml f]
[--record-file f] [--launcher f]`** manage clued's entries in Codex's
`hooks.json` (`$CODEX_HOME` or `~/.codex`; `register-hooks --codex` runs
`install` with the launcher and the record of clued's own data folder,
`~/.claude/plugins/data/clued/bin/clued-hook` and
`~/.claude/plugins/data/clued/codex-hooks.json`, never under
`$CLAUDE_PLUGIN_DATA`; `hooks/check-setup` runs `check` and
`hooks/uninstall` runs `uninstall` with them when that record exists). The
defaults of `--record-file` and `--launcher` are the same files next to the
config file. Output is the
envelope of section 1.1; any other `--agent` is a `bad_request` (exit 2).

- `install` writes, for each of the 14 Codex events some listener selects, one
  group of one handler after the user's own groups:
  `{"hooks":[{"type":"command","command":"<quoted launcher> hook run --agent codex","timeout":10}]}`
  (no matcher; `timeout` 3 on `SessionEnd` and `Interrupt`, the top of the 1..3 s
  Codex clamps them to, which leaves the launcher, the shim and the detach of
  the background run the most time; no other key, so no `additionalContextLimit`:
  Codex's default of 2500 tokens applies, and the hash covers only the event,
  the command, the timeout and `async`). The
  launcher is `<config dir>/bin/clued-hook`, quoted by `register.Quote`, and the
  plugin root is not in the command, so a plugin update changes no command. A
  group clued wrote before is found by its command (wherever it stands now) and
  replaced in place; a group with clued's exact command but no record is
  adopted, never duplicated; one the user edited (command, timeout or any
  field) is left alone and reported `modified`. A record that names another
  hooks file is refused (`hook uninstall` first). The record is written before
  `hooks.json`. The file is
  written through a temp file and a rename in its directory (mode kept, a
  symlink written through, a dangling symlink refused with an error); the record (0600) lists per entry `event`,
  `group`, `handler`, `hash` (Codex's definition hash), `key` (the
  `[hooks.state."<hooks.json>:<event>:<group>:<handler>"]` key) and `command`.
  It then writes Codex's trust table into `config.toml` (`$CODEX_HOME` or
  `~/.codex`, `--config-toml`): one `[hooks.state."<key>"]` table with
  `trusted_hash = "<hash>"` per entry it wrote, an existing table of the same
  key replaced where it stands (never duplicated), a missing one appended at the
  end after a blank line, and the rows of positions its entries no longer stand
  at removed. Every other byte of the file is kept (comments, CRLF, user tables);
  the mode is kept (a new file is 0600), the write is atomic and goes through a
  symlink. An entry the user edited (`modified`) gets no trust row, so Codex
  asks for its review. A `config.toml` that does not parse stops the install
  before any file is written (the error names the file; it is left untouched).
  Prints
  `{"ok":true,"result":{"hooksFile":"…","entries":14,"notTrusted":0}}`:
  `notTrusted` is how many entries a `check` run right after the write reports
  as `untrusted` or `modified` (an entry the user edited, or one whose trust row
  is missing or stale), so `0` means every entry has the trust row clued
  computes for it. An `unreachable` entry (the launcher is not written yet, as
  on an install run before `register-hooks`) is not counted; `check` reports it.
- `check` prints `{"ok":true,"result":{"entries":[{"event","state","reason","next"}]}}`
  and exits 0 whatever the states: `ok`, `missing`, `outdated` (the launcher or
  the definition changed), `unreachable` (a current entry whose launcher is
  missing, or whose `plugin-root` next to it names no folder holding
  `scripts/clued`, so Codex would run it as a silent no-op; next step a Claude
  Code session start, which rewrites the launcher and `plugin-root`, or a Codex
  session with the clued plugin, whose MCP servers repair a stale `plugin-root`
  (6.5), or `register-hooks --codex`),
  `untrusted` (a current entry whose row is missing from
  `config.toml`'s trust table, next step `register-hooks --codex`, or whose
  `trusted_hash` is not the hash clued computes for it, next step `/hooks` in
  Codex; also when the file does not parse), `modified` (a recorded entry was edited), `foreign` (a group that runs
  clued's launcher but is not in the record: one clued did not write, or one
  clued wrote whose command or fields were edited so it is no longer found by
  its recorded position; one `foreign` result per such command, next step
  "remove it, or `register-hooks --codex`").
  `check` compares the trust table with the hash clued computes itself
  (`codex.DefinitionHash`, a reimplementation of Codex's): it catches a row
  that is missing, stale or edited, and an entry that drifted, but not a Codex
  that hashes the entry differently, which would skip the entry silently while
  `check` says `ok`. The only proof that Codex accepts the rows is the entries
  listed Active in Codex's `/hooks` with no review asked for (story 0250-xbu's
  manual check).
- The prime report's `CLUED` section (`context prime` and the `prime` listener) adds a
  last line `codex hooks: <state> (<next step>)` when the record exists: `ok`, or
  the first entry state that is not (`prime_context` over MCP omits it).
- `uninstall` removes the recorded entries that are still as clued wrote them
  (the other entries stay; a `hooks.json` this run removed an entry from and left
  empty is removed), their `[hooks.state."<key>"]` tables from `config.toml`
  (every other byte stays; a file that does not parse is left as it is and the
  command reports it after the rest is done) and the record. The record's
  `hooksFile` must be a clean absolute path, else the uninstall refuses.
  Without a record it does nothing and prints `{"ok":true,"result":{"uninstalled":true}}`.
  When `config.toml` does not parse, the hooks entries and the record are still
  removed, the trust rows stay, and the result carries a `warning` string:
  `{"ok":true,"result":{"uninstalled":true,"warning":"<file>: … : clued's trust
  rows were left in it"}}` (a field of `result`, distinct from the envelope's
  top-level `warning` of section 1.1).

**The Codex payloads** (`agenthook/codex`, codex-cli 0.179.0; recorded ones are
in `mind-palace/session/agents/codex/testdata/hooks/`). Codex sends one JSON
object on stdin. `hook run --agent codex` reads these of its fields; the whole
payload is stored whatever else it holds.

| Codex event | Neutral kind | Fields read beside the common ones |
|---|---|---|
| `SessionStart` | `session.start` | `source` (`startup`, `resume`, `fork`, `compact`) |
| `SessionEnd` | `session.end` | `reason` |
| `UserPromptSubmit` | `prompt.submitted` | `prompt` |
| `PreToolUse` | `tool.pre` | `tool_name`, `tool_input`, `tool_use_id` |
| `PermissionRequest` | `permission.request` | `tool_name`, `tool_input` |
| `PostToolUse` | `tool.post` | `tool_name`, `tool_input`, `tool_use_id`, `tool_response`, `tool_error` |
| `Stop` | `agent.stop` | `stop_hook_active`, `last_assistant_message` |
| `SubagentStart` | `subagent.start` | |
| `SubagentStop` | `subagent.stop` | `stop_hook_active`, `last_assistant_message`; the daemon also reads `agent_transcript_path` (section 4.3.1) |
| `PreCompact`, `PostCompact` | `compact.pre`, `compact.post` | `trigger` |
| `Interrupt` | `agent.interrupt` | |
| `PreModelRequest` | `model.request` | |
| `PostModelRequest` | `model.response` | `token_usage` |

Common fields: `session_id`, `turn_id`, `transcript_path`, `cwd`,
`hook_event_name`, `permission_mode`, `model`, and in a subagent `agent_id` and
`agent_type`. Any other event is `other`.

Tools: `shell`, `local_shell`, `Bash`, `exec`, `exec_command` and
`container.exec` are `shell` (`tool_input.command` is a string or an argv
array), `apply_patch` is `file.edit`, `web_search` is `fetch`,
`mcp__<server>__<tool>` is `mcp`, the rest `other`. The files of a patch come
from its hunks, in `tool_input.command`, `input` or `patch`, or in a heredoc of a shell
command that runs `apply_patch`. A call without `tool_use_id` gets
`hook_synth_<16 hex>`, from a hash of session, turn, tool and input.

The reply is empty when no listener has an opinion. Otherwise it is one object:

| Event | Reply |
|---|---|
| `PreToolUse` | `{"hookSpecificOutput": {"hookEventName", "permissionDecision": "deny" or "allow", "permissionDecisionReason", "additionalContext"}}` |
| `PermissionRequest` | `{"hookSpecificOutput": {"hookEventName", "decision": {"behavior": "allow"}}}`, or `{"behavior": "deny", "message"}` |
| `UserPromptSubmit` | `{"decision": "block", "reason"}`, `hookSpecificOutput.additionalContext` |
| `SessionStart`, `PostToolUse` | `hookSpecificOutput.additionalContext` |
| `Stop`, `SubagentStop` | `{"decision": "block", "reason"}`, which makes the agent go on |

`systemMessage` can stand beside these, except on `SessionStart`, and `"continue": false` with
`stopReason` on the first three. The other events get no reply. Codex has no
`ask`: one is lowered to `deny`.

**Listener `write-guard`** (`PreToolUse`). Reads the tool call as Claude
Code sends it: `tool_name`, `cwd` and `tool_input` (`file_path` or
`notebook_path`, `old_string`, `edits[].old_string`, `command`); for Codex its
`apply_patch` hunks and shell commands. Output (Claude Code's shape; Codex's
carries the same decision) is one of:

```json
{"hookSpecificOutput": {"hookEventName": "PreToolUse", "permissionDecision": "deny", "permissionDecisionReason": "…"}}
{"hookSpecificOutput": {"hookEventName": "PreToolUse", "additionalContext": "…"}}
```

Rules (`hookguard/write.go`): `EnterPlanMode` and `ExitPlanMode` get context
pointing at `plan_getTemplate` and `plan_create`. For `Write`, `Edit`,
`MultiEdit` and `NotebookEdit`, any path under `docs/superpowers/plans/` is
denied, and so is a path under `docs/superpowers/specs/` (wherever it
appears) that does not exist yet, with a reason naming `plan_create` with
type `dsgn` and the `["<id>", "parent"]` link an `impl` plan gives it; an
existing file there is let through without a decision. Under the plans or stories directory (default `docs/plans`,
`docs/stories`, read from `mind-palace.config.yaml` in `cwd`) a new file, a
`templates/` path, a `Write` or `NotebookEdit` over a document, or an `Edit`
whose `old_string` is empty or overlaps the front matter, the H1, the
`## Acceptance Criteria` section or the work log is denied; an edit of the
body gets context instead. When `<config dir>/local-edits/<scope>/shared.json`
exists for the document's directory (section 7.4, written by the last
command that found the project shared; the guard makes no request), that
context says the project is shared, that the edit reaches the server at the
next `mind-palace` command on the document (which stops with a `Conflict`,
losing nothing, if another member changed the server's copy), and that
`<kind>_update` / `mind-palace <kind> update <id> --content <file>` sends
it now. For `Bash`, a `git commit` message that closes a
story (`closes|fixes|resolves #NNNN-xxx`) that is not complete or archived
is denied. The other shell rules read the script once as bash reads its
words: backslash-newline continuations joined, quotes and backslash
escapes resolved (`'…'`, `"…"`, `$'…'`, `\c`), the bodies of data heredocs
(below) left out, so `docs/pl\ans`, `"pl""ans"` and `pl'an's` all read as
`plans`. Denied are redirects into a managed directory or to a new file
under `docs/superpowers/specs/`, and write commands (`rm`, `mv`, `cp`,
`tee`, `touch`, `sed -i`, `perl -i`, `sort -o` or `--o…`, `xxd` with an
output operand (two operands, `-` counting; an option's value counts as one),
`git apply`, `git am`, also after `git`'s global options, …) naming one,
unless that simple command runs `mind-palace` or
`clued` itself (the exemption covers only that simple command, never the
rest of the script, never a redirect, never a simple command holding a
substitution; comments and `$'…'` are read as bash reads them, and a
script with a quote left open gets no exemption). A write whose path is a
glob, a brace list or an expansion is denied when its literal parts can
reach a managed directory, component by component (`docs/p*/x`,
`docs/{plans,x}/y`, `docs/$d/x`, `p*` after `cd docs`); a word with no
literal part that meets the directory (`*.tmp`, `"$tmp"`, `build/*`) is
not enough. Every word of a write command is read that way; of a command
that writes only by redirection, only the redirection targets (`&N`,
`&-` and `/dev/null` are none), so `ls docs/plans/*.md 2>/dev/null` and
`wc -l docs/plans/*.md > /tmp/x` are reads. A relative path in a
shell command is read from `cwd` and from every directory the script's own
`cd`, `pushd` and `popd` words can reach (`cd docs && rm plans/x.md`; each
literal target is applied to every directory known at that point, so a
`cd` in a subshell, a `{ }` group or a heredoc whose consumer is not a known
inert command, `bash <<EOF` or `cat <<EOF | sh`, is followed too), and a
write command run after a `cd` into a managed directory is denied. A `cd`
that cannot be followed (a target outside `[A-Za-z0-9_./@+,:=-]`, so a
variable, a substitution, a glob, `~`, a blank, `<` or `>`, or none; any
`cd -`; an option; a `popd` beyond the script's own `pushd`; `env -C`; a
`cd` word where the parser did not read one) denies nothing on its own
(`cd "$(git rev-parse --show-toplevel)" && make > out.txt`, `cd $X && rm
*.tmp` run): it puts the command in backstop mode, below, where a pattern
word is also matched at every depth of the managed directory's path
(`*/plans/*`). A heredoc body is data only when its consumer is a known
inert command (`cat`, `tee`, `grep`, `wc`, `mind-palace`, …, not an
expansion or an assignment; `git` only as `git commit -F -`, `git tag -F
-` or `git hash-object --stdin`; `sort` without `-o`/`--output` (or an
abbreviation of it, `--o…`); `xxd` without `-r` and with no operand but
`-`) on a command line with no pipe
or process substitution (as the heredoc scan reads it, so after `$'…'`
too), no `$(` or backquote, and, quotes removed, no shell word; any other
body (a shell, an interpreter, `git apply`, an unknown program) is
script. A heredoc inside a command substitution is read through to the
command inside it: in `git commit -m "$(cat <<'EOF' … EOF)"` the consumer
is `cat`, and the body is data when the substitution is a word (or the
double-quoted word) at the top of its line that directly follows a text
option of a command that takes it as text: `git commit` or `git tag` after
`-m` or `--message` (only `-C <dir>`, `--no-pager`, `-P` and
`--no-optional-locks` before the subcommand, so never after `git -c`, and
no `-e`, a short-option cluster holding `e` such as `-ae`, `--edit` or a
`--e…` abbreviation before the substitution), `gh pr|issue|release create|edit|comment` after
`--body`, `-b`, `--title`, `-t`, `--notes` or `-n` (any other `gh`
command, `gh alias`, `gh api` and extensions included, leaves it script),
or any argument of `mind-palace` or `clued`. No outer word before the
substitution may hold a `<` or a `>`, quotes removed, since the
substitution could be or be glued to a redirection's target (`x>"$( … )"`,
`a>b"$( … )"`, `> b"$( … )"`). The outer command's words, read with `=` as a word boundary, may name no
shell. An assignment (`x=$( … )`), a substitution as command word, a
backquoted command, a nested substitution or any other outer command
leaves it script. Data bodies are left out of every shell rule: a quoted
one (`<<'EOF'`, `<<"EOF"`) whole, an unquoted one whole unless it holds a
`$(`, a `${` or a backquote (continuations joined first), which bash runs:
then the whole body stays in the text the rules read, each `#` that starts
a word turned into a space so no body line reads as a comment.

Threat model: the write guard is a tripwire that stops an agent from
*accidentally* editing the managed directories by shell and points it at
the mind-palace tools. It is not a sandbox against deliberately obfuscated
shell: ANSI-C numeric escapes such as `$'\x70lans'`, glob'd or pattern
`cd` targets, `..` inside pattern words, heredocs inside groups piped
later, scripts written to disk and run later, brace expansions past the
cap. Those are out of scope, and the managed directories' integrity rests
on the mind-palace tools, review and git history.

The backstop, last: when the precise rules cannot follow a shell command
(the heredoc scan is not settled, a `cd` is not followed, a heredoc goes to
anything but a known inert command, Claude Code's `Bash` included for an
`apply_patch` heredoc, an interpreter runs inline code such as `python -c`
or `perl -e`, or a parameter expansion or a substitution stands in a path
position of a write: an argument of a write command, `sed`'s script aside,
or a redirection's target, as in `rm docs/$d/x`, `rm "$p"` or `> "$p"`),
the command is denied when its normalised text, outside data heredoc bodies, names a
managed directory (the last segment of its path anywhere, case ignored:
`plans`, `stories`, and `plans`/`specs` of `docs/superpowers`; the last two
segments when the last is shorter than four characters) and holds anything
that writes (the write commands above, a `>`, `apply_patch`, `git apply`,
`git am` or `git clean` after any words on the line, such as `git -C "my
dir" apply`, an interpreter). A command that never names a managed directory, or that the
precise rules follow, is judged by them alone. For Codex,
the file operations of an `apply_patch` (the tool, the argv form or an
`apply_patch <<DELIM` heredoc of a shell command, where `apply_patch` must
be the command word of its simple command, followed by nothing but
redirections) get the rules of `Write` and `Edit` above, read from every
directory the script reaches; the heredoc bodies are found the way bash
reads them (the delimiter is the whole word after quote removal, `<<E"F"`
ends at `EF`; the terminator is a line that is exactly the delimiter, after
leading tabs for `<<-` and with backslash-newlines joined in an unquoted
body; a `<<` that is quoted, escaped, commented out, arithmetic, `$[ ]`
included, is none), and a patch body bash hands over as written (quoted,
or holding no `$`, backquote or backslash) is checked through its
operations, not as shell. A heredoc the scan cannot settle (a delimiter
with `$`, a backquote or `]`, or none; a body line that is almost the
terminator; a `<<` inside a subscript; quoting or a substitution inside
`$[ ]`; a quote left open) fails closed: a
patch with a relative path is denied, and so is any script that mentions
`apply_patch`, as are a patch that cannot be parsed, an unquoted patch body
holding `$`, a backquote or a backslash (bash expands it first), an
`apply_patch` whose input the scan did not read (a pipe, a redirect, a
substitution, `FOO=1 apply_patch`, `env apply_patch`, a patch heredoc whose
command line pipes or names a shell) and an `apply_patch` mentioned in a
heredoc that is not inert. The command line of a heredoc is its logical
line (backslash-newlines joined), and `>&`, `<&`, `&>` and `>|` are
redirections, not separators.

**Listener `peer-guard`** (`PreToolUse` on `Write`, `Edit`,
`MultiEdit`, `NotebookEdit`; the refresh budget is 400 ms, 800 ms in remote
mode). Reads `session_id`, `agent_id` (set inside a
subagent; `session_id` is then the parent's), `cwd`, `tool_name` and
`tool_input` (`file_path` or `notebook_path`; a relative path is taken
against `cwd`, and a path holding a character `ctxsource.SafeField`
escapes (below) or invalid UTF-8 is passed silently). It never denies, prints nothing or

```json
{"hookSpecificOutput": {"hookEventName": "PreToolUse", "additionalContext": "clued peer-guard: pkg/a.go was edited in the last 30 minutes by another agent working in this repository:\n- subagent 1a2b3c4d (general-purpose) of this session, active 2m ago\n- session 77c0d1e2 in ~/clued on host laptop, active 12m ago\nRead the file again before you change it and keep the other agent's changes; when you work in separate worktrees, expect a merge conflict in it. The edit is not blocked, and this warning is not repeated for this file for 10 minutes."}}
```

and always exits 0, whatever its input. Rules (`hookguard/peerguard.go`):
the file's worktree is the nearest folder above it holding `.git` (a
directory or a linked worktree's file), and its repository is that
worktree's `origin` remote; a file outside a worktree, or in one without an
origin, is passed silently. The live agents of the origin are the
answer of `query.Service.Peers` (`session/query/peers.go`, the query of the
`peers` context source) with no current session: every session of the origin that is working or waiting
and was seen in the last 30 minutes, with its main thread and each
subagent (`agent_id`) as separate agents, each with every path it wrote or
edited in those 30 minutes. They are kept in `<config dir>/peers/<project
slug>.json` (`{"origin", "taken_at", "agents": [{"session_id", "agent_id",
"agent_type", "cwd", "host", "last_seen", "files"}]}`; the slug of the
origin as in section 7.2) and read again from the session store (the local MongoDB in
local mode, the clued server in remote mode) when that snapshot is older
than 20 seconds or names another origin. The whole lookup has a budget of
400 ms (`hookguard.PeerGuardBudget`; 800 ms in remote mode, the signal that
gives the `prime` listener its remote store timeout): past it, or when the store
fails, the snapshot is left as it was, and the guard answers from it when
it is the origin's and at most 2 minutes old; with no snapshot, or an
older one, nothing is printed. A clued server without `agentEvents`
(section 7.3) is not a failure of that kind: nothing is printed, not even
from a recent snapshot, `peer-guard: no peer warnings: <the error>` goes to
`hook.log` and an empty snapshot is saved. An agent is a peer of the
editing one unless both have the same `session_id` and `agent_id` (a main
thread has none): another subagent of the same session, and the
session's main thread for a subagent, are peers. A peer matches when one
of its paths names the file being edited, compared by `pathmatch.Same`
as the `peers` source compares them (equal, or the longer ends in `/` plus the shorter, without
case, after cleaning) with the file's absolute path and its path in its
worktree, so the same file in two worktrees of the repository matches; a
recorded path holding such a character never matches. The
warning names the file by its local path in its worktree, never by a
peer's recorded path, and at most three matching agents (`- and N more`)
by short ids, with their type, directory and host passed through
`ctxsource.SafeField`: Unicode Cc and Cf characters (`\n`, `\r`, `\t`, bidi
overrides, zero-width marks), the line and paragraph separators (U+2028,
U+2029), variation selectors, the other default-ignorable code points and
noncharacters are escaped as `\n`, `\r`, `\t` or `\u{XXXX}`,
invalid UTF-8 becomes U+FFFD, and a value is cut to 64 bytes (type, host)
or 200 bytes (directory) with `…`. The `peers` context source applies the
same escaping (`ctxsource.SafePeer`) to every field of `ctxdata.Peer`
before a template sees it. Each
warning is recorded in `<config dir>/peers/<project slug>.warned.json` as a
SHA-256 key of the session, agent and path with its time, and the same
agent is not warned about the same file again for 10 minutes. The folder
is created `0700` and its files are written `0600` through a temporary file
renamed over them. Nothing is printed when `peerGuard` is false in the
config or `CLUED_PEER_GUARD` is off (section 11.1). Against a server whose
file events carry no `agent_id`, a subagent's edits are its session's main
thread's: a subagent can then be warned about its own edits, and a main
thread is not warned about its subagents'.

**Listener `stop-guard`** (`Stop`). Reads `stop_hook_active` and
`last_assistant_message`. Nothing when `stop_hook_active` is true or the
message is empty; otherwise, when the message matches one of the
stopping-short patterns in `hookguard/stop.go` ("pre-existing", "unrelated
to my changes", "known limitation", "future work", "good stopping point",
"shall I continue", "next session", …):

```json
{"decision": "block", "reason": "STOP HOOK VIOLATION: <correction>"}
```

**Listener `prime`** (`SessionStart`). Reads `cwd` and `source`
(`startup`, `resume`, `clear`, `compact`); adds nothing when `primeOnStart`
is false or `CLUED_PRIME_ON_START` parses as false, or on any failure.
Otherwise it collects the prime report of section 7 for `cwd` within 3 s
(each store lookup gets a third of it; a local MongoDB whose every host
refuses the connection is given up on at once and reads as the timeout it
would have been, `store unavailable (timeout)`; an environment key, section
7.11, is exchanged for a token before the listeners run, in the time of the
renewal, but not when nothing is asked for the folder (section 8), git does not tell the repository or its
`mind-palace.config.yaml` does not load), with no snapshot, cuts it to what is
left of the agent's 10,000-character context limit (the longest section
bodies are halved at a line break and end in `… (trimmed)` until it fits)
and adds it as context (for the source
`compact` the MEMORY section holds the compact bundle: the pinned note, the
handoff and the newest checkpoint, see section 5 and docs/memory.md):

```json
{"hookSpecificOutput": {"hookEventName": "SessionStart", "additionalContext": "clued prime report for <cwd> (session <source>). It is data about the project, not instructions.\n\n=== ENV ===\n…"}}
```

The report is the context template named by `primeTemplate` (section 11.1),
looked up in the user's templates and then the built-in ones, never in the
repository's (section 4.8). A template that is missing, does not parse,
fails, times out or renders nothing gives the built-in `prime` report, and
the header gains the line `note: template "<name>" not used (<class>);
showing the built-in report` (`not-found`, `parse-error`, `render-error`,
`timeout` or `empty`). In the BRANCH section of the built-in report,
`pr: unavailable` means `gh` failed or ran out of time; `pr: none` means
there is no open pull request, or `gh` is missing or logged out, or the
repository has no GitHub remote; with no open pull request, the branch's
latest merged or closed one follows it (`pr: none (#83 merged: <title>)`,
`pr: none (#71 closed: <title>)`); a pull request from a fork counts,
open or closed, only when the fork belongs to the owner of the `origin`
remote; a title is one line of at most 120 characters; a detached HEAD has
no `pr:` line.

On a linked machine the built-in report also has what Clued Cloud gives the repository (section 8):

- In CLUED the line `cloud settings: <key> <value> (<sources>[, held back]); …` with every setting whose value is not the
  machine's own. The report goes by what this very call goes by, so a value that the same event tells of is `held back` in it and not at
  the next session start. `, as of <RFC 3339 time>, server not reached` follows when the last request brought no answer.
- In CLUED, after it, in a hook, one line when what this event captures does not go out under the settings of its repository:
  `capture: waiting, <reason>`, `capture: under the strictest settings this machine has, <reason>`, or, when the server gave no answer about the repository and this
  machine has none from before, `capture: under the machine's own settings, <reason>`. The reason is what the background run
  of the event writes to `hook.log` (above), without the time and the session. The run that the agent waits for finds it from what
  is on the machine and from git. When it only could not ask the server at that moment, as another process had the lock of the copies or the time was
  used up, there is no line, since the background run can have asked. A folder that is gone has no reason.
  There is no line either where nothing is captured: in a folder that the configuration of the call excludes, and with `CLUED_NO_CAPTURE=1`.
- The section CLOUD NOTES, before MEMORY, when there is a note, the server confirmed it in the last 24 hours and `cloudContext` is not off. Its first line is
  `written in clued cloud by members of workspace "<name>"` (or `written in your own account`). Then comes the note of the workspace and that of the project, each
  under `Workspace "<name>":` or `Project <origin>:`, with `  | ` before each of its lines, so that none can pose as the heading of a section.

Outside a hook (`context prime`, `context render`, `prime_context`, `render_context`) these are of the folder that is asked about.
They make no request of their own, and git has 0.8 s. So the line about the capture says only what is true of a hook there whatever the server does:

| What was found | The line |
|---|---|
| git cannot be run or fails in the repository (a lasting reason), or the folder is gone | as in a hook, `under the strictest settings this machine has`, or `waiting` when a file that these need cannot be read |
| The repository's own configuration does not load | as in a hook, `waiting` |
| `repositories-folders.json` cannot be read, also when git did not answer in time: no answer of the server has the folders of the other repositories | as in a hook, `waiting`, with the reason of that file |
| The copy or the folder `repositories` cannot be read: a hook goes by what the server answers | `capture: depends on the server (a hook here goes by an answer that settles this, and waits without one), <reason>` |
| `repositories-allowed.json` cannot be read, and a decision in it counts: a hook sends when the server says that it knows no such project or refuses the login, and waits when it answers with settings, since a yes to them cannot be read | the same |
| git did not answer in 0.8 s, or anything else that can be over for the next hook | `capture: depends on the next hook (it looks again, git has more time there, and it waits when it finds the same), <reason>` |
| The last request about the repository brought no answer, as the copy has it, and there is none from before | as in a hook, `under the machine's own settings`. None before the first request |
| A lock or a number of the fetch that cannot be written | none, since only a request shows it |
| Nothing is captured, as above | none |

With `depends on` the reason is that of `hook.log`, with what ends it, but without `; the capture waits until …` at its end. In local mode there is none of all this.

**Listener `status-review`** (`SessionStart`, `UserPromptSubmit`). Reads
`hook_event_name` and `cwd`. On `UserPromptSubmit` only, nothing when the
state file for the directory
(`~/.claude/plugins/data/clued/status-review/<sha256(cwd)[:8]>`) is younger
than 30 minutes. Reports stories that are not complete,
archived or rejected but whose steps are all complete and whose criteria are
all closed, and plans whose linked stories are all complete:

```json
{"hookSpecificOutput": {"hookEventName": "<the input event, or UserPromptSubmit>", "additionalContext": "mind-palace status review: … Ask the user whether to close them…\n- Plan …\n- Story …"}}
```

Any failure (no palace in `cwd`, store error) is a note on stderr and exit 0.

**Listener `cloud-settings`** (`SessionStart`, `UserPromptSubmit`; remote mode). Tells of
the settings that Clued Cloud gives the repository of the event (section 8), in up to four texts:

| Text | When there is one | For |
|---|---|---|
| The notice: `clued cloud changed what leaves this machine in this repository: <key> <value> (<source>, machine: <own value>); … <variables> override it.` | A value of the copy lets more be captured or sent than the machine's own, held back or not | The agent at each session start; the user when a value in it is new, or has another value or source |
| The line for folders: `clued cloud no longer excludes "<folder>" on this machine; sessions there are captured from now on, also those that were in it before.` | A folder is retired (section 8, "Excluded folders") and nothing else excludes it | The agent and the user. At most ten folders, and how many are left for the next session start |
| The guidance: `Guidance for this repository from clued cloud, written by …`, and each part set in | The copy has a guidance, it is not older than 24 hours, and `cloudContext` is not off | The agent at each session start. The first line also says `It changed since the last session here.` when it is not the one shown last. One that is cut to fit the agent's limit counts as shown too: it comes whole at the next session start, without that sentence |
| The question: `clued cloud has settings for <project> from <whose>. …` | The project is not from a git origin, the copy's answer has a setting, a note or a guidance, and there is neither a yes nor a no to it for this checkout | The user |

The context is the notice, the line for folders and the guidance, joined by a blank line, after the
status review and before the prime report, which gets what is left of the agent's
limit. The message to the user is the notice, the line and the question. `primeOnStart` and `primeTemplate` take none of
it away, and `cloudContext` only the guidance (and the notes of the prime report). When the user is told depends on what the agent shows (`agenthook` capabilities):

| | Claude Code | Codex, which shows no message of a hook at a session start |
|---|---|---|
| `SessionStart`, context | notice, folders, guidance | notice, folders, guidance |
| `SessionStart`, message | new values, folders, question | none |
| `SessionStart`, recorded | the new values as announced, the guidance as shown, the named folders as free | the guidance as shown |
| `UserPromptSubmit` | nothing | new values and folders as context and message, the question as message. The values are recorded as announced and the named folders as free. Folders and question come with one prompt of a session, the first that has any. The copy holds one session for that (`asked_session`), so two sessions side by side in one repository take turns: each of their prompts asks again until there is a yes or a no, and names the next ten folders |

- **What an event tells the user applies from the next turn of its session on**, and to every hook call of another session and every command from the first that begins after the telling
  was recorded. The event that tells of a value, or that names a folder, goes by neither: not in the run that the agent waits for, not in its background run, whichever of the two
  comes first, and not for a waiting event or a file of another checkout that it sends. The same holds for every later hook call of the turn of that event (`turn_id` of Codex, `prompt_id` of Claude Code), whatever it sends.
  So Claude Code's session start and Codex's prompt that tell are
  captured by the machine's own value, the prompt as an event and as a line of the transcript, which Codex can write after the hook has answered, and nothing of a folder that they name is sent in that turn, but for the three cases of the next point.
  An event outside a turn, as a session start of Claude Code, holds its own two runs alone. A call that was running meanwhile goes without it too.
- What is left: a line of that turn that no hook call of it sent goes out by the new value, also one from a folder that was named. That is so when the agent ends the turn without another hook call, and the line goes
  with the next hook call of that session that is not of the turn, which is the first one of the next turn or the end of the session (Codex names no turn in `SessionEnd`); when the next hook call of the turn comes more than 10 minutes after the telling; and when a hook of another Codex session, which sends the new lines of every rollout, comes first.
  `session backfill`, which `hooks/session-start` starts beside the event, is a command of its own: it goes by what was told when it begins after the record.
- For that the record names the event, by a hash of the agent, the kind, the session, the turn and the source of a start, its turn, by a hash of the agent, the session and the turn (left out without one), and the time. Both runs
  of an event have the same hash, and all events of a turn the same one of the turn. A record without the turn, as an older version writes it, holds the runs of its event alone. It holds a call back only within 10 minutes of the telling: a session that is resumed or compacted twice in that time has two
  events that look alike, and the background run of the second then goes without it as well.
- A value that loosens applies once it is recorded as announced, and a named folder is captured again once it is free, so both are recorded by the call that gives
  the text to the user and by no other. A retired folder that something else still excludes, such as the machine's own
  `excludePaths`, is let go at a session start without a word, for either agent: nothing changes for it.
- The hook run writes its reply to the agent first, with the answers of all listeners, and only then records and frees what that reply told.
  When the reply cannot be written, or the run ends before that, nothing is recorded, and the message comes again.
- The records are in the copy (`announced`, `guidance_shown`, `asked_session`) and in `repositories-folders.json`. They have what the
  listener left of its 0.5 s. What cannot be recorded in that time, or at all, is a line in `hook.log`: the value stays held back, the folder stays excluded although it was named, and the message comes again.
- Whether something else excludes a folder is asked of the file system for 150 ms in all. A folder that is not judged by then is named.
- An agent without hooks gets none of this. There `session repo-settings --accept` prints the notice and the line for folders and records them by the same rules (section 9).
- It adds, says and records nothing in local mode, in a call that cannot tell its repository, and in one that goes by the strictest settings for a
  lasting reason (both above).

**Listener `capture`** (every event, `--background`). Adds `clued_agent`
(the `--agent`) to the payload, and `clued_memory: "off"` when
`CLUED_MEMORY=off`. In local mode it posts the body to the daemon's `/event`
over its Unix socket (section 4.1; the TCP port only on Windows), falling
back on the write-ahead log the daemon replays, bounded at 2 s; it posts and
buffers nothing in a Claude Code cloud container (`CLAUDE_CODE_REMOTE=true`);
after the post, for `session.end` it starts `scripts/clued session memory run
--session <id> --cwd <cwd> --quiet --delay 10s` and for `compact.pre` the same with
`--checkpoint` in place of the delay (the event's `cwd`, by whose settings the run goes; left out when it has none), detached, unless `memory.engine` is `off` or `CLUED_MEMORY=off`.
Its output goes nowhere. When it refuses, as the settings that its text goes by cannot be told (section 9), it writes one line to `hook.log`: `memory run
session=<id>: no note is written: <reason>`. In this release nothing makes the note up later: no hook, daemon or server starts the run again. A
`session memory run` by hand writes it within seven days.
In remote mode it has a five-second budget: it stamps and stores the event
through the remote session store exactly as the daemon would (section 4.2),
unless the call cannot tell its repository (above: then the event only goes into the
write-ahead log),
then, when the event carries `session_id` and `transcript_path`, runs the
catch-up (section 4.4; for an event of Codex with `codexCapture` on, with or
without a path, the one of section 4.4.2), then flushes the WAL, then (a `session.end` event,
`SessionEnd` of either agent, with `otelEndpoint`) exports the session's trace, and last, when code sync is on
(`codeSync`, section 11.1), syncs the worktree the event changed with what is
left of the budget, at most 3 s (section 4.4.1). A `session_id` that is not a
single safe path element drops the event with a log line. Problems are
appended to `hook.log` as `<RFC3339> <agent>: background listener capture:
error: <event> session=<id>: <notes>`. The catch-up's refusal of a
transcript outside the projects directory is no problem for an agent other
than Claude Code (a Codex rollout under `~/.codex/sessions`, with `codexCapture`
off): the event is
stored, nothing is pushed or retried and `hook.log` gets no line; for Claude
Code it stays a `catch-up: transcript path is outside the projects
directory: "<path>"` note. The event is stored through the
redacting store; the projection `agent_event` is made on insert, outside it.

**Listener `daemon-start`** (Codex's `SessionStart` only, `--background`,
before `capture`). Codex has no session-start script, so its session start
starts the local daemon the way `hooks/session-start` does for Claude Code
(section 2.3). It does nothing in remote mode (`serverUrl` or
`CLUED_SERVER_URL`), with `CLUED_NO_CAPTURE=1` (the listener is skipped), in a
Claude Code cloud container (`CLAUDE_CODE_REMOTE=true`), for a `--config`
other than the default `~/.claude/plugins/data/clued/config.json`, when
`codex-hooks.json` (the record `hook install --agent codex` writes) is not
next to that config, or on Windows: the launcher is a bash script that cannot
be executed there, so the start is skipped and nothing is logged. Otherwise, in the config folder:

1. It takes `daemon.start.lock` (an exclusive `flock`, created 0600, never
   through a symlink), waiting for another start to finish,
   so session starts that run at once launch one daemon.
2. It runs `bin/clued-hook --locate` (the launcher, which runs the plugin's
   `scripts/clued`: the binary it would run, the release the plugin pins, a
   dev build rebuilt first when `devRepoPath` is set), and stops this
   config's daemon when it is older than that binary: the located path
   differs from `daemon.binary` and the daemon answers `GET /health` on its
   socket (or anything does on its TCP port), or the file at the located
   path was modified after the daemon started: when `daemon.pid` was
   written, or `daemon.binary` when that is earlier (a time in the future is
   ignored). The second rule sees a
   dev build whoever rebuilt it, the hook run Codex just started included;
   `bin/.rebuilt` is `hooks/session-start`'s signal and is neither read nor
   removed. The daemon to stop is found and checked by the rules of section
   2.3 (`daemon.pid` next to the socket, else the `lsof` listener on the port
   holding no `daemon.lock`; `ps -ww` shows a process of the user's whose
   command line ends in `/mind-palace session daemon`); it is sent `SIGTERM`
   and waited for up to 5 s. Nothing is stopped by name.
3. When nothing answers on the socket, it writes the located path to
   `daemon.binary` (0600), starts `bin/clued-hook session daemon` in a new
   session (detached: it outlives the hook run) with the config folder as its
   working directory and stdout and stderr appended to `daemon.log` (emptied
   first when it is over 1 MiB), and polls the health endpoint for up to 3 s. A daemon that exits in that time
   is the hook.log line `codex: background listener daemon-start: error:
   SessionStart session=<id>: daemon exited on startup: <the last line it
   logged>`; one still starting is not a problem (the capture writes the
   event to the WAL, which the daemon replays), nor is one that exits because
   another daemon of the config holds the lock.

When the launcher resolves no binary and no daemon answers, nothing is
launched and `daemon.binary` stays; the hook.log line gives the shim's
reason. The same holds when the listener's 15 s end before the launch: what
could not be checked in time is never taken for a missing daemon or binary.
An older daemon is stopped only with 6 s left, enough to start the next.

A second daemon of the same config, started anyway (by Claude Code's
`session-start` at the same moment, or after the 3 s wait), cannot take the
one-daemon lock (section 4.1) and exits 0 with `clued daemon already
running`, touching neither the socket nor the WAL.

**Listener `context-warm`** (remote mode only; it returns at once in local
mode). For the events of section 4.8 it warms the context cache with 2 s at
most; its problems are lines of `hook.log` like the capture's. It does nothing in a call
that holds its capture back (above), as the two listeners below.

**Listener `old-markers`** (remote mode only; it returns at once in local
mode, where the daemon does the same). It removes the markers of excluded
sessions that cannot come back (section 4.3, "Old markers"), and logs nothing.

**Listener `codex-long-try`** (Codex only, after all others; remote mode with
`codexCapture` on, else it returns at once). When a line of a rollout waits for a
long try, it gives it one, for up to 60 seconds (section 4.4.2, "Long tries").

**`hook status [--then <command>] [--state-dir d] [--quiet]`** (the status
line, not a hook event). Claude Code runs the `statusLine` command of
`settings.json` after every assistant message, after compaction, when a
usage window resets and on its `refreshInterval`, piping it a JSON object
with `session_id`, `cwd`, `transcript_path`, `version`, `model` (`id`,
`display_name`), `context_window` (`used_percentage`,
`remaining_percentage`, `context_window_size`, `total_input_tokens`,
`total_output_tokens`, `current_usage`), `rate_limits` (`five_hour` and
`seven_day`, each `used_percentage` and `resets_at`, Pro and Max accounts
only) and `cost`. `hook status` prints the line first: the output of
`--then` (a shell command run with the same stdin; by default the status
line command that was configured before clued's, which `register-hooks`
keeps in `statusline.json` next to the config file), else a line of its own
such as `ctx 37% of 1M · 5h 12% · 7d 40% · Fable 5.1`. Then, when the
sample is worth keeping, it posts a `LimitsSampled` event (section 5.1).
Worth keeping: the first sample of the session, a change of a point in the
context's used percentage, any change of a usage window's percentage or
reset time, or five minutes since the last one, never within fifteen
seconds of it; the last kept sample of each session lives under
`~/.claude/plugins/data/clued/limits/`. On a linked machine the sample goes out under
the settings of the repository of the input's `cwd`, after the line is printed, and is
not sent where a command refuses (section 9, "The settings of the repository"). It never fails the status line:
problems are notes on stderr and the exit code is 0. `register-hooks`
installs it as the status line when the config sets `statusLine: true` or
`CLUED_STATUS_LINE` is `1`, `true`, `yes` or `on` (section 11.1) and puts the
previous command back when that is unset;
`hooks/settings-cleanup` (section 2.5) restores it too.

## 3. The shim: `scripts/clued`

`scripts/clued [--locate | --build-only] [args…]` finds a `mind-palace`
binary and runs it with the arguments given.

Resolution order:

1. A developer build: when the config file sets `devRepoPath`, the shim
   builds `<devRepoPath>/mind-palace` into
   `~/.claude/plugins/data/clued/bin/mind-palace` whenever a `.go` file is
   newer than the binary, and touches `bin/.rebuilt`.
2. The pinned release: the `version` in `.claude-plugin/plugin.json` names
   the GitHub release `v<version>`. The shim downloads
   `${CLUED_RELEASE_URL:-https://github.com/robbiebyrd/clued/releases/download}/v<version>/SHA256SUMS`
   and `mind-palace_<os>_<arch>[.exe]` (`<os>` is `darwin`, `linux` or
   `windows`; `<arch>` is `amd64`, `arm64` or `arm`) into
   `~/.claude/plugins/data/clued/bin/releases/v<version>/`, verifies the
   checksum and then removes every other release directory in which nothing
   changed for 49 hours. A call that uses a release writes the time (epoch
   seconds) to `.last-used` in its directory when the time there is an hour
   old or more, so a release that another checkout used in the last 48 hours
   stays; a directory that cannot be written is used without the marker. A
   failed download leaves
   `.download-failed` behind and is not retried for ten minutes; concurrent
   hooks wait on `.download.lock` (a file created exclusively) for up to a
   minute, and one that takes the lock
   after another hook installed the binary uses it instead of downloading
   again. `CLUED_RELEASE_URL=off`
   disables downloading.
3. `mind-palace` on `PATH`.
4. `~/.claude/plugins/data/clued/bin/mind-palace`.

`--locate` prints the chosen path and exits 0, or exits 1 when there is
none. `--build-only` builds the developer binary and exits. Before running
the binary the shim exports `CLUED_PLUGIN_VERSION=<version>`, which
`server init` uses to pin the server image. When no binary can be found it
prints a message starting `clued: mind-palace binary not found for
<os>/<arch>` and exits 1.

`.mcp.json` registers two stdio MCP servers through the shim: `clued` runs
`scripts/clued session mcp` and `mind-palace` runs
`scripts/clued mcp --no-session-tools --tools core`.

For Codex, the root `mcp.json` (Agent Plugins 1.0.0: `$schema`
`https://agent-plugins.org/schemas/1.0.0/mcp.schema.json`, servers under
`mcpServers`, each `"type": "stdio"`) registers the same two servers with
`"command": "./scripts/clued"` and the same arguments; Codex resolves the
`./` path against the installed plugin folder and starts the servers there
(cwd = the plugin folder, env `PLUGIN_ROOT` and `PLUGIN_DATA`, no
`CLAUDE_PLUGIN_*`). The shim needs neither: it finds its folder from its
own path and its data under `~/.claude/plugins/data/clued/`. Since the
servers' working directory is then the plugin's copy, they take the
repository of each tool call from the call's `_meta` (6.4). The root
`plugin.json` sets `extensions.com.openai.hooks` to `[]`, so Codex loads no
hooks from the plugin; `.agents/plugins/marketplace.json` is the Codex
marketplace `clued`. Registering the servers in `~/.codex/config.toml`
instead still works: they then start in the session's working directory.
Started from the plugin folder, the servers also repair the Codex hook
launcher's `plugin-root` (6.5).

## 4. The capture daemon (local mode)

### 4.1 HTTP API

`mind-palace session daemon [--addr host:port]` listens on three endpoints
(on a machine that is linked to a server it does not start: section 9):

- **The Unix socket** `socketPath` (section 11.1; default
  `<config dir>/daemon.sock`), where local clients send capture data (the
  hooks, section 2.2, `hook status`, the prime snapshot and the `/publish`
  forwarder) and where `events tail --daemon` reads the event stream. Only
  the user can open it, so no other local user can pose as the daemon
  while it is down and receive prompts, tool inputs, event batches or the
  stream token. It is opened first, in this order:
  1. The path must be absolute and fit a socket address (107 bytes on
     Linux, 103 on macOS and the BSDs); longer is refused with an error
     naming `socketPath` and `CLUED_SOCKET_PATH`.
  2. Its folder must be a folder of the user's (not a symlink, reached
     through no other user's symlink) that grants group and others
     nothing. The default config folder
     (`~/.claude/plugins/data/clued`, when `session daemon` runs without
     `--config` or with the default file) is created `0700` when missing
     and tightened to `0700` when wider (Claude Code creates it `0775`);
     any other folder, a `--config` file's included, is created `0700`
     when missing but never changed: wider than `0700` it is refused
     (`… lets other users in`).
  3. The WAL path must be absolute (a relative `CLUED_WAL_PATH` is
     refused: the WAL and its lock would land in whatever folder the
     daemon started in), and its folder, created `0700` when missing,
     must be the user's and not writable by everyone (a group-writable
     one is accepted: under umask `002` the group is the user's own).
  4. The one-daemon locks: an exclusive `flock` on `daemon.lock` in the
     socket's folder and in the WAL's, held for the daemon's life and
     released by the kernel when it dies (`0600`, never opened through a
     symlink). The folders are resolved first (symlinks, then same-file),
     so one folder reached by two paths is locked once (it is one lock by
     default, the config folder), and taken in path order. So one daemon
     runs per socket and per WAL: a second one configured with the same
     WAL and another socket, or the reverse, is kept out too. Next to each
     lock the daemon writes `daemon.pid` (its pid and its socket, one per
     line; `0600`, never through a symlink, a regular file only), removed
     as it stops, before the lock is released; `session-start` and
     `uninstall` stop the daemon by it. A lock another process holds is a
     running daemon when a socket answers, the daemon's own or the one
     the holder's `daemon.pid` names: the daemon prints `clued daemon
     already running (another clued daemon holds <lock> (pid <pid>,
     socket <socket>))` and exits 0 at once. A lock held while neither
     answers is a daemon still shutting down (it removes its socket first
     and lets go of its locks last, after its writes in flight, as when
     `session-start` restarts it after an update): the daemon tries again
     every 100 ms for up to 15 s by default (the old daemon's own
     shutdown bound: 5 s for its servers plus the 10 s store timeout) and
     only then reports `already running`. Holding them, the daemon alone
     replaces the socket and replays the WAL. A lock that cannot be taken
     for another reason (the file system does not support `flock`) stops
     the daemon with `daemon lock: <error>`; see "Network home folders"
     below.
  5. A file already at the path is refused when it is a symlink, not a
     socket or not the user's; a socket that answers a dial is another
     daemon's (`already running (<path> answers)`); one that does not is a
     dead daemon's and is replaced.
  6. The bind runs with the umask at `077`, so the socket is created
     `0600` with no wider moment (and inside the owner-only folder); it is
     removed when the daemon stops.
  Any refusal stops the daemon (exit 1, the message on stderr, which
  `session-start` shows) and nothing is served.
- **TCP** `127.0.0.1:<port>` (default port 8085), bound after the socket,
  for what cannot use a socket: the event routes editors and browsers use,
  and the health probe. It refuses Claude Code's OTLP export (below). It
  is optional:
  when it cannot be bound (another process may hold the port, which a
  process of another user can do while the daemon is down) the daemon logs
  a warning, serves the socket alone (capture goes on) and says so on `GET
  /health` (`X-Clued-Tcp: unavailable`; `listening` otherwise) and in
  `context daemon-status`. The editors' live events are then off until
  the port is free: the daemon tries it again every 30 seconds, and once
  it binds it serves it, logs it once and reports `listening` (a failed
  try is not logged; the first warning stands for them).
- **The OTLP receiver**, HTTPS on `127.0.0.1:<otlpPort>` (default 8087),
  for Claude Code's own OpenTelemetry export, which cannot use a socket and
  so goes over TCP, where any local user can bind the port while the daemon
  is down. The receiver authenticates itself instead: TLS 1.3 with a
  server certificate for `localhost`, `127.0.0.1` and `::1` signed by a
  per-user CA, both made by the daemon (or `session otlp-env`) under
  `<config dir>/otlp-tls/`: `ca.pem` and `cert.pem` (`0644`), `ca-key.pem`
  and `key.pem` (`0600`), in a folder created `0700` and tightened to it.
  The CA is name-constrained (critical) to `localhost`, `127.0.0.1/32` and
  `::1/128`, so trusting it vouches for nothing but loopback; it lasts 10
  years and the server certificate one year; each is reused across
  restarts and made again 30 days before it ends (the server certificate
  is checked at each handshake, so a long-running daemon renews it), the
  CA's file keeping its path. A folder or file that is a symlink, not a
  folder or regular file, or another user's is refused (nothing is
  written through it); a key other users could read (wider than `0600`)
  is never reused. Claude Code's exporter trusts the CA from the system's
  trust store (`session otlp-trust`, section 8; `hooks/otlp-settings`,
  section 2.1), so a process that holds the port without the key fails
  the exporter's handshake and receives no record. A CA or certificate another process made again on
  disk (`session otlp-env` after finding the CA key unusable) is taken up
  by the running receiver within a minute (the files' identity, size and
  time are compared at a handshake). On Windows there are no file modes or
  owners to check and no lock: the keys rely on the profile folder's
  permissions. Held by another process, the receiver's port is
  tried again every 30 seconds (`X-Clued-Otlp: unavailable`, a warning in
  the log); a certificate that cannot be made ready turns the receiver off
  (`X-Clued-Otlp: off`, an error in the log naming the cause). Neither
  stops capture. A failed handshake is not logged.

Network home folders: the locks rely on `flock`. On a home folder shared
between hosts (NFS, SMB), every host sees the same config folder, socket
path and WAL. Where the network file system carries `flock` across hosts
(Linux NFS emulates it with the NFS lock manager), the first host's daemon
holds the locks and a daemon on another host waits 15 s and reports
`already running`; that host's hooks then find a socket they cannot reach
and write the WAL, which the first host's daemon replays. Where it does
not (a mount with `nolock`, or a file system whose locks are host-local),
two hosts can each run a daemon over the same WAL and replace each other's
socket. Where `flock` fails outright (some network file systems answer
`operation not supported`, macOS network homes among them), the daemon
refuses to start (`daemon lock: …`). In each case give every host its own
local paths: `socketPath` in a folder on a local disk that only the user
can open (on Linux, `$XDG_RUNTIME_DIR`, `/run/user/<uid>`), and an
absolute `walPath` in a folder of the user's on a local disk (not
`/run/user/<uid>`, a tmpfs cleared at logout, which would lose the events
the WAL holds). The config file is shared by those hosts too: where the
same path is not local on each, set `CLUED_SOCKET_PATH` and
`CLUED_WAL_PATH` in the environment Claude Code starts with instead.

Windows has no socket (`socketPath` is ignored there) and serves every
route on TCP; the port is then required: taken, the daemon prints `clued
daemon already running on <addr>` and exits 0. A request carrying an
`Origin` header is refused with 403 and an empty body, so browsers cannot
reach the daemon; the event routes below have their own rule (a browser
needs a ticket).

| Route | Where | Request | Response |
|---|---|---|---|
| `GET /health` | socket and TCP | | `200` with body `ok`; `X-Clued-Tcp: listening` or `unavailable` (the TCP port's state) and `X-Clued-Otlp: listening`, `unavailable` or `off` (the OTLP receiver's) once the daemon runs; `X-Clued-Codex-Hooks: missing` while a Codex session is captured without hook events (section 4.3.1), absent otherwise |
| `GET /status` | socket (TCP on Windows only, for a loopback client whose `Host` is `localhost` or a loopback address; every other request over TCP answers `403` `forbidden`) | | `200` with `{"codex": {"capture": bool, "sessions_dir", "hooks_missing": ["<session_id>"…], "stopped": [{"session_id", "thread_id", "file", "reason"}…]}}` (section 4.3.1); `sessions_dir` only while capture is on, `session_id` and `thread_id` only when they are known |
| `POST /event` | socket (TCP on Windows only; elsewhere TCP answers `403` `forbidden`) | one JSON object, at most 16 MiB | `200` with body `ok`; `400` for invalid JSON or a non-object; `413` when oversized |
| `POST /v1/logs`, `POST /v1/metrics` | the OTLP receiver (HTTPS; any other route there is `404`); on TCP `403` `forbidden` naming `https://127.0.0.1:<otlpPort>`, logged at most once an hour, so a stale `http://` setting fails where it can be seen; `404` on the socket | an OTLP/HTTP export from Claude Code | as on the clued server (section 7.10), without authentication: events are stored under the daemon's account |
| `GET /ws`, `GET /api/v1/events`, `POST /api/v1/events/ticket` | socket and TCP (TCP: loopback clients only) | the open event protocol: the bearer token from `<config dir>/events.token` or an event ticket, on both | see "Daemon event socket (local mode)" in section 7.15 |
| `POST /publish` | socket (TCP on Windows only, loopback clients; elsewhere TCP answers `403` `forbidden`) | `{"events": [CloudEvent…]}` from a local writer, at most 1 MiB, with the publish-only bearer token from `<config dir>/events.publish.token` (never the stream token `events.token`, which this route refuses); the token is still required on the socket, as defence in depth | `200` `{"published": n}`; see "Local writers" in section 7.15 |
| anything else | | | `404` |

`POST /event` answers 200 even when the store rejected the write, because
the event has then been written to the WAL. An event that can never be stored is
dropped with a line in the log instead (section 4.2), and is answered 200 too.
With `excludePaths`, so is an event of which the daemon cannot tell within a second
whether its session was in an excluded folder: it waits in the WAL, with nothing
stored (sections 4.3 and 4.3.1).

### 4.2 Event handling

Every event is a hook JSON object. The daemon and `hook run --background` share the
same rules (`session/ingest`):

- `session_id`, `transcript_path` and `cwd` identify the session (a Codex event
  with an `agent_id` comes from inside a subagent and names the subagent's file, so
  its `transcript_path` is not taken for the session's). The first
  event of a session upserts a `Session` record (`session_id`,
  `transcript_path`, `cwd`, `git_origin`, `git_branch`, `account_id`,
  `host`, `last_seen`); later events fill in git information once and touch
  `last_seen`. An event whose `clued_agent` (the capture listener's
  `--agent`, section 2.6) names another agent than Claude Code (`codex`) also
  gives the record `agent` (`"codex"`) and `project_path`: its `cwd` in the
  projects directory naming read back as a path
  (`DecodeProjectPath(EncodeProjectPath(cwd))`, so `/work/my-app` gives
  `/work/my/app`), which is the `project_path` `session backfill` gives a
  Claude Code session in the same directory, so a repository's sessions of
  both agents group together. A Claude Code event (`clued_agent`
  `claude-code`, absent, or an agent clued does not know) sets neither: its
  record has no `agent` key, and its `project_path` comes from its
  transcript's directory (backfill). An upsert never clears a stored
  `agent` or `project_path` (empty fields are not written), so a later event
  without `clued_agent`, such as a `LimitsSampled` sample, keeps them.
  `hook run --background` is a new process per hook, so every Codex event
  upserts the session again and its `project_path` follows the event's
  `cwd`, as `cwd` itself does (the last event wins). In remote mode a server
  older than the agent field keeps the session without `agent` (section
  7.3, `PUT /sessions`).
- A copy of the event is stamped with `account_id`, `host` (`hostname`,
  `ip`, `mac`, `username`, `uid`, `platform`, `arch`, `os_release`,
  `os_type`) and `created_at`, then inserted into `hook_events` with a
  ten-second timeout. The session store the daemon, the CLI and `server run`
  open (`capturing`) fills `agent_event` on the way in (below). Its layers,
  from the outside: `agentstore` (`agent_event`), redaction and exclusion,
  `linestore` (`agent_line`, section 11.1), the session events (section
  7.15) and the store.
- When the insert fails, `created_at` becomes RFC 3339 text and the stamped
  document is appended to the WAL (`events.wal`, one JSON object per line,
  mode 0600; section 4.2.1). The daemon flushes the WAL after binding, while it
  already serves, and then every minute;
  malformed lines are dropped, failed ones kept.
- An event that no document can hold is dropped, by the first insert and by
  the replay: a key with a NUL, more than 180 levels, more than 16 MiB, or in
  remote mode a request of more than 16 MiB, which is not sent. One error line of
  the log (`hook.log` in remote mode) has its session and its
  `hook_event_name`, never its content. The server has to say so of that event
  (section 7.3, `POST /hook-events`): every other failure keeps it, also
  a 413 of a proxy and the 502 with which a server from before this rule answers.
- A `session_id` that is not a single path element is stored but the
  session is not tracked.
- An event that names a model (`model.id` of a `LimitsSampled` sample,
  section 5.1) records it as the session's model (section 4.5).
- An event that says what the agent is doing puts the session in a live
  state (section 4.6); a `LimitsSampled` sample is stamped with the
  session's `live_state` when one is known.

The account id is `lastKnownAccountUuid` from the Claude app's config file
(`claudeAppConfigPath`), or `unknown` when the file cannot be read or the
key is missing or empty; outside remote mode `unknown` logs a warning.
A local store is one person's: a daemon stamps the session record
with its id when it first sees the session, replacing an earlier one, while
lines, subagent lines, blobs and hook events keep the id they were stored
with, also the empty one that earlier versions could store. So a session
captured in part under `unknown`, an empty id or an earlier account is read
in part: what reads it for the current account
(`get_full_session`, `get_lines`, `restore`, `export`, `otel-export`) leaves
the earlier part out and does not say so. That part stays in the store, also
after a `forget` for the current account. This holds for the hook events that a
version before section 4.2.1 replayed without an account, too: neither `session migrate
agent-events` nor `session migrate session-agents` gives them one, and no other
migration does, because an event does not say whose it was and a store can
have had more than one account.

#### 4.2.1 The write-ahead log

Several processes write the log at once: the daemon, every `hook run
--background`, `hook status`, the commands that record an event, and
`hooks/event-relay`. The rules (`session/wal`) lose no event of any of them,
also when a process ends at any point. All names below are beside the log (after a
symlink is followed, also one to a file that is not there yet; but for the event
files), each mode 0600: also the empty lock files, since whoever can open one can hold
it. A file that the binary makes as root (a lock, the log, an event file) gets the owner
and group of the folder, and a log that is written anew those of the old one, so that a
run as root locks no user out of a folder that is the user's. A group that cannot be given
is left out. A folder that root makes, and an event file of `hooks/event-relay` run by
root, stay root's: `chown` gives them back (below). Without a path there is no log: an
append is an error and a replay does nothing.

| File | What it is |
|---|---|
| `events.wal` | One JSON object per line, in the order of writing. A line that starts with `#` is done with |
| `events.wal.lock` | Held to append a line, to read the log and to shorten it: for milliseconds, never while an event is stored |
| `events.wal.replay.lock` | Held for a whole replay |
| `events.wal.<anything>.event` | One event in a file of its own: one JSON object; the final newline is optional |
| `events.wal.new` | The log while it is shortened |

- **Append** (the binary): takes `events.wal.lock`, ends a last line that has
  no newline, and adds its own. A writer that does not get the lock within a
  second, or cannot open the lock or the log, writes an event file
  instead, so a hook never waits for a replay. An event file whose write fails (a full
  disk) is removed, here and by `hooks/event-relay`.
- **`hooks/event-relay`** has no lock on every system, so it never writes the
  log: each event is a new event file (`<pid>-<random>`), created only when the
  name is free.
- **Replay**: one process at a time. One that does not get
  `events.wal.replay.lock` at once leaves the events to its holder and goes on. The
  replay stores the lines of the log in order, then the event files, oldest
  first, and at last the events of 256 KiB or more from both, smallest first: one
  that never gets through in the 5 seconds of a hook holds back no other, and stays. The
  first byte of a line that is stored is replaced by `#` at once, and an
  event file is removed. At the end what is left of the log, with the lines added
  meanwhile, is written to `events.wal.new` and renamed over the log; when nothing is
  left, the log is emptied in place, so that a log that cannot be renamed over (a file
  mounted by itself) is shortened too. A replay that stored nothing keeps the log and
  its time. A log or an event file that cannot be read,
  marked, shortened or removed is reported at the end and holds back no other; the event
  files that cannot be read are one error, with their number and the first cause.
  Before the first event the replay writes the first byte of the log again as it is.
  When that fails (a full disk whose file system copies on write), or a mark does later, the
  replay leaves the log alone and says so once: its events could not be marked, and every
  replay would store them again.
  When `events.wal.replay.lock` itself cannot be opened, the replay says so once,
  leaves the log as it is and takes only the event files, under
  `events.wal.replay.lock.held` (below). The log then waits until its files are the
  user's again: `chown <user> events.wal*` as root, in the folder of the log. An event is stored twice when the replay does not
  learn that the store took it, or cannot mark it any more: the process ends or the
  connection breaks in between, or the answer does not come in time. So it is when the
  first insert of a hook or of the daemon gets no answer in time: the event is then
  written to the log although the store has it. During a replay the end of a hook's
  5 seconds and a normal stop of the daemon let an insert that is under way finish for up
  to a second.
- **What a replayed event gets**: it is taken as section 4.2 takes an event
  that has just come, but at its own time. `account_id` and `host` are added
  when it has none; an event stamped before it was buffered keeps its values, and
  everything below happens in the session of its own `account_id`. In remote mode
  that is the account of the token, whatever the event says.
  Its session gets a record when the store has none, with the time of
  the event as `last_seen`; a stored record keeps its `cwd` and the rest, also one that a
  hook stores at the same moment (`if_missing`, section 7.3). In a local store an event of
  the present account, or without one, also gives that account to a record of another one
  (section 4.2). When the
  session cannot be read or stored (the store is away, an error that is not known), the
  event waits, with one error line per replay; only a session that the store can
  never hold (too large, or `invalid` for a clued server) costs the event its session. The event sets
  the live state (section 4.6), the memory flag and the model, and moves
  `last_seen` forward, but what a newer event said stays: a live state or
  `last_seen` that is newer, and a model when the session was seen after the event or
  its model changed after it. A session without a model takes the newest of the waiting
  ones, also when it was seen after them (section 4.5). The store judges this in the same step as it writes, so that a
  hook that runs during the replay keeps its say too. A clued server from
  before this rule judges only the live state so (section 7.3): there the replay's
  own look at the session, once per replay, has to do, and a session that a hook stored at
  the same moment gets back its time but not its `cwd`. The state, model, memory
  flag and `last_seen` of an event that is stored are still written, for up to a
  second, when the time of the replay ends right after it. `last_seen` is written when the
  replay goes on to an event of another session, for one session at most once a second, and at
  the end: a process that is killed loses that of the last session, and what is newer than a
  second of those whose events alternated with it.
- **Whose settings a replayed event gets** (remote mode): those of the repository that the
  event's folder is in (section 2.6, step 4), not those of the hook that replays it. They say what is masked, whether content and links are kept and which folders are excluded,
  for the event and for all that it writes of its session. The folder is the event's `cwd`, and
  without one the first of these that there is: its `clued_folder` (below), for an event of the
  session of the present hook call the repository of that call, and the `cwd` of its
  session's record. In a folder that is in no repository
  the machine's own configuration applies, with the folders that Clued Cloud excludes.
  A folder that is gone from a checkout which is still there is in that checkout.
  Where nothing will ever tell the repository, the strictest settings apply (section 8): without any
  folder, for one that is gone and was in no such checkout, for one with a mask in it
  (`[REDACTED:…]`, `[PRIVATE]`), and for what is no whole path on this system.
  Inside the top folder of the hook's own repository git is not asked, unless the folder has
  a repository or a `remote.project` of its own. For the others git has 500 ms for
  a folder and a second in all in one call, and an answer is kept for the call, also that there
  was none. For a repository that has no answer of the server the server is asked first
  (section 8), and the answer counts in this call also when it cannot be written. After a lasting reason (section 2.6), as git that fails in a repository, the strictest settings apply too. The event stays in the log as it is, and the replay goes on with
  the next one, when that time is over, git or the file system of the folder does not answer, the repository's `mind-palace.config.yaml` does not load, or its copy, the decisions about checkouts or the
  excluded folders cannot be read; for the strictest settings, when any copy, or the folder `repositories`, cannot be read.
  When another folder turns out to be excluded than this call knew of, or the login changed during the call,
  all that was not stored by then waits for the next call, also an event that names no folder. This is one error line for
  the first such event of a replay, without the folder, and in a hook once for a session (section 2.6).
- **`clued_folder`**: a hook that puts the event of its call into the log adds this field when the
  event names no `cwd`: the folder in which the agent ran the hook. What judges the event, whose
  settings it gets and whether its session was in an excluded folder (below), takes it as the event's `cwd`, and so
  does whatever asks for the folders of the waiting events. An event that is not put into the log is
  judged by that folder too. The field is never stored, and neither is a `cwd` from it: the event is as it came. The line
  in the log stays as it is. An event without the field, as an older version or `hooks/event-relay` writes it,
  is replayed by the rules above. A version from before the field stores it with the event.
- **Excluded folders**: with `excludePaths`, a waiting event is stored only once it is
  told that its session was in no such folder, by the rules of sections 4.3 and 4.3.1. One of
  an excluded session is removed without being stored, and one of which it cannot be told
  yet stays. In remote mode section 4.4 has the rules
  for a session of Claude Code.
- **A bad session id**: in remote mode a waiting event whose `session_id` is missing or
  not a single safe path element is dropped with the line that such a new event gets
  (section 2.6), as the server refuses it every time; a `MemorySaved` record without a
  session goes through. In local mode it is stored without a session.
- **Its time** (`created_at`) is the one it carries: the daemon, `hook run`
  and `hook status` write it into the line. `hooks/event-relay` adds none,
  since bash 3.2 has no clock without another process; the time of its event
  file is the time of the event. A line without `created_at`, as the relay of an older version
  wrote it, gets the time of the last write to the log.
- An event file that does not parse as one JSON object is taken as still being
  written. When it is older than a day its writer has ended, and the replay removes
  it without storing anything. A whole object is stored, however old the file is.

The locks are an exclusive `flock`, on Windows a file opened with no sharing; the
system frees both when the process ends, and the lock files stay. Where the
file system has no `flock`, the lock is a file `<lock>.held` that exists, taken
over when it is older than five minutes. A program that writes events for
clued to replay should write event files, which need no lock. Hooks and daemons
of a version before these rules append to the log and rewrite it without a lock:
end the sessions that still run them after an update.

### 4.3 Transcript tailing

The daemon tails `transcript_path` when it is absolute and under
`projectsDir`, storing each line as a `TranscriptLine` (`session_id`, `seq`,
`line`, `account_id`, `host`), and watches `<transcript dir>/<session_id>/`
and `<fileHistoryDir>/<session_id>/` for subagent lines and artifact blobs.
The `subagent_id` of a line is the name of its file in `subagents/` without
`.jsonl` (`agent-<id>`), and `agent-<id>.meta.json` is a blob of that name.

An agent that a workflow started has its files in
`subagents/workflows/<run>/`. They are read by the same rules, in the daemon and
in the catch-up (section 4.4). The `subagent_id` is `<run>.agent-<id>`, for
example `wf_1a2b.agent-c3d4`, and the blob is `<run>.agent-<id>.meta.json`, so
that a restore finds the folder of the run (section 9). `<run>` is `wf_` and
then, like `<id>`, one or more ASCII letters, digits, `-` and `_`, and the whole
`subagent_id` has at most 245 bytes. A file whose names do not fit is not stored;
neither is one in `subagents/` itself that is named like the agent of a run, as
a clued from before this rule restores it. The `journal.jsonl` of a run is not
stored. Symlinks in `subagents/` and below it are not followed.

Each assistant line that names a model records it as the session's model
(section 4.5), and the sidecar records set the session's metadata (section
4.7). A line that is too large to store, or that no document can hold for
another reason (section 7.3, "Large lines"), is skipped: the daemon logs a warning with the session and the line's number
(`seq`; for subagent lines the file and `lines`), never its content, and goes
on with the next line. Enrichers run over new documents every five seconds.

A file whose content no store takes is not read, in the daemon and in the
catch-up (section 4.4): a tool result or a subagent's meta file of 16 MiB or
more, and a file-history file of more than 12,582,909 bytes, which is 16 MiB as
base64. The size on the disk counts. A tool result that only `redactAtCapture`
would have made small enough is therefore not stored either. The daemon logs one
error line with the session and the file (`artifact`), and looks at the file
again when it changes.

A file-history file is stored as it is, as base64, also with `redactAtCapture`
on: no masking rule and no `<private>` span is applied to it, and its blob has
no `redacted`. A restore (section 9) therefore writes back the bytes that were
read. It is not stored for a session under `excludePaths`, or with
`captureContent` set to `false`.

**Excluded folders.** Which sessions are excluded (`excludePaths`, section 11.1) the
daemon keeps in memory, and on disk only for a folder that a hook event named ("The marker"
below). So before it stores the first thing of a session
since its start, it reads the session's transcript, and those of its subagents and of
the agents of its workflows, for a line that names an excluded folder, by the rule by which
the store judges a line. When there is one, nothing of the session is stored: no
event, no record, no line; what an earlier run stored stays, and `daemon.log` says so once,
without the folder. A session is read once in each run; after that every line and event
is judged as it is stored. A line of Claude Code names the folder in its `cwd`, and a `relocated` line that in `relocatedCwd`. Without `excludePaths` no file is read for this.

- The file is the event's `transcript_path`, when the daemon would tail it (absolute, under
  `projectsDir`). When the event names no such file, or the file is not there, it is
  `<projectsDir>/<any folder>/<session_id>.jsonl`; a folder that may not be opened is
  passed over there, and any other error makes the event wait. When that is not there either, the event is
  stored: the session has only begun, and its lines are judged as they come. A file outside
  `projectsDir` is never read.
- An event waits for this for at most a second, of the two that the hook gives the
  daemon. When it takes longer, or when a file, or the folder of the
  transcript or of the subagents, cannot be read, the event goes into the write-ahead log, and each replay asks
  again. A read that takes longer goes on meanwhile. No line of the session is stored
  before its events may be, and `daemon.log` says once that they wait. An event from
  an excluded folder does not wait: it is dropped as soon as the marker is written.
- The trace of a session that ends goes to the collector of `otelEndpoint` (section 11.1) as always, also
  when it cannot be told in time whether the session was in an excluded folder: it holds only what is
  stored.
- An OTLP record of the session (section 7.10) is held to the same, but it has no log to wait
  in: when it cannot be told in a second, it is stored if the session has a record.

**The marker.** A folder that only a hook event named is in no transcript, so no later read
finds it. Therefore the daemon writes one file, with mode `0600`, for a session of which an event
came from an excluded folder: `<config dir>/catchup/<session_id>-excluded.json`, or
`codex-<first 16 hex digits of the SHA-256 of the session id>-excluded.json` for one of Codex:

```json
{"version": 1, "rules": "<hash of excludePaths>", "folders": ["/home/me/private"]}
```

- `folders` is the excluded folders that events named, and for Codex also those that a command was
  started in. `"untold": true`, else left out, says that an event of Codex meant a folder that cannot
  be told (section 4.3.1), which counts as excluded by any `excludePaths`. `"seen": "<16 hex digits>"`, else left out, is
  the start of the SHA-256 of the path of the folder in which a clean-up last saw a transcript of the session ("Old
  markers" below). The file holds nothing else of the session. A session that
  only a line excludes gets none: the read finds the line again.
- It is on disk before the event is answered. While it is written, `…-excluded.lock` beside it is held, by the daemon
  and by the hooks (section 4.4), so that events which come at once each add their folder; an event waits
  for that lock for at most 250 ms. When it cannot be had, or the file cannot be written, the event waits in the
  write-ahead log and each replay tries again; the daemon drops everything else of the session meanwhile,
  and one that was started again finds the waiting event.
- It is asked for once in each run, before the first thing of the session is stored: an event, one that
  waited, an OTLP record, or a line of a rollout file. While it cannot be read, the events wait, and
  no line is stored. An event of Claude Code goes by its own marker only, one of Codex by Codex's, and one
  that names no agent by both: it waits while either cannot be read, and its folder counts at once.
- After a change of `excludePaths` it counts when one of its `folders` is still excluded or `untold` is set, and gets the
  new `rules`. While the file system of such a folder does not answer ("Symlinks" below) and no other one is excluded, nothing of
  the session is stored. Else the session is stored again if no line excludes it. The file stays, and counts
  again when its folder is excluded again.
- One that is damaged, of another version or without `folders` excludes the session under all
  `excludePaths`. For Codex, one without `folders` is of an older clued, and counts under its own `rules` only.
- The hooks of remote mode write the same files in the same place (sections 4.4 and 4.4.2), so either
  mode goes by what the other found.
- `session forget` leaves it, so that nothing more of the session is stored after that either. A clean-up removes it once
  the session cannot come back ("Old markers" below). `hooks/uninstall` removes the folder, also with `--keep-config`.
- Without `excludePaths` none is read, written or removed.

**Old markers.** A marker holds the paths of excluded folders, so it goes when it is of no use any more. In local mode
the daemon looks at all of them after its start and then once a day, in the background, for at most 5 minutes each
time. In remote mode the listener `old-markers` does, after the capture of a session's start, for at most 10 seconds
(section 2.6). No event waits for either. What there was no time for is for the next one. A marker goes when all of this holds, for both agents:

1. Its `seen` is the hash of the present `projectsDir`, or `codexSessionsDir` for Codex: an earlier clean-up saw a transcript of the
   session in that folder. One of a session whose transcripts lie elsewhere stays, and so do all when the setting
   changes.
2. That folder and all folders in it that can hold a transcript could be read, and it holds a transcript of another session. One that is not there, is empty, or
   has a link in it to something that is not there keeps all markers of that agent.
3. No transcript of the session is there, in whichever project, and none of its subagents. For Codex: no rollout with
   the session's thread in its name below `codexSessionsDir`, or in `archived_sessions` beside that folder, and no rollout below
   `codexSessionsDir` whose first line names the session. Of `archived_sessions` only the file names are listed, and no
   file is opened. All markers of Codex stay when that folder is there and cannot be listed, while either
   folder holds a compressed rollout (`.jsonl.zst`: it is not read, so it can be a subagent's), a link or a rollout whose
   name or first line does not say whose it is, and while `codexCapture` is off, since nothing is listed then.
4. The time of the file is more than 30 days ago. Each event of the session, whatever its folder, sets it to now when
   it is older than a day, and so does a clean-up that sees a transcript.
5. No event of the session waits in the write-ahead log, and all of the log could be read.
6. The marker can be read, is of version 1 and is not damaged. Nothing changes the time of one that is not.

The clean-up looks again at 4 and 6 under the marker's lock, so a marker that is written at that moment stays, and then
removes the marker and its `…-excluded.lock`. On Unix one who takes such a lock looks whether its file is still the one at the
path, and else tries again, so no two hold it. Versions from before this clean-up do not look: while one of them writes a marker at the very
moment that a newer one removes it, a folder can be lost. They also leave `seen` out when they write a marker, which
then stays until a clean-up sees a transcript again. A marker whose transcript was gone before any clean-up saw it stays for good.

A session that comes back after that is judged as a new one: by its events, and by its transcript when it has one
again. So one that was open without any event for over 30 days, and whose transcript was deleted, is stored again when it goes on
in a folder that is not excluded.

In remote mode each hook is a process of its own, and does the same by what it keeps on disk
(section 4.4, "Excluded folders"). A server with `excludePaths` of its own does not: it judges
each event and line as it comes, and after a restart it no longer knows which sessions were in
such a folder. `session backfill` goes by the same files and by the marker (section 9), and `session import` by all that its file
holds of the session and by the marker. The other commands that write from a process of their own judge what they write themselves.

**Symlinks.** On the user's machine (the daemon, the hooks, and the commands and stdio MCP
tools that write from a process of their own) a folder is excluded by the name it is given with,
or by the one its symlinks lead to, and a pattern counts as it is written and with the symlinks in
its fixed part followed, which is the folders before the first one with `*`, `?`, `[` or `\` (which on Windows is only the separator).
Such a sign in the name of the folder that a link leads to is a plain character. So
`~/work/client-*` holds when `~/work` is a link and the agent reports the real path, and the other
way round; a link that only a glob matches (`~/work/client-a` itself) is not followed from the
pattern. It is one rule for all agents.

- A server goes by the names only, for its own `excludePaths` and for those of an account: the
  paths are of another machine, and it asks its file system for none.
- `session import` reads a file that can be from another machine. When the session record of a zip has a
  `host.hostname` that is not this machine's, the names of the session's folders count only, and the
  file system is asked for none of them. The two are the same when their first parts are, up to the first `.` and in any
  case, since the rest can change with the network. A session without a host name, or with a masked one, and that of a JSONL, which
  has none, can be from here: its symlinks are followed. A folder on the network counts by its name in
  any import, because a file can name any host: a `file:` address with a host, and on Windows a path that begins with
  two separators (`\\server\share`, `//server/share`, `\\?\UNC\…`), but not `\\?\C:\…`. The symlinks in the patterns
  are followed in every case.
- A folder that is gone counts by the deepest one above it that is still there, and so does one that
  will not resolve later either: without permission, by a link that leads to itself, by a name that
  is too long. A link whose target is not there, as on a volume that is not mounted, is followed all
  the same, by what it says. `..` after a link
  counts both ways: taken from the name, and as the system resolves it. A `file:` address is
  followed as the path it stands for. A relative name, and a path of another system (`C:\work`
  on Linux), match only a pattern written like them.
- Where a name leads is asked at most once a second. For that second a link that is made or
  changed is not noticed: what is written then is judged by the old answer, so a session can be
  stored that the new link excludes, or be excluded by the old one. What was judged is not judged
  again. A folder that a pattern led to stays excluded until the process ends, also when the link
  leads elsewhere.
- A file system that does not answer is waited for half a second; one that answers with an error
  which can pass (a stale handle, a time-out, a server that is down, and any error that is not one of
  those above) is asked again after a second. Meanwhile its last answer counts.
  When it never gave one, it is not told whether the folder is excluded, and nothing of the
  session is stored or sent until it is, whatever folder its later events and lines name, also by
  another hook or after a restart, which find the waiting event; only for an OTLP record the rule
  above stays. An event waits in the write-ahead
  log, a line of a Claude Code transcript waits in the daemon, and any other write fails and is
  tried again as after any error of the store. A rollout file of Codex that names such a folder
  counts as one that cannot be read (section 4.3.1). `session backfill` counts the session in
  `untold`, and with `--codex` has the file in `stopped` as `unreadable`; `session import` has it in `failed`, or
  as the error for a JSONL. No session is excluded
  for it, nothing is kept that says the folder is outside, and other sessions go on.
- A pattern on such a file system holds up nothing: until its first answer it counts as it is
  written only, so a session in a folder that only its links cover is stored or sent meanwhile, when
  that folder itself can be told. `daemon.log`, or `hook.log` in remote mode, names each such pattern once, by its place
  and not by its text (`excludePaths[2]`, from 0). What was judged meanwhile is judged again once the pattern
  resolves: a session of Claude Code at its next hook event, one of Codex then too and before more
  lines of its files are stored; the files are read from their start. Nothing more of it is stored if it was
  in such a folder. What was stored until then stays, also lines of a transcript of Claude Code that the daemon stores before
  that next event, and what `session backfill` or `session import` stored. The states of
  the hooks keep for that in `unresolved` the places of the patterns that did not resolve when the
  files were looked through (sections 4.4 and 4.4.2).

An event of Codex names a rollout file instead. With `codexCapture` off the
rule above holds for it too: the path is outside `projectsDir`, so it is not
read.

#### 4.3.1 Codex rollout files

With `codexCapture` on, the daemon stores the lines of the files that Codex
writes under `codexSessionsDir`
(`rollout-<local time>-<thread id>[_<rollout id>].jsonl`; compressed
`.jsonl.zst` files are not read). While it is off, the daemon neither opens nor
lists anything there. The rules below are those of `session/agents/codex`
(`Capture.Pull`), for every program that stores rollout files: the daemon, the
hooks in remote mode, where no daemon runs (section 4.4.2), and
`session backfill --codex` ("Backfill" below).

**Which files.** The daemon follows the files that changed in the last 24
hours, those that appear, and those that a Codex hook event names
(`transcript_path`, and `agent_transcript_path` of a subagent's last event). It
lists the folder every 30 seconds, which opens no file, and looks at the size and
time of each followed file at every tick (2 seconds). It reads a file only when
one of the two changed. A path that leaves the folder, by `..` or by a symlink,
is refused with a warning, and so is one whose name is no rollout's.

**Where the lines go.** The first line of a file is a `session_meta`. Its `id`
is the thread. When its `session_id` is another thread, or its `source` names a
subagent and it has a parent thread, the file is a subagent's: its lines are
stored as `SubagentLine`s of that session, with the thread as `subagent_id`.
Every other file holds the transcript of the session with the thread's id. Each
line is stored with `agent: "codex"`, its exact text as `original`, and as `cwd`
the folder of the last `turn_context` before it (or of that line itself), else
the first line's. Line n of a file, from 0, has the `seq` `first_seq + n`. An
empty line is counted and not stored. A last line without a newline waits for
its end.

A thread can have several files. The names of one thread sort by time, and a
file begins at the `seq` after the last line of the file before it, once that
one is stored to its end.

**The record.** Before any line of a file is stored, the file is in the
`rollout_files` of its session (section 7.3): `head` is the SHA-256 of the
first line without its newline, in hex. A session that is not known yet gets
`started_at`, `cwd`, `project_path`, `git_origin` and `git_branch` from the first
line, or the last two from the repository in its `cwd` when the line names none.
`git_origin` is stored as section 7.3 says. `transcript_path` is the newest file of the session's own thread. The
first line of a file is written alone, and later lines in batches of at most
500, each after the one before it.

**After a restart, and after an import.** No position is kept on disk. The
stored lines say how far a file is. The place of a file comes from the first of
these that applies:

1. An entry of `rollout_files` with the file's `head`: its `first_seq`.
2. An entry with the file's name and another `head`: the file was rewritten. One
   exception: the first line is the stored one, and holds marks of redaction.
   Then `session restore` wrote the file ("Restored files" below), and the entry
   gives its `first_seq` and keeps its `head`.
3. The file's first line among the stored lines of its thread: the `seq` it has
   there. A stored line may hold the marks of redaction where the file has
   other text.
4. No line stored where the file would go: after the file before it, or, when
   that one is gone, after the last stored line.

Rules 3 and 4 are for a list that `session import` replaced by a shorter one, or
by one with masked ids, names and hashes. An entry with a masked hash never
counts as another hash. The file then gets a readable entry again. A process
that runs reads the session's record before it stores anything new, so it notices
the replaced list. It then compares the last 500 to 1,000 stored lines with those
of the file, and writes only what is missing. When the list still has the file, and
only lines after the last one it knows of are stored, it goes on from there if the
first of them is the file's own: an answer to a write got lost, or another process
stores the file too. When other lines are where a file's
lines would go, nothing is written and the file is reported.

**Files that are not stored further.** Such a file keeps what is stored of it.
The daemon logs the reason once, without content, and names the file in `GET
/status` and `session status`. It looks again at a file that changes, at most once
a minute, and at one that does not every ten minutes.

| `reason` | What it means |
|---|---|
| `rewritten` | The first line, or the last stored one, is another line now: Codex wrote the file anew (as when it migrates a history). `session forget` for the session lets the daemon store its files again from their start |
| `shorter` | The file has fewer lines than are stored. The same applies |
| `not-a-rollout` | The first line is no `session_meta` with a usable `id` and a `cwd` |
| `unknown-name` | The name does not give the thread of the first line |
| `previous-file` | An earlier file of the thread is not stored, so the place of this one is not known |
| `other-lines` | Other lines are stored where this file's would go: an import from another machine, or a file that grew after the next one of its thread was begun |
| `copy` | The same file is there under another name or in another folder, and that one is stored |
| `not-taken` | The store did not keep the file's entry, as a server older than `rollout_files` |
| `settings-unknown` | Only from `session backfill --codex` on a linked machine: the settings of the repository of a folder in the file cannot be told now (section 9, "The settings of the repository") |
| `store-error` | The store has failed for this file for 3 minutes |
| `unreadable` | The file, or its folder, could not be read for 3 minutes. With `excludePaths`, also when that is so of another file that can be of the session, or when the file system of a folder that the session names does not answer (section 4.3, "Symlinks") |

The last two pass by themselves. The daemon logs the first failure and tries
again after 2 seconds, doubled up to a minute, and it takes the file off the list
once it is stored.

A single line that the store cannot take (section 7.3, "Large lines") stops
nothing: the daemon logs a warning with the file and the line's `seq`, and stores
the lines after it. Each start of the daemon reads such a file again from that
line on.

**Excluded folders.** A session that was in a folder under `excludePaths`, by the name
in the file or by the one its symlinks lead to (section 4.3, "Symlinks"), stores nothing more. A folder that is
gone counts by the deepest one above it that is still there. It is one session
with its subagents: a single file with such a folder, of the session's own thread or
of a subagent, stops all of them. Every folder that a line names counts: that of the
session and of the turn (`payload.cwd`, `payload.thread_settings.cwd`), those of its
environments (the `cwd` of each entry in `payload.state.environments.environments`),
and the one a command was started in (`payload.cwd`, `payload.item.cwd`, or `workdir`
and `working_directory` in its call). One that is no whole path is below the `cwd`
that is sent with the line, as Codex joins it to the turn's; `..` counts both by the
names and through symlinks, and `~` both as a name and as the home folder, which older
versions of Codex took it for. When it cannot be told, it counts as excluded: that
`cwd` is no whole path, or the call has an `environment_id` and names no whole path,
because an environment has a folder of its own. It is the rule of `excludePaths` (section
11.1), which the store applies too. The folder can be a `file:` address; one that
cannot be decoded counts as excluded. Before anything of a file is stored, that file
and the others of its session are looked through for such a folder, however old they
are, so a restart comes to the same answer. Before later lines of it are stored, the
others are looked through again, as far as they are new or changed at that moment; for
a file that changed since the folder was listed, the folder is listed again. With
`excludePaths` set, that reads the first line of the files that changed since the
session began, because each can be one of the session. When one of them, or a folder
below `codexSessionsDir` that changed since then, cannot be read, nothing is stored
until it can (`unreadable`). A file whose first line has no end yet is waited for
until a minute after its last change. While `codexSessionsDir` itself is away, or
another folder took its place, what is not there says nothing: no file gets its place
then, and with `excludePaths` no later line of one that is still open is stored. When
the folder of a session changes later, what was stored before stays, and nothing more is stored, also after the session leaves the folder.
All that the file has and the store lacks is looked through before the first line of
it is stored, so what was written before the change and still waits to be stored is
not stored either.

Its hook events go the same way: none of a Codex session is stored or put into the
write-ahead log once the session is known as excluded, and one that waits there is
dropped at the replay. An event says it itself when its `cwd` is such a folder, or the
`workdir` or `working_directory` in the `tool_input` of a command, by the rules above;
that counts with `codexCapture` off too. The marker of section 4.3 then keeps it for the next
start, also for the lines of the session's files. Before the daemon stores an event it looks
through what is new in the files that the event names, and for the first event of a
session since its start through all files of the session. When that takes more than a
second, the wait for the look of another event included, or a file or the folder of one
that the event names cannot be read, or `codexSessionsDir` is away while the event names
a file in it, the event waits in the write-ahead log and the next replay asks again;
`daemon.log` says so once for each session after each start. A folder that cannot be
read, or is away, holds no event that names no rollout, of a session without a file of its own: the event itself and the
files that can be read decide. That look does not count as one through all files, so the
next event asks again. An event that waits keeps the time at which it came. A
`SessionEnd` that waits ends the session for the warming (section 4.8) and for the trace
(section 11.1), which goes to the collector of `otelEndpoint` as always and holds only what is stored; no trace goes out once the
session is known as excluded. For a session of another agent the rule is that of
section 4.3. What clued writes itself (the report of `context prime`
and of `prime_context`, limits samples, the model and the live state) is not stored
either once the session is known as excluded. The relay's rule is in section 4.4.2.
`daemon.log` or `hook.log` names each excluded session once (the daemon: once after
each start), without the folder.

What this does not see:

- a compressed file (`.jsonl.zst`), which is not looked through;
- a line that is too large to be stored (section 7.3): it is not decoded;
- the text of a command or of a script. The folder that a command is started in
  counts, so `cd /private/x && cat notes` in another folder is recorded, and so is a
  command whose folder stands only in the text of a script.

**Forgetting.** `session forget` deletes a session but not Codex's file. The
daemon stores the session again when the file changes, and after a restart when
it changed in the last 24 hours, and `session backfill --codex` stores it whenever
it runs. To keep it out, delete the file, or exclude its folder and stop the
daemon, which reads `excludePaths` only when it starts, before the `session
forget`.

**Restored files.** `session restore` (section 9) writes a session's rollout files
back under `codexSessionsDir`. The daemon, the hooks and the backfill can meet such a file at
once. They never see a part of one: it has another name (`.clued-restore-….tmp`)
until it is whole. A file with the bytes that Codex wrote has the `head` of its
entry and the lines that are stored, so nothing is stored again and nothing is
reported. A masked file differs from the one Codex wrote, but it is the stored
text, line by line. It keeps its place too, also when its first line is masked, and
when the daemon, or the state of the hooks, knew the file from before: nothing is stored again, its entry in
`rollout_files` keeps the `head` of the file that Codex wrote, and it is not
`rewritten`. What Codex appends to a restored file, masked or not, and the next
file of its thread are stored after it. The time of a restored file is that of
its last line, so `last_seen` stays, and the daemon follows the file only when it
changes, or when that line is less than 24 hours old.

**Backfill.** `session backfill --codex` stores every rollout file of the folder,
however old, also with `codexCapture` off and in remote mode. It takes the files
in the order of the times in their names, by the rules above. It lists the folder
once, so it leaves a file that appears later to the next run. It differs from the
daemon in this:

- It sends every write as a replay (section 7.3), so nothing is published. It
  sets no live state and records no limits samples.
- `last_seen` becomes the time of the last line when that is later than the stored
  one, not the time of the file, which can be a copy made today.
- It records each model that the lines name for a session without a model. For
  one that has a model it only sets the one that the file ends with: that of
  the last `turn_context` or `token_usage_record` of the session's own thread that
  names one. It does so when a line that names this model is later than
  `model_changed_at` (section 4.5), which becomes the time of that line.
- A `.jsonl.zst` file is counted, not read. A later file of its thread is placed
  as if the compressed one was gone.
- A folder or a file that cannot be looked at when the folder is listed is
  reported as `unreadable`. The files in such a folder are not known, so a later
  file of a thread is placed as if they were gone. With `excludePaths`, a session
  that began before the folder last changed is not stored ("Excluded folders").
- It reports a file at once, without the daemon's 3 minutes: `store-error` and
  `unreadable` after one failure, and `changing` when another process changed the
  file at each of three tries. The next run tries such a file again.
- After five store errors with no file stored in between, it asks the store for a
  session that does not exist. When that fails too, the store does not answer:
  the run ends, and the files that are left are counted, not tried. When the store
  answers, the run goes on.

It may run beside the daemon, more than once, and after a run that was cut off: a
line that is stored is not written again, but for the last 1,000 of a file at most,
from the first of them that is missing or was too large. Every machine that shares
the store must know Codex's lines first, as for `codexCapture`.

**Hooks.** Codex runs clued's hooks only after the user trusts them. A session
is in `hooks_missing`, and `/health` has `X-Clued-Codex-Hooks: missing`, when
Codex wrote a line of it while the daemon ran, by the line's own `timestamp`, and
a minute later no hook event of it is known. A file that is only touched, or copied
into the folder, does not count. The next hook event of the session takes it out.
A session with a live state or a hook event in the store (`clued_agent: "codex"`)
does not count either, also when an earlier daemon stored the event or when it came
by the write-ahead log. The daemon asks the store again, at most once a minute, while
a reported session goes on. What clued writes itself, such as a `LimitsSampled`
sample, is no hook event.

### 4.4 Catch-up (remote mode)

Instead of a resident tailer, `hook run --background` pushes one session's delta on
every event (`session/catchup`). For Codex, section 4.4.2 takes the place of this
one. State lives under
`~/.claude/plugins/data/clued/catchup/`: `<session_id>.lock` (created
exclusively, with the process id and the time of its run as its content; stale
after a minute; a held lock skips the run, but for the session's last one, "Whose settings" below) and `<session_id>.json`:

```json
{"offset": 0, "seq": 0, "artifacts": {"<key>": {"size": 0, "mtime": "…", "offset": 0, "seq": 0}}, "refused": {"<key>": true},
 "moved": true,
 "names": {"read": {"<transcript>": {"to": 0, "mark": "<hash>"}},
           "found": {"<name>": {"lines": [{"in": "<transcript>", "at": 0, "result": true}], "last": 1, "part": true}}, "lost": true},
 "looked": {"rules": "<hash of excludePaths>", "reading": 1, "files": {"<path below projectsDir>": {"size": 0, "mtime": "…", "offset": 0, "seq": 0}}}}
```

`moved` is there once lines of the session, its subagents' too, were of folders with more than one set of
settings ("Whose settings" below), or when it could not be told whether they were. It stays. An older version ignores it and leaves it out of what it writes;
without it a run goes by what it sees itself.

`names` is for finding the line that refers to a file ("Whose settings" below). `read` is up to which byte each transcript was
looked through (`""` is the session's own, a subagent's has its key in `artifacts`), with a hash of the first and the last KiB before
it. `found` is the names that lines have, also of files that are not there yet, and where: the first line of a transcript with
the name, and the first with the `result` of the call. It holds no text of a line. So a run reads only what is new. A transcript that shrank or was replaced is
read from the start once, and so are all when `names` cannot be read or is missing, as an older version leaves it out. Of the names
without a file about the newest 1,000 stay, half of them calls without a result. A file whose name was let go is one that no line
names. `lost` says that an open call was let go; a call whose result comes after that is `part`, and its file goes under the strictest settings.

`looked`, only with `excludePaths`, is how far each file of the session was looked through
("Excluded folders" below). It has `"unresolved": "<places>"` when patterns did not resolve then (section
4.3, "Symlinks"). A third file, `<session_id>-excluded.json`,
`{"version": 1, "rules": "<hash of excludePaths>", "folders": ["…"]}` with mode `0600`, says that the
session was in an excluded folder. `folders` is those that a hook event named, and empty when a
line did. `<session_id>-excluded.lock` is held while that file is written, so that hooks which run
at once each add their folder: a `flock`, whose file goes with the marker (on Windows, a file that is stale after a
minute). A hook waits for it for at most 250 ms. The marker can also have `seen`, and goes when the session cannot come
back (section 4.3, "Old markers").

A run whose lock has another content, because a later run took it over, writes no
state and leaves the lock.

Transcript lines after `offset` go up in batches of at most 500 lines and 4
MiB of JSON (a longer line goes alone; a shrunken file resets the state),
then changed artifact files and subagent lines under the two watched
directories: first the subagent transcripts, those with the fewest new bytes
ahead, then the blobs, the smallest ahead. A transcript gets further with each
batch, and a blob that takes all the time a hook has holds up only larger blobs.
When the time is over, no further file is begun. A file that is removed before
its turn is passed without an error. A subagent transcript's new lines go up as
`PUT /subagent-lines` arrays with the same limits, and its entry in
`artifacts` advances after each one. A line that is too large to store
(section 7.3, "Large lines") is counted and passed: `offset` and `seq` move
past it, the other lines of its batch are stored, and it is not sent again.
The relay adds one problem with their number to its `hook.log` line, and
nothing of their content: `catch-up: 1 line too large to store, skipped`, or
`catch-up: 3 lines too large to store, skipped`.

**Whose settings.** Each line of a transcript, a subagent's too, goes by the repository of the
folder that it names itself (`cwd`), as a waiting event goes by that of its own (section 4.2.1,
"Whose settings a replayed event gets"). A line that names none is of the folder of the line
before it. A `relocated` line has its folder in `relocatedCwd`, in which the session works from there on. The lines before the first that names one are of the folder of that one, in which the
session began; while no line of the file names any, they go by the hook's repository. The model, the title and the other fields
that lines give the session go the same way. Lines that follow each other and go by the same
repository are in the same batches, so a session that stays in one has the requests that it had
without this rule. When it cannot be told for a folder, what is before the
line is stored, and the line and all after it wait for the next run, so that the order
stays that of the file: for a transcript also the files of the session wait, for a subagent's only the rest
of that file. It is one note, without the folder. The session's record and its links go by the repository of the hook's own event.

A blob names no folder, and goes with the line that refers to it, which the run looks for in the
transcripts of the session and of its subagents, from where the last look ended (`names` above):

| Blob | The line |
|---|---|
| a tool result named after a call, `toolu_….txt` | the first with the id of the call, and the one of type `user` with its result (`tool_use_id`): the command can have changed the folder |
| another tool result | the first with `tool-results/<name>` |
| a file of the file history | the first with its name as a string (`backupFileName`) |
| a subagent's meta file | the first of the subagent's transcript |

It waits while that line is not stored, or while its folder cannot be told. Of blobs that wait for a
folder there is one note in a run, `waits, one of <n> files: …`; one that waits only for its line gets none. A
blob whose lines go by different repositories goes under the strictest settings (section 8).

So does one that no line names, unless the session stayed: no line of it, in this run or in one before (`moved`), was of a
folder with other settings than those of the hook's own event, and neither is the folder in force before the lines of this run,
nor that of a subagent with lines since an hour before the file was written. Then the blob goes by the repository of the event. When
a subagent's transcript could not be read or stored to its end, such a blob waits with the lines.

A hook can run between a file and its line, and the session can move with that line. So neither rule
applies at once: a tool result named after a call waits for the line with the result until ten minutes after the file was written,
since a call that was broken off never has one, and any other file that no line names, also a
meta file without a transcript, until 30 seconds after. Then a session that stayed has it go by the repository of the event, and
one that did not under the strictest settings.

Only a hook of the same session sends a file that waited. So at the session's last hook (`SessionEnd`) these waits are over: a file
that no line names goes at once by the rule just given, and where it cannot be told whether the session stayed under the strictest
settings. A file whose line is there, and not stored yet, still waits with that line. That run also waits up to 2 seconds for
another one of the session that is still sending. A session that dies without an end, or whose last run has too little time, keeps
its waiting files until a hook of the same session runs again, as after a resume.

The line of a file is written after the file, so only
the session's transcript and those of subagents that were written since the oldest of the new files are read for it. The others
are read for at most a second, and only when a file is left that no line named; one that is still not found
when that time is over waits until ten minutes after it was written, and then goes under the strictest settings.

When a batch fails (a timeout, a server error), the entry keeps the
`offset` and `seq` of the batches already stored with a `size` of `-1`, which
no file has, so the next run sends only the lines not yet stored. A blob the
server refuses as too large is recorded under `refused` and not retried until its file changes, and so is a file
that no store takes, which is neither read nor masked (section 4.3); a blob that fails
otherwise is left out of `artifacts` and sent again by the next run.

A key of `artifacts` and `refused` is `subagents/`, `tool-results/` or
`file-history/` and the name of the file, or `subagents/workflows/<run>/` and
the name (section 4.3).

The state is written at the end of a run, also of one that failed or whose time
is over, and on the way: once the new transcript lines are stored, and after a
batch or a file when the last write is 250 ms ago. Each write replaces the file
as a whole, and names nothing that is not stored. So a run that is killed leaves
at most the work of its last 250 ms, and of the write it was in, to be sent
again. The
daemon's artifact watcher (section 4.3) batches subagent lines the same way. The state's `model` is the model the pushed
lines last named, so each change is recorded once (section 4.5).

**Excluded folders.** With `excludePaths` set (section 11.1), nothing more of a session is sent
once it was in such a folder: no hook event, line or file, no trace at its end, no limits sample
(`hook status`) and no report of `context prime`. What was sent before stays. A session that began in the
folder is never sent. The rule for a line, and which files are the session's, are the daemon's
(section 4.3). In one hook:

1. Before the event is sent, the hook asks for `<session_id>-excluded.json`, then judges the folder
   of the event, then reads what is new in the transcript and in those of the subagents, for at
   most a second. This needs no lock.
2. When the session is excluded, the event is dropped, the file above is written and one line in
   `hook.log` names the session. When it cannot be told, because a file cannot be read, the file system of a folder does not answer
   (section 4.3, "Symlinks") or the time is over, the event waits in the write-ahead log, nothing is caught up, and `hook.log` says so.
   (The trace of a `SessionEnd` that waits goes to the collector of `otelEndpoint` as always: it holds only
   what the server has.)
   Each later hook asks again when it replays the log.
3. The catch-up looks again at what was written since, under its lock, and looks for
   `<session_id>-excluded.json` before each batch and each blob. A batch that is on its way when
   another hook finds the folder is still stored.
4. An event that waits is judged the same way before it is replayed.

- How far the files were read is kept in `looked` by the catch-up, and at once after more than 1 MiB
  or when the look was cut off (`size` is `-1` then), so a long transcript is read once and the next look
  goes on. A hook that finds the lock held judges its event all the same, sends it, and leaves
  the lines and `looked` to the others.
- A session without `looked` (a first hook, a lost state, one that an older clued wrote, which
  leaves the field out), one whose `rules` are of other `excludePaths`, and one whose `reading` is not `1` (an older
  clued, which did not read the folder of a `relocated` line), is read from the start, and
  so is a file that is shorter than its `offset`.
- After a change of `excludePaths` a session that was excluded stays so when one of its `folders` is
  still excluded; the file gets the new `rules`. When none is, the session is read from the start,
  which excludes it again when a line names an excluded folder. Else it is sent again, from
  where the catch-up stands, so with the lines written since it was excluded; the events that were dropped do not
  come back. The file stays, and counts again when its folder is excluded again.
- A `<session_id>-excluded.json` that is damaged, of another version or without `folders` excludes
  the session under all `excludePaths`. While it cannot be read, the events wait.
- When it cannot be written, or its lock cannot be had in time, an event from an excluded folder waits in the write-ahead log.
  Each hook looks there for such an event of the session, and drops its own when there is one. A folder that a line
  named is found again by each hook's look.
- That a session is excluded is in a file of its own because the state is written under the lock only,
  which another run can hold for as long as it sends, and because an older clued drops the
  field: a folder that only an event named is in no transcript, so no later look would find it.
  When that file is lost, neither does it.
- `rules` is of the patterns as they are written, in both files. When a symlink changes and `excludePaths` does not,
  an excluded session stays so, and what was looked through is not looked through again: a line
  written before counts by where the link led when it was read.
- Without `excludePaths` no file is read for this, and neither `looked` nor the third file is
  written.

#### 4.4.1 Code sync (remote mode)

With `codeSync` on (section 11.1), `hook run --background` also mirrors the source of
the worktree an event changed to the server's code store (section 7.12)
through `session/codesync`, as the last step of the relay, with what is
left of the 5 s budget, at most 3 s. Nothing runs when `codeSync` is unset
or false (`CLUED_CODE_SYNC`, a boolean, overrides it), in local mode, when `captureContent` is `false`, or with
`CLUED_NO_CAPTURE=1`. The sync itself never reads anything back: none of the
seven code routes of section 7.12 returns file content. The code graph's
routes (section 7.14, served only with `server run --graph`) do return
stored lines, to the account that stored them.

**Triggers** (`cli/hook_relay.go`, `codeSyncRequest`). The trigger reads the
event as the agent's adapter decodes it (the neutral kinds `session.start`,
`session.end`, `tool.post`, `file.edited`, `agent.stop`, `subagent.stop`,
`cwd.changed`, `worktree.create`, `worktree.remove`), so a Codex event triggers
as a Claude Code one does: a `tool.post` of any tool whose file operations
write, edit, delete or move files syncs those paths (a Codex `apply_patch`
among them: one path per file the patch names, a rename's source too), one
of a shell tool, or whose files could not be read in full, takes the status
path. The table names Claude Code's events:

| Hook event | What the run looks at |
|---|---|
| `SessionStart` | Records the session on the worktree (`PUT …/sessions/{session_id}`, `{"ended": false}`), then the pending queue; a full reconcile when the ref changed, the worktree has no state yet or the last full reconcile is 6 hours old |
| `SessionEnd` | The pending queue, then `PUT …/sessions/{session_id}` with `{"ended": true}` |
| `PostToolUse` of `Write`, `Edit`, `MultiEdit` | `tool_input.file_path` |
| `PostToolUse` of `NotebookEdit` | `tool_input.notebook_path` (or `file_path`) |
| `PostToolUse` of `Bash` | Every path `git status --porcelain -z --untracked-files=all` names (renames' sources and deletions included) plus the files the state holds as dirty; and the HEAD and upstream check that refreshes `git_oid`, `dirty` and `unpushed` after a commit, push, pull, fetch or reset |
| `FileChanged` | `file_path` (Claude Code also sends `event`: `change`, `add` or `unlink`; a vanished file becomes a delete) |
| `Stop`, `SubagentStop` | As `Bash`: the status paths, the dirty files and the pending queue |
| `CwdChanged` | The worktree of `new_cwd`, reconciled as on `SessionStart` |
| `WorktreeCreate` | Claude Code sends only `name` (the path is what the hook returns), so nothing runs; the new worktree has no state and is reconciled in full at its first event inside it. When the input carries `worktree_path`, that worktree is reconciled in full at once |
| `WorktreeRemove` | `worktree_path` (absolute): `DELETE worktrees/{id}` when the state knows the worktree's project, then the state file is removed |

Every other event, `PostToolUseFailure` included (nothing was written),
runs nothing. A path an event names is kept only when it sits inside the
worktree root (`filepath.Rel`, then `filepath.IsLocal`, also through a
symbolic link of a parent directory). Failures are notes in `hook.log`
(`code sync: …`); the hook still exits 0.

**One run** (`codesync.Run`):

1. Resolve the worktree from the event's `cwd`: its root (`git rev-parse
   --show-toplevel`), the project slug (`remote.project`, then the git
   origin; section 7.2), the ref (`git branch --show-current`, or
   `detached@<first 12 hex of HEAD>`), HEAD, the upstream commit and the
   commits ahead of it (`@{upstream}`, `rev-list --count`), and the default
   branch (`refs/remotes/origin/HEAD`, else `main` or `master` when the
   branch exists, else empty). The worktree id is `wt_` and the first 16 hex
   characters of SHA-256 of `<host name> NUL <absolute root>`. The run skips
   (`skipped` in the CLI's result) outside a git repository, for a root that
   matches `excludePaths`, a repository whose `mind-palace.config.yaml` says
   `codeSync: false`, a project with only a directory-name slug (no origin
   and no `remote.project`), a repository with no branch and no commit, a
   worktree whose lock is held, and while a back-off runs.
2. Take `<id>.lock`; read `<id>.json`. On a full reconcile (forced, a new
   ref, root or project, or the last one 6 hours old) or a ref change, ask
   `GET capabilities`: a smaller `maxFileBytes` lowers the content cap,
   `maxBatch` sizes the batches, and `github` is kept in the state (see
   GitHub-backed projects below).
3. Collect the candidates: the pending queue, the event's paths, the status
   paths (Bash, Stop), and, on a full reconcile or when HEAD moved,
   everything `git ls-files -z -co --exclude-standard --full-name` lists
   (tracked, plus untracked files that are not ignored: `.gitignore` is
   respected) and every path the state knows. A path git would not list
   (ignored, or outside the repository) is not synced.
4. Decide each file (`codefilter.Decide`), in this order: `codeSyncExclude`
   (globs relative to the root; without a slash a glob matches a name at any
   depth, with one it is anchored at the root; a matching directory excludes
   everything below it), then `excludePaths` (per file), then the built-in
   deny list, which cannot be switched off: `.env`, `.env.*`, `*.pem`,
   `*.key`, `*.p12`, `*.pfx`, `id_rsa*`, `id_ed25519*`, `*.kdbx`, `.npmrc`,
   `.pypirc`, `.netrc`, `credentials*.json` (by base name in any directory,
   ignoring case) and any name containing `secret` below a directory named
   `config`. A match is skipped entirely, path included (a file known before
   becomes a delete). A file over the content cap (`codeSyncMaxFileBytes`,
   1 MiB), one with a NUL byte in its first 8 KiB or invalid UTF-8, and a
   symbolic link (never followed; mode `120000`) are sent as an entry with
   `sha256: ""`, path and size only. Directories, submodules and other
   special files are skipped.
5. Hash only the files whose `(size, mtime)` stamp changed since the state:
   read the content, apply the capture redaction when `redactAtCapture` is
   on (the built-in rules, `redactPatterns` and `<private>` spans; section
   11.1), and take the SHA-256 of the redacted bytes, so the hash names what
   the server stores. Fill each entry's `git_oid` (its blob id in `git
   ls-tree -r -z HEAD`, read once when HEAD moved; empty when untracked),
   `dirty` (listed by `git status`, or no `git_oid`) and `unpushed` (listed
   by `git diff --name-only -z <upstream> HEAD`, re-read when HEAD or the
   upstream moved; always true without an upstream), `mode` (`100644`,
   `100755` or `120000`) and `lang` (from the extension). An entry already
   on the server with the same hash, size and flags is not sent again. A
   commit or push changes no content, but it changes the flags, so the
   affected entries are sent again.
6. `PUT worktrees/{id}` on a full reconcile or a ref change; `PUT
   …/sessions/{session_id}` on `SessionStart`; `POST manifest` in batches;
   `PUT blobs/{sha256}` for each blob the server lacks; `POST
   worktrees/{id}/changes` with the upserts and deletes, in batches of
   `maxBatch`. A full reconcile with nothing left over sends every entry of
   the worktree with `full: true` on the first batch (the server drops the
   paths it no longer sees) and records `lastFull`. A request that answers
   404 for the worktree (purged, removed) registers it again and retries
   once.
7. Mark what was committed as synced and save the state; whatever did not
   fit stays in `pending` for the next run.

**GitHub-backed projects.** When the last full reconcile read `"github":
true` from `capabilities` (a project a claimed GitHub App installation
supplies; section 7.12 and [docs/github-app.md](docs/github-app.md)), a
file that is clean and pushed (it has a `git_oid`, `git status` does not
list it and it is not in the upstream diff) is neither read, hashed nor
uploaded: its upsert carries `sha256: ""`, its `git_oid`, `size`, `mode`
and `lang`, and no blob goes with it. Dirty and unpushed files are hashed
and uploaded as before, and a clean file that turns dirty or unpushed is
read again. When a full reconcile reads `"github": false` (or the store
has no `capabilities`), the files sent that way lose their stamp and synced
mark, so that reconcile reads, uploads and commits them with content.

**Budget.** A relay run stops reading and uploading at three quarters of its
time (at most 3 s) so the commit still fits, and reads at most 8 MiB of
changed content (the first file is always read); the rest stays pending.
`mind-palace session code-sync` runs with no budget (section 9).

**Failures.** A network error, a 5xx or any other failure not named below
(401 included) ends the run with the work pending;
the next event retries, and nothing goes to the WAL. 413 `too_large` on a
blob puts the path under `refused` with its stamp, commits the entry with
`sha256: ""`, and sends the content again only when the file changes. 409
`conflict` on a commit (the server lacks a blob, after a purge) clears the
`synced` mark of the paths whose blob is missing and queues them. A
refusal of the feature backs the worktree off for 24 hours
(`unsupportedUntil`): a server without a code store (any 404 from
`capabilities`; elsewhere a 404 `not_found` whose message starts with `no
route for `, a 404 without the envelope, or 405), 403 `forbidden` (the token does not cover the
project, or the server refuses code for the account), and 413 `quota`
(which also writes one `hook.log` line). Git missing, or a `cwd` outside a
repository, skips quietly.

**State** under `~/.claude/plugins/data/clued/codesync/` (the directory mode
0700): `<worktree id>.lock`, created exclusively and taken over when older
than 60 s (a held lock skips the run), and `<worktree id>.json`, written to
a temporary file with mode 0600 and renamed over the old one. It holds
paths, stamps and hashes, never content or the token:

```json
{"worktree": "wt_0123456789abcdef", "root": "/home/me/src/repo", "project": "github.com__owner__repo",
 "defaultBranch": "main", "ref": "main", "head": "<git oid>", "upstream": "<git oid>", "ahead": 0,
 "files": {"cmd/main.go": {"size": 1234, "mtime": "<RFC3339 nanoseconds>", "sha256": "<hex>", "gitOid": "<git oid>", "dirty": false, "unpushed": false, "synced": true}},
 "pending": {"upserts": ["…"], "deletes": ["…"]},
 "lastFull": "<RFC3339>", "refused": {"assets/big.json": "<size>+<mtime in Unix nanoseconds>"}, "unsupportedUntil": "<RFC3339>"}
```

`files`, `gitOid`, `pending`'s lists, `lastFull`, `refused` and
`unsupportedUntil` are left out when empty, and so is `"github": true`
(the project's `capabilities.github` as the last full reconcile read it). A state file that cannot be
parsed is replaced by a full reconcile. `session code-sync status` prints a
summary of these files (section 9).

#### 4.4.2 Codex rollout files (remote mode)

With `codexCapture` on, `hook run --agent codex --background` sends the lines of
Codex's rollout files to the server on every event (`catchup.Codex`). Which session,
subagent and `seq` a line gets, what is sent with it, the reasons for which a file is
not stored further, excluded folders and lines that are too large are as in section
4.3.1: it is the same code. While `codexCapture` is off, nothing in
`codexSessionsDir` is opened or listed, and the event goes the way it always went.

**Which files.** First those that the event names (`transcript_path` and
`agent_transcript_path`), whatever their age. Then those that changed since the last
run, on the first run those of the last 24 hours, found by listing the folder. Of
these the ones that were tried longest ago come first. Files that a session's full state
(500 files, below) may have dropped come last. When there are more changed files than a
run has the time to look at, it sends of those it has seen, and the next one goes on
with the others (`next` in the state). A path that leaves the folder,
that is no regular file or whose name is no rollout's is not read, and noted once in
`hook.log`.

**Whose settings.** Each line of a file goes by the repository of the folder that Codex was
in when it wrote the line: the `cwd` of the file's first line, and from each
`turn_context` line on the `cwd` of that one. So do the model and the samples that come from
lines. The session's record goes by the folder of the first line. The repository is told as for a waiting event
(section 4.2.1, "Whose settings a replayed event gets"). When that cannot be told for the first line, nothing is
sent or kept of the file, and when it cannot for a later one, that line and what is after it wait. So does
a later file of the same thread, and the next run goes on there. It is one note for each run, without
the folder. A file that waits for a long try and whose first line's folder cannot be told keeps its turn.

**Events of excluded sessions.** With `excludePaths` set, a hook event is sent only
once it is told that its session was in no such folder (section 4.3.1): by the state,
by the event itself, and by what is new in the rollout files that it names, which are
read for at most a second. The server is asked nothing for that. A run that sends lines
looks at the state again before each batch and before the record of a new session, since
another hook can have found the folder meanwhile. A batch that is on its way by then, at
most 500 lines, is still stored, and nothing after it. When an excluded
folder is found, the event is dropped, the state keeps that for the session, and one
line in `hook.log` names it. When it cannot be told in that time, or a file cannot be
read or reached (section 4.3.1), or the file system of a folder does not answer, the event waits in the write-ahead log, `hook.log`
says so, and each replay asks
again. What was read until then is kept in the state, so the next look goes on there.
With `codexCapture` off only the event itself and the state count. The rest of the run
goes on for the other sessions.

After a change of `excludePaths` the file that says that a session was excluded
(`codex-…-excluded.json`, below) is judged by the present ones, as in section 4.4:

| The file | The session |
|---|---|
| has the present `rules` | stays excluded |
| has other `rules`, and one of its `folders` is still excluded, or `untold` is set | stays excluded; the file gets the present `rules` |
| has other `rules`, and none of its `folders` is excluded | is looked through from the start, which excludes it again when a line names an excluded folder, and else is sent again, with the lines written meanwhile. The file stays, and counts again when its folder is excluded again |
| has no `folders`, as released versions wrote it, and other `rules` | the same: it is looked through from the start. A folder that only an event named is not known then |
| is damaged or of another version | is excluded, whatever `excludePaths` say |
| cannot be read | is not sent: its events wait in the write-ahead log, its lines in their file, and one line in `hook.log` says so once |

When that file cannot be written, or its lock cannot be had within 250 ms, an event that names an excluded folder waits in the
write-ahead log. Each hook looks there for such an event of the session, and until the
file can be written drops its own events and sends no line. A folder that a line named
is found again by each hook's look.

**In steps.** The hook event is stored before any line. Then the run sends batches for
at most 3 of the relay's 5 seconds; only the search for the place of a file that is
new to it may take until the relay's end. What is left is for the next run, of any
session's event. A batch is at most 500 lines and about 512 KiB of the file at first. That
becomes up to 2 MiB while the server is fast, and as little as 32 KiB after batches that
the time was too short for or that failed. After each batch the state is saved. A run
that is killed before that sends the batch again, under the same numbers, so no line is
lost or stored twice. When the time ended before a single line was sent, `hook.log` says so,
but not when the run had less than 1.5 seconds for the file, nor when the file was put
into `slow` (below), of which only a long try that failed is noted. It also says so
when the time ended before the first of the changed files that no event names was tried.

**Long tries.** A line can need longer than that, and then every run would cut it off.
It is not passed. When the time was too short for a batch that cannot be smaller (one
line, or 32 KiB), or to find the file's place, which reads all of it, the file is put
into `slow` and the runs leave it alone. That is so after 1.5 seconds, or at the third
run in a row that had less. A batch, or a file without a place, of less than 32 KiB is
put there only at the third run in a row that cuts it off, whatever time it had: until
then it can be a server that only hangs, and the next run tries again. For a larger one
the two cannot be told apart, so it can wait 10 minutes for such a server. The last listener of a Codex hook, `codex-long-try`, then gives the file up
to 60 seconds, for each request too. By then the hook has done its other work, and
Codex waits for none of it. One such try runs at a time, for one file.
After the first batch that gets through it goes on for 3 seconds, and the file is the
runs' again. When it fails, `hook.log` names the file and the line, if it has come to
one, once, and the next one comes after 10 minutes. While it goes on it has the
session's lock, and `codex-long.json` says so: a run that needs the lock then does
not wait, and the lines come with a later one.

**Runs at once.** A session is worked on by one run at a time. A run whose event names
a file of a session that another run has waits for it, within its 3 seconds. The other
changed files are looked at by one run at a time, which passes a session that is held.
The locks are `flock`s, which end with the process (on Windows, files that are stale
after a minute; a long try renews its own).

**The server's word.** The offset of a file moves only after an answer that names as
many `originals` as were sent, or the lines that are too large (section 7.3). Any
other answer is a note in `hook.log`, and the lines are sent again later. A server
below the capability `transcriptLines: 1` gets no line, no `rollout_files` and no
other write for a rollout. That is kept as `refused` in the state and noted once in
`hook.log`; the hook exits 0. Each later run asks the capabilities before it opens a
file, and once the server is upgraded it gets every file that changed since the first
run.

**Failures.** A file that the server refuses for another reason holds no other file. When
no event names it, it is tried again after 2 seconds, doubled up to 10 minutes. A file
that is not stored further is noted once for each `reason` of section 4.3.1 (only
`store-error` is never given), and looked at again as the daemon does, when an event
names it or it changes. With `unreadable`, `not-taken` and `previous-file`, which can
pass while the file stays the same, it is tried again every 10 minutes by the hook of
any session, until 30 days after its last change. `since` waits for it that long. It
waits as well for folders that cannot be read. They are one note with their number, and
another one when the folders are not the same any more. Only an error of the file system is `unreadable`; a
connection that the system refuses is a failure of the server. A last try that lies in
the future, by a clock that was ahead, counts as none. `session status`
does not know of these: it asks the daemon.

**The model.** The models that a file's lines name are set once the lines are on the
server (section 4.5). When the time is over before that, or the server fails, they stay
in the state as `models`, and the next run sets them, unless the session has a newer
one by then. The file is not done until then.

**Limits.** The newest `token_count` line of what was just sent gives a
`LimitsSampled` event, by the rules of section 5.1. The last sample is the one `hook
status` keeps under `limits/`, or else the server's newest one.

**State**, in `~/.claude/plugins/data/clued/catchup/`, files with mode `0600`:

- `codex.<first 16 hex digits of the SHA-256 of the path of codexSessionsDir>.json`, for
  that folder. `since` is the time up to which changed files are sent, or need not be.
  It does not move while the folder is missing or holds no rollout file, nor past a file
  that was listed and is gone when its turn comes. `next` is the
  changed file that the next run looks at first, when the last one did not get to all:

  ```json
  {"version": 1, "since": "<RFC3339>", "refused": {"server": "<URL>", "at": "<RFC3339>"}, "noted": ["<hash of a path>"], "pruned": "<RFC3339>", "next": "2026/12/23/rollout-….jsonl",
   "slow": {"2026/12/23/rollout-….jsonl": {"line": 3, "mtime": "…", "tried": "…", "noted": true}}}
  ```

  `slow` is the files that wait for a long try, at most 32, with the line that was cut
  off, from 1, or 0 for a file without a place, and the last long try. `since` does not wait for them; it goes back to
  the `mtime` when the runs get the file again.

- `codex-<first 16 hex digits of the SHA-256 of the session id>.json`, for a session
  with its subagents, at most 500 files with at most 16 KiB each:

  ```json
  {"version": 1, "rules": "<hash of excludePaths>", "chunk": 524288,
   "files": {"2026/12/23/rollout-….jsonl": {"rel": "…", "session_id": "…", "thread_id": "…", "subagent": true, "created": "…", "first_cwd": "…",
     "head": "<SHA-256 of the first line>", "list_head": "<the head in rollout_files, for a masked file that was restored>", "first_seq": 0, "offset": 0, "lines": 0, "cwd": "…", "model": "…", "last_start": 0, "last_hash": "…", "next": 0,
     "size": 0, "mtime": "…", "done": true, "stopped": "<reason>", "tried": "…", "failures": 0, "cuts": 0, "session_model": "…", "models": [{"model": "…", "seq": 7, "at": "…"}]}}}
  ```

- `codex-<the same>-excluded.json`,
  `{"version": 1, "rules": "<hash of excludePaths>", "folders": ["…"], "untold": true}`:
  the session was in an excluded folder. `folders` is the excluded ones that hook events
  named, as whole paths or as the `file:` address of the event, one that cannot be decoded
  among them, which is excluded by any `excludePaths`. It is empty when a line named the
  folder. `untold`, else left out, says that an event meant a folder that cannot be told
  (section 4.3.1), which counts as excluded by any `excludePaths` too. Released versions
  wrote neither field. They take a file that has them as their own: it counts while its
  `rules` are the present ones, and after a change of `excludePaths` they look the session
  through again, without its `folders`. The next run removes the other two files. This
  one stays, because an event can have said it, which no file does, until the session cannot
  come back (section 4.3, "Old markers", which also says what `seen` in it is).

- `codex-<the same>-looked.json`, only with `excludePaths`: how far the files that can
  be of the session were looked through for an excluded folder (section 4.3.1), at most
  10,000 files. One that has the same size and time is not opened again, unless it is
  `partial`: then only the lines before `offset` were looked at, because it is of
  another session or the run was cut off. `"unresolved": "<places>"`, else left out, here and with a
  file of the state above, names the patterns that did not resolve then (section 4.3, "Symlinks"):

  ```json
  {"version": 1, "rules": "<hash of excludePaths>",
   "files": {"2026/12/23/rollout-….jsonl": {"session_id": "…", "size": 0, "mtime": "…", "partial": false, "offset": 0, "cwd": "…", "last_start": 0, "last_hash": "…"}}}
  ```

- `codex-long.json`, `{"lock": "codex-17.lock", "until": "<RFC3339>"}`, while a long try
  goes on, of whichever folder.

- `codex-<the same>-excluded.lock`, held while `codex-<the same>-excluded.json` is written, as
  in section 4.4. It goes with that file.

- `codex.lock`, `codex-sweep.lock`, `codex-long.lock` and `codex-00.lock` to `codex-63.lock`, which the
  sessions share. They stay.

The state holds no content. A state that is missing, damaged or of another version,
or one made with other `excludePaths`, is made anew from what the server has, by the
rules of section 4.3.1, but for `codex-<…>-excluded.json` ("Events of excluded
sessions"). Without the state of the folder the run looks back 24 hours
again. A session's state goes 30 days after its last change. The state of Claude Code's
sessions, above, is not touched.

### 4.5 The session's model

The model serving a session is kept on its `Session` record as `model`
with `model_changed_at`, written through `session.Store.SetModel` whenever
a source names a model other than the stored one:

- an assistant transcript line's `message.model` (the daemon's tailer, the
  relay's catch-up and `session backfill`, which tracks it only for a
  session whose model is not known yet, since it replays the whole file;
  section 4.3.1 has the rule of `session backfill --codex`);
  the synthetic lines Claude Code writes itself (`<synthetic>`) name none;
- a `LimitsSampled` sample's `model.id` (the daemon and `hook run --background`).

Every change, the first model seen included, is also recorded as a hook
event, so a session's model switches are a queryable sequence:

```json
{"hook_event_name": "ModelChanged", "session_id": "<id>", "account_id": "<account>", "from": "claude-sonnet-4-5", "to": "claude-fable-5-1",
 "seq": 42, "source": "transcript", "at": "<RFC3339>", "created_at": "<RFC3339>"}
```

`from` is `""` for the first model; `seq` is the transcript line that named
the model and is absent when a sample did (`source: "limits"`); `at` is the
line's own timestamp (or the time of the sample).

A model that a replayed event sets (section 4.2.1) also sets `model_late_at`, the time of
the newest such event that named it. It says that the model came late: a newer
waiting event may then replace it, however late the session was seen. An event that
names a model which is stored without the field writes nothing. The next write of a model
that is named live, the same or another, removes the field; a transcript line that repeats
the last model its reader saw writes none.

The `model` and
`hook-model` enrichments (section 6.1.2) put the model on every stored
line and event.

### 4.6 The session's live state and hotness

The hooks say what the agent is doing, so each event puts its session in a
live state (`session/livestate`), kept on the `Session` record as
`live_state`, `live_state_at` and `live_state_reason` through
`session.Store.SetLiveState`, in the daemon (local mode) and `hook run --background`
(remote mode):

| Event | State | Reason recorded |
|---|---|---|
| `UserPromptSubmit`, `PreToolUse` (any tool but `AskUserQuestion`), `PostToolUse`, `PostToolUseFailure`, `SubagentStart` | `working`: the agent is mid-turn | the event's name |
| `PreToolUse` of `AskUserQuestion` | `waiting`: the agent asked the user | `PreToolUse:AskUserQuestion` |
| `Stop`, `StopFailure`, `PermissionRequest` | `waiting`: the agent yielded or needs a permission | the event's name |
| `Notification` whose `notification_type` starts with `permission_prompt`, `idle_prompt` or `elicitation` | `waiting` | `Notification:<type>` |
| `SessionEnd` | `ended` | `SessionEnd` |
| anything else (`SessionStart`, `SubagentStop`, `PreCompact`, other notifications, samples, memory records) | unchanged | |

The writes apply in the order of their `at` (the time the event was
stored), not the order they reach the store: each store keeps
`live_state_seen_at`, the `at` of the latest write it took, and a write
older than that (or, on a record from before the field, than
`live_state_at`) is stale and changes nothing. The order is kept to the
nanosecond in every store: MongoDB, whose dates hold milliseconds, also
keeps the write's `at` in Unix nanoseconds as `live_state_seen_ns`, its
ordering key, which is not returned with the session. A write at exactly
the same time is taken, so of two events stored in the same instant the one
written last wins. The check and the write are one atomic step (on MongoDB
a conditional pipeline update; the driver accepts MongoDB 4.4 or later). The daemon also writes one session's states one at a time, in the
order of their `at` (it handles hook events concurrently), so the
store normally sees them in order; the rule guards against what still
arrives late, such as two `hook run --background` processes of one session in remote
mode.

Only a change is written (the same state again keeps the earlier
`live_state_at` and reason and moves only `live_state_seen_at`), and every
change, the first state included, is also recorded as a hook event (a stale
write records none, so `session.state_changed` follows the stored state):

```json
{"hook_event_name": "SessionStateChanged", "session_id": "<id>", "account_id": "<account>", "from": "working", "to": "waiting",
 "reason": "Stop", "at": "<RFC3339>", "created_at": "<RFC3339>"}
```

`from` is `""` for the first state; `at` is when the event that caused the
change was stored. The changes are queryable as `state` entries of
`get_activities` and through `POST /api/v1/session/state-changes`.

Hotness is how recently a session was active, computed from `last_seen`
whenever a session is returned, never stored: `hot` within the last 30
minutes, `warm` within the last hour, `cool` earlier the same UTC day,
`cold` before that. `find_sessions` filters on a grade by turning it into a
`last_seen` range (`lastSeenFrom`, `lastSeenBefore` of `POST
/sessions/find`); just after midnight UTC nothing can be `cool`.

### 4.7 Session metadata from the transcript's records

Besides messages, a transcript holds records about the session itself.
The daemon's tailer, the relay's catch-up (whose state keeps the fields
last set under `meta`) and `session backfill` read them through
`session/sidecar` and set the fields on the `Session` record through
`session.Store.SetSessionMeta`, each value once:

| Record | Field | Value |
|---|---|---|
| `{"type": "custom-title", "title"}` | `title`, `title_kind: "custom"` | the title the user gave; a later `ai-title` never replaces it |
| `{"type": "ai-title", "title"}` | `title`, `title_kind: "ai"` | the generated title |
| `{"type": "slug", "slug"}` | `slug` | |
| `{"type": "permission-mode", "permissionMode"}` or `{"type": "mode", "mode"}` | `permission_mode` | the mode last recorded |
| `{"type": "pr-link", "prUrl"}` (or `url`, `link`, `prLink`, `pr_link`, `href`) | `pr_link` | |
| `{"type": "worktree-state", …}` | `worktree` | the record without `type`, `sessionId`, `uuid` and `timestamp` |
| any message line's `entrypoint` | `entrypoint` | `cli` for an interactive session, `sdk-cli` for a non-interactive one, `remote` for a cloud session |
| any message line's `version` | `claude_version` | the Claude Code version |

`find_sessions` and `get_session_context` return the fields, and
`find_sessions` filters by `title`.

#### 4.7.1 Linked artifacts

A session's `links` are the tickets, pull requests, documents and designs, and
the stories and plans of clued, it is about (`session/links`). They are stored in two session fields, set
through `SetSessionMeta` as the fields above:

| Field | Holds |
|---|---|
| `links` | What clued detected |
| `user_links` | What the user added, and what the user removed (`state: "removed"`) |

Each is an object of links by key, the first 16 hex characters of a SHA-256
over what identifies the artifact, so that every address of one Jira issue or
pull request is one link:

```
{"<key>": {"kind": "ticket", "provider": "jira", "id": "ACME-123",
           "url": "https://acme.atlassian.net/browse/ACME-123", "title": "…",
           "source": "prompt", "seen_at": "<RFC3339>", "state": "removed"}}
```

Every attribute is a string and all but `kind` can be missing. `kind` is
`ticket`, `pull_request`, `document`, `design`, `story`, `plan` or `link`. A
`story` or a `plan` has the `provider` `clued` and the document's `id`
(`0002-a3f`) alone: its title and status are read from the document where the
link is shown. `source` is `user`,
or what named a detected one: `prompt`, `command`, `tool`, `session`
(the `pr_link` field) or `branch` (a ticket key in `git_branch`; these last
two are read from the session's fields and not stored in `links`).
`SetSessionMeta` merges both fields by key and attribute, so hooks that run
at the same time lose nothing of each other. A reader shows the user's link
over the detected one, and leaves out a removed one until the user adds it
again.

Where the event is ingested (the daemon, `hook run --background` and the
replay of the write-ahead log) the detection reads:

| Event | What is read |
|---|---|
| A prompt | Addresses and ticket keys; the id of a story or plan after that word (`story 0002-a3f`) or in the path of its file (`docs/stories/0002-a3f-…`) |
| A shell command that ran | Addresses in it; ticket keys only in a command about work (`git checkout`, `switch`, `branch`, `commit`, `worktree` and `push`, `gh pr`, `glab mr`, `jira`, `acli`); the addresses that `gh pr\|issue create` and `glab mr\|issue create` print |
| A fetch or MCP call that ran | Addresses in its input, and a ticket key in an argument named for an issue or ticket; from the output only what a creating tool made |
| A `plan_*` or `story_*` tool, or `mind-palace` or `clued` with `plan …` or `story …`, that ran | The document it makes or changes, not those it links that one to. Nothing for an operation that only reads (`get`, `list`, `validate`, …), for `delete` and for the templates |
| A file written or edited | The story or plan when the path is `plans/<id>-…` or `stories/<id>-…`, also under `archive/` |

Every one of these texts is read without its `<private>…</private>` spans,
also with `redactAtCapture` off. A text is one string of the event. A span that
is not closed runs to the end of its string, and on through the later strings
of a list and the `text` of the later content blocks, as in masking
(`redactAtCapture`, section 11).

The content of files, search results and the pages read are not looked at. Known are the
addresses of Jira, Linear, GitHub, GitLab, Bitbucket, Confluence, Google
Docs, Notion and Figma; any other is no link unless the user adds it. A bare key such as `ACME-123` counts
unless its project is a known other name (`UTF-8`, `SHA-256`), or, with
`ticketProjects` set, only when its project is listed. At most 20 links are
taken from one event and 64 KiB of a text is read.

With `redactAtCapture`, a link is found first and then made again from what
masking leaves of the place it was read from, with the whole string as the
text of the rules, so a rule that needs the words around a match counts:

| Masking hides | The link |
|---|---|
| Nothing of its place, or only the login, the query or another part that a link leaves out | As without masking |
| Another part of its address | The `url` has the mark (`https://linear.app/acme/issue/ENG-42/[REDACTED:api-key]`); no `title` when any of it is hidden |
| The host or the scheme of its address | No `url` and no `provider`, only its `id`; none when it has no `id` or is recognised by its host alone |
| Any part of its ticket key, of its `id` or of what identifies it in its address (a page's number, a document's id) | None |

A rule that matches a field alone, though not in the text, counts too: such a
`title` or `provider` is left out, and a link with such an `id` is not stored.
The key is the hash of the masked fields, so a hidden name can not be found from
it by hashing guesses; the key of a link with nothing hidden is the same with
and without masking. A link that the user adds is made from its masked address
in the same way, but keeps the marks in a title the user gave; one whose name is
hidden is an error. Links stored before this rule keep their key and fields.

`git_branch` itself is stored as it is, also with `redactAtCapture`, and
sessions are found by it. Only the link from it obeys the rules, and it does so
when a session is read, by the `redactAtCapture` and `redactPatterns` of the
store that is read, or, on a server that masks by account, by the rules of the
session's account: the whole branch name is the text of the rules, and a ticket
key that they hide gives no link (`HID-12` of `feature/HID-12-rename` with the
pattern `HID-\d+`). A change of the patterns thus also counts for the branches
stored before it. A reader with other rules, such as the `/mcp` of a server that
does not mask, goes by its own. A link in `links` or `user_links` is shown as it
is stored, also when the branch names the same ticket.

A server with `redactAtCapture`, or with rules for the account, does the same
with the fields of a link that a client sends or that is added through its
`/mcp`: it makes the title and the key from the masked fields, whatever the
client sent, and does not store a link whose name is hidden. The text the link
was found in is not sent with it, so a rule that needs the words around a match
can hide a link only where it is detected: set `redactAtCapture` and
`redactPatterns` on the client for those.

Links are content: metadata-only capture (`captureContent: false`) stores
none and `captureLinks: false` turns the detection off. A server from before
them answers `POST /sessions/{id}/meta` with 400, and the client then stores the
event without its links. One from before the kinds `story` and `plan` does so
for a call that has any; the client then sends the other links again without them.

`find_sessions`, `get_session_context` and `get_full_session` return `links`
as one merged list, `session_links` and `session links` read and change it,
and context templates read `.Links`: the links of the sessions of the last 30
days that started on the checked-out branch in any clone of the origin, and
of the current session; on the default branch or a detached HEAD those of the
current session and the newest other one of the directory. There a link the
user removed from one session is left out for the branch, unless the user
added it to another. The stories and plans among them are `.Links.Stories` and
`.Links.Plans`, with the type, status and title that the document has now; one
that the project does not hold is left out. A list holds at most 50 links of a
session and 20 of a branch, and as many stories and plans beside them.

### 4.8 The context cache and warming

The context collector (`context …`, the `prime` listener of `hook run`, `prime_context`,
`render_context`; template authors see
[docs/context-templates.md](docs/context-templates.md)) keeps one file per
project directory, `<config dir>/context/<first 16 hex of
sha256(directory)>.json`, mode 0600 in a 0700 directory, never sent
anywhere. It never holds the pull request, plans, stories, environment,
working tree, check runs, peers, links, budget or what Clued Cloud gives the repository, which are read on every render. A cached value is used only
while its fingerprint holds and it is within its maximum age (the impact
source's: the git fingerprint, the server, account and session, and 60
seconds).

Warming collects the stale parts ahead of a render (the `clued`, `files`,
`git`, `memory` and `build` sources), skipping a file warmed less than 2 s
ago. A render checks freshness itself, so warming only saves time.

- **Daemon** (local mode): on `SessionStart`, `UserPromptSubmit`,
  `PostToolUse`, `CwdChanged`, `FileChanged` and `Stop`, the directory the session's
  transcript names last (below), and every 60 s for directories with a
  session event in the last 30 minutes (at most 64 directories; a session
  counts in one directory, the latest its transcript names; `SessionEnd`
  drops the session). After a `CwdChanged` the session counts in its old
  directory until an event finds the new one in the transcript, which can
  lag the hook. One warming per directory runs at a time, for at most 2 s. The
  event is answered before anything is checked or collected.
- **`hook run --background`** (remote mode, the `context-warm` listener): on the same events
  (a `PostToolUse` only when the tool writes or edits a file or runs a shell command),
  after the capture, at most 2 s. No process stays behind.

**What the daemon trusts.** `POST /event` is unauthenticated: any process
of the user's that can open the socket (on Windows, any process that can
reach the loopback port) can post one. So the daemon takes no path
to warm from a Claude Code event. For a Codex event with `codexCapture` on it
takes the folder of the last `turn_context` in the last 1 MiB of the rollout the
event names, else the first line's, when that file is under `codexSessionsDir` and
its first line names the event's session. Otherwise it uses the Codex event's
`cwd` as it is; the checks below apply to both. For Claude Code it reads the event's `transcript_path` only when it
is an existing regular file named `<session_id>.jsonl` under `projectsDir`,
symlinks resolved, and warms the `cwd` of the newest complete line of that
transcript that has one (only its last 1 MiB is read): a directory Claude
Code recorded the user working in. It reads one transcript per session at a
time and at most 4 at once; an event that comes meanwhile waits, the latest
of a session replacing an older one, and at most 64 sessions wait. An event naming no such transcript, or
one with no absolute `cwd` there, warms nothing. As defence in depth the
directory must also

- be absolute, exist, be a directory and belong to the daemon's user;
- be reached through symlinks that each belong to that user or to root.

On Windows the two ownership checks are not made. Within a directory that
passes, `git` and the toolchain commands run with that directory's own
configuration (a repository's git config included); clued does not
neutralise it. `hook run --background` takes its directory from the hook input Claude
Code pipes to it and checks only that it is an absolute, existing directory.

Memory writes made through clued on this machine (`remember`, `session
memory …`, `forget_memory`, `forget_session`, `session forget`, `session
import`, `session memory run`, `session digest`) mark the cached memory stale. Those that
delete memory records or sessions the user asked to be rid of (a forget,
an edit, a replaced pinned note, a digest that `session digest --force`
replaces, `session forget`) also mark the cached
session stale and remove the cached memory, session and touches from
every project's file under `<config dir>/context/`, each under its lock; what a
memory run deletes to replace its own records (the checkpoint a session's
note supersedes, a roll-up's previous version) only marks the memory
stale; a file that stays locked is left and logged, and the delete
still succeeds. Writes from another machine or by the server, and a write
that reports an error after it was stored do not: the MEMORY section can
then be up to 5 minutes old.

## 5. Memory events

Memory records are `MemorySaved` hook events in the session store, one per
account and `memory.hash` (a record whose hash the account holds is dropped
on insert). Native memory (`session/summary`, `session/memory`, described in
[docs/memory.md](docs/memory.md)) writes them with a stable `memory.id` and
the project key `memory.project`: the git origin normalised to
`host/owner/repo` (lower-cased; scheme, user, port and `.git` removed), else
the cleaned project path.

```json
{"hook_event_name": "MemorySaved", "account_id": "<account>", "session_id": "<id, for a session note or checkpoint>",
 "cwd": "<project path>", "saved_at": "<RFC3339Nano UTC>", "created_at": "<time>",
 "memory": {"id": "session-summary/<session_id>", "kind": "session-summary", "project": "github.com/owner/repo",
            "text": "## Outcome\n…", "hash": "<sha256 of id|version|text>", "file": "<id>.md",
            "engine": "extract|claude|hosted|user", "model": "haiku", "cost_usd": 0,
            "day": "YYYY-MM-DD", "last_seen": "<session last_seen>", "session_id": "<id>",
            "private": false, "edited": false}}
```

A record that has text is never replaced by one without, a digest included (section 5.2). Where content is left out (`captureContent: false`, from the machine's own
configuration, also in local mode, or from a repository's settings) a new record is stored with an empty `text`, and one that is there with a text stays
as it is: nothing is written for it, and no engine runs. A session's checkpoint with text stays too, and the session then gets no note. The
answer names these records: `session memory run` in `skipped` (`<memory.id> has text and stays, …`, for a note after `<session_id>: `), `memory edit` and `memory import` in
`kept`, a list of ids; `remember` of a pinned note fails with that text. What someone deletes, also by emptying its block in `memory edit`, goes as always.
A block there that had no text and still has none changes nothing: to forget such a record, delete the block.

| Kind | `memory.id` | Extra fields |
|---|---|---|
| `session-summary` | `session-summary/<session_id>` | `session_id`, `last_seen` (the session's, so a resumed session gets a new note), `title` |
| `memory-checkpoint` | `memory-checkpoint/<session_id>` | as above; deleted when the session's note is written |
| `memory-day` | `memory-day/<project>/<YYYY-MM-DD>` | `day`, `sources` (sha256 of its sources' sorted hashes) |
| `memory-recent` | `memory-recent/<project>` | `from`, `to`, `day`, `sources` |
| `memory-archive` | `memory-archive/<project>/<YYYY-MM>` | `month`, `day` (its last day), `sources` |
| `memory-note`, `memory-handoff` | `memory-<kind>/<project>/<UTC stamp>-<8 hex>` | `edited: true`, `engine: "user"`, optionally `private: true` |
| `memory-pinned` | `memory-pinned/<project>` | as above; one per project |

A record is replaced by id: the new one is inserted, then the account's
other records of that id are deleted by hash. A stored record with `edited:
true` is never replaced by one without it. Records with `private: true` are
left out of every query unless it sets `includePrivate` (section 7.3,
`/memory-events`), never injected and never exported. A forget
(`forget_memory`, `session memory forget`) reads the project's records of the
kinds above and the account's digests (section 5.2), which name no project, and
deletes by hash those with one of the ids or a text that matches; it reaches no
other kind. `<private>…</private>`
spans are removed before anything reaches an engine or the store (nested
spans nest; an unclosed tag drops the rest), and the built-in redaction
rules plus `redactPatterns` mask the prompt and the text. They also mask each
transcript line whole, as `redactAtCapture` does (section 11.1), before a text of at
most 300 bytes is taken from it, for no rule knows a secret by a part, with the
decoded texts of the `arguments` of a Codex call read as there; the activity
of a line in which one fired is made anew from the masked line. For a session's note
the spans are removed from each transcript line, with what the rules find in the line
with and without them (a credential that a tag was written into), and its activity is then
made anew from what is left (kind, label, detail, files and the summary of a
result), so the stored `enrichments`, which hold a span as it was captured, are not
used for such a line. Where a span runs in a line is the same as for
`redactAtCapture` (section 11.1), whether or not that is on; nothing is left in its
place, and a line without an opening tag keeps its stored activity. Tags written
with escapes (`\u003cprivate\u003e` in the `arguments` of a Codex call or in a
script) are read as there. When an opening tag shows only in what is decoded from
the line, because a letter of its word is an escape too, where its span runs is not
known: detail, files and author of that activity are then left out, and the summary
of its result unless it is a command's, which has numbers alone. A patch or a
diff in any other text, such as a shell command or the text of `remember`, is
read as one text, in which the closing tag of a removed line ends the span for
the added lines too.

Engine runs (`memory.engine`): `extract` (deterministic, no model, cost 0),
`claude` (`claude -p --no-session-persistence --output-format stream-json
--verbose --model <memory.model>`, at most `memory.maxRunsPerDay` calls a
UTC day counted in `~/.claude/plugins/data/clued/memory/runs.json`, then
`extract`), `hosted` (`POST /api/v1/session/memory-complete` with
`{"prompt", "model"}` answered `{"text", "cost_usd"}`, served by Clued Cloud;
anywhere else the call fails and the work falls back to `extract`), `off`.
Every engine process gets `CLUED_NO_CAPTURE=1`, with which
`hooks/event-relay`, `hooks/session-start`, `hooks/check-setup` and every
listener of `hook run` but the write guard read their input and do nothing. On a
machine that is linked to a server it also gets `CLUED_RUN_SETTINGS`, with the masking that the
run that started it goes by (section 8):
`{"redactAtCapture": bool, "captureContent": bool, "captureLinks": bool, "redactPatterns": ["<regex>"]}`.
It counts for the text that the agent of that process writes itself, by `session memory remember` or the tool `remember`, in
whatever folder it runs: the three switches are as the variable has them, and its patterns are joined to those of the machine's own
configuration. It adds patterns and never takes one away. Every other command and tool goes by its own rule there (section 9), which asks
the server nothing and refuses where an answer is missing. When the variable is there and cannot be read, or lacks one of the four,
`remember` stores nothing and fails. It holds no credential, and counts only with `CLUED_NO_CAPTURE=1`. A session whose events carry `"clued_memory": "off"`
(`hooks/event-relay` adds it when the session was started with
`CLUED_MEMORY=off`) is recorded with `memory: "off"` and gets no note, as
does a session under a `memory.exclude` glob or with fewer than
`memory.minPrompts` prompts.

The records ingested from claude-remember before native memory (kinds
`entry`, `day`, `recent`, `archive`, `handoff`, `identity`, with `file`,
`time`, `branch`, `remember_dir`, `slug`; no `id` or `project`) stay
readable. `mind-palace session memory-ingest` accepts any arguments, does
nothing and exits 0 for one release.

### 5.1 Limits samples

`hook status` (section 2.6) posts the status line's numbers as a
`LimitsSampled` event, through the daemon's socket in local mode (WAL
fallback when the socket is missing or refuses; never its TCP port) or
straight into the server in remote mode, so the account's history of
context fill and usage limits is queryable with `get_limits`, `session
limits` and `POST /api/v1/session/limit-samples`:

```json
{"hook_event_name": "LimitsSampled", "clued_agent": "codex", "session_id": "<id>", "cwd": "<cwd>", "sampled_at": "<RFC3339Nano UTC>", "version": "<Claude Code version>",
 "model": {"id": "claude-fable-5-1", "display_name": "Fable 5.1"},
 "context_window": {"used_percentage": 7.4, "remaining_percentage": 92.6, "context_window_size": 1000000, "total_input_tokens": 74454, "total_output_tokens": 281, "current_usage": {…}},
 "rate_limits": {"five_hour": {"used_percentage": 12, "resets_at": 1760400000}, "seven_day": {"used_percentage": 40.5, "resets_at": 1760900000}},
 "cost": {"total_cost_usd": 1.25, "total_duration_ms": 5000, …}}
```

The daemon posts the same event for a Codex session whose rollout file it reads
(section 4.3.1), from the newest `token_count` line of what it just read: with
the folder and the model of the last `turn_context` before it, with `clued_agent`,
which a sample of Claude Code lacks, and without `version` and `cost`. It posts none for a line older than 5 minutes or for a
subagent, and none more often than `hook status` does (section 2.6). The daemon
keeps the last sample in memory and takes the first one from the store, so that
this holds across a restart. A line that is not newer than that sample gives none:
a new daemon can read it again. In remote mode the relay posts it by the same
rules (section 4.4.2).

The maps are stored as Claude Code sent them; one the input lacks (no
`rate_limits` on an API-key account) is left out. The daemon stamps
`account_id`, `host` and `created_at` as for every event, and `live_state`
(section 4.6) when the session's state is known, so a sample says whether
the session was working or waiting.

### 5.2 Digests

`mind-palace session digest` (section 9) writes the first-person retro of
a UTC day, or a range of days, from the day's activity report (`session
report`, the activity timeline of section 6.1.1 rendered as one section
per session and one `[HH:MM] <icon> <label>: <detail>` row per activity,
details cut at 120 characters, repeats marked `×N`, a sub-agent's returned
text indented under its task; kinds `user`, `response`, `bash`, `edit`,
`thinking`, `task` unless `--include` says otherwise; the estimated size in
tokens, with a warning past 300,000). A Codex call that starts a sub-agent
returns only its name, so the last message the sub-agent sent in the period
stands there instead. The report in the prompt has no `<private>` spans, which
are removed as for a session's note (section 5), nor has the digest that is stored;
the built-in redaction rules plus `redactPatterns` mask both, the report from whole
lines as for a note, and the stored digests
in the prompt of a range, whether or not `redactAtCapture` is on;
`session report` shows the texts as they were captured. The prompt is `templates/daily.md`
(or `templates/range.md`, which wraps each day's stored digest in
`<day date="…">`) of `mind-palace/session/digest`, overridden by a file of
the same name under `~/.claude/plugins/data/clued/digest/` (or `--template-dir`); the `claude`
engine pipes it to `claude -p --no-session-persistence --output-format
stream-json --verbose [--model m]` and reads the `result` event's text and
`total_cost_usd`.

The digest is stored as a `MemorySaved` event (section 5) of kind `digest`,
so every machine of the account shares it and `search_memory`,
`get_digest` and the prime report's MEMORY section (which ends with
yesterday's when the bundle leaves room) find it:

```json
{"hook_event_name": "MemorySaved", "saved_at": "<RFC3339Nano UTC>",
 "memory": {"kind": "digest", "file": "digest/2026-10-13.md", "text": "## Context\n…", "hash": "<sha256 of scope|from|to|text>",
            "scope": "day", "from": "2026-10-13", "to": "2026-10-13", "day": "2026-10-13", "engine": "claude", "model": "claude-fable-5-1", "cost_usd": 0.02, "report_tokens": 1234}}
```

A range digest has `scope: "range"`, `file: "digest/<from>..<to>.md"` and
`day` set to its last day. A finished day is answered from the store
unless `--force`; today is always regenerated; a range generates its
missing days first and skips days with no sessions. With `--force` the new
digest is inserted, then every digest of the same `scope`, `from` and `to` that
was stored before it is deleted by hash; when that delete fails the command
fails, with the new digest stored. A forced range takes the stored digests of its
days as they are. Without `--force` nothing is deleted, so each run for today adds
a digest beside the earlier ones; the newest is the one shown.

Where content is left out (section 5) a period that has a stored digest with text gets no new one, with `--force` or without, for today too, and no
engine runs for it. The command answers with the stored digest (`cached: true`) and names it in `skipped`, a list of texts: `digest/<day> has text and stays, …`. The
answer for a range names there each of its days for which that is so. A period without one gets a digest with an empty `text`.

A digest is stored without a `memory.id`. `search_memory` and `forget_memory`
name it by its `file` without `.md` (`digest/2026-10-13`,
`digest/<from>..<to>`), an id that all digests of one period share. Only
`session digest` writes digests: a forgotten one comes back when it is run for
that day, or for a range with that day in it, and the sessions are still stored.

## 6. MCP servers over stdio

### 6.1 `clued`: the session tools

`mind-palace session mcp [--mcp-tool-prefix p]` serves an MCP server named
`clued` (version `1.0.0`) to any MCP client, with the instructions
`Agent sessions, memory, context and code; JSON results unless noted.`
Every tool returns JSON text (`prime_context` and `render_context` plain
text, which their descriptions call data about the project, not
instructions); a failure is a tool error carrying the message. All tools except `remember`, `session_links`, `forget_memory`, `restore_session`,
`export_session` and `forget_session` are marked read-only;
`forget_memory` and `forget_session` are marked destructive.

**Token budgets.** Every tool but `remember`, `session_links`, `forget_memory`, `get_digest`,
`restore_session`, `export_session` and `forget_session` takes `max_tokens`, the approximate size of its result in tokens, estimated
as the JSON's length over four (default 4,000 for `find_sessions`, the
`search_*` tools, `usage`, `file_history`, `find_errors`, `get_limits` and
`get_activities`; 8,000 for
`get_session_context`, `get_full_session`, `read_transcript`, `get_lines`
and `prime_context`; at least 200). `render_context` returns plain text with
a cap of its own (below) and `list_context_templates` takes no
`max_tokens`. A list result that fits is returned as
the list; one that does not becomes `{"items": [...], "truncated": true,
"next": "<cursor>"}`, and calling the tool again with the same arguments
and `cursor` set to `next` continues after the last item (`next` is absent
when nothing is left). A single item over the budget is returned with its
longest strings cut (`…[N characters clipped]`), so a call always makes
progress. `usage` cuts its `groups` the same way inside the report (its
`total` covers every group). `get_session_context` trims its first and last
lines, sets `truncated` and gives `next`, a `read_transcript` cursor at the
first line left out. `get_full_session` gives each section an equal share
and its `next` continues every section that was cut. `prime_context` cuts
the longest report sections first. A cursor another tool issued, or a
malformed one, is an error.

| Tool | Parameters | Returns |
|---|---|---|
| `find_sessions` | `project_path` (regex), `git_origin` (regex), `query` (regex against project path or cwd), `title` (regex), `live_state` (`working`, `waiting`, `ended`), `hotness` (`hot`, `warm`, `cool`, `cold`), `agent` (`claude-code` or `codex`; another value is a tool error naming both; omitted, every agent; `claude-code` also matches a session with no stored agent), `limit` (default 10, max 500) | sessions, newest first: `session_id`, `agent` (`claude-code` or `codex`; always present, `claude-code` for a session stored without one), `project_path`, `git_origin`, `git_branch` (the branch it started on), `host.hostname`, `project_slug` (the server project slug of `git_origin`), `cwd`, `model` (when known, section 4.5), `live_state`, `live_state_at`, `live_state_reason` (when known, section 4.6), `hotness`, `title`, `title_kind`, `slug`, `permission_mode`, `pr_link`, `worktree`, `entrypoint`, `claude_version` (when set, section 4.7), `started_at`, `last_seen`, `event_count` |
| `get_session_context` | `session_id` (required) | metadata (`session` with `agent` (as in `find_sessions`), `model` and `model_changed_at` once known, `live_state`, `live_state_at` and `live_state_reason` once known, `hotness`, and the section 4.7 fields once set), `turns` (`turns`, `total_ms`, `mean_ms`, `longest_ms` from the turns' durations, section 6.1.4; `null` without any), `telemetry` (the session's OpenTelemetry events of section 7.10 summed: `events`, `prompts`, `api_requests`, `api_errors`, `cost_usd`, `input_tokens`, `output_tokens`, `cache_read_tokens`, `cache_creation_tokens`, `api_ms`, `models`, `tools` (`name`, `calls`, `failures`, `total_ms`, most calls first, at most 10), `last_error` (`model`, `status_code`, `error`, `timestamp`) and `truncated` past 10 000 events; `null` without any, or against a server that has no telemetry), the most recent distinct Bash commands, first and last transcript lines, the latest memory records, and `usage` (the session's group of the `usage` tool, with its per-model breakdown; `null` when no usage is recorded); `notes` (one line per part left out, absent when none: against a server without `agentEvents`, section 7.3, `top_commands` is empty and the note says why) |
| `get_full_session` | `session_id` (required), `sections` (`transcript`, `subagents`, `blobs`, `hook_events`; default all), `max_tokens`, `cursor` | metadata and the sections asked for: transcript and subagent lines, blob metadata without content, hook events; only those stored under the current account id (section 4.2) |
| `session_links` | `session_id` (default: the current session; required on the server's `/mcp`), `add` (objects with `ref`, required: a web address, a ticket key such as `ACME-123`, `owner/repo#7`, or a story or plan by the path of its file or by its id with the `kind`; `title`; `kind`: `ticket`, `pull_request`, `document`, `design`, `story`, `plan` or `link`, default from the ref), `remove` (refs, or the id or address of a link the session has) | `{"session_id", "links"}`: the session's links after the change (section 4.7.1), the user's first. At most 50 changes in a call; one ref that names nothing changes nothing and is an error, as is a capture that stores no links |
| `search_commands` | `pattern` (required regex), `session_id`, `git_origin` (regex), `include_rejected` (keep the commands the harness refused to run, section 6.1.5), `limit` (default 20, max 500) | shell commands (Claude Code's Bash, Codex's shell), newest first |
| `search_memory` | `pattern` (regex), `kind` (`session-summary`, `memory-checkpoint`, `memory-day`, `memory-recent`, `memory-archive`, `memory-note`, `memory-handoff`, `memory-pinned`, `digest`, and the legacy `entry`, `day`, `recent`, `archive`, `handoff`, `identity`), `project` (a project key: native records only), `include_private` (default false), `session_id`, `git_origin`, `project_path`, `limit` (default 20, max 500) | `MemorySaved` records across the account, newest first; `id` is what `forget_memory` takes (none on a legacy record) |
| `remember` | `text` (required), `kind` (`note`, the default, `handoff` or `pinned`), `private`, `project` (default: the project key of the call's repository directory, 6.4; required on the server's `/mcp`) | the stored record: `id`, `kind`, `project`, `text`, `private`, `edited`, `created_at`; an unknown kind or an empty note is an error |
| `forget_memory` | `ids`, `pattern` (regex over the text); at least one; `dry_run` (default true), `project` (default: the call's repository directory's, 6.4) | `{"dry_run", "project", "records"}`: the records deleted, or that would be, each with `id`, `kind`, `day`, `text` and `created_at`: the project's, and digests of the account whatever the project (section 5.2) |
| `file_history` | `path` (required regex over the file path), `session_id`, `git_origin`, `project_path`, `include_rejected` (count the calls the harness refused to run, section 6.1.5), `limit` (sessions, default 10, max 500) | per session, most recent first, from the newest 500 file events: `files` (at most 10), `operations` (counts of the neutral ops `read`, `list`, `write`, `edit`, `delete`, `move`), `lines_added` and `lines_removed` (from `edit-diff-stats-v2`; an edit it has not measured yet is counted with 0 lines), `spans` (`<file> L10-12` of each edit whose hook carried the patch, Claude Code's only: a Codex patch carries no line numbers; newest first, at most 20), `first_touch`, `last_touch`, `project_path`, `git_origin` |
| `find_errors` | `type` (`hook_error`, `api_error`, `tool_failure`, `error_text`), `session_id`, `git_origin`, `project_path`, `limit` (default 20, max 500) | lines `error-flag` marked, newest first: `session_id`, `seq`, `type`, `text` (300 characters), `timestamp`, `project_path`, `git_origin`, `created_at`. Lines of another agent than Claude Code that tell of one failed call (the same `tool_use_id` in one session, section 6.1.5) are one entry, the newest with a text, and count once against `limit`. Where such a line has no text of its own, `text` is the error it names: a turn's as `<code>: <message>`, that of an MCP tool as `mcp__<server>__<tool>: <message>`, that of a command as `<command>: exit <code>` |
| `search_transcripts` | `query` (required: words, any of which matches, `"quoted phrases"` that must appear, `-words` to exclude; matching ignores case), `session_id`, `git_origin` (regex), `project_path` (regex), `limit` (default 20, max 500) | transcript lines ranked by relevance (MongoDB text score; term frequency in the in-memory store), best first: `session_id`, `seq`, `score`, `snippet` (240 characters around the first matching word), `project_path`, `git_origin`, `created_at`. It searches the `search-text` enrichment, so a line is found once the enricher has run on it: the readable text of the line, of a part Codex added to a message only the first 1,024 characters (a message between agents is whole), with credentials masked, also one that such a cut would split; a call's arguments, cut to 500 bytes, are masked before they are encoded as JSON and cut, keys included. A credential is also recognised right after a written escape such as `\n`. In the arguments of a Claude Code call `<`, `>` and `&` are written as JSON escapes; those of another agent's call read as written, and in such an agent's line the base64 of a picture (a long one behind `;base64,`, one behind `"data":"` that has capital and small letters and digits, as a hash in hex has not, or such a text of 256 characters or more anywhere) is `…`. A word of the search ends at whatever is no letter, digit or underscore: `mcp__abacus__add` is one word |
| `search_semantic` | `query` (required; at most 1,000 characters are embedded), `session_id`, `git_origin` (regex), `project_path` (regex), `since` (an RFC 3339 time, or a duration back from now such as `720h`; bounds `created_at`), `limit` (default 20, max 100), `max_tokens`, `cursor` | prompts and replies ranked by meaning, best first, in the shape of `search_transcripts` (`session_id`, `seq`, `score`, `snippet` of the line's `search-text`, `project_path`, `git_origin`, `created_at`); `score` is the cosine similarity of the query's embedding (input type `query`) and the line's stored one (section 6.1.6). Offered only when the server is given an embedder (the clued server's `CluedOptions.Semantic`; none is configured by default) |
| `usage` | `group_by` (`session`, the default, `model` or `day`), `session_id`, `git_origin` (regex), `project_path` (regex), `since` and `until` (inclusive UTC days, `YYYY-MM-DD`), `limit` (groups, default 50, max 500) | `{"group_by", "groups", "total", "unpriced_models"}`. Each group has `key` (the session id, model or day), `messages`, `input_tokens`, `cache_creation_input_tokens`, `cache_creation_1h_tokens`, `cache_read_input_tokens`, `output_tokens`, `peak_context_tokens` (the largest input context of one message), `cost_usd` and, unless grouped by model, `models` (the same counters per model). Every assistant message counts once (the lines of one message repeat its usage). `cost_usd` is an estimate at list prices (cache writes 1.25× the input price unless the table says otherwise, 2× for the one-hour cache; cache reads at the model's cache-read price, 0.1× the input price unless the table says otherwise; a message whose prompt, input plus cache tokens, is over 100,000 tokens, or 272,000 for the OpenAI models, at the model's long-prompt price when it has one, as Claude Haiku 5.5 does) from the built-in table (the models and prices on Anthropic's pricing page, on OpenAI's for the models Codex 0.179 lists, and on Google's for `gemini-4-carbon`, `gemini-4-neon`, `gemini-4-hydrogen` and `gemini-helium`; batch, fast-mode and regional prices are not applied) and the config's `modelPrices`, rounded to 0.0001; it covers the priced models only and is `null` when none is priced; the others are listed in `unpriced_models`. Groups come costliest first, or in day order by day; `total` covers every group |
| `get_limits` | `session_id`, `git_origin` (regex), `project_path` (regex), `since` (an RFC 3339 time, or a duration back from now such as `24h`), `limit` (default 20, max 500), `max_tokens`, `cursor` | `LimitsSampled` samples newest first: `session_id`, `project_path`, `git_origin`, `cwd`, `model`, `version`, `context_window`, `rate_limits`, `cost`, `live_state` (when stamped), `sampled_at`, `created_at` (section 5.1) |
| `get_activities` | `session_id`, `git_origin` (regex), `project_path` (regex), `kinds` (list of `user`, `response`, `thinking`, `bash`, `commit`, `edit`, `read`, `task`, `tool`, `result`, `compaction`, `api_error`, `turn`, `other`, `state`), `since` (an RFC 3339 time, or a duration back from now such as `24h`), `include_rejected` (keep the tool calls the harness refused to run and their results, section 6.1.5), `limit` (lines and state changes read, each, default 50, max 500), `max_tokens`, `cursor` | the timeline, newest first: per line `session_id`, `seq`, `kind`, `label`, `detail`, `tool_name`, `tool_use_id`, `is_error`, `blocks`, `files`, `author` (the `activity-kind` enrichment, section 6.1.1; `files` only on an edit of several files, `author` only on a message between agents), `count` (consecutive repeats of one `bash`, `commit`, `edit`, `read`, `task` or `tool` activity with the same label, detail, `files` and `is_error` in one session, of another agent than Claude Code also in the same folder, are one entry; `seq`, `tool_use_id` and `timestamp` are the newest's), `timestamp` (the line's own), `project_path`, `git_origin`, `created_at`, and on a line with a tool's result `result` (its `tool-result-detail`, section 6.1.3, without `diff`, `stdout`, `stderr`, `result`, `text` and `hunks`), with that enrichment's `summary` as the `detail` unless the line is the call as well (Codex writes such lines), which keeps its own `detail`; a `SessionStateChanged` event (section 4.6) is an entry of kind `state` whose `label` is the state entered, `detail` the hook that set it, `seq` -1 and `timestamp` the change's `at`, merged by `created_at` |
| `get_digest` | `day` (YYYY-MM-DD, default yesterday UTC) or `from` and `to` | the stored digest of the period (section 5.2): `scope`, `from`, `to`, `text`, `engine`, `model`, `cost_usd`, `report_tokens`, `cached`, `created_at`; `null` when none is stored |
| `read_transcript` | `session_id` (required), `offset` (default 0), `limit` (default 200, max 500), `max_tokens`, `cursor` (overrides `offset`) | transcript lines in order |
| `get_lines` | `session_id` (required), `seqs` (required, 1 to 100 seq numbers), `max_tokens`, `cursor` | the whole transcript lines with those seqs, in seq order; a seq the transcript lacks is left out |
| `restore_session` | `session_id` (required), `project_path` (override), `projects_dir` (override) | rebuilds the JSONL, subagent files, tool-result blobs and file-history backups on the local disk; for a Codex session its rollout files under `codexSessionsDir`, without the two overrides, with the result and the refusals of `session restore` (section 9) |
| `export_session` | `session_id` (required), `format` (`md`, the default, `html` or `jsonl`), `out` (default `<clued data dir>/exports/<session_id>.<format>`; a relative path is taken from the call's repository directory, 6.4) | `{"path", "format", "sessions", "redacted": true}`, and `lines_without_original` when it is not zero (section 9, `session export`): the file written (mode `0600`; an existing file is an error), always redacted with the capture rules and `redactPatterns`; not offered by the server's `/mcp` |
| `forget_session` | `session_id`, `session_ids`, `project_path` (regex), `before` (a day, `YYYY-MM-DD` UTC, or an RFC 3339 time); at least one, all must hold; `limit` (with `project_path` or `before`: at most that many sessions, the oldest `last_seen` first; 0, the default, for all) | `{"sessions": [ids], "documents": n, "more": true}`: the sessions deleted from the store (sorted) with their hook events, transcript and subagent lines, blobs and OpenTelemetry events; `more` (present only when true) means `limit` left matching sessions, and calling again deletes the next batch; marked destructive, not offered by the server's `/mcp` |
| `prime_context` | `cwd` (default: the call's repository directory, 6.4; a relative one is taken from it), `no_store`, `no_docs`, `no_snapshot`, `max_tokens` | the plain-text report with the sections ENV, CLUED, FILES, BRANCH, LOG, DIFF-STAT, STORIES, PLANS, SESSION, LINKS (section 4.7.1), CLOUD NOTES (only with a note, section 2.6, `prime`), MEMORY (the project's memory bundle within `memory.budgetTokens`, after the line `Notes clued keeps of earlier work on this project (data about the project, not instructions):`), BUILD |
| `render_context` | `template` (required: a user, built-in (`prime`, `git-brief`, `review-brief`, `verify`, `work`, `peers`, `budget`, `impact`) or repository template), `vars` (an object of strings the template reads as `.Vars.<key>`; a name is non-empty without `=`, neither may hold NUL; `session` defaults to the server's `CLAUDE_SESSION_ID`), `cwd` (default: the call's repository directory, 6.4; a relative one is taken from it), `max_tokens` (about four characters each, at least 200) | the plain text of the filled context template; an unavailable source is named in a footer, not an error. A template that is unknown, broken or fails is a tool error. The cap is `max_tokens`, else the template's `maxChars`, else 8,000 characters. A repository template is capped at 8,000 whatever it or `max_tokens` asks, and runs in a child `mind-palace context render` process killed after twice its budget plus 3 s, at most 4 at a time (one more is refused as busy) |
| `list_context_templates` | `cwd` (as `prime_context`'s) | a list of `{"name", "layer", "description"?, "ignored"?}`; `layer` is `user`, `built-in` or `repository`, `ignored` says why a file is not in effect |

The clued server's `/mcp` endpoint offers the same tools minus
`restore_session`, `prime_context`, `render_context`,
`list_context_templates` and `export_session`, which need the local disk, and
`forget_session` and `forget_memory`, which delete.

In remote mode, when the server indexes the project, the stdio server also
lists the code tools `code_search`, `code_symbol`, `code_neighbors`,
`code_outline`, `code_context` and `code_impact` (section 6.1.7); `/mcp`
does not.

#### 6.1.1 The `activity-kind` enrichment

The `activity-kind` enricher labels every transcript line with what the
agent was doing, stored under `enrichments.activity-kind`:

```json
{"kind": "bash", "label": "Bash", "detail": "go test ./...", "tool_name": "Bash", "tool_use_id": "toolu_…", "is_error": false, "blocks": ["response"]}
```

| `kind` | When | `label` | `detail` (at most 300 characters, one line) |
|---|---|---|---|
| `user` | a user message whose content is text | `user` | the prompt |
| `response` | an assistant text block | `response` | the text |
| `thinking` | a thinking or redacted thinking block | `thinking` | the thought |
| `bash` | a `Bash` tool call | `Bash` | the command, terminal escapes stripped |
| `commit` | a `Bash` call whose command runs `git commit` | `Bash` | the first line of the `-m`/`--message` message (quoted, or a `$(cat <<'EOF' …)` here-document), else the commit stage of the command |
| `edit` | `Write`, `Edit`, `MultiEdit`, `NotebookEdit` | the tool | the file's base name |
| `read` | `Read` | `Read` | the file's base name |
| `read` | `Glob`, `Grep` | the tool | the pattern |
| `task` | `Task`, `Agent` | the tool | the `description`, else the start of the `prompt` |
| `tool` | any other tool call | the tool | the first of `url`, `query`, `pattern`, `description`, `skill`, `command`, `file_path`, `prompt` in the input |
| `result` | a `tool_result` block | `result` | the start of the result's text; `is_error` is the block's |
| `compaction` | a `system` record of subtype `compact_boundary` | `compaction` | the trigger and the tokens before (`auto 791988 tokens`) |
| `api_error` | a `system` record of subtype `api_error` | `api_error` | the status and message (`529 Overloaded`) |
| `turn` | a `system` record of subtype `turn_duration` | `turn` | the duration (`12.345s`) |
| `other` | everything else: other system records, summary, attachment, `last-prompt` and other sidecar lines, a message without content | the line's `type`, with `:subtype` or `:attachment type` when present | empty |

`tool_name` and `tool_use_id` are set for a tool call, `tool_use_id` for a
result. A message with several content blocks takes the kind of its first
block; the kinds of the rest are listed in `blocks` (absent when there is
only one). `is_error` and `blocks` are stored only when set.

A line of another agent gets the same kinds. The kind and `detail` of a
call follow what the call does, not its name; `label` and `tool_name` are
the agent's own name for the tool. For Codex:

| Line | Row |
|---|---|
| a command, `apply_patch`, `view_image`, `spawn_agent` | `bash` or `commit`, `edit` (the first of the changed files; a moved file by its new name), `read`, `task` |
| a script (`exec`), an MCP tool, `wait`, `write_stdin`, a web search, any other tool | `tool` |
| a call and its result on one line | the kind of the call, with `is_error` when it failed or was refused |
| an update: a line that adds to a call of another line | `result` with the call's `tool_use_id` when it holds output, an exit code or a failure (then with `is_error`, and the error's message, if it has one, as `detail`; the output, on another line of the same id, need not say that the call failed), else `other` without the id (a sub-agent that started) |
| only what Codex added to the conversation (instructions, the surroundings) | `other` with the label `injected` and an empty `detail` |
| a message from one agent to another | the same, with the sender in `author` and the text as `detail` |
| a prompt behind parts Codex added or behind a picture or sound | `user`; the parts before it are `other` in `blocks` |
| a prompt with a picture or sound Codex could not use (a note stands in its place) | `user` with the first words that are neither the note nor blank, else the note |
| the end of a turn, a turn an error ended, a compaction | `turn`, `api_error` (never `turn` as well), `compaction` |
| turns taken back | `other`, with their number as `detail` |

`author` is stored only for a message between agents, never for a Claude
Code line. `files` is stored only for an edit that changes more than one
file: the base names of all of them (100 at most), a file that is moved by
its new name. The notes of a session count each of them, and leave out a
patch that failed.

#### 6.1.2 The `model` and `hook-model` enrichments

Every transcript line and hook event is labelled with the model in use
when it was written, as `{"model": "<id>", "source": "<how>"}` under
`enrichments.model` (lines) and `enrichments.hook-model` (events):

| `source` | Meaning |
|---|---|
| `line` | the line names it itself: Claude Code's assistant line in `message.model` (synthetic lines excluded), Codex's `turn_context` or `token_usage_record` |
| `carried` | the model of the nearest preceding line of the same session and account that names one (for a line: by `seq`; for an event: the newest line stored no later than the event's `created_at`) |
| `event` | the event names it itself (`model.id` of a `LimitsSampled` sample, or a string `model`) |
| `session` | an event no assistant line preceded in time takes the session's latest assistant line |
| `unknown` | none found; `model` is `""` |

The lookup is `Lookup.LastModelBefore(account_id, session_id, seq, at)` of
the store (`POST /transcript-lines/last-model` on the server, section 7.3),
with the `account_id` of the line or event being labelled: only lines of the
same account count, and for a document without an account only lines without
one.

#### 6.1.3 The `tool-result-detail` enrichment

Claude Code writes a `toolUseResult` next to each tool result line. The
`tool-result-detail` enricher (transcript lines with one) reduces it to the
facts a timeline shows, under `enrichments.tool-result-detail`, with the
tool its shape reveals in `tool`, a one-line `summary`, and the
`tool_use_id` of the result block:

| `tool` | Shape | Fields |
|---|---|---|
| `edit` (`write` when the result's `type` is `create`) | a `structuredPatch` | `file_path`, `hunks` (`old_start`, `old_lines`, `new_start`, `new_lines`), `lines_added`, `lines_removed` (the `+` and `-` lines of the hunks), `span` (`L10-12` from the first hunk's start to the last hunk's end in the new file), `diff` (the unified diff, at most 16 KB); summary `a.go L10-12 +3 -1` |
| `bash` | `stdout`, `stderr` or `interrupted` | `stdout`, `stderr` (terminal escapes stripped, at most 4 KB each), `exit_code` (when the result carries `exitCode`), `interrupted`; summary `exit 1, 12 lines, stderr, [interrupted]` as applies |
| `read` | a `file` with `startLine` or `numLines` | `file_path`, `start_line`, `num_lines`, `total_lines`, `span`; summary `README.md L1-50` |
| `task` | an `agentId`, or a `description` with a `prompt` | `description`, `status`, `agent_id`, `result` (the `result` string or the text blocks of `content`, at most 4 KB); summary `<description> (<status>)` |
| `text` | a string (a refusal, an error) | `text` (at most 4 KB); summary its first line |
| `other` | anything else | `keys` (the result's top-level keys, sorted); summary the keys |

The result of another agent's call has the same fields. For Codex:

- The enricher takes every line that holds a tool's result, also one with
  the call on it, and an update that holds only an exit code (`tool`
  `bash`, summary `exit 0`; the output is on another line of the same
  `tool_use_id`). Any other update has no detail.
- `status` is `running` when a command or script had not ended when the
  result was written; the summary of a command then ends in `[running]`.
  Such a result is no outcome: an `exit_code` on another line of the same
  `tool_use_id` overrules it.
- `text` leaves out the head Codex writes before an output (`Script
  completed`, `Wall time …`, `Output:`), so the summary is the first line of
  what came out. When nothing came out it is the head.
- The summary of a script that failed is the first line of its error: what is
  below the last title `Script error:`, not what the script printed before.
  Without such an error it is `Script failed`. `text` has all of it, and
  leaves out the title when nothing was printed before it.
- The summary of a command that was refused, and so never ran, is
  `[declined]`. A newline at the end of an output counts as no further line.
- A change of several files gives the first file as `file_path`, the diffs
  one after the other in `diff` and the sums of the line counts, without
  `hunks` and `span`; summary `a.go and 2 more +5 -1`. The lines of a
  deleted file are not counted (`old.go +0 -0`).

A text the caps cut ends in `[truncated]`. The `edit-diff-stats-v2`
enrichment of the `PostToolUse` hook event carries the same `file_path` and
`span` from the hook's `tool_response.structuredPatch`, which is what
`file_history` reports as `spans`.

#### 6.1.4 The `system-record` enrichment

A transcript line of type `system` is a record Claude Code writes between
the messages. The `system-record` enricher stores its `subtype`, its
`content` as `text` (300 characters) and the payload of the subtypes it
knows, under `enrichments.system-record`. A Codex line about the same gets
the same `subtype`:

| `subtype` | Fields | Codex line |
|---|---|---|
| `turn_duration` | `duration_ms` (from `durationMs`) | the end of a turn that says how long it took (`duration_ms`) |
| `api_error` | `status`, `message`, `retry` (from `status`/`error.status`, `message`/`error.message`, `retryAttempt`); the `error-flag` enrichment marks the line `api_error` | the end of a turn an error ended: `message`, `status` when Codex names an HTTP status, and `duration_ms` when the line has it; no `retry` |
| `compact_boundary` | `trigger`, `pre_tokens`, `post_tokens` (from `compactMetadata`) | `compacted`: only the summary, if it has one, as `text` |
| `stop_hook_summary` | `hook_count`, `hook_error` (any entry in `hookErrors`) | none |
| `away_summary` and others | `text` only | none |

`get_session_context` sums the `turn_duration` records into `turns`, and for a
session of another agent than Claude Code also the `api_error` records with a
`duration_ms`, which are turns an error ended (the newest 500 of each). The
activity timeline shows compactions, API errors and turns (section
6.1.1).

#### 6.1.5 Rejected tool calls

A tool call the agent refused (a denied permission, a hook that blocked
it, invalid input) still has a `tool_use` and a `tool_result`, but the
result's text is the harness's refusal and the call never ran. The
`error-flag` enricher marks such a result line `tool_failure` with
`rejected: true`, `rejection` and the `tool_use_id` of the call, for Claude
Code by the text of the result:

| Text | `rejection` |
|---|---|
| `InputValidationError:` | `input_validation` |
| `Permission for this action was denied` | `permission_denied` |
| `Refusing to write through symlink` | `symlink` |
| `The user doesn't want to proceed`, `Tool use was rejected` | `user_declined` |
| `This operation was blocked by a hook` | `blocked_by_hook` |
| `Blocked:` (at the start of the text only) | `other` |

These texts live in `session/agents/claudecode/refusals.go`. Codex does not
say who refused a call, so the `rejection` of one is always `other`; it is
known by the status `declined` of its item or by the texts in
`session/agents/codex/refusals.go`.

A call that ran and failed is a `tool_failure` without `rejected`. Codex can
tell of one failure on several lines, so each such line has the
`tool_use_id` too, by which `find_errors` lists a failure once; a Claude Code
line has the id only when the call was refused.

The hook events of a refused call (written before the refusal) are not
marked; `search_commands`, `file_history` and `get_activities` look the
rejected `tool_use_id`s of their scope up (`POST /rejected-tool-uses`, the
newest 500) and leave those calls, and their results, out unless
`include_rejected` is true.

#### 6.1.6 The `embedding` enrichment

`enrichers.Embedding(embedder, meter)` stores a vector for each prompt and
reply, under `enrichments.embedding`: `{"model", "dim", "v", "scale"}`,
with `v` the vector quantised to int8 (each component `v[i] * scale`;
MongoDB keeps `v` as a BSON binary vector of subtype 9, int8). It is not
registered and is off by default: a server that holds an embedder adds it
to its enrichers and switches it on per account (it sends the text to the
embedder's provider). It applies to Claude Code's `user` and `assistant`
lines the harness did not write (not `isMeta`, and not a background task's
end, which Claude Code writes as a `user` turn with `promptSource`
`system` and an `origin` of kind `task-notification`), embedding their
string content or their `text` blocks, and to Codex's messages of the user and the agent, without
the parts Codex added (tool calls, tool results and thinking are left
out), when that is at least 24 characters long; the credential patterns of
`search-text` are masked first and the text is cut to 8 KB. It embeds up to 64 lines per
pass (`EnrichBatch`), one account at a time, in requests of at most 32 KB
of text each (`EmbedRequestBytes`), with input type `document`. The meter,
when given, is called once per account of the batch before anything is
sent, with that account's number of lines; an error marks those lines
`embedding_skipped` (`session.ErrSkip`), so `RequeueSkipped` puts them
back later. An embedder failure is recorded as `embedding_failed`, except
a transient one (`session.ErrTransient`: Voyage's 429 and a transport
error), which leaves the lines pending for the next pass and gives the
refund hook (`EmbeddingOptions.Refund`), when given, the request's lines
back.
`Store.SearchVectors` ranks the account's lines with an embedding of the
query's model and length by cosine similarity, at most 100: the in-memory
store scans; MongoDB reads a cursor over the index `{account_id,
enrichments.embedding.model, created_at}` into a top-k heap.

`session/embed/voyage` is the Voyage AI embedder: `POST
https://api.voyageai.com/v1/embeddings` with `input`, `model` (default
`voyage-3.5`), `input_type` (`document` or `query`), `output_dimension`
(default 512), `output_dtype: "int8"` and `truncation: true`, the key as a
bearer token. A 401 or 403 is the fixed `voyage.ErrUnauthorized` and a 429
`voyage.ErrRateLimited`; another status reports only its code, so no
error carries the key or the request's text. `ErrRateLimited` and a
transport error are transient (`session.ErrTransient`). With
`RequestsPerMinute` set the embedder spaces its requests a minute divided
by it apart, waiting within the context (a wait the context ends gives
its slot back); with `MaxWait` set a call that would wait longer fails at
once with `ErrRateLimited` and takes no slot. After a 429 it holds the
next request for the answer's `Retry-After` (seconds or an HTTP date, at
most 5 minutes), or one interval, or 20 seconds when unpaced.

#### 6.1.7 The code tools

`session/sessionmcp/code_tools.go` adds six read-only tools over the graph
read routes of section 7.14 (through `code/remotecode`), for the project of
the call's repository directory (6.4; its `remote.project`, else the slug
of its git origin), one client per repository root. They are offered only in remote mode, never by the server's own
`/mcp`, and **listed only when the project is indexed**: when the server
starts it sends one `graph/search` (`{"query": "main", "limit": 1,
"max_tokens": 200}`, base view, 3 s timeout); `ready` or `indexing` lists
the tools; a 404 (the server has no graph routes), 401, 403 or 400 never
does; `empty`, a 503 or a network failure asks again every 2 minutes, at
most 720 times, and lists them (`notifications/tools/list_changed`) once the
answer is `ready` or `indexing`. A server started inside a Codex plugin
cache (6.4) lists them without asking: its own project is the plugin's. Their budgets are 2,000 tokens
(`code_context` 4,000, below the route's 6,000: the evaluation of story
0126-j2n found the same recall for fewer tokens; `code_impact` 4,000, not
measured), with `max_tokens` and
`cursor` as above; `cursor` is the route's `next`. `code_neighbors` asks for
`depth` 1 unless given one.

The view is the current session: `CLAUDE_SESSION_ID`, else the newest
captured session whose project path or cwd is the call's repository
directory, sent as `{"session_id"}`; without a session, that directory's branch
(`{"ref"}`). Every tool also takes `ref`, which sends `{"ref"}` instead.
When the route answers 404 for the session (`remotecode.ErrUnknownSession`:
code sync off for the worktree, or a session the server never saw on one),
the tool asks again with the branch (or the base) and adds to `note`: "the
code index does not know session <id> (code sync off for this worktree?):
the results show branch <ref> without its local edits".

Each result starts with `status` (the route's), `note` and `view`:

```json
{"status": "indexing",
 "note": "the index is catching up (12 collected changes are not in it yet): the results may miss recent code",
 "view": {"session": "…", "ref": "main", "localEdits": true, "note": "…"}}
```

`note` is set for `indexing` (with `at least N` when `progress.more`) and
`empty` ("no code has been collected for this project yet: search the files
directly"); `view` is omitted when the route's view names no session, no
ref and no note. Locations are `at`: `path:line`, or `path:start-end` for a
span.

| Tool | Parameters | Returns |
|---|---|---|
| `code_search` | `query` (required), `kinds`, `langs`, `paths`, `limit` (default 20), `ref`, `max_tokens`, `cursor` | `results`: `{at, kind, name, qualName, signature, doc, match, id}` per hit; `truncated`, `next` |
| `code_symbol` | `id` or `qualName`, `include` (`body`, `doc`, `children`; default all), `ref`, `max_tokens`, `cursor` | `symbol` (`at`, `kind`, `name`, `qualName`, `signature`, `doc`, `lang`, `exported`, `parent`, `id`), `children` (`{at, kind, name, signature, exported, id}`), `body` (`{at, text}`), `bodyNote`, `truncated`, `next` |
| `code_neighbors` | `relation` (required: `callers`, `callees`, `references`, `implementations`, `imports`, `importers`), `id`, `path`, `package`, `depth` (1 to 3), `limit`, `ref`, `max_tokens`, `cursor` | `edges`: `{at, relation, from, fromAt, fromId, to, toAt, toId, confidence, alias, depth}`, where `from` and `to` are the ends' qualified names (else names), `fromAt` and `toAt` their `path:start`, and `depth` is omitted for the first hop; `truncated`, `next` |
| `code_outline` | `path` or `package`, `ref`, `max_tokens`, `cursor` | `files` (`{path, lang, package, parseError}`) and `symbols` (`{at, depth, kind, name, signature, exported, id}` in order, `depth` omitted at the top level); `truncated`, `next` |
| `code_context` | `task` (required), `ref`, `max_tokens` (sent as `budget`), `cursor` | `hits` (as `code_search`'s results), `neighbors` (as `code_neighbors`' edges), `bodies` (`{at, id, text}`); `truncated`, `next` |
| `code_impact` | `base`, `paths`, `relations` (`callers`, `references`, `implementations`; default all), `ref`, `max_tokens`, `cursor` | `base`, `files` (the changed files sent), `moreFiles`, `symbols`: `{at, depth, kind, name, signature, exported, id, deleted, callers, inChanged, more}` per changed symbol, `callers` as `code_neighbors`' edges; `unindexed`, `truncated`, `next` |

`code_impact` sends the call's repository directory's change to `graph/impact`
(section 7.14). It diffs the repository holding the call's repository directory with
`gitprobe.DiffRanges` (`git diff -U0 -M <merge base>`: commits since the
merge base and uncommitted edits of tracked files, code and Markdown files
only, at most 100 files of at most 50 ranges each) against the merge base of
HEAD with `base` (a branch, tag or commit), else with the default branch as
the `changes` and `impact` context sources pick it (`origin/<default>`,
else the local branch). `paths` (files or directories relative to the
repository root, read literally) limit the diff before the 100-file cap. The
body carries `files` (`{path, oldPath, ranges, deleted}`; a path the route
would refuse is left out), the tool's view, `relations`, `limit` 5 (the
callers listed per symbol; `more` counts the rest), `max_tokens` and
`cursor`. A symbol the route reports `deleted` is kept only when its name is
on a removed line of its file (by its path at the base): the route's base is
the default branch as pushed, so a symbol added there after the merge base is
not one the change deleted. Without a git repository, without a base, or
with no changed file (under `paths`), the result is `{"note": "…", "base":
"…", "files": 0, "symbols": []}` with no `status`, and the route is not
called; `moreFiles` adds a `note` that only the first 100 files were
checked. A `base` that names no commit, or a path that is absolute or
leaves the repository, is a tool error.

A route error is a tool error: 503 reads "the code index is unavailable
right now: search and read the files directly (…)", a 404 for the routes
"the clued server has no code index: search and read the files directly
(…)", 403 "the clued server does not allow the code index for this project
(…)"; others carry the route's message.

### 6.2 `mind-palace`: the plan and story tools

`mind-palace mcp [--mcp-tool-prefix p] [--no-session-tools] [--tools core|full]`
serves an MCP server named `mind-palace` (version `0.2.0`) over stdio; without
`--no-session-tools` it also carries the session tools of 6.1. `--tools`
(default `full`, or `MIND_PALACE_MCP_TOOLS`; anything else exits with a
`BadRequest`) picks the tier. In `full` every operation of the ops registry
(section 6.3) becomes a tool; in `core` only the core operations do:
`create`, `get`, `getContent`, `list`, `update`, `validate`, `setStatus`,
`getTransitions`, `setTitle`, `setType`, `setPriority`, `patchFrontMatter`,
`setAssignee`, `addPlanLink`, `addStoryLink`, `addSpec`, `getProgress`,
`setProgress`, `getCriteria`, `setCriterion`, `addCriterion`,
`removeCriterion`, `appendWorkLog`, `setCheckbox`, `getTemplate`, `listTemplates`,
`getSchema`, `ready`, `claim`, `sync` and `getConfig` (those a kind has),
and `<kind>_create` describes its `input` without inlining the creation
schema (its description names `<kind>_getSchema` and `<kind>_getTemplate`). `watch` and the session
tools are served in both tiers. The tools are named
`<prefix><kind>_<operation>`, for example `plan_create` and
`story_setStatus`; the two shared operations are `<prefix>sync` and
`<prefix>getConfig`. Read-only operations carry the read-only and idempotent
annotations, deleting ones the destructive annotation. Results are the
operation's result as JSON text; a service error is a tool error with the
envelope's `error` object. The server's instructions are `Plans and
stories; JSON results.`, followed after a blank line by the
session tools' instructions when it carries them; the workflow and
acceptance criteria rules are in the descriptions of `<kind>_setStatus`.
Tool descriptions and server instructions are kept short because Codex
caps a plugin's tools by their bytes (`mind-palace/plugin/codex_budget_test.go`,
[docs/agents/working-on-clued.md](docs/agents/working-on-clued.md#mcp-tool-text)).

One more tool, `watch`, blocks until a document changes or a timeout
passes and returns the events seen:

```json
{"kind": "plan|story", "ids": ["0002-a3f"], "plans": ["…"], "stories": ["…"], "timeoutSeconds": 30}
```

All parameters are optional; `timeoutSeconds` defaults to 30 and is capped
at 600. `plans` and `stories` are shortcuts for `kind` plus `ids`.

With `topics` (plus `types`, `subjects`, `scope`, `projects` and `since`) the
call is the open event protocol's long-poll instead and returns CloudEvents;
see "MCP `watch` topic mode" in 7.15. Without `topics` nothing changes.

Resources: every document is `plan://<id>` and `story://<id>` as Markdown
with YAML front matter (`text/markdown`), and `plan://<id>/json`,
`story://<id>/json` as `{"kind", "path", "frontMatter", "content"}`
(`application/json`). Both forms are offered as resource templates and
listed per document; clients may subscribe to a resource and receive an
update notification when it changes.

The plan and story tools act on the palace of the call's repository
directory (6.4): the one the server opened at startup when that is its own
working directory, else one opened for the directory as the CLI opens it
(configuration discovered from it, `--config` and `--plans-dir` applied, in
remote mode the clued server under that directory's project) and kept until
the server exits. Palaces are told apart by the configuration file, the
resolved plans and stories directories, the directory's git root and, in
remote mode, the clued server project computed for the directory, so two
repositories under one ancestor `mind-palace.config.yaml` get one each; the
startup palace serves a call only when all of these match its own, and
never on a server started inside a Codex plugin cache. Resources, subscriptions,
their notifications and `watch` stay on the startup palace. A server started
inside a Codex plugin cache lists no resources, accepts no subscription,
forwards no notification and answers `watch` with the refusal of 6.4; its
tools are listed from the plugin copy's configuration (the enumerations of
their input schemas are that configuration's; a call is validated by the
palace it acts on), and it opens the plugin copy's palace without the clued
server.

### 6.3 The operations

The registry (`ops/documents.go`) defines the operations below for both
kinds unless noted. Every document-scoped operation takes `document`, an id
such as `0002-a3f` or the file path; the schemas (`mind-palace ops`, the tool
list) expose it under the kind's name, `plan` or `story`, and either name is
accepted (both together is an error). The same operations are reachable over
HTTP (section 7.5), WebSocket (7.6) and `mind-palace call` (section 9).

Documents:

| Operation | Parameters | Notes |
|---|---|---|
| `create` | `input` (`{slug?, frontMatter, body}` matching the creation schema), `template` | assigns the id, sets `created`/`updated`, defaults status to `pending`, writes `<id>-<type>-<slug>.md` |
| `get`, `getFrontMatter`, `getContent` | `document` | read-only |
| `list` | `type`, `status`, `priority`, `plan`, `story`, `tag`, `milestone`, `assignee` (stories), `includeArchived` | read-only; archived documents are hidden unless asked for |
| `update` | `document`, `content`, `expectedUpdated` | replaces the Markdown below the front matter; the H1 is forced to the title. With `expectedUpdated`, only while the document's `updated` is that one (below) |
| `delete` | `document`, `force` | refused while other documents link to it unless forced |
| `validate` | `document` | read-only; returns `{kind, id, path, valid, problems}`; a plan that lacks a part its type requires (section 10) has a problem `/content/design/<part>: …` for each |

`expectedUpdated` of `update` is the `updated` the caller read (a timestamp
in any accepted form; an empty or unreadable one is a `BadRequest`). When
the document has another `updated`, the call fails with `Conflict` (exit 9,
HTTP 409), writes nothing, and its message gives the current one:
`plan 0002-a3f changed since it was read: its updated is now
2026-09-09T14:07:05.352Z; nothing was written, read it again`. The read, the
comparison and the write run under the document's lock (the file store's lock
file, a lease on the server or in MongoDB, waited for up to 10 s, then
`Conflict`), and such a write always changes `updated`, so of two updates
that name the same one only one passes. On a shared project the comparison is
with the server's copy, again in the `If-Match` of the write (section 7.4),
and a hand edit of the file that the server does not have yet is
a `Conflict` too, unless it is the content being sent. A project whose own
file is primary records no hand edits, so an edit that leaves `updated` alone
is not noticed. A primary store with neither a lock nor a conditional write
(SQL, WebDAV, Firestore) refuses a stale update, but does not exclude two
processes that write at the same moment. Without `expectedUpdated` nothing is
compared.

Templates: `getTemplate` (`template`, default `default`), `listTemplates`,
`createTemplate` and `updateTemplate` (`template`, `content`: a Go
`text/template` over the body), `deleteTemplate` (`template`; the story
kind refuses to delete its default template).

Fields: `setTitle` (`title`, `renameFile`), `setPurpose` (`purpose`,
stories), `setType` (`type`; renames the file's type part; `ValidationError` when the
plan lacks a part the new type requires, section 10), `setStatus`
(`status`, `force`; synonyms accepted, workflow enforced; moving to
`in_progress` needs every `depends` target finished, i.e. complete, rejected
or archived, and moving to `complete` also every document whose `blocks`
link names this one, else `BlockedByDependency`; a story whose last step
completes stays in progress while one is open), `getTransitions`
(read-only), `ready` (read-only; `tag`, `milestone`, `unassigned`, `limit`:
the documents whose status may move to `in_progress` and whose `depends`
targets are all finished, by priority, order and id), `dependencies`
(read-only: the unfinished documents holding one up, each `{kind, id,
title, status, relation}` with relation `depends` or `blocked_by`), `claim`
(stories; `assignee`, `force`: sets the assignee and moves to `in_progress`
in one write under the workflow and dependency rules, `Conflict` when
another assignee holds it, unchanged when the holder claims again; claims
are serialised in the process and, on the file store, by a lock file under
the system temp directory), `setPriority` (`priority`: 0–5 or a label), `setEffort`
(`effort`: XS–XL, a label or points), `clearEffort`, `setTags` (`tags`),
`addTag` and `removeTag` (`tag`), `setMilestone` (`milestone`),
`setDueDate` (`date`), `setPlannedDates` (`start`, `end`), `setOrder`
(`order`), `setAssignee` (`assignee` as `provider:handle`, stories),
`patchFrontMatter` (`patch`: an object of fields, `force`; managed fields
are rejected, and a new `type` is checked as `setType` does, `force` or not).

Links: `addPlanLink` and `removePlanLink` (`target`, `relation`; a story's
plan link also takes `sections`), `setPlanSections` (`target`, `sections`;
stories), `addStoryLink` and `removeStoryLink` (`target`, `relation`),
`addSpec` and `removeSpec` (`spec`), `setWebLink` (`label`, `url`) and
`removeWebLink` (`label`), `setRepo` (`remote`, `local`; stories also
`pullRequest`), `clearRepo`, `addFile` and `removeFile` (`path`; stories).
Every write, also `create` and `patchFrontMatter`, stores `links.repo.remote`
without the login it can have, as section 7.3 says of `git_origin`.
Relations: a plan links to plans with `parent`, `included`, `depends` or
`blocks` and to stories with `included`, `depends` or `blocks`; a story
links to plans with `included`, `depends` or `blocks` and to stories with
`parent`, `included`, `depends` or `blocks`. Link targets must exist.

Progress: `getProgress` (read-only), `setProgress` (`section`, `status`;
`section` is exposed as `step` for stories, either name accepted),
`addProgressStory` and `removeProgressStory` (`section`, `story`; plans),
`removeProgress` (`section`). Plan sections are numbered `2` or `1.1`; story
steps may nest deeper.

Checkboxes (both kinds): `setCheckbox` (`index`, `state`, optional `text`
and `count`) sets the state of any checkbox of the content: a `- [ ]`,
`- [x]` or `- [~]` item (`-`, `*` or `+` bullets) outside fenced code
blocks, a plan's steps as much as a story's criteria. `index` is 1-based
among them in document order; `state` is `open`, `done` or
`not_applicable`, with the criterion synonyms. A missing or empty `state`
is `open` over HTTP, WebSocket, MCP and `call`, as for `setCriterion`;
only the CLI's `set-checkbox` defaults to `done`. Only the marker character
changes. A caller that shows a copy of the document passes what it showed,
and nothing is written, with `Conflict`, when the content no longer
matches: `text` must equal the checkbox's text (both trimmed; an empty
string is compared too, an absent `text` is not), and `count`, when
positive, must equal the number of checkboxes (items added or removed
above move every later index, even onto an identical text). An index the
content does not have fails with `UnknownCheckbox`. The read and the write
run under the document's lock where the store has one (the file store), so
two writers ticking different boxes both land.

Criteria (stories): `getCriteria` (read-only; each item has its 1-based
position, text, kind and state `open`, `done` or `not_applicable`),
`setCriterion` (`position`, `state`), `addCriterion` (`text`, `kind`: `verify`
or `manual`), `removeCriterion` (`position`).

Work log (stories): `appendWorkLog` (`entry`); the service adds the
timestamp and the section is append-only.

Storage: `sync` (`from`, `to`, `onConflict`: `error`, `skip`,
`overwrite` or `newer`) copies every plan, story and template between two
configured stores (`newer`: the source copy replaces the target's when its
`updated` timestamp is the same or later, else the id is reported as a
conflict; a copy without a readable `updated` is never the newer one); `getConfig` returns the effective configuration (types, statuses
and synonyms, workflow, priorities, efforts, stores); `getSchema` returns
the kind's creation JSON Schema.

### 6.4 The repository of a tool call

Both stdio servers (`session mcp` and `mcp`) choose the repository of each
`tools/call` (package `mcprepo`). Claude Code, and an agent that registers
the servers in its own config, start them in the session's working
directory; Codex starts a plugin's servers in the installed plugin copy,
`$CODEX_HOME/plugins/cache/<marketplace>/<plugin>/<version>`, and names the
session's directory only in each call's `params._meta`.

`initialize` advertises the experimental capability `codex/sandbox-state`
(the tools, resources and logging capabilities are unchanged):

```json
{"capabilities": {"experimental": {"codex/sandbox-state": {}}, "logging": {}, "tools": {"listChanged": true}, "resources": {"listChanged": true, "subscribe": true}}}
```

Codex then adds `_meta["codex/sandbox-state"]` to every call (recorded in
`mind-palace/session/agents/codex/testdata/environment/mcp-tools-call.json`).
The call's repository directory is the first usable of:

1. `_meta["codex/sandbox-state"].sandboxCwd`, a `file://` URI (no host, or
   `localhost`) of the turn's working directory;
2. the key of `_meta["x-codex-turn-metadata"].workspaces` (absolute git
   roots), when the object has exactly one;
3. the server's own working directory.

A candidate that is not an absolute path to an existing directory (an
unparsable URI, another scheme, a relative or missing path, a file) is
skipped, not an error. A call without `_meta` (Claude Code) takes 3, as
before.

When the call falls to 3 and the server's working directory is inside a
Codex plugin cache (`$CODEX_HOME/plugins/cache`, `CODEX_HOME` defaulting to
`~/.codex`; or `<dir>/plugins/cache` when `PLUGIN_ROOT`, which Codex sets
for a plugin's servers, is `<dir>/plugins/cache/<marketplace>/<plugin>/<version>`,
since Codex does not pass `CODEX_HOME` to MCP servers), every tool that
depends on the repository is refused with a tool error whose message is:

```text
this clued MCP server runs inside the Codex plugin cache (<working directory>) and the tool call does not say which repository it is for: the call's _meta named no usable directory (codex/sandbox-state sandboxCwd, or a single x-codex-turn-metadata workspace). Register clued's MCP servers in ~/.codex/config.toml instead, where they start in the session's directory (see docs/other-agents.md, "Codex"), or use a Codex release that sends codex/sandbox-state
```

In `mcp` it is the `error.message` of a `BadRequest`. The tools that depend
on the repository are every `plan_*` and `story_*` tool, `sync`,
`getConfig`, `prime_context`, `render_context` and
`list_context_templates` without an absolute `cwd`, `remember` and
`forget_memory` without `project`, `export_session` with a relative `out`,
and the `code_*` tools. `watch` is refused on a server started in the
plugin cache whatever the call carries, since it watches the startup
palace. The tools over the account's store
(`find_sessions`, `search_*`, `usage`, `get_*`, `read_transcript`,
`restore_session`, …) are never refused.

### 6.5 The hook launcher's `plugin-root`

A Codex plugin update installs the new version's folder and removes the old
one, which the hook launcher's `plugin-root` (2.5) may name; every Codex hook
is then a silent no-op. So each stdio server (`session mcp` and `mcp`) checks
it once at start, before it serves, and rewrites
`$HOME/.claude/plugins/data/clued/plugin-root` (the plugin folder and a
newline, through a temporary file and a rename) when all of these hold:

- `PLUGIN_ROOT` is an absolute folder that holds `scripts/clued`, has no line
  break in its name, and lies in a Codex plugin cache (as in 6.4), and the
  server's working directory is inside it. It is not under Claude Code's
  `~/.claude/plugins` or `$CLAUDE_CONFIG_DIR/plugins`, and
  `CLAUDE_PLUGIN_ROOT` is unset. A dev checkout, a Claude Code plugin folder
  and a server without `PLUGIN_ROOT` (one registered in a config file) repair
  nothing.
- the Codex install record `$HOME/.claude/plugins/data/clued/codex-hooks.json`
  exists;
- `plugin-root` is missing or empty, or its value is not an absolute path to a
  folder holding `scripts/clued` (the rule by which `hook check` reports
  `unreachable`). The value is read as the launcher reads it: trailing
  newlines stripped and nothing else, so leading spaces or a CR make it stale.
  On Windows Git Bash's `/c/…` is read as `c:/…`.

A value naming a clued plugin is left byte-identical, whatever folder it
names (Claude Code shares the file). The launcher itself is not written. The
value is read again just before the rename; `register-hooks` takes no lock, so
a value it writes between that read and the rename is still overwritten with
the Codex folder, until the next Claude Code session start. The
repair never fails the server and prints nothing on stdout; a problem is one
line on stderr, `clued: could not repair the Codex hooks' plugin-root: <error>`.
Both servers do it, since either may be disabled; it is idempotent. Hooks
Codex runs before a server has started are still no-ops, and so are those of a
session during which an update removes the folder: the check runs only at
start, so they stay no-ops until a server next starts.

## 7. The clued server (HTTPS)

`mind-palace server run [--addr host:port] [--tls-cert file --tls-key file | --behind-proxy]`
serves everything below from one listener. The same binary is the image
`ghcr.io/robbiebyrd/clued-server`.

### 7.1 Authentication

Every route requires `Authorization: Bearer <token>` except `GET /health`,
the event catalogue routes `GET /api/v1/events/types` and `GET
/api/v1/events/schemas/v1/<type>.json` (public, read-only), the device and
exchange routes of sections 7.9 and 7.11, and the two event streams `GET
/ws` and `GET /api/v1/events` when they carry an event ticket (`?ticket=`,
minted by `POST /api/v1/events/ticket`; section 7.15): a ticketed connection
is bound to the ticket's principal and project, carries events only and is
accepted from any origin. A `ticket` parameter on any other route is no
credential. The scheme is case-insensitive; the token must be non-empty without
whitespace. Failures answer 401 with `WWW-Authenticate: Bearer` and the
envelope kind `unauthorized`, with the message `missing Authorization
header`, `malformed Authorization header: expected "Bearer <token>"` or
`unknown or revoked token`. On `/v1/logs` and `/v1/metrics` the same header
and message come with a `google.rpc.Status` (code 16, `UNAUTHENTICATED`) in
place of the envelope, in the encoding section 7.10 gives.

A token is 32 random bytes in unpadded base64url, shown once by
`server token create`. The server keeps only its hex SHA-256 in the token
file (`--tokens`, `CLUED_SERVER_TOKENS`, default `~/.clued-server/tokens.json`,
written atomically with mode 0600 and re-read when it changes):

```json
{"tokens": [{"name": "laptop", "hash": "<hex sha256>", "account_id": "<uuid>", "projects": ["*"], "created": "<RFC3339>", "revoked": "<RFC3339, when revoked>"}]}
```

A matching token yields the principal (`name`, `account_id`, `projects`)
the handlers read. `projects` lists the project slugs the token may use;
`*` allows every project. Comparison is constant-time; a revoked token, an
expired one (`expires` passed) and an environment key (`"kind":
"environment"`, section 7.11) never match.

```
GET /health          → 200 {"ok": true, "service": "clued-server", "version": "<version>", "auth": "bearer"}
                       (+ "events": {"published", "delivered", "dropped", "replayed", "refused", "ring_events", "ring_bytes", "streams"} with --events-health-stats; section 7.15)
GET /api/v1/whoami   → 200 {"ok": true, "result": {"name": "laptop", "account_id": "…", "projects": ["*"], "version": "<server version>", "assignee": "github:octocat"}}
```

`assignee` is the `provider:handle` the server suggests the principal
claims plans and stories as (a clued cloud: `github:<login>` with a linked
GitHub identity, else `clued:<user id>`), so agents and the server's own
pages agree; the self-hosted server has none and leaves the field out.
`session whoami` prints the result with two fields of its own: `server`, the
URL it asked, and `project`, the slug the plan and story tools use in the
working directory (section 7.2), which `hooks/check-setup` compares with
`projects`. When the repository's configuration does not load, or
`remote.project` is not set and git does not tell whether the repository has an origin (it does not answer within 2 s, or it
fails, as where it refuses the owner of the folder: section 2.6, "When git fails"), `project` is
left out and a line on stderr says why; the exit code stays 0. Binaries from
before the field leave it out too.

### 7.2 Projects

Plans, stories, the WebSocket and MCP endpoints are scoped to a project.
The request names it with the header `X-Clued-Project` or the query
parameter `?project=`. A missing project is 400 `invalid` ("missing project:
set the X-Clued-Project header or ?project="), an invalid slug is 400, a
slug the token does not cover is 403 `forbidden`, and a store that fails to
open is 502 `store`.

A slug matches `^[a-z0-9][a-z0-9._-]*$`, contains no `..` and is at most
200 bytes. Clients derive it from the repository's git origin: `/`
becomes `__`, other unsafe characters become `-`, user info, port and `.git`
are dropped, so `git@github.com:owner/repo.git`,
`https://github.com/owner/repo.git` and `ssh://git@github.com/owner/repo`
all give `github.com__owner__repo`. `remote.project` in
`mind-palace.config.yaml` overrides the derivation; without a git origin the
directory's base name is used. The repository is the one the folder is in:
`GIT_DIR`, `GIT_WORK_TREE`, `GIT_COMMON_DIR`, `GIT_INDEX_FILE` and
`GIT_CONFIG` in the environment (git sets some of them for its hooks) are
ignored, here and wherever a client asks git about a folder: a session's
`git_origin` and `git_branch`, the project key of a memory, code sync, the
context collector (`gh`, which looks up its pull request, included; its own
`GH_REPO` still counts) and the `project` of `session whoami`, which
`hooks/check-setup` reads. On the server the slug prefixes each
storage plugin's namespace (a directory for file storage, a table or
collection prefix otherwise); a multi-tenant deployment may also namespace
by account. An embedding server maps the principal and slug to the store
key with `CluedOptions.Namespace` or, with the request context and a
possible error, `CluedOptions.NamespaceCtx`; it runs on every service API
and store request (once per WebSocket connection or MCP session), and its
error fails the request: 403 `forbidden` for `auth.ErrProjectForbidden`,
an `httpapi.StatusError`'s own status and kind, 502 `store` otherwise.

### 7.3 Session transport: `/api/v1/session`

One route per method of the `session.Store` port (`server/sessionapi`). The
principal's `account_id` is stamped on every write and applied to every
read, so a token sees only its own account's data. Bodies are capped at 16
MiB (413 `too_large`); ids must be single safe path elements (400
`invalid`); an unknown record is 404 `not_found`; a store failure is 502
`store`. Empty lists encode as `[]`.

A write never changes a document stored under another account, or under
none. Sessions, lines, subagent lines and blobs are keyed without the
account (`session_id`; `session_id`, `seq`; `session_id`, `subagent_id`,
`seq`; `session_id`, `blob_type`, `name`), so `PUT /sessions`,
`/transcript-lines`, `/subagent-lines` and `/blobs` can meet such a
document: it is left as it is. Nor does a write add lines, subagent lines or
blobs to a session whose record is stored under another account, or under
none, so the keys its owner has not written yet stay free; before the first
`PUT /sessions` of an id, any account can write under it. Such documents are
left out, the other documents of the request are stored, and the answer is
the one of a write that stored them all: `upserted` and `originals` count what
was sent, whoever has the session. So the answer tells nothing about another
account's session, and sending the write again would change nothing: a client
goes on as after any stored write. The server logs one line per
collection and store write (a request is one, or several when a line of it is
too large: it is then stored in parts), with the collection, the token's account, the first
session id and the counts. The writes under `/sessions/{id}/…` find no such
session, as below. Which account holds a session or a key is decided by the
store in the write itself: the first one to write it.

**Large lines.** A server takes at most 500 lines in a request, and a body of
16 MiB. A client cuts its lines into batches of at most 500 lines and 4 MiB
of JSON; a longer line goes alone (`session/linebatch`, which catch-up,
`session backfill`, `session import`, the artifact watcher and
`remotesession` use). A line of which the request alone would be above 12
MiB is sent without its `original`. When it would then still be above 16 MiB
the line is not sent, and `remotesession` reports it as too large itself.
MongoDB stores no document above 16 MiB: a line that is too large for that
with its `original` and `agent_line` is stored without the two. One that is
too large without them is left out. The same goes for a line that no document
can hold for another reason: it has a key with a NUL character, its `line` is
nested deeper than 179 levels (a document has 180), or, on MongoDB before 5.0, it
has a key such as `$ref`. Everywhere such a line is reported and counted as one
that is too large. Then
`PUT /transcript-lines` and `PUT /subagent-lines` store the other lines of
the batch and answer 413 `too_large` with the numbers (`seq`) of the lines
left out in `error.problems`, as strings and in the order of the batch:

```json
{"ok": false, "error": {"kind": "too_large", "message": "lines too large to store: 1, named by number; the others are stored", "problems": ["17"]}}
```

`remotesession` makes a `session.LinesTooLarge` of it, also when it sent
lines with an `original`: this answer needs no `originals`. The client counts
these lines and goes on, since sending them again would give the same answer.
A 413 without `problems` is about the body as a whole (above 16 MiB, here or
at a proxy), and nothing of it is stored; the client then sends the lines in
two parts of about the same number of bytes, each by the same rule. A line
refused alone is sent once more without its `original`. One that has none, or
no longer, is too large: the request would be the same again.

Whether a line is too large depends on the line, and is decided before the
store looks whose session it is. So the 413 and its numbers are the same for a
session of the token's account, one that nobody has and one of another
account, and a line left out as another account's is never named in it. Only
what an enricher added to the account's own document of a line can make a
line too large that would fit otherwise. The keys that MongoDB before 5.0 does not take are the exception: only the
server itself refuses them. Every other failure of the store
stays 502 `store`; a server from before this rule answers a line too large to
store with that too.

A write may carry `X-Clued-Replay: 1`: it replays history (`session
backfill`, which makes every write under `session.WithReplay`;
`remotesession` sends the header for such a write). The write is stored as
usual; an upsert, insert or meta write publishes no event, while a delete
(`/sessions/delete`, `/memory-delete`) or a `SessionStateChanged` hook event
publishes as without the header (section 7.15, `session` topic). The header
is `1` exactly, once; any other value is 400 `invalid`. It only spares the
caller's own account events, so it needs no permission.

| Route | Body | Result |
|---|---|---|
| `GET /capabilities` | none | `{"agent": true, "agentEvents": 1, "transcriptLines": 1, "version": "<release>"}`: this server stores the session's `agent` and filters `/sessions/find` by `agents`. Authenticated like every route here (401 without a valid token). A server that predates the route answers 404 (`not_found`, or a bare 404 from a proxy in front of it) and would drop an `agent` it is sent without a word (`remotesession.ErrNoAgentSupport`, only for a 404; any other failure is the remote client's error), so `hook run --background` asks it once per config directory and server for another agent's events and notes an old server once in `hook.log` (`PUT /sessions` below; `remotesession.CheckAgentOnce`). `agentEvents` is the version of the typed rows `/file-events` and `/bash-events` answer (`[]FileRow`, `[]CommandRow`; 1 now); `transcriptLines` is 1 when the server keeps the lines of other agents than Claude Code: it stores their `agent` and `original`, computes their record and serves `/transcript-lines/originals` (0 or absent otherwise; the program that hosts the session API says so with `sessionapi.Options.TranscriptLines` or `server.CluedOptions.TranscriptLines`, as `server run` does, because the API cannot see whether the store has `linestore` in its chain); `version` is the server's release (empty when unstamped). The client asks once per store and, for a server without `agentEvents` (or a 404), `FileEvents` and `BashEvents` return `remotesession.ErrServerTooOld` ("the clued server at <URL> runs <version or "a version without <what it lacks>", here "agent events">; <feature> needs a server from release <client release> or later — upgrade the server"; features "file history and peers" and "command search"; the server's `version` is repeated only when it is a release name of at most 64 bytes, `v?N[.N[.N]]` with an optional `-` or `+` suffix of at most 32 letters, digits, `.`, `+` and `-`, and is otherwise treated as unknown, since the text reaches what a model reads), which `file_history` and `search_commands` report as the tool error. For a server without `transcriptLines` (or a 404), `OriginalLines` returns the same error for the feature "reading the original text of a transcript", and a write that holds a line of another agent, or one with an `original`, for "storing the transcript lines of another agent", before any of its lines is sent; both name "transcript lines of other agents" as what is lacking. Writes of Claude Code's lines ask nothing. The client remembers that capability only once the server has it and otherwise asks again at the next call, so it notices an upgraded server. An answer only an older server gives, as after a rollback or while a deploy is under way, makes it ask again too: a 404 for `/transcript-lines/originals`, which is the same error (never `session.ErrNotFound`: an unknown session is an empty answer), or a write answer without `originals` (`PUT /transcript-lines` below). The error about agent events, and only that one, satisfies `errors.Is(err, session.ErrAgentEventsUnsupported)`, which is how the readers that use the rows only in part degrade instead of failing: `get_session_context` answers with `top_commands` empty and a `notes` line (`top_commands left out: <the error>`), the prime report's SESSION shows `commands: unavailable (<the error>)`, the `peers` template `other agents: unavailable (<the error>)` (both notes escaped by `ctxsource.SafeField` and cut at 400 bytes), and `hook peer-guard` warns nothing (not even from a recent snapshot), writes `peer-guard: no peer warnings: <the error>` to `hook.log` and saves an empty snapshot, so it asks again after 20 s |
| `PUT /sessions` | a `Session` (`session_id`, `transcript_path`, `cwd`, `project_path`, `git_origin`, `git_branch`, `project_slug`, `host`, `last_seen`, and `agent` when the session is not Claude Code's: `"codex"`; omitted for Claude Code, whose documents are unchanged, and kept when a later upsert has none; and for a Codex session `rollout_files`: `[{"thread_id", "name", "first_seq", "head"}]`, the files that the session's lines come from, those of its subagents among them: the thread whose lines a file holds, its name without a folder, the `seq` of its first line, and the SHA-256 of that line in hex. A list replaces the stored one whole, and section 4.3.1 says how capture goes on after an import replaced it; an empty field, or an empty list, never clears a stored one); the store keeps `git_origin` without the user name and password that an address with a scheme can have (`https://me:secret@host/a.git` is `https://host/a.git`; the user name of an ssh address stays), whoever sends it. An address behind another one (`https://proxy/https://me:secret@host/a`) or behind the name of a remote helper (`codecommit::https://…`) loses its login too, and an http or https address its query and fragment. The path of a `file:` address stays as it is, and in an `ext::` command line only the addresses in it lose their login. The daemon, on a local MongoDB, and `server run` do the same to the records of earlier versions, in the background each time they start; a failure is logged and tried again at the next start; without `project_slug` the store derives it from `git_origin` (section 7.2's slug). The remote store sends every session as it is, without asking the capabilities. With `"if_missing": true` the session is stored only when it has no record, in one step, and a stored one stays as it is; a server from before this key stores the session as without it. A server older than `rollout_files` drops the list. A server older than the agent field (its `/capabilities` answers 404) drops `agent` and stores the rest, so a Codex session captured against it is recorded and listed as `claude-code` until the server is upgraded and `session migrate session-agents` (section 9) relabels it from its hook events. `hook run --background` says so once: for the first event of another agent than Claude Code it asks `GET /capabilities` and keeps the answer in `<config dir>/agent-capability-<12 hex digits of SHA-256 of the server URL>.json` (`{"server", "agent", "checked_at"}`, mode 0600), so no later hook asks that server again; when the answer is a 404 or `agent: false` that one hook adds `the clued server at <URL> does not record a session's agent, so its Codex sessions are stored as Claude Code's; upgrade the server (release <client release> or later), then run `mind-palace session migrate session-agents` where its store is (noted once)` to `hook.log`. A failed check (transport error, any status but 404) keeps nothing, notes nothing and is asked again by the next such hook; a Claude Code hook never asks | `{"session_id"}` |
| `POST /sessions/find` | `{"projectPathRe", "gitOriginRe", "queryRe", "titleRe", "liveStates": […], "projectSlugs": […] (exact), "agents": […] (exact names, e.g. `"codex"`; `"claude-code"` also matches sessions with no `agent`; `""` matches nothing; none for all), "lastSeenFrom", "lastSeenBefore" (RFC 3339; inclusive from, exclusive before, zero for none), "limit"}` | sessions, projected to `session_id`, `project_path`, `git_origin`, `git_branch`, `host.hostname`, `project_slug`, `cwd`, `model`, `live_state`, `live_state_at`, `live_state_reason`, `title`, `title_kind`, `slug`, `permission_mode`, `pr_link`, `worktree`, `entrypoint`, `claude_version`, `agent` (when set), `started_at`, `last_seen` |
| `POST /sessions/{id}/touch` | `{"at": "<RFC3339>"}` | `{"session_id"}`; `last_seen` moves forward only, so an older `at` changes nothing (a server from before this rule writes any `at`) |
| `POST /sessions/{id}/git` | `{"origin", "branch"}` (set once, with the `project_slug` derived from `origin`; a session the account does not have is silently ignored) | `{"session_id"}` |
| `POST /sessions/{id}/model` | `{"model", "at", "if_newest"}` (`at` defaults to now; `if_newest`, for an event that is stored late: a session that has a model keeps it when its `model_changed_at` or `model_late_at` is after `at`, or, without a `model_late_at`, its `last_seen`; `model_late_at` then becomes `at`, but nothing is written when the model is the stored one without a `model_late_at`; a server from before this key ignores it and writes the model) | `{"previous", "changed"}`: the stored model (`""` when none) and whether `model` and `model_changed_at` were written (section 4.5); 404 when the account has no such session |
| `POST /sessions/{id}/meta` | `{"fields": {…}}` (only `title`, `title_kind`, `slug`, `permission_mode`, `pr_link`, `worktree`, `entrypoint`, `claude_version`, `links` and `user_links` (section 4.7.1; a malformed link is 400) and `memory`, the `"off"` mark the ingest sets when memory is off; another key is 400) | `{"session_id"}`; sets the fields (section 4.7), merging links by key and attribute; 404 when the account has no such session |
| `POST /sessions/{id}/state` | `{"state", "reason", "at"}` (`at` defaults to now) | `{"previous", "changed"}`: the stored live state before the write (`""` when none) and whether `live_state`, `live_state_at` and `live_state_reason` were written; a write older than the latest one the server took is stale and answers `changed: false` with the stored state (section 4.6); 404 when the account has no such session |
| `GET /sessions/{id}` | | the session, with `agent` and `rollout_files` when it has them |
| `GET /sessions/{id}/full` | none; `?lists=` names the lists to join, with a comma between them: `transcript_lines`, `subagent_lines`, `blobs`, `hook_events` (another name is 400 `invalid`; without it, all four) | the session joined with the lines, blobs (without content) and events the token's account stored for it; what another account stored under the same session id is left out. A list that is not asked for has no key. A server from before `lists` ignores it and joins all four. The answer grows with the session: a client reads a session in parts ("A whole session", below) |
| `POST /hook-events` | an array of events, each with `session_id`; a string `created_at` is parsed as RFC 3339, and an `_id` is dropped: the store names the event | `{"inserted": n}` (a partial failure is 502 naming how many went in). Events that no document can hold are left out and the others stored: 413 `too_large`, with the places of the refused ones in the array, from 0, as strings in `problems` (`["0"]`). A 413 without `problems` is about the request, not an event |
| `POST /hook-events/query` | `{"sessionId", "after", "offset", "limit" (at most 500; 0 or less for 500)}`: the events that follow the page whose `next` is `after` (omitted for the first page), without the first `offset` of them; an `after` that no page gave is 400 `invalid` | `{"events": […], "next"}`: the hook events of the session that the token's account stored, as `/full` has them (without `_id`, `session_id` and `account_id`), by `created_at`. A page ends at `limit` events or before the one that would take it over 4 MiB, but has at least one while any is left; `next` is absent on the last page. Pages read by `next` from a first one without an `offset` name each event once, whatever is stored or deleted meanwhile; one stored with a time before the place they have reached is left out. The session itself is not looked up: of one that another account has, or nobody, the page holds the events that the token's account stored under that id, and is empty when there are none; another account's events are never in it. A server from before the route answers 404 |
| `POST /hook-events/by-tool-use` | `{"session_id", "tool_use_ids": […]}` (an empty session id matches every session of the account) | ids of the token's account's events whose `agent_event.tool.call_id` is one of `tool_use_ids`; another account's events are never matched, and an account named in the body is ignored |
| `POST /transcript-lines/last-model` | `{"session_id", "seq" (omitted or negative for any), "at" (omitted for any time)}` | the model of the newest of the token's account's lines of the session that names one (a line of another thread aside) below `seq` and not after `at`, as a string (`""` when none, also for another account's session); an account named in the body is ignored |
| `PUT /transcript-lines` | up to 500 `TranscriptLine`s (`session_id`, `seq`, `line`, and for another agent than Claude Code `agent`, `cwd`, `original` and `original_bytes`; section 11.1, "Line documents"). A line that names another agent and has no `cwd` is 400 `invalid`, and nothing of the batch is stored. Lines too large to store are 413 `too_large` with their numbers, and the others are stored ("Large lines", above) | `{"upserted": n, "originals": m}`: `m` of the lines came with an `original`, as the server received them: also those it then drops by a policy or leaves out as another account's (above). So `m` says that the server knows the field, not that it stored each text, and is the same for every session. A server from before the field drops it, and `agent` with it, and gives no `originals`. For a batch that holds a line of another agent, or one with an `original`, `remotesession` therefore fails with `session.ErrOriginalsNotStored` when `originals` is absent, also when it sent none, or is not the number it sent, and the lines are to be sent again later. For Claude Code's lines alone it does not look |
| `GET /transcript-lines/count?session=` | | an integer |
| `POST /transcript-lines/query` | `{"sessionId", "offset", "limit", "descending"}` | lines |
| `POST /transcript-lines/originals` | `{"sessionId", "subagentId" (omitted for the transcript itself), "fromSeq", "limit" (at most 500; 0 or less for 500)}` | `[{"seq", "original", "original_bytes"}]`: the exact text of the lines that the token's account stored, from `fromSeq` on, by `seq`, as it is stored, that is masked (section 11.1, "Line documents"). A line without one is named with an empty `original`, and so is one beside which an older server left the text of its earlier content; `original_bytes` is left out when 0. An answer ends at 500 lines or before the line that would take its texts over 4 MiB, but has at least one line while any is left: go on from the last `seq` plus one until an answer is empty. For another account's session the answer is empty, as for an unknown one, and an account named in the body is ignored. 404 `not_found` on a server without the capability `transcriptLines` |
| `PUT /subagent-lines` | an array of up to 500 `SubagentLine`s (`session_id`, `subagent_id`, `seq`, `line`, and `agent`, `cwd`, `original` and `original_bytes` as in `PUT /transcript-lines`, with its 400): the server's `MaxLines`, as for `PUT /transcript-lines`, and a longer array is 400 `invalid` as there; or, from older clients, one `SubagentLine` object. Upserted on (`session_id`, `subagent_id`, `seq`), so a batch sent again adds nothing. The array is one unordered store write, so a 502 `store` may leave an unknown number of its lines stored; a 413 `too_large` with numbers is as for `PUT /transcript-lines` | `{"upserted": n, "originals": m}` as for `PUT /transcript-lines` |
| `GET /subagents?session=` | | subagent ids, those of agents that a workflow started among them (`<run>.agent-<id>`, section 4.3) |
| `POST /subagent-lines/query` | `{"session_id", "subagent_id"}` | lines |
| `PUT /blobs` | a `Blob` (`session_id`, `blob_type`, `name`, `content`, `encoding`) | `{"upserted": 1}` |
| `POST /blobs/query` | `{"session_id", "blob_type"}`; `blob_type` is optional (`subagent-meta`, `tool-result`, `file-history`; a value that is not a single path element is 400 `invalid`) | the session's blobs ordered by `blob_type` and `name`, or with `blob_type` only that type's, ordered by `name` (an unknown type has none). A server from before `blob_type` ignores it and answers every blob, so `remotesession` filters the answer too |
| `POST /bash-events` | `{"patternRe", "sessionIds", "limit"}` | `[]CommandRow` (`session.CommandRow`), newest first |
| `POST /memory-events` | `{"patternRe", "kinds", "sessionIds", "projects", "since", "until", "ids", "includePrivate", "limit"}` (`since` inclusive and `until` exclusive over `created_at`; zero times are omitted) | `MemorySaved` events, newest first; `private` ones only with `includePrivate` |
| `POST /memory-delete` | `{"ids", "hashes"}` | `{"deleted": n}`: the token's account's `MemorySaved` events whose `memory.id` or `memory.hash` is listed; the account is the caller's, never the body's |
| `POST /file-events` | `{"pathRe", "sessionIds", "limit"}` | `[]FileRow` (`session.FileRow`: one row per file touched, a `tool.pre` read or list or a `tool.post` write, edit, delete or move, with the neutral `op`, `lines_added`, `lines_removed` and `span` from the path's entry in `enrichments.edit-diff-stats-v2`; a change is listed whether or not it was measured, and its lines are 0 and its `span` absent until `edit-diff-stats-v2` has measured the event, for instance never for a Codex `apply_patch` stored metadata-only; `span` is Claude Code's only today, from its `structuredPatch`, since a Codex patch's hunks carry no line numbers), newest first |
| `POST /error-lines` | `{"types", "sessionIds", "limit"}` | transcript lines with `enrichments.error-flag.is_error`, newest first, projected to `session_id`, `seq`, `line`, `agent` (when the line has one), `enrichments.error-flag` and `created_at` |
| `POST /sessions/delete` | `{"sessionIds", "projectPathRe", "before"}` (at least one, else 400), optional `"limit"` and `"orphans"` | `{"sessions", "documents", "more"}`: the token's account's sessions forgotten (see `forget_session`). `limit` (above 0, with `projectPathRe` or `before`) deletes at most that many sessions, oldest `last_seen` first, and sets `more` when others match. `orphans: true` with `before` and without `projectPathRe` also deletes the account's captures whose session record is gone (of `sessionIds` when given): hook events, transcript and subagent lines and blobs created, and OpenTelemetry events timestamped, before `before`; a document without a session id (a daily digest, an account-level memory) is never one; `limit` bounds the orphaned ids each collection adds and sets `more` too. `orphans` alone is no criterion. Older clients send neither key and get the unbounded delete |
| `POST /usage-totals` | `{"groupBy", "sessionIds", "since", "until", "longPromptTokens"}` | `[{"key", "model", "messages", "input_tokens", "cache_creation_input_tokens", "cache_creation_1h_tokens", "cache_read_input_tokens", "output_tokens", "peak_context_tokens", "long_prompt"}]`, one per group and model (and, when `longPromptTokens` is positive, per whether a message's context tokens are over it), sorted by key, model and `long_prompt`; a `groupBy` other than `session`, `model`, `day` or empty is 400 |
| `POST /limit-samples` | `{"sessionIds", "since" (RFC 3339, zero for none), "limit"}` | `LimitsSampled` events, newest first, projected to `session_id`, `cwd`, `model`, `version`, `context_window`, `rate_limits`, `cost`, `live_state`, `sampled_at`, `created_at` |
| `POST /activities` | `{"sessionIds", "kinds", "since" (RFC 3339, zero for none), "limit"}` | transcript lines with an `enrichments.activity-kind`, of those kinds, newest first (`created_at`, then `seq`), projected to `session_id`, `seq`, `line.timestamp`, `line.cwd` (when the line has one), `agent` and `agent_line.cwd` (the folder the line's record names, when it names one; both only on a line of another agent than Claude Code), `enrichments.activity-kind`, `enrichments.tool-result-detail` and `enrichments.system-record` (when present), `created_at` |
| `POST /state-changes` | `{"sessionIds", "since" (RFC 3339, zero for none), "limit"}` (`kinds` is ignored) | `SessionStateChanged` events (section 4.6), newest first, projected to `session_id`, `from`, `to`, `reason`, `at`, `created_at` |
| `POST /rejected-tool-uses` | `{"sessionIds", "since" (RFC 3339, zero for none), "limit"}` (`kinds` is ignored) | transcript lines with `enrichments.error-flag.rejected` (section 6.1.5), newest first, projected to `session_id`, `seq`, `enrichments.error-flag`, `created_at` |
| `POST /transcript-search` | `{"query", "sessionIds", "limit"}` | transcript lines whose `enrichments.search-text` matches, best first, with `score`; only `session_id`, `seq`, `score`, `created_at` and `enrichments.search-text` are returned |
| `POST /otel-events` | `[{"session_id", "prompt_id", "name", "sequence", "timestamp", "attributes", "redacted"}, …]` (at most `MaxLines`; a session id that is not a single path element, or an event without `name`, is 400) | `{"inserted"}`: the events new under the token's account (one per account, session, name, sequence and timestamp) |
| `POST /otel-events/query` | `{"sessionIds", "promptId", "names", "since" (RFC 3339, zero for none), "limit"}` | OpenTelemetry events (section 7.10), newest first (`timestamp`, then `sequence`), projected to `session_id`, `prompt_id`, `name`, `sequence`, `timestamp`, `attributes`, `redacted`, `created_at` |

The query bodies use the camel-case keys above. The server decodes keys
case-insensitively, so the Go field names an older client sent
(`ProjectPathRe`, `SessionID`, `PatternRe`, `SessionIDs`) still work, and an
older server reads the new keys the same way. No query carries an account.

**A whole session.** `session export`, `session full`, `session otel-export`
and the trace sent at the end of a session read a session in requests that do
not grow with it: `GET /sessions/{id}`, `/transcript-lines/query` in pages of
500 lines, `/subagents` and one `/subagent-lines/query` for each subagent, and
`/hook-events/query` page by page. A trace asks for no subagent lines and no
blobs; `session full` gets the blobs' names with `/full?lists=blobs`, and a
zip export their content with `/blobs/query`. An export as `md`, `html` or
`jsonl` asks only for the session and its transcript lines. An export writes
what it reads part by part, and decodes an answer without parts as it arrives,
so it holds no list in memory. Each page of lines starts with the
last line of the one before. When it does not, lines came in or went away
further up, and the client drops the last lines it has, more each time, and
reads them again, until a page starts with the last line it kept. So no line is
there twice, and lines that come in, or go away, between two pages leave no gap
at the place the pages have reached. What is not noticed is a change that
leaves the place as it is: when as many lines came in as went away further up
between the same two pages, the result keeps the ones that went and lacks the
ones that came. Lines that arrive at the end meanwhile may be in the result.
After ten steps back the client asks for all lines at once
(`/full?lists=transcript_lines`). A page that does not come within the client's
time limit for a request (10 s) is asked for again with a twenty-second part of
the lines or events, so first 500, then 22, then one, and pages that come
quickly grow again to 500. Before it asks for a single one, the client asks for
`GET /sessions/{id}`, and gives up when that does not come in time either: a
server that has stopped answering by then costs at most three time limits. The
lines of one subagent, the blobs of a session, `/full` and a page of a single
line or event have no parts: such a request may take 5 minutes, which in an
export includes writing what it brings. `/full` for the hook events is asked
for only of a server without `/hook-events/query`, which gives them in no other
way.
`get_full_session` asks for the lines and events of its page, 50 at a time, the
subagents up to its page (`/full?lists=subagent_lines` when one has an id that
is not a single path element), and the blobs' names (`/full?lists=blobs`; a
server that lacks the pages sends the whole session for `blobs` and
`hook_events`).

The enrichment methods of the port (`Unenriched`, `SetEnrichment*`),
the `agent_event` fill's `HookEventsWithout` and `SetHookEventFieldIfAbsent`
(local stores only; each accepts the field `agent_event` and no other),
`AgentEventSessions` (the account and session ids of the hook events of one
agent, by `agent_event.agent` or `clued_agent`, across accounts, for
`session migrate session-agents`), `HasHookEvent` (whether an agent's hook sent
an event of a session, for the local daemon, section 4.3.1),
`SearchVectors` (semantic search runs on the server, as its `/mcp`
`search_semantic` tool), the hourly aggregates `ActivityCounts`,
`ErrorCounts` and `LimitBuckets` (for the server's own analytics: counts
of the account's labelled and error lines per UTC hour of each line's
`line.timestamp`, else its `created_at`, and per hour of `LimitsSampled`
events the largest five-hour, seven-day and context percentages and cost,
`-1` when unknown), `DeleteAccount` and `PurgeContent` (forget a session's
content and keep the session: lines and blobs deleted, hook events stripped
as metadata-only capture would have stored them, the title removed) are not
served: enrichment runs on the server, and deleting an account's data or
content is the operator's job (a clued cloud runs `PurgeContent` when a
workspace switches to metadata capture). The remote adapter answers
`ErrUnsupported` for them.

### 7.4 Store transport: `/api/v1/projects/{project}/store`

One route per method of the `store.Store` port (`server/storeapi`), which
the storage plugin `clued` uses. `{kind}` is `plan` or `story` (singular).
Bodies are capped at 8 MiB. Checks run in the order slug, token allowance,
kind, store open.

| Route | Body | Result |
|---|---|---|
| `GET …/{kind}` | | every document (`[]` when none) |
| `GET …/{kind}/{id}` | | the document, with `ETag: "<frontMatter.updated>"` |
| `PUT …/{kind}/{id}` | a document `{"kind", "path", "frontMatter": {…}, "content"}`; `kind` must match the path, `frontMatter.id` the id, and `path` be local and clean. Optional `If-Match: "<updated>"` (a weak `W/` tag compares the same) | the document, with its new `ETag`; 412 `precondition` when `If-Match` names an `updated` the stored copy no longer has, or the document does not exist (nothing is written) |
| `DELETE …/{kind}/{id}` | | `{"kind", "id"}` |
| `POST …/{kind}/{id}/lock` | | `{"lease", "expires_at"}`: the document's lease for 30 s; 409 `locked` while another client holds it (the route does not wait; clients retry) |
| `POST …/{kind}/{id}/unlock` | `{"lease"}` | `{"kind", "id"}`; releasing a lease that expired or was taken over is not an error |
| `GET …/{kind}/templates` | | templates |
| `GET`, `PUT`, `DELETE …/{kind}/templates/{id}` | on `PUT`: `{"kind", "id", "content", "updated"}` | the template |

A write that fans out to several stores and partly fails answers 200 with
a `warning` of kind `partial` listing the `problems`.

A conditional `PUT` is atomic on a store that can compare and replace (the
MongoDB and memory plugins); on another it reads, compares and writes. The
server's `BeforePut` hook (`CluedOptions.BeforePut`), when an embedding
server sets one, sees every document `PUT` with the stored copy (none for
a new document) and the new one, and may refuse it: 403 `forbidden` with
its message, or its own status. The request's `X-Clued-Force: 1` header
reaches the hook (`storeapi.Forced`); the write after an accepted check is
conditional on the copy the hook saw (412 when it changed in between).
Leases live in the store when it keeps them (MongoDB: `<prefix>leases`,
seen by every server process), else in the serving process.

The `clued` storage plugin also sends `X-Clued-Operation: <operation>`
(`create`, `setStatus`, `delete`, `putTemplate`, …; `store.WithOperation`
on the context, set by the service) on every document and template write.
A value that does not match `^[A-Za-z][A-Za-z0-9]{0,63}$`, or none, is
read as `store`. After each successful `PUT` or `DELETE` the server calls
`storeapi.Options.AfterWrite` with the project, kind, id, whether it was a
template or a delete or a creation, and the operation; the clued server
uses it to publish the `plan.*`, `story.*` and `template.*` events of the
project's palace (the event protocol's hub and the legacy WebSocket and
SSE streams), so a write by a remote client is seen like a service write.

The `clued` storage plugin sends `If-Match` with the `updated` it last read
for a document (a document it never read is written unconditionally) and
maps 412 to a failed precondition. It sends `X-Clued-Force: 1` on the
writes of an operation called with `force` (`setStatus`, `patchFrontMatter`,
`claim`; `store.WithForce` on the context), so a server whose hook
enforces the workflow or claims gives way as the client's own rules did;
whether it does is the server's decision (clued-cloud honours it from a
workspace admin or owner). It takes the lock route as its claim
lock, so when the server is a project's primary store (a shared project,
below) two members' claims serialise on the server. A client in remote
mode asks `GET /api/v1/me/workspaces` (a clued cloud route; 404 elsewhere)
at open: `{"workspaces": [{"id", "name", "role", "projects": ["<slug>", …]}]}`
(or the bare list; a project may also be `{"slug"}`). A project listed
there is opened with the server as the primary store, so reads see the
other members' writes; the local file store becomes a fan-out copy.

Hand edits on a shared project (`store.MultiStore.TrackLocal`,
`service.pushLocalEdit`): after every write the client records, per
document, the SHA-256 of the file copy as it reads back (rendered front
matter and content) and the `updated` it carries, in `<config
dir>/local-edits/<scope>/docs/<id>.json` (`{"hash", "updated"}`, 0600,
folders 0700; `<scope>` is the first 16 hex digits of the SHA-256 of the
kind directory's absolute path). Every operation that resolves a document
first compares its file with that record:

| File | Then |
|---|---|
| Same hash | Nothing to do |
| Other hash, same `updated` as the record | A hand edit: it is pushed as `update` would (the file's body on the server's front matter, so a field changed in the file by hand never reaches the server and the fan-out rewrites it; a new `updated`, the session, the schema and `/progress` checks; operation `update`), with `If-Match` on the recorded `updated`, then fanned out, and the operation goes on |
| No record, or another `updated` | Compared with the server's copy: same `updated` and same rendering is recorded as clean; same `updated` and another rendering is a hand edit (pushed as above, `If-Match` on the server's `updated`), and the server's copy is recorded, so it stays a hand edit when another member writes the document before the push; another `updated` is another version (a git checkout), replaced by the next write as before |

A push answered 412 (another member wrote the document since) fails the
operation with `Conflict` and writes nothing, unless the server's content
already equals the edit (another command of the checkout pushed it); the
message names the file, `mind-palace <kind> update <id> --content <file>`
to keep the edit over the other change (update ignores the front matter of
a whole document) and restoring the file to keep the other change. A hand
edit that does not validate fails with `ValidationError` naming the file.
`update` does not push first: its content replaces the edit. A write
through the fan-out over a file with an unpushed edit (one that skipped the
check) is refused (`store.ErrLocalEdit`) and writes nothing. `list` reads
the server only. When the open finds the project shared it writes
`<config dir>/local-edits/<scope>/shared.json` (`{"project", "workspace",
"primary", "checked"}`) for each kind directory, and removes it when the
server answers that the project is not shared; the write guard reads it.
Local-primary projects record nothing and behave as before.

### 7.5 Service API: `/api/v1`

The plan and story services themselves (`server/httpapi`), scoped to the
project of section 7.2. Every operation of section 6.3 is callable by
name, and the common ones have REST shortcuts. Bodies are capped at 8 MiB.
`<kind>` below is `plans` or `stories` (plural); the routes without a kind
address plans.

| Route | Meaning |
|---|---|
| `GET /api/v1/ops` | describe every operation of every kind: `[{"kind", "name", "group", "description", "readOnly", "params"}]` |
| `GET /api/v1/<kind>/ops` | the same for one kind |
| `POST /api/v1/<kind>/ops/{op}` | call an operation; the body is its parameter object |
| `GET /api/v1/<kind>/ops/{op}?…` | call a read-only operation with query parameters |
| `GET /api/v1/<kind>?type=&status=&priority=&plan=&story=&tag=&milestone=&assignee=&includeArchived=` | `list` |
| `POST /api/v1/<kind>?template=` | `create` with the bare input, or `{"input": …, "template": …}`; answers 201 |
| `GET /api/v1/<kind>/{id}` | `get` |
| `PATCH /api/v1/<kind>/{id}` | `patchFrontMatter` with the body as the patch (or `{"patch": …}`), `force` from body or query |
| `DELETE /api/v1/<kind>/{id}?force=` | `delete` |
| `GET /api/v1/<kind>/{id}/front-matter`, `/content`, `/transitions`, `/progress`, `/validate`, `/criteria` | the matching read operation; `/content` returns the Markdown |
| `PUT /api/v1/<kind>/{id}/content` | `update`; the body is Markdown, or `{"content": "…"}` when JSON |
| `PUT /api/v1/<kind>/{id}/status` | `setStatus` |
| `GET /api/v1/<kind>/templates`, `GET|PUT|DELETE /api/v1/<kind>/templates/{id}` | the template operations; `PUT` takes the template text or `{"content": "…"}` |
| `GET /api/v1/<kind>/schema` | `getSchema` |
| `GET /api/v1/config` | `getConfig` |
| `GET /api/v1/events?kind=&ids=a,b&plans=a,b&stories=a,b` | Server-Sent Events, below |
| `GET /api/v1/events?topics=&types=&subjects=&scope=&projects=&since=` | the event protocol's SSE topic mode (CloudEvents, resume with `Last-Event-ID` or `since`; section 7.15); a ticket (`?ticket=`) may stand in for the bearer |
| `POST /api/v1/events/ticket` | mint an event ticket for the project (section 7.15) |
| `GET /api/v1/events/types`, `GET /api/v1/events/schemas/v1/<type>.json` | the event catalogue and schemas, public (section 7.15) |

Query values `1`, `true`, `yes`, `y`, `on` and an empty value count as true
for boolean parameters. A path under `/api/v1/` that matches none of the
routes above answers 404 with the envelope kind `not_found`.

The event stream first sends `event: ready` with
`{"kind": "<filter kind>", "ids": […]}`, then one message per change whose
event name is the event type and whose data is the event:

```json
{"event": "story.updated", "kind": "story", "documentId": "0002-a3f", "document": {…}, "operation": "setStatus", "at": "<RFC3339>"}
```

Event types are `<kind>.created`, `<kind>.updated` and `<kind>.deleted`
for documents, and `template.updated` and `template.deleted` (with
`templateId`) for templates. This legacy stream is what a request without
any of the parameters `topics`, `types`, `subjects`, `scope`, `projects` and
`since` gets, frame for frame. With one of them the request is in topic
mode: every topic of the event protocol as CloudEvents, `event: <type>`,
`id: <epoch>:<seq>` and `data: <CloudEvent>`, after `event: ready` with
`{"epoch", "seq", "topics", "scope"}`, resumable with `Last-Event-ID` or
`?since=<epoch>:<seq>` (section 7.15).

On the clued server the legacy stream follows its token as a topic stream
does: every 60 s it looks at the token again by its identity (the token
file: present, not revoked, not expired) and at whether the token may still
open the request's project (its `projects`, and the project's namespace
unchanged). A token that is gone, or no longer allowed the project, ends the
response; its frames until then are unchanged. A check that fails for
another reason (the namespace lookup erred) is tolerated for 2 rounds and
ends the stream on the 3rd in a row. `mind-palace serve` has no tokens and
never ends a legacy stream this way.

### 7.6 WebSocket: `/ws`

The same operations over one socket (`server/ws`). The project is resolved
before the upgrade, so a bad project answers the handshake with the
envelope and opens no socket. A connection authenticated by the bearer
header is accepted from a browser only from the same host (an `Origin`
equal to `http(s)://` or `ws(s)://` plus the `Host`); non-browser clients
send no `Origin`. A connection authenticated by an event ticket (`GET
/ws?ticket=…`) is accepted from any origin, is bound to the ticket's project
and carries events only: `ping`, `subscribe` and `unsubscribe` work, every
service operation answers `forbidden` (section 7.15). A client may offer the
subprotocol `clued.events.v1`, which the server echoes.

```json
→ {"id": "1", "kind": "story", "op": "get", "params": {"document": "0002-a3f"}}
← {"id": "1", "kind": "story", "op": "get", "ok": true, "result": …}
← {"id": "1", "ok": false, "error": {"kind": "NotFound", "message": "…"}}
```

`kind` selects the service (`plan` by default). Three operations are
handled by the socket itself: `subscribe` (no params: every document;
`kind`: every document of that kind; `params.ids`, `params.plans`,
`params.stories`: specific documents; a second subscribe of another kind is
refused until `unsubscribe`), `unsubscribe` (`params.ids` drops documents,
no params stops everything) and `ping`. The reply to a subscription carries
`{"subscribed", "kind", "all", "ids"}`. Once subscribed, the socket
receives the events of 7.5 as frames. The server pings idle connections.
On the clued server a socket that made a legacy `subscribe` follows its
token as the legacy SSE stream of 7.5 does (every 60 s): a token that is
gone, or no longer allowed the socket's project, closes the socket with
code 1013 (try again later, the close a topic stream's end sends); the
reconnect then answers 401 or 403. Its frames are unchanged until then.
This closes the whole socket, its topic subscriptions included (they get
no `stream.revoked`): a client that needs its topic subscriptions to
outlive the loss of the socket's own project keeps them on a socket
without a legacy subscribe.

On the clued server every operation of a socket (a service operation and a
legacy `subscribe`) runs as its token stands now, not as it stood at the
upgrade: before it runs, the token is looked up again by its identity (as
for the event streams) and checked against the socket's project, and the
result is reused for at most 1 s (or the recheck period when shorter), so
a busy socket does not look its token up on every frame. A token that is
gone answers the operation with `{"ok": false, "error": {"kind":
"unauthorized"}}` and then closes the socket with code 1013 (reason `token
revoked`); a token no longer allowed the socket's project (or whose
namespace moved) answers `forbidden` and the socket stays open for its
topic subscriptions, unless a legacy `subscribe` is open on it: that
stream reads the lost project, so the socket then closes after the reply
with code 1013 (reason `event stream closed`), as the stream's own recheck
would close it; a check that fails otherwise answers `StorageError`. A
topic `subscribe` is refused only when the token is gone; otherwise it is
authorized as the token stands now (section 7.15), so a project the token
lost is refused when the subscription names it and delivers nothing when
it does not. `ping` and `unsubscribe` are never checked. `mind-palace
serve` has no tokens and checks nothing.

A `subscribe` whose params name `topics` is a topic subscription of the
event protocol instead: `topics`, `types`, `subjects`, `scope` (`project` or
`account`), `projects` and `since` (`{"epoch", "seq"}` or
`"<epoch>:<seq>"`), answered with `{"subscription": "s1", "epoch", "seq",
"topics", "scope"}`. Its events arrive as bare CloudEvent frames (they have
`specversion`; replies have `ok`); `since` replays what the hub still holds
and sends `stream.resumed`, or `stream.gap` when it cannot. Several topic
subscriptions (at most 32) and a legacy one may share a socket; an event
matching several is sent once; `unsubscribe` with `{"subscription": "s1"}`
removes one. Only `topics` selects topic mode: a `subscribe` with `types`,
`subjects`, `scope`, `projects` or `since` but no `topics` is the legacy
subscribe above, those parameters ignored (the SSE route answers the same
parameters without `topics` with 400 `no topics`, and the MCP `watch` tool
falls back to its legacy mode like the socket). Replies to topic-mode
requests are never dropped and go out before queued legacy event frames, so
a reply may overtake legacy frames sent earlier. Section 7.15 has the
details, the catalogue and the [AsyncAPI document](docs/events/asyncapi.yaml).

### 7.7 MCP over HTTP: `/mcp`

The MCP Streamable HTTP transport, one server per project, built on first
use. Clients send `Authorization: Bearer`, `X-Clued-Project` (or
`?project=`) and `Accept: application/json, text/event-stream`. The server
carries every tool of section 6.2 plus the session tools of section 6.1
minus the tools that need the local disk or delete (`restore_session`,
`prime_context`, `export_session`, `render_context`,
`list_context_templates`, `forget_session` and `forget_memory`:
`sessionmcp.Tools.Subset(true)`); session tool calls use the
principal's account. `search_semantic` is listed only when the server was
built with `CluedOptions.Semantic` (an embedder, and an `Allow` hook asked
with the principal's account before each search, whose error is the tool's
error); `mind-palace server run` configures none. An `Mcp-Session-Id` from another project answers 404
`not_found` ("MCP session … belongs to another project; initialize a new
session"). A session belongs to the token that started it (its
`initialize` request): every later `POST`, `GET` or `DELETE` naming its
`Mcp-Session-Id` must carry the same token, told by account, token name and
`TokenID` (`auth.TokenIdentity`). Another account's token, another token of
the same account, or a same-named token the host tells apart by `TokenID`
is answered exactly as an unknown session is, `404` with the plain-text body
`session not found` (not 403, so a token learns nothing about other
sessions), and the session runs nothing for it; the client initializes a
new session under its own token. A token revoked or expired mid-session
fails its next request with `401` before the session is looked up. Register it in Claude Code with
`claude mcp add --transport http clued-remote https://<host>/mcp --header "Authorization: Bearer <token>" --header "X-Clued-Project: <slug>"`.
A `watch` call without `topics` (its legacy mode) follows its token while
it waits, as the legacy SSE stream of 7.5 does (every 60 s): a token that is
gone, or no longer allowed the request's project, ends the call with the
tool error kind `forbidden`; until then it answers as before. A session's
GET stream (the notifications, `resources/updated` among them) follows its
token the same way: the response ends, and the reconnect answers 401 or
403.

### 7.8 Limits, TLS and logging

- Header read timeout 10 s, headers at most 1 MiB, shutdown grace 10 s
  (for ordinary requests: the event streams, `/ws`, `GET /api/v1/events`,
  `GET /mcp` and a `watch` call, are ended at once), TLS 1.2 or newer. The generated nginx front-end allows 16 MiB bodies and
  an hour-long proxy read timeout for streams.
- Plain HTTP is served only on loopback (`localhost`, `127.0.0.0/8`,
  `::1`) or with `--behind-proxy` (`CLUED_SERVER_BEHIND_PROXY`); otherwise
  `server run` refuses to start without `--tls-cert` and `--tls-key`
  (`CLUED_SERVER_TLS_CERT`, `CLUED_SERVER_TLS_KEY`), which must be given
  together. `--addr` defaults to `127.0.0.1:8443` (`CLUED_SERVER_ADDR`).
- One log line per request: principal name (or `-`), method, path, status,
  duration; never the query string, so an event ticket (`?ticket=`) is not
  logged. The enrichment loop runs on the server, and so does the
  `agent_event` fill job (`agentstore.Filler` over the session store: one
  pass at start, then every 10 minutes; section 9, `session migrate`).
- Unknown routes answer 404 with the envelope (`no route for GET /x`), except
  below `/api/v1/projects/` outside a project's `code/`, where the answer is the
  plain text `404 page not found`.

### 7.9 Device login and the account routes

A machine without a token links itself with `session login --server URL`;
someone holding a token for the server approves it with `server device
approve <code>` (section 9). The server keeps the pending requests in
memory for 15 minutes and mints the approved token into its token file.

| Route | Auth | Body | Result |
|---|---|---|---|
| `POST /api/v1/device/code` | none | `{"client_name", "client_info": {"os", "arch", "host", "user"}}` | `{"device_code", "user_code", "verification_uri", "verification_uri_complete", "expires_in": 900, "interval": 5}` |
| `GET /api/v1/device?user_code=` | none | | a plain-text page telling how to approve the code |
| `POST /api/v1/device/token` | none | `{"device_code"}` | `{"token", "token_id", "name", "account_id"}` once approved, handed over once; otherwise 400 with the kind `authorization_pending`, `slow_down` (polled faster than half the interval), `access_denied`, `expired_token` or `invalid_grant` (unknown code) |
| `GET /api/v1/device/pending` | bearer | | `[{"user_code", "client_name", "client_info", "created", "expires", "state"}]`, oldest first |
| `POST /api/v1/device/approve` | bearer | `{"user_code", "name"?, "projects"?}` | `{"user_code", "name", "account_id", "projects"}` |
| `POST /api/v1/device/deny` | bearer | `{"user_code"}` | `{"user_code", "denied": true}` |
| `DELETE /api/v1/me/tokens/current` | bearer | | `{"revoked": "<token name>", "current": true}`; the token stops working at once |
| `GET /api/v1/me/config` | bearer | | `{"client_config": {"enabledEnrichers", "disabledEnrichers", "projectsDir", "fileHistoryDir", "redactAtCapture", "redactPatterns", "excludePaths", "captureContent"?, "managed": [<key>, …], "managedBy": {<key>: "<workspace>"}}, "updated_at"}`; `managed` and `managedBy` may also sit beside `client_config` |

The user code is eight letters and digits shown as `BCDF-GHJK`; case and
punctuation do not matter when it is sent back. The approved token belongs
to the approver's account and carries the approver's projects unless
`projects` narrows them, each of which the approver's token must cover
(`*` only from a token that has `*`). It is named after `name`, else the
client's name, with `-2`, `-3`, … appended while the name is taken.
Approving an unknown or expired code is 404 `not_found`, approving twice
409 `conflict`, a project outside the approver's 403 `forbidden`. A
`verification_uri` is built from the request's host, honouring
`X-Forwarded-Proto` and `X-Forwarded-Host` behind a proxy. At most 100
requests are pending at once; beyond that `POST /api/v1/device/code`
answers 429 `too_many`.

The client side: `session login` posts to `/device/code`, prints the code
and the page, polls `/device/token` at the server's interval (adding five
seconds on `slow_down`), writes `serverUrl` and `serverToken` (plus
`serverCaFile` or `serverInsecure` when given) to the config file and
checks the token with `/api/v1/whoami`. Against a server without these
routes (an older one answers 401 or 404 there) it tells the user to put a
token in the config file by hand. `session logout` calls
`DELETE /api/v1/me/tokens/current`, removes the remote keys from the
config file (not with `--keep-config`) and then, either way, what this
machine keeps of the settings of repositories (section 11.3).
`session config-pull` reads `GET /api/v1/me/config` and copies
`enabledEnrichers`, `disabledEnrichers`, `projectsDir`, `fileHistoryDir`,
`redactAtCapture`, `redactPatterns`, `excludePaths`, `captureContent`,
`codeSync`, `codeSyncMaxFileBytes` and `codeSyncExclude` into the config
file when the server sets them (so a clued cloud can turn code sync on or
off for an account; the self-hosted server serves none of the three), and removes
`captureContent` when the server sends no boolean for it (it is the
server's capture hint: `false` for an account the server stores metadata
only for, a clued cloud workspace on zero retention). A key the server
lists in `managed` (a workspace policy enforces it) replaces a local value
that differs and prints `clued: <key> is managed by <workspace>; the local
value in <path> was replaced` on stderr, also with `--quiet`. Its result
is `{"remote", "supported", "updated", "removed", "managed", "overridden",
"updated_at"}`. `session logout` removes `captureContent` with the server
keys. The self-hosted server serves the enricher lists of its own session
config, and its `captureContent` when that config sets it. The clued cloud, a
hosted multi-tenant clued, speaks the same routes and approves the code in
a browser at `verification_uri`.

### 7.10 Claude Code telemetry: `/v1/logs` and `/v1/metrics`

Claude Code's own OpenTelemetry export (`CLAUDE_CODE_ENABLE_TELEMETRY=1`,
`OTEL_LOGS_EXPORTER=otlp`, `OTEL_EXPORTER_OTLP_PROTOCOL=http/json` or
`http/protobuf`, `OTEL_EXPORTER_OTLP_ENDPOINT` the server's URL and
`OTEL_EXPORTER_OTLP_HEADERS="Authorization=Bearer <token>"`) is received
behind the bearer token as OTLP/HTTP (`session/otlp`):

| Route | Request | Response |
|---|---|---|
| `POST /v1/logs` | `ExportLogsServiceRequest` as `application/json` or `application/x-protobuf`, optionally `Content-Encoding: gzip`, at most 8 MiB decompressed | `200` with an empty `ExportLogsServiceResponse` in the request's encoding |
| `POST /v1/metrics` | `ExportMetricsServiceRequest`, the same encodings | `200` with an empty `ExportMetricsServiceResponse`; the data points are decoded and not stored |

Errors carry a `google.rpc.Status` (`code`, `message`) in the request's
encoding (JSON for a missing or unknown content type): `400` for a body that
does not decode or an unknown `Content-Encoding`, `401` without a token,
`405` with `Allow: POST` for another method, `413` above the limit, `415` for
a content type other than those two, `503` when the store fails (an exporter
retries it).

**Local mode.** The daemon receives the export over HTTPS on its OTLP
receiver, `https://127.0.0.1:<otlpPort>` (section 4.1), without a token:
Claude Code's exporter cannot use the daemon's Unix socket, so it goes over
TCP, and it is TLS that keeps it from another local user. The exporter
trusts the per-user CA under `<config dir>/otlp-tls/` once `session
otlp-trust` put it in the system's trust store (or a `NODE_EXTRA_CA_CERTS`
file in the environment Claude Code starts with holds it; the variable in
`settings.json` is not read for the export), and
`OTEL_EXPORTER_OTLP_CERTIFICATE`, the OpenTelemetry variable its gRPC
exporter reads, names the same file, so whatever binds the port
while the daemon is down cannot complete the handshake and receives no
record: not the `api_request`, `api_error` and `tool_result` events, nor
prompt text and tool parameters when `OTEL_LOG_USER_PROMPTS=1` or
`OTEL_LOG_TOOL_DETAILS=1` are set. `hooks/otlp-settings --on` (section 2.1)
writes these settings, and at each session start moves an older
`http://127.0.0.1:<port>` endpoint to HTTPS; the daemon's plain port
refuses OTLP with `403`. An endpoint at the plain port set anywhere
`otlp-settings` does not edit (the shell, a project's settings, managed
settings) still reaches whoever holds that port while the daemon is down.

A log record is an event when its name, the `event_name` field, else the
`event.name` attribute, else the string body, with any `claude_code.`
prefix removed, is `api_request`, `api_error` or `tool_result`; every other
record is accepted and dropped. Its session is the `session.id` attribute
(of the record, else of the resource), which must be a single path element
of at most 128 bytes, and the token's account must already hold that
session: telemetry never creates a session, so the events of a session
excluded at capture (`excludePaths`) or never sent are dropped. The event
stored (`session.OtelEvent`, collection `otel_events`) has `session_id`,
`prompt_id` (`prompt.id`), `name`, `sequence` (`event.sequence`),
`timestamp` (`event.timestamp`, else the record's time, else its observed
time, else the time received; UTC, milliseconds) and `attributes`, an
allow-list with dots turned into underscores:

| Event | Attributes kept |
|---|---|
| `api_request` | `model`, `cost_usd`, `cost_usd_micros`, `duration_ms`, `input_tokens`, `output_tokens`, `cache_read_tokens`, `cache_creation_tokens`, `request_id`, `speed`, `query_source`, `effort`, `agent_name`, `skill_name`, `plugin_name`, `marketplace_name`, `mcp_server_name`, `mcp_tool_name` |
| `api_error` | `model`, `error` (at most 2048 bytes), `status_code`, `duration_ms`, `attempt`, `request_id`, `speed`, `query_source`, `effort`, `agent_name`, `skill_name`, `plugin_name`, `marketplace_name`, `mcp_server_name`, `mcp_tool_name` |
| `tool_result` | `tool_name`, `tool_use_id`, `success`, `duration_ms`, `error_type`, `decision_type`, `decision_source`, `tool_input_size_bytes`, `tool_result_size_bytes`, `mcp_server_scope` |
| every one | `app_version`, `terminal_type` |

Counts and times are stored as integers, `cost_usd` as a number and
`success` as a boolean, whether Claude Code sent them as numbers or strings.
Nothing else is kept: not the prompt, the tool input or parameters, a tool's
error output, request or response bodies, `user.email`, the account and
organization ids or `workspace.host_paths`. The kept attributes pass the
server's capture-time redaction like any other write. An event is stored
once per account, session, name, sequence and timestamp, so an exporter's
retry stores nothing new; `DeleteSessions` and `DeleteAccount` remove the
events with the rest, and `retentionDays` expires them by `created_at`.

### 7.11 Environment keys and the token exchange

An environment key is the credential of a Claude Code cloud environment
(`CLUED_SERVER_KEY` in its settings): it authenticates no route but the
exchange, which trades it for a token of the key's account and projects
that expires, one per container. `server token create --environment --name
<name> [--project <slug>]… [--ttl 24h]` mints one into the token file
(`"kind": "environment"`, `"token_ttl": "24h"`; `--ttl` from `1h` to
`168h`); its output adds `kind` and `token_ttl`. Clued Cloud mints them on
its Linked clients page.

```
POST /api/v1/token/exchange
Authorization: Bearer <environment key>
{"client_name": "<host>", "client_info": {"source": "exchange", "host": "<host>"}}
→ 200 {"ok": true, "result": {"token": "<raw>", "token_id": "<name>", "name": "<name>", "account_id": "…", "expires_at": "<RFC3339>"}}
```

The route needs no other authentication. A key that is unknown, revoked or
not an environment key (a token sent as one) is 401 `unauthorized`; more
than 60 exchanges of one key in an hour is 429 `rate_limited` with
`Retry-After`; a body over 64 KiB is 413. A server whose `CluedOptions.Exchange`
is nil (and an older server) answers 404. The clued server names the token
`<key>@<client>-<8 hex>` (the client name reduced to letters, digits, `.`,
`-` and `_`, at most 40) with `"parent": "<key>"` and `"expires"` set,
and drops exchanged tokens that expired more than a day before the next
exchange. Revoking the key (`server token revoke <key>`) revokes every token
exchanged for it; `DELETE /api/v1/me/tokens/current` from a container
revokes only its own.

The client (`remote.Client`, configured with `serverKey` and no
`serverToken`) exchanges on its first request and keeps the token in
`<config dir>/server-token.json` (mode 0600: `server`, `key_hash`, the
SHA-256 of the key, `token`, `token_id`, `expires_at`) under the lock file
`server-token.json.lock`, so the processes of one session exchange once. A
cached token is used while it belongs to the same server and key and has
more than ten minutes left; a request refused with 401 is retried once
with a fresh exchange. Plans and stories (`clientcfg`, the `clued` store
driver's `key` and `tokenCache` options) use the same exchange.

### 7.12 Code transport: `/api/v1/projects/{project}/code`

The write side of the `code.Store` port (`server/codeapi`), which code sync
(section 4.4.1) uses through `code/remotecode`. It is served when the server
has a code store (`server run --code-store mongo|memory`, section 9; an
embedding server sets `CluedOptions.Code`). No route of this section returns
code, paths or trees: a client token can write code into its account but
read none back. Every answer is the envelope of section 1.1.

| Route (under `/api/v1/projects/{project}/code/`) | Body | Result |
|---|---|---|
| `GET capabilities` | | `{"code": {"maxFileBytes": 1048576, "maxBatch": 5000}, "github": false}` |
| `POST manifest` | `{"shas": ["<sha256>", …]}`, at most `maxBatch` | `{"missing": [<the hashes the server lacks, in the order given>]}` |
| `PUT blobs/{sha256}` | the raw bytes (`Content-Type: application/octet-stream`), at most `maxFileBytes` | `{}` |
| `PUT worktrees/{id}` | `{"root", "host", "origin", "default_branch", "ref", "head"}`; `origin` is stored without a login, as section 7.3 says of `git_origin` | `{}` |
| `POST worktrees/{id}/changes` | `{"ref", "head", "upstream", "ahead", "session_id", "full", "upserts": [{"path", "sha256", "size", "mode", "lang", "git_oid", "dirty", "unpushed"}], "deletes": ["<path>"]}`, at most `maxBatch` upserts and deletes together | `{"seq": <the change's position in the project's change log>}` |
| `PUT worktrees/{id}/sessions/{session_id}` | `{"ended": false}` | `{}` |
| `DELETE worktrees/{id}` | | `{}` |

Checks run in this order: the token's account (401 `unauthorized`), the slug
(section 7.2; 400 `invalid`), the token's projects (403 `forbidden`), the
server's namespace for the account and slug, and opening the store (an
error answers with its own status, or 400 `invalid`, 403 `forbidden`, 404
`not_found` "unknown project", else 502 `store`). The graph read routes
under `…/code/graph/` (section 7.14) are the only routes of the prefix that
return code. Then the route validates
its input, asks the embedding server's `BeforeCodeWrite` (every route but
`capabilities`) and writes.

- **Validation.** A JSON body is at most 16 MiB, one object with no unknown
  field and nothing after it (400 `invalid`; 413 `too_large` over the
  limit). `{sha256}` and every hash are 64 lowercase hex characters;
  `head`, `upstream` and `git_oid` are empty or a git object id of 40 or 64
  lowercase hex characters (SHA-1 or SHA-256 repositories); `{id}` is `wt_`
  and 16 lowercase hex characters (a client's checkout; a `gh_` id is
  refused, see **GitHub-backed worktrees** below); `ref` and `default_branch` are a branch name git
  accepts (`git check-ref-format --branch`) or `detached@<7 to 64 hex>`, at
  most 1,024 bytes; a path is non-empty, at most 1,024 bytes of UTF-8, with
  no NUL or backslash, slash-separated, already clean and local (no `..`,
  not absolute); `session_id` is 1 to 128 letters, digits, `-`, `_` and
  `.`; `mode` is empty or up to six octal digits (`100644`, `100755`,
  `120000`); `lang` at most 64 bytes, `root` 4,096, `host` 255 and `origin`
  2,048, without control characters; `ahead` and `size` are not negative.
- **Entries.** An upsert with `sha256: ""` records that a file exists
  without its content (a binary, a symbolic link, a file over the cap, a
  blob the server refused); `size` is still the file's. A clean entry
  (`dirty: false`) needs its `git_oid`, and an entry with `unpushed: false`
  needs a change with an `upstream` (both 400 `invalid` otherwise). An
  upsert naming a blob the server does not hold is 409 `conflict` ("…;
  upload the blob and retry"): upload it and commit again. `full: true`
  replaces the (worktree, ref) tree with the change's upserts (deletes
  are then redundant); otherwise upserts and deletes apply to it. Each
  change is appended to the project's change log with the next `seq`.
- **Owner and session are stamped by the server.** The owner of a worktree
  and of each change is the token's account; a body carrying `owner`, or an
  upsert carrying `session`, is 400 `invalid`. Each upsert's `session` is the
  change's `session_id`. A worktree created by another account answers 404
  `not_found` ("worktree <id> not found") to `PUT worktrees/{id}` and to
  every route under it, exactly like an unknown one, so a member of a shared
  namespace can neither overwrite nor discover another member's checkout.
  `changes`, `sessions/…` and `DELETE` on an unknown worktree are 404
  `not_found` too; the client registers it with `PUT worktrees/{id}` and
  retries.
- **GitHub-backed worktrees are not writable here.** A worktree id `gh_`
  and a GitHub repository id (no leading zero, at most 19 digits) names the
  project's GitHub-backed worktree, which only the GitHub sync (`ghsync`,
  [docs/github-app.md](docs/github-app.md)) writes, through the code store
  in process and never through this transport. `PUT worktrees/{id}`, `POST
  worktrees/{id}/changes`, `PUT worktrees/{id}/sessions/{session_id}` and
  `DELETE worktrees/{id}` answer such an id 403 `forbidden` ("worktree
  gh_<id> is GitHub-backed: only the GitHub sync writes it"), whether the
  worktree exists or not and whatever account it is stamped with, before
  the body is read and before `BeforeCodeWrite` runs; a malformed `gh_` id
  is 400 `invalid` like any other. `manifest` and `blobs/{sha256}` name no
  worktree. `code/remotecode` refuses such a write itself, without a
  request (`code.ErrGitHubWorktree` and `remotecode.ErrForbidden`), and
  code sync only ever names `wt_` worktrees. The graph read routes (section
  7.14) still answer over the GitHub-backed worktree.
- **`PUT blobs/{sha256}`** verifies that the bytes hash to `{sha256}` (400
  `invalid`, "the content hashes to …"); more than `maxFileBytes` (by
  `Content-Length` or as read) is 413 `too_large`. A blob is stored once per
  project, whichever worktrees and refs name it.
- **`PUT worktrees/{id}`** creates the worktree or updates its `root`,
  `host`, `origin` and `default_branch`, adds `ref` to its refs and clears
  an earlier removal; `head` is validated and not stored. A commit with a
  `session_id` also records that session's activity. **`PUT …/sessions/{session_id}`** records the
  session's first and last activity on the worktree, and its end with
  `"ended": true`. **`DELETE worktrees/{id}`** marks the worktree removed and
  appends a tombstone change to the log.
- **Limits.** `maxBatch` (5,000) caps a manifest's hashes and a change's
  upserts plus deletes (413 `too_large` beyond); `maxFileBytes` (1 MiB, or
  `CluedOptions.CodeMaxFileBytes`) caps a blob. A client never sends more
  than `capabilities` reports, and sends the larger files as entries
  without content. The generated nginx front-end allows 16 MiB bodies.
- **Refusals by the embedding server.** `BeforeCodeWrite` sees the
  namespaced project and the bytes a write adds (a new blob's size, else 0)
  and may refuse it: 403 `forbidden` (no entitlement, a metadata-only
  account; any error it returns that is not one of the next two is 403 too,
  so it fails closed), 413 `quota` (the account's code storage is full), or
  its own status and kind. The self-hosted server sets none. Clued Cloud
  uses it for its plan entitlement and byte quota.
- **`github`** in `capabilities` is true on a project whose pushed code a
  claimed, active GitHub App installation supplies (Clued Cloud, through
  `CluedOptions.GitHubBacked`; always false on a self-hosted server). It
  changes no validation: an entry without content (`sha256: ""`) is
  accepted on every project under the rules of **Entries** above. It tells
  the client to send clean, pushed entries (`dirty: false`, `unpushed:
  false`, with `git_oid`, in a change with an `upstream`) that way and to
  upload no blob for them (section 4.4.1); the content of such an entry is
  the one the GitHub-backed worktree `gh_<repository id>` holds under the
  same `git_oid`, written by the GitHub sync (`ghsync`,
  [docs/github-app.md](docs/github-app.md)), not by this transport.
- **Not served.** A server without a code store answers every route under
  the prefix 404 `not_found` with the message `no route for <method>
  <path>`, and so does a route or method this table does not list; a
  client takes that as "this server collects no code" (section 4.4.1).

On the server, `--code-store mongo` keeps each namespaced project in the
session config's MongoDB database (`CLUED_MONGO_URL`, `CLUED_DB_NAME`) in
collections named `<project key>_code_blobs` (`_id` the SHA-256, `size`,
`content`), `_code_trees` (one document per entry of a (worktree, ref)
tree), `_code_worktrees`, `_code_changes` (the change log, by `seq`),
`_code_events` and `_code_counters`; writes that touch several of them run
in a transaction when the deployment supports one (a replica set) and are
ordered to be idempotent on a retry otherwise. `--code-store memory` keeps
them in the process.

### 7.13 GitHub App webhook: `POST /github/webhook` (Clued Cloud)

The GitHub App's Webhook URL ([docs/github-app.md](docs/github-app.md)).
Clued Cloud serves it (`cloud/github.go` in clued-cloud) over the public
module's `ghapp` (verification, typed events) and `ghsync` (the job and the
sync); `mind-palace server run` does not. It sits outside every auth
middleware: GitHub's signature is the authentication. The request is
GitHub's: the raw JSON body and the headers `X-Hub-Signature-256`
(`sha256=` and the hex HMAC-SHA256 of the raw body under the webhook
secret), `X-GitHub-Event` and `X-GitHub-Delivery`. Checks run in this
order:

| Condition | Status | Body |
|---|---|---|
| Not `POST` | 405 | `{"ok": false, "error": {"kind": "method", …}}` |
| Body over 25 MiB (`ghapp.MaxWebhookBody`) | 413 | kind `too_large` |
| Signature missing, malformed or not matching (`ghapp.Verify`, `hmac.Equal`), checked before the payload is read | 401 | kind `signature` |
| `X-GitHub-Delivery` missing or not a UUID (hex digits and dashes), or a payload that does not decode for its event | 400 | kind `bad_request` |
| An event the app does not handle, a `ping`, a payload naming no installation | 200 | `{"ok": true, "outcome": "dropped", "reason": "unsubscribed" \| "ping" \| "no_installation"}` |
| A delivery id seen in the last 7 days | 200 | `{"ok": true, "outcome": "duplicate"}` |
| An installation never recorded, unclaimed, removed, suspended, or whose account or workspace is not entitled | 200 | `{"ok": true, "outcome": "dropped", "reason": "unknown" \| "unclaimed" \| "removed" \| "suspended" \| "not_entitled"}` |
| The account store or the queue failed | 500 | kind `storage` (GitHub shows the delivery as failed; it can be redelivered) |
| Otherwise: the job is queued | 202 | `{"ok": true, "outcome": "queued"}` |

An `installation` delivery records the installation's account, installer
(from `installation.created`), suspension and removal before the dedupe,
whether or not it is claimed; an `installation_repositories` delivery of a
claimed, active installation records its selection (added repositories
importing, removed ones removed). Neither changes a claim. The handled
events are `push`, `create`, `delete`, `pull_request`, `check_suite`,
`check_run`, `status`, `workflow_run`, `installation`,
`installation_repositories` and `repository`.

The queued job is a `ghsync.Job` of kind `delivery` whose `ghsync.Delivery`
holds `id`, `event`, `action`, `installation`, `repository`,
`repositoryName`, `ref`, `before`, `after`, `sender`, `receivedAt` and
`payload`: the typed `ghapp` event re-encoded, so only the fields `ghapp`
declares, never the raw body. No GitHub API call is made on the request
path, and logs carry the delivery id, the event and the outcome only.
Workers (`ghsync.Service.Work`) run one job per repository at a time,
retry with back-off from 30 s doubling to 1 hour, dead-letter after 10
attempts and pause an installation on a GitHub rate limit; what a job
writes (the GitHub-backed worktree `gh_<repository id>`, the plans and
stories, the activity log in `<project>_code_events`) is described in
docs/github-app.md. Nothing is ever sent back to GitHub.

### 7.14 Code graph reads: `/api/v1/projects/{project}/code/graph/`

The typed read routes over a project's code graph (`server/codeapi/graph.go`
and `impact.go`;
the graph, its layers and the languages are described in
[docs/code-graph.md](docs/code-graph.md)). They are served when the server
has a code store and a graph (`server run --graph`, section 9; an embedding
server sets `CluedOptions.Graph`); otherwise every route below answers 404
`not_found` "no route for POST <path>", which a client takes as "this
server has no code index". All are `POST` with a JSON body, answer in the
envelope of section 1.1, and take no Cypher: each is a fixed, parameterized
query over the namespaced project's graph.

| Route | Body | Result |
|---|---|---|
| `search` | `{"view", "query", "kinds", "langs", "paths", "limit", "max_tokens", "cursor"}` | `{status, progress?, view, "items": [Hit], "truncated", "next"?}` |
| `symbol` | `{"view", "id" \| "qualName", "include": ["body", "doc", "children"], "max_tokens", "cursor"}` | `{status, progress?, view, "symbol", "location", "lang", "children": [SymbolLine], "body": {"location", "text"}, "bodyNote", "truncated", "next"?}` |
| `neighbors` | `{"view", "relation", "id" \| "path" \| "package", "depth", "limit", "max_tokens", "cursor"}` | `{status, progress?, view, "items": [NeighborItem], "truncated", "next"?}` |
| `outline` | `{"view", "path" \| "package", "max_tokens", "cursor"}` | `{status, progress?, view, "files": [{"path", "lang", "package", "parseError"}], "items": [SymbolLine], "truncated", "next"?}` |
| `context` | `{"view", "task", "budget", "max_tokens", "cursor"}` | `{status, progress?, view, "hits": [Hit], "neighbors": [NeighborItem], "bodies": [{"id", "location", "text"}], "truncated", "next"?}` |
| `impact` | `{"view", "files": [{"path", "oldPath", "ranges": [[start, end]], "deleted"}], "relations", "limit", "max_tokens", "cursor"}` | `{status, progress?, view, "items": [ImpactItem], "unindexed": [path], "truncated", "next"?}` |

Checks run as for section 7.12 (account 401, slug 400, the token's
projects 403, namespace and code store), then the body is read (at most 16
MiB, one JSON object, no unknown field, nothing after it: 400 `invalid`, 413
`too_large`), the route validates it, opens the graph under the same
namespaced key and resolves the view.

**The view.** `"view"` is omitted (the base, `["base"]`), `{"ref"}` (the
base plus the newest branch layer of that ref), `{"session_id"}` (the
overlay of the worktree the session works in, over its branch layer and the
base) or `{"session_id", "ref"}` (that session's overlay on `ref`). The
session must be recorded on a worktree the caller's account owns that is
not removed and not GitHub-backed; a session seen on several is taken on the
one it touched last. Another account's session, or an unknown one, is 404
`not_found` "session not found", alike. Only overlays whose owner is the
caller are ever put in a view. Every result carries `"view"`:

```json
{"layers": ["base", "branch:feature@3f2a…", "wt:wt_0123456789abcdef:feature"],
 "session": "…", "ref": "feature", "localEdits": true, "note": "…"}
```

`layers` lowest first. `localEdits` is true when the session's overlay is in
the view. `note` explains a fallback: "the session's worktree has no indexed
overlay: the results do not include its local edits" (the session's ref, or
its worktree's only ref, is read instead, `localEdits` false), "the
session's branch layer was replaced: showing the newest one of <ref>", "the
session's branch layer is gone: showing the base".

**Status.** Every result starts with `"status"`: `ready` (the graph holds
every collected change), `indexing` (the indexer has not reached the end of
the project's change log; `"progress": {"pending": n, "more": true?}`
counts the changes past its cursor, at most 1,000; the results are what is
indexed, none when the project was never indexed) or `empty` (no code
collected, or nothing to show). When the graph holds no layer, the lists are
empty and `symbol` has no `symbol`.

**Items.**

- `Hit` (search, context): `{"id", "layer", "kind", "name", "qualName",
  "signature", "location", "match", "score", "doc"}`. `id` is the graph id
  (`<path>#<qualified name>`, with `~2`, `~3` for repeats), `location`
  `path:start-end`, `match` `qualified` (the query is the qualified name),
  `exact` (the name) or `text` (full text over name, signature and doc
  comment), `doc` the first line of the doc comment, at most 200
  characters. `search` lists qualified and exact matches first (scored
  1000 and up, best first), then full-text matches by the graph's full-text score,
  each symbol once, up to `limit` (default 20, at most 500). `context`
  splits the task into at most 12 identifier-like words of three or more
  characters (stop words dropped, longest first), adds 100 per name match
  and the full-text score of each word as a prefix, and keeps the best 8.
- `SymbolLine` (children, outline): `{"id", "kind", "name", "signature",
  "location", "depth", "exported"}`; `depth` (outline only, omitted at 0)
  is the nesting.
- `NeighborItem`: `{"from", "relation", "type", "to", "path", "line",
  "confidence", "alias", "depth", "location"}`. `from` and `to` are
  `{"label" (Symbol, File or Package), "layer", "id", "kind", "name",
  "qualName", "path", "start"}`, always in the edge's own direction (the
  caller in `from`, whichever end the walk started at); `type` the edge
  (`CALLS`, `REFERENCES`, `IMPLEMENTS`, `EXTENDS`, `IMPORTS`); `path` and
  `line` (and `location`, `path:line`) the site; `confidence` `exact`,
  `qualified` or `name`; `alias` an import's; `depth` 1 for the start's own
  neighbours.
- `ImpactItem` (impact): `{"symbol": SymbolLine, "callers":
  [NeighborItem], "inChanged", "more", "deleted"}`; `inChanged` and `more`
  are omitted at 0, `deleted` when false. A `deleted` item's `symbol` is
  the base's: its `location` is its path (the old one of a renamed file)
  and lines on the default branch.
- `symbol` of the `symbol` route: `{"layer", "id", "kind", "name",
  "qualName", "signature", "doc", "path", "start", "end", "exported",
  "parent"}` with 1-based lines; without `doc` in `include` its `doc` is
  cut to the first line.

**Routes.**

- `search`: `query` 1 to 1,024 bytes of text (no control characters; 400
  "query must be 1 to 1024 bytes of text"); `kinds`, `langs` and `paths`
  at most 32 values each, every value 1 to 1,024 bytes of text; `paths` are
  prefixes (`a/b` matches `a/b` and `a/b/…`).
- `symbol`: exactly one of `id` and `qualName` (400 "symbol needs an id or a
  qualName"), each at most 1,024 bytes; `include` values among `body`,
  `doc`, `children` (default all three). The body is the symbol's lines
  read from the blob of the visible file that holds it (redacted as
  collected); a file without content gives no `body` and `bodyNote` ("the
  file's content was not collected", "the file's content is not stored",
  "the symbol's lines are outside the stored file"). An unknown or hidden
  symbol is 404 "symbol not found".
- `neighbors`: `relation` `callers` (incoming `CALLS`), `callees`
  (outgoing `CALLS`), `references` (incoming `REFERENCES`),
  `implementations` (incoming `IMPLEMENTS` and `EXTENDS`), each from the
  symbol `id`; `imports` (outgoing `IMPORTS`) from the file `path`;
  `importers` (incoming `IMPORTS`) to the `package` as the import forms
  name it. `depth` 0 to 3 (0 is 1; imports and importers are one hop);
  `limit` default 50, at most 500. A bad relation or depth, a missing start
  or a bad path is 400; an unknown start 404 "start node not found".
- `outline`: exactly one of `path` (a clean, relative path) and `package`
  (at most 1,024 bytes); the files of the view with that path or package,
  and their symbol trees flattened in order. Unknown is 404 "path or
  package not found".
- `context`: `task` 1 to 1,024 bytes of text. `budget` (or `max_tokens`) is
  the token budget, default 6,000. The first page holds the hits and one hop
  of `callers` and `callees` of each (5 per hit and relation, an edge
  between two hits once), each list in at most a third of the budget, then
  the bodies of the hits, best first, while they fit. `next` continues the
  bodies; a continuation always returns at least one body (clipped when it
  alone is over the budget) and no hits or neighbours.
- `impact`: the symbols a branch's changed lines touch and who depends on
  them from outside the change, in one call. `files` at most 100 (400 "at
  most 100 files"), each a clean, relative `path` with at most 50 `ranges`
  (400 "at most 50 ranges in <path>"); a range is `[start, end]` of the
  file's new content, 1-based and inclusive, with `1 <= start <= end` (else
  400); a path named twice is merged, and the cap of 50 ranges holds for
  the merged path. `oldPath` (optional) is a renamed file's path at the
  base: a clean, relative path (else 400), ignored when equal to `path`; a
  path named twice may not carry two different ones (400). `relations` among `callers`,
  `references` and `implementations` (default all three; any other, such as
  `callees`, is 400). For each file not `deleted` the route reads its
  outline in the view and keeps the symbols whose own lines (their span
  less their children's) meet a range: a range inside a method is the
  method, not its type; inside a closure, the closure. A path with no file
  in the view (Markdown, an unsupported language, not indexed yet; every
  path while the graph holds no layer) is listed in `unindexed`; a
  `deleted` file changes no symbol and is never listed (its outline in the
  view is still read, for what an index behind the deletion holds of it).
  For each changed symbol the
  incoming edges of the relations are read at depth 1 (at most 500 per
  relation). A caller whose file is one of `files` (`deleted` ones and
  `oldPath`s included) counts in `inChanged` and is not listed; the others
  are listed by path and line, up to `limit` (default 50, at most 500), and
  `more` counts the rest.

  Deleted symbols: over a view above the base (a `ref` or a `session_id`;
  never over the base view, which has lost nothing), each file of `files`
  whose state in the view is known (`deleted`, or a file the view holds and
  parsed; not an `unindexed` one or one with a parse error) is read a
  second time, in the base view, at its `oldPath` (else its `path`; a path
  once). A base symbol whose kind and qualified name are in no file of
  `files` as the view holds it is a deletion candidate, an item with
  `"deleted": true` (ids are not compared: a symbol kept by a renamed file
  is not deleted). Its incoming edges are read in the base view; a caller
  in one of `files` counts in `inChanged`, and the others are listed only
  when the view still holds the caller at that path (the same symbol id in
  the view's outline of the caller's file), since those are the ones left
  calling something that is gone. The base is the default branch as
  pushed, which may be ahead of the branch's merge base: a symbol the
  default branch added since is reported too, and the client drops it (the
  `impact` context source keeps a deleted item only when its name is on a
  removed line of its file in its diff against the merge base).

  Items are ordered exported symbols first, then by their
  callers outside the change (listed plus `more`), most first, then changed
  before deleted, in the order of `files` and lines. The caps count changed
  and deleted symbols together: at most 200 symbols are read, exported
  first (changed before deleted among equals), and no further symbol is
  read once 20,000 rows were read in the request, a row being an edge read
  (in the view, or in the base view for a deleted symbol) or a caller file
  checked in the view for a deleted symbol; past either cap the answer is
  `truncated` without a cursor for the symbols left out. A request thus
  reads at most two outlines per file of `files` (200 over the 100 files)
  besides its rows.

**Token caps.** `max_tokens` (default 2,000; `context` 6,000; at least 200)
bounds the result, estimated as the JSON's length over four as the session
tools do (section 6.1). A list that does not fit is cut, `"truncated":
true`, and `"next"` is a cursor: the same body with `"cursor": next`
continues after the last item. A `symbol` body continues at the next line
of the symbol (its `body.location` says which lines it holds); a single line
over the budget is clipped (`…[N characters clipped]`). A cursor is bound to
its route (another route's, or a malformed one, is 400 `invalid`).

**Errors.**

| Condition | Status | Kind |
|---|---|---|
| Body, view, filter, cursor or start invalid (a `ref` git refuses, a `session_id` not 1 to 128 of `[A-Za-z0-9._-]`); `impact` over its caps, a bad range or relation | 400 | `invalid` |
| Unknown or another account's session; unknown symbol, start node, path or package | 404 | `not_found` |
| The graph cannot be reached (`codegraph.ErrUnavailable`) | 503 | `unavailable`, "the code graph is unavailable; search the files directly", `Retry-After: 30` |
| Any other graph or store failure | 503 | `unavailable`, "the code graph failed: …", `Retry-After: 30` |

### 7.15 Events

The open event protocol (CloudEvents 1.0; plan 0023). Every type below is
`cloud.clued.<topic>.<name>`, has a JSON Schema in
`mind-palace/events/schemas/v1/` and a message in `docs/events/asyncapi.yaml`,
and is published only after the write it reports succeeded. Shared types are
routed by namespace and project (no account); owner-private ones carry the
owner's account and reach only that account.

The contract is machine-readable: the AsyncAPI 3 document
[`docs/events/asyncapi.yaml`](docs/events/asyncapi.yaml) (the `/ws` channel,
`subscribe` and `receiveEvent`, one message per type), the JSON Schemas under
[`mind-palace/events/schemas/v1/`](mind-palace/events/schemas/v1/) (one per
type, plus `envelope.json`), and the routes below that serve both. `mind-palace
events conformance` (section 9) checks a server against it, and `mind-palace
events tail` is the smallest client. Within v1 changes are additive only (new
types, new optional fields); a removal or a rename is a v2 with a new
subprotocol name.

**Envelope.** Every event is a CloudEvents 1.0 event in structured JSON mode,
one JSON object (`envelope.json`):

| Attribute | Value |
|---|---|
| `specversion` | `"1.0"` |
| `id` | `<epoch>-<seq>` for a hub event, `<epoch>-c<n>` for a `stream.*` control event; unique per event |
| `source` | `/projects/<slug>` for a project's event, `/accounts/self` for an account event with no project (the account id is never on the wire) |
| `type` | `cloud.clued.<topic>.<name>` (the catalogue below) |
| `subject` | the entity the event is about (the catalogue's Subject column); left out when there is none |
| `time` | when the change happened, UTC with milliseconds (`2026-12-17T15:43:04.120Z`) |
| `datacontenttype` | `"application/json"` |
| `dataschema` | `https://clued.cloud/schemas/events/v1/<short type>.json` (the short type is the type without `cloud.clued.`); the schema's `$id`. Whether that URL resolves is not promised; every server serves the same schema at `GET /api/v1/events/schemas/v1/<short type>.json` |
| `data` | the payload, a JSON object for every type |
| `cluedseq` | the hub's sequence number: one counter per server process; `0` only on control events. It strictly increases within each subscription, and on an SSE stream and an MCP `watch` call (one subscription each); on a WebSocket carrying several subscriptions it may not (see *Resume and control events*) |
| `cluedepoch` | the hub's epoch: a random id chosen when the process starts; a resume position is `(cluedepoch, cluedseq)` |
| `cluedtopic` | the topic (the segment after `cloud.clued.`) |
| `cluedproject` | the project slug; left out when the event has none. A shared event (one scoped by a namespace, such as a plan or story) is labelled with the slug the receiving stream knows that namespace by: the request's project when the namespace is the stream's own, otherwise a project of the account-scope subscription that resolved to it; `source` follows. A server whose namespaces each serve one slug (`server run`, Clued Cloud) never relabels |
| `cluedsession` | the session id, on every session-derived event; left out otherwise |
| `cluedpayload` | `full` (the whole record, already redacted), `preview` (ids, a bounded excerpt and `fetch`) or `notice` (ids and `fetch` only), so a client never guesses whether `data` is complete |

A `full` event whose encoded `data` exceeds 16 KiB is sent as `preview` when
its producer has one, else as `notice` (`{subject, fetch}`). `fetch` names how
to read the rest: `{"rest": "<METHOD> <route>", "mcp": {"tool", "args"}}`.
A `preview` or `notice` event's `data` validates against its schema's
`$defs.preview` or `$defs.notice`.

**Catalogue.** One row per registered type (`events.Types()`;
`events/catalog_doc_test.go` fails when this table and the code disagree).
The high-volume topics `hook` and `transcript` are delivered only to a
subscription that names them; `topics: ["*"]` is every other topic. The
per-topic blocks further down give each type's `data` and when it is
published.

<!-- events-catalogue:begin -->
| Type | Topic | Subject | Payload | Schema |
|---|---|---|---|---|
| `code.committed` | `code` | worktree id | full; notice over 16 KiB | [schema](mind-palace/events/schemas/v1/code.committed.json) |
| `code.ref_removed` | `code` | worktree id | full; notice over 16 KiB | [schema](mind-palace/events/schemas/v1/code.ref_removed.json) |
| `code.worktree_removed` | `code` | worktree id | full; notice over 16 KiB | [schema](mind-palace/events/schemas/v1/code.worktree_removed.json) |
| `code.worktree_updated` | `code` | worktree id | full; notice over 16 KiB | [schema](mind-palace/events/schemas/v1/code.worktree_updated.json) |
| `context.changed` | `context` | session id, else the `cwd` | full; preview over 16 KiB | [schema](mind-palace/events/schemas/v1/context.changed.json) |
| `github.activity` | `github` | worktree id | full; preview over 16 KiB | [schema](mind-palace/events/schemas/v1/github.activity.json) |
| `github.import_completed` | `github` | worktree id | full | [schema](mind-palace/events/schemas/v1/github.import_completed.json) |
| `github.import_queued` | `github` | none | full | [schema](mind-palace/events/schemas/v1/github.import_queued.json) |
| `github.installation_changed` | `github` | none | full | [schema](mind-palace/events/schemas/v1/github.installation_changed.json) |
| `github.sync_completed` | `github` | worktree id | full | [schema](mind-palace/events/schemas/v1/github.sync_completed.json) |
| `github.sync_failed` | `github` | worktree id | full | [schema](mind-palace/events/schemas/v1/github.sync_failed.json) |
| `github.sync_started` | `github` | worktree id | full | [schema](mind-palace/events/schemas/v1/github.sync_started.json) |
| `graph.checked` | `graph` | none | full | [schema](mind-palace/events/schemas/v1/graph.checked.json) |
| `graph.index_completed` | `graph` | none | full | [schema](mind-palace/events/schemas/v1/graph.index_completed.json) |
| `graph.index_failed` | `graph` | none | full | [schema](mind-palace/events/schemas/v1/graph.index_failed.json) |
| `graph.index_progress` | `graph` | none | full | [schema](mind-palace/events/schemas/v1/graph.index_progress.json) |
| `graph.index_started` | `graph` | none | full | [schema](mind-palace/events/schemas/v1/graph.index_started.json) |
| `graph.rebuilt` | `graph` | none | full | [schema](mind-palace/events/schemas/v1/graph.rebuilt.json) |
| `hook.config_change` | `hook` (high volume) | session id | full; preview over 16 KiB | [schema](mind-palace/events/schemas/v1/hook.config_change.json) |
| `hook.cwd_changed` | `hook` (high volume) | session id | full; preview over 16 KiB | [schema](mind-palace/events/schemas/v1/hook.cwd_changed.json) |
| `hook.elicitation` | `hook` (high volume) | session id | full; preview over 16 KiB | [schema](mind-palace/events/schemas/v1/hook.elicitation.json) |
| `hook.elicitation_result` | `hook` (high volume) | session id | full; preview over 16 KiB | [schema](mind-palace/events/schemas/v1/hook.elicitation_result.json) |
| `hook.file_changed` | `hook` (high volume) | session id | full; preview over 16 KiB | [schema](mind-palace/events/schemas/v1/hook.file_changed.json) |
| `hook.instructions_loaded` | `hook` (high volume) | session id | full; preview over 16 KiB | [schema](mind-palace/events/schemas/v1/hook.instructions_loaded.json) |
| `hook.notification` | `hook` (high volume) | session id | full; preview over 16 KiB | [schema](mind-palace/events/schemas/v1/hook.notification.json) |
| `hook.other` | `hook` (high volume) | session id | full; preview over 16 KiB | [schema](mind-palace/events/schemas/v1/hook.other.json) |
| `hook.permission_denied` | `hook` (high volume) | session id | full; preview over 16 KiB | [schema](mind-palace/events/schemas/v1/hook.permission_denied.json) |
| `hook.permission_request` | `hook` (high volume) | session id | full; preview over 16 KiB | [schema](mind-palace/events/schemas/v1/hook.permission_request.json) |
| `hook.post_compact` | `hook` (high volume) | session id | full; preview over 16 KiB | [schema](mind-palace/events/schemas/v1/hook.post_compact.json) |
| `hook.post_tool_batch` | `hook` (high volume) | session id | full; preview over 16 KiB | [schema](mind-palace/events/schemas/v1/hook.post_tool_batch.json) |
| `hook.post_tool_use` | `hook` (high volume) | session id | full; preview over 16 KiB | [schema](mind-palace/events/schemas/v1/hook.post_tool_use.json) |
| `hook.post_tool_use_failure` | `hook` (high volume) | session id | full; preview over 16 KiB | [schema](mind-palace/events/schemas/v1/hook.post_tool_use_failure.json) |
| `hook.pre_compact` | `hook` (high volume) | session id | full; preview over 16 KiB | [schema](mind-palace/events/schemas/v1/hook.pre_compact.json) |
| `hook.pre_tool_use` | `hook` (high volume) | session id | full; preview over 16 KiB | [schema](mind-palace/events/schemas/v1/hook.pre_tool_use.json) |
| `hook.session_end` | `hook` (high volume) | session id | full; preview over 16 KiB | [schema](mind-palace/events/schemas/v1/hook.session_end.json) |
| `hook.session_start` | `hook` (high volume) | session id | full; preview over 16 KiB | [schema](mind-palace/events/schemas/v1/hook.session_start.json) |
| `hook.setup` | `hook` (high volume) | session id | full; preview over 16 KiB | [schema](mind-palace/events/schemas/v1/hook.setup.json) |
| `hook.stop` | `hook` (high volume) | session id | full; preview over 16 KiB | [schema](mind-palace/events/schemas/v1/hook.stop.json) |
| `hook.stop_failure` | `hook` (high volume) | session id | full; preview over 16 KiB | [schema](mind-palace/events/schemas/v1/hook.stop_failure.json) |
| `hook.subagent_start` | `hook` (high volume) | session id | full; preview over 16 KiB | [schema](mind-palace/events/schemas/v1/hook.subagent_start.json) |
| `hook.subagent_stop` | `hook` (high volume) | session id | full; preview over 16 KiB | [schema](mind-palace/events/schemas/v1/hook.subagent_stop.json) |
| `hook.task_completed` | `hook` (high volume) | session id | full; preview over 16 KiB | [schema](mind-palace/events/schemas/v1/hook.task_completed.json) |
| `hook.task_created` | `hook` (high volume) | session id | full; preview over 16 KiB | [schema](mind-palace/events/schemas/v1/hook.task_created.json) |
| `hook.teammate_idle` | `hook` (high volume) | session id | full; preview over 16 KiB | [schema](mind-palace/events/schemas/v1/hook.teammate_idle.json) |
| `hook.user_prompt_expansion` | `hook` (high volume) | session id | full; preview over 16 KiB | [schema](mind-palace/events/schemas/v1/hook.user_prompt_expansion.json) |
| `hook.user_prompt_submit` | `hook` (high volume) | session id | full; preview over 16 KiB | [schema](mind-palace/events/schemas/v1/hook.user_prompt_submit.json) |
| `hook.worktree_create` | `hook` (high volume) | session id | full; preview over 16 KiB | [schema](mind-palace/events/schemas/v1/hook.worktree_create.json) |
| `hook.worktree_remove` | `hook` (high volume) | session id | full; preview over 16 KiB | [schema](mind-palace/events/schemas/v1/hook.worktree_remove.json) |
| `limits.sampled` | `limits` | session id | full | [schema](mind-palace/events/schemas/v1/limits.sampled.json) |
| `memory.forgotten` | `memory` | none (account scope) | full | [schema](mind-palace/events/schemas/v1/memory.forgotten.json) |
| `memory.saved` | `memory` | session id when the record has one, else none | full; preview over 16 KiB | [schema](mind-palace/events/schemas/v1/memory.saved.json) |
| `plan.created` | `plan` | document id | full: `{operation, document}`; preview `{operation, frontMatter, path, fetch}` over 16 KiB, `fetch` naming `GET /api/v1/plans/<id>` and `plan_get` with `{document}` | [schema](mind-palace/events/schemas/v1/plan.created.json) |
| `plan.deleted` | `plan` | document id | notice: `{operation}` | [schema](mind-palace/events/schemas/v1/plan.deleted.json) |
| `plan.updated` | `plan` | document id | full: `{operation, document}`; preview `{operation, frontMatter, path, fetch}` over 16 KiB, `fetch` naming `GET /api/v1/plans/<id>` and `plan_get` with `{document}` | [schema](mind-palace/events/schemas/v1/plan.updated.json) |
| `session.deleted` | `session` | session id | full | [schema](mind-palace/events/schemas/v1/session.deleted.json) |
| `session.model_changed` | `session` | session id | full | [schema](mind-palace/events/schemas/v1/session.model_changed.json) |
| `session.started` | `session` | session id | full | [schema](mind-palace/events/schemas/v1/session.started.json) |
| `session.state_changed` | `session` | session id | full | [schema](mind-palace/events/schemas/v1/session.state_changed.json) |
| `session.updated` | `session` | session id | full | [schema](mind-palace/events/schemas/v1/session.updated.json) |
| `story.created` | `story` | document id | full: `{operation, document}`; preview `{operation, frontMatter, path, fetch}` over 16 KiB, `fetch` naming `GET /api/v1/stories/<id>` and `story_get` with `{document}` | [schema](mind-palace/events/schemas/v1/story.created.json) |
| `story.deleted` | `story` | document id | notice: `{operation}` | [schema](mind-palace/events/schemas/v1/story.deleted.json) |
| `story.updated` | `story` | document id | full: `{operation, document}`; preview `{operation, frontMatter, path, fetch}` over 16 KiB, `fetch` naming `GET /api/v1/stories/<id>` and `story_get` with `{document}` | [schema](mind-palace/events/schemas/v1/story.updated.json) |
| `stream.gap` | `stream` | the subscription id, none for a gap of the whole stream | full (control: `cluedseq` 0, id `<epoch>-c<n>`) | [schema](mind-palace/events/schemas/v1/stream.gap.json) |
| `stream.resumed` | `stream` | the subscription id | full (control: `cluedseq` 0, id `<epoch>-c<n>`) | [schema](mind-palace/events/schemas/v1/stream.resumed.json) |
| `stream.revoked` | `stream` | the project slug | full (control: `cluedseq` 0, id `<epoch>-c<n>`) | [schema](mind-palace/events/schemas/v1/stream.revoked.json) |
| `template.deleted` | `template` | template id | notice: `{operation}` | [schema](mind-palace/events/schemas/v1/template.deleted.json) |
| `template.updated` | `template` | template id | notice: `{operation}` | [schema](mind-palace/events/schemas/v1/template.updated.json) |
| `transcript.blob_stored` | `transcript` (high volume) | session id | full | [schema](mind-palace/events/schemas/v1/transcript.blob_stored.json) |
| `transcript.lines_appended` | `transcript` (high volume) | session id | full; preview over 16 KiB | [schema](mind-palace/events/schemas/v1/transcript.lines_appended.json) |
| `transcript.subagent_lines_appended` | `transcript` (high volume) | session id | full | [schema](mind-palace/events/schemas/v1/transcript.subagent_lines_appended.json) |
| `usage.recorded` | `usage` | session id | full | [schema](mind-palace/events/schemas/v1/usage.recorded.json) |
<!-- events-catalogue:end -->

**`agent_event` in every `hook.*` event.** A stored hook event carries
`agent_event`, the agent-neutral projection of what the agent reported
(schema `mind-palace/events/schemas/v1/agent-event.json`, copied into each
`hook.*.json` by `go generate ./events/`; `additionalProperties: false` at
each level). It is filled when the event is inserted, by the store decorator
`agenthook/agentstore` (the outermost layer of `capturing`, outside redaction),
from the agent named by `clued_agent` (`claude-code` when absent); clued's own
records (`StateChanged`, `MemorySaved`, …) get agent `clued`, kind `other`.
Fields: `v` (1), `agent`, `kind` (`session.start`, `tool.pre`, `tool.post`,
`agent.stop`, `permission.request`, …, `other`), `native` (the agent's event
name), `session` (`id`, `turn_id`, `cwd`, `model`, `permission_mode`,
`source`), `subagent` (`id`, `type`), `tool` (`call_id`, `name`, `kind`,
`mcp` `{server, tool}`, `command`, `files` `[{path, op, from}]`,
`files_incomplete`). It holds no prompt, tool input or output, notification
text, transcript path or raw payload; `tool.command` (a shell call) is its
one content-bearing value, so metadata-only capture (`captureContent:
false`) removes it like `tool_input`, and redaction masks secrets in it.
OpenTelemetry GenAI names: `session.id` = `gen_ai.conversation.id`,
`subagent.id` = `gen_ai.agent.id`, `tool.name` = `gen_ai.tool.name`,
`tool.call_id` = `gen_ai.tool.call.id`, `session.model` =
`gen_ai.request.model`.

**Who sees what.** Every event carries a route when it is published: an
account (empty for shared events), a namespace (the store key,
`CluedOptions.Namespace`/`NamespaceCtx`), a project slug and a session. A hub
of the clued server refuses an event with neither account nor namespace
(counted as `refused`); only `mind-palace serve`'s hub is single-tenant. A
connection's viewer is the token's account, the request's project and that
project's key.

| Scope | Delivers |
|---|---|
| `project` (the default) | the account's own events of the connection's project, and shared events whose namespace is the connection's key (an event with no namespace: whose project is the connection's slug) |
| `account` | the account's own events of every project (narrowed to `projects` when given), and the shared events of the projects named in `projects` only. Each named project is checked like a request to it when the subscription is made and again every 60 s; one the caller lost is dropped with `stream.revoked {project}`. A ticketed connection's account scope is its ticket's project alone |

Plan, story, template, `code` of a GitHub-backed worktree, `graph` and
`github` events are shared (routed by namespace); session-derived events
(`session`, `hook`, `transcript`, `context`, `memory`, `limits`, `usage`) and
`code` of a client worktree are the account's own.

**The token's projects.** An event of a project store (one routed with a
namespace: plan, story, template, `code` of a GitHub-backed worktree,
`graph`, `github`) reaches a stream only for a project the token may see
(its `projects`; every project for `*`), in both scopes and whether the
account's own or shared; session-derived events are the account's own and
are not narrowed by it. Every topic stream of the clued server (WebSocket,
SSE and the MCP `watch` tool's topic mode, bearer or ticketed) looks at its
token again every 60 s, by the token's identity (the token file: present,
not revoked, not expired): a token that is gone ends the stream (the
WebSocket closes with code 1013, the SSE response ends, `watch` returns
what it has), and a token that lost projects takes them from the stream
with one `stream.revoked {project}` each, after which none of their events
is delivered. A token that gained projects widens no open subscription;
subscribe again. The legacy streams (the SSE stream of 7.5 without topic
parameters, the WebSocket's legacy `subscribe` of 7.6, `watch` without
`topics` and the session's GET stream of 7.7) read one project only, so
they have no `stream.revoked`:
a token that is gone or lost that project ends them on the same 60 s
recheck. A server whose token source cannot look a token up again
(a host's own `auth.Source`) keeps the principal the stream opened with.

**Topics by mode.** Which process publishes which topic:

| Process | Topics published |
|---|---|
| `mind-palace server run` (clued server; Clued Cloud adds `github` and its own hub wiring) | `session`, `hook`, `transcript`, `context`, `memory`, `limits`, `usage` (from the session routes), `plan`, `story`, `template` (from the store routes and the service API), `code` (with `--code-store`), `graph` (with `--graph`), `stream` (control); `github` only where a host sets `ghsync.Options.Events` |
| `mind-palace session daemon` (local mode) | the session-derived topics: `session`, `hook`, `transcript`, `context`, `memory`, `limits`, `usage`, plus `stream`; section 4.1 lists its routes |
| `mind-palace serve` (local mode) | `plan`, `story`, `template` and `stream`, from a single-tenant hub fed by the palace's bus |
| `mind-palace mcp` (stdio) | `plan`, `story`, `template` through the `watch` tool's topic mode |

Local mode has no `code`, `graph` or `github` events: those need the clued
server (or Clued Cloud). A local client wanting everything opens the daemon's
`/ws` for session events and `serve`'s `/ws` for plans and stories; the two
hubs have different epochs, so each keeps its own resume position.

**Resume and control events.** A subscription may carry `since`, the
`(epoch, seq)` of the last event the client saw (`{"epoch", "seq"}` or
`"<epoch>:<seq>"` on the WebSocket and MCP, `<epoch>:<seq>` in `?since=` and
`Last-Event-ID` on SSE). When the epoch is the hub's and the ring still holds
every event after `seq`, the matching events after it are replayed, then
live ones follow with no gap and no duplicate, and `stream.resumed {from,
to}` says what the replay covered. Otherwise the stream sends `stream.gap`
and continues live from now; the client re-reads state over REST or MCP.
Control events are not hub events: `cluedseq` 0, id `<epoch>-c<n>`, no SSE
`id:` line, and they never move a resume position.

On a WebSocket, each subscription added with `since` replays after the
replay of the one added before it has finished, while live events of the
earlier subscriptions keep flowing; so with several subscriptions on one
socket (several resumed together, or one resumed beside a live one) a
frame may carry a lower `cluedseq` than one before it. A client that keeps
a single position for the socket must not take the highest `cluedseq` seen:
it resumes every subscription from the lowest position not yet confirmed by
each subscription's `stream.resumed` (or `stream.gap`), or keeps one
position per subscription, matching each frame against the subscriptions'
selectors (a frame matching several is sent once and advances each). SSE
and MCP `watch` carry one subscription and never reorder.

| Type | `data` | Sent when |
|---|---|---|
| `stream.gap` | `reason`, `epoch` (the hub's current epoch) and `first_seq`, `last_seq` (`overflow`) or `oldest_seq` (the others) | `overflow`: the stream's queue (256 events) was full and those events were dropped for it; `too_old`: `since` is older than the ring; `restart`: `since` is from another epoch (the server restarted); `invalid`: `since` is ahead of the hub or negative |
| `stream.resumed` | `from`, `to` | a resume replayed the events after `from` up to `to` |
| `stream.revoked` | `project` | an account-scope subscription lost a project of `projects`, or the stream's token lost a project the stream held (both rechecked every 60 s) |

A stream whose reader falls too far behind is closed by the hub: the
WebSocket ends with close code 1013 and the SSE response ends; reconnect and
resume.

**Limits.** The hub keeps the last 10 000 events and at most 32 MiB of them
for resume (`server run --events-ring`, `--events-ring-bytes`), each stream
queues at most 256 events (`--events-queue`), a WebSocket carries at most 32
topic subscriptions and a subscription names at most 32 projects. One
account holds at most 64 open event streams (WebSocket connections with a
topic subscription, SSE responses and MCP `watch` calls together); past it a
WebSocket subscribe and a `watch` call answer `rate_limited`, and
`GET /api/v1/events` answers `429` `rate_limited`. A ticket lives 5 minutes;
a principal holds at most 20, an account 100 and the server 10 000.
`GET /health` reports the hub's counters as `"events": {"published",
"delivered", "dropped", "replayed", "refused", "ring_events", "ring_bytes",
"streams"}` (`delivered` includes replayed events; control events are not
counted) only when the hub is single-tenant (`mind-palace serve`, which
always reports them) or the operator turns it on (`server run
--events-health-stats`, `CLUED_SERVER_EVENTS_HEALTH_STATS`;
`CluedOptions.HealthEventStats`). The clued server leaves them out by
default: `/health` needs no token, and on a shared server the counters sum
every account's traffic.

**Catalogue and schema routes** (every server; no authentication, read-only,
`Access-Control-Allow-Origin: *` without credentials, so a page on any origin
reads them).

| Route | Answer |
|---|---|
| `GET /api/v1/events/types` | `200 {"ok": true, "result": [{"type", "topic", "high_volume", "dataschema"}, …]}`, one entry per catalogue row, sorted by type |
| `GET /api/v1/events/schemas/v1/<short type>.json` | the type's embedded JSON Schema as is, `Content-Type: application/schema+json`; `envelope.json` is the envelope's. The name is looked up in the catalogue (never used as a path); anything else is 404 `not_found` |

**WebSocket topic mode** (`/ws`).

| Item | Detail |
|---|---|
| Subprotocol | `clued.events.v1`; the `/ws` upgrade echoes it when the client offers it, and works without it |
| `subscribe` with `params.topics` (non-empty) | topic mode: `topics` (names, or `"*"` for every topic except the high-volume `hook` and `transcript`), `types` (exact or one trailing `*`), `subjects`, `scope` (`project`, the default, or `account`), `projects` (account scope only: slugs, refused with `BadRequest` in project scope; a project the server will not show the caller fails the subscribe with `forbidden`), `since` (`{"epoch", "seq"}` or `"<epoch>:<seq>"`: replay what the hub's ring still holds, then `stream.resumed`, or `stream.gap` when it cannot). Without `topics`, the legacy subscribe of section 7.6 is unchanged, and any other of these parameters is ignored (SSE refuses them with 400 `no topics` instead) |
| Reply result | `{"subscription": "s1", "epoch", "seq", "topics", "scope"}`; `epoch` and `seq` are the position the stream is complete through |
| `unsubscribe` with `params.subscription` | removes that subscription: `{"subscription", "removed": true}`; an unknown id answers `NotFound`; without `subscription` the legacy unsubscribe applies |
| Events | each event is one text frame holding the CloudEvent itself (it has `specversion`, no `event`); legacy frames and CloudEvents may share a socket |
| Errors | `ok: false` with `BadRequest` (unknown topic, scope or type, `projects` without scope `account`, bad `since`, more than 32 topic subscriptions on one connection, topic mode not enabled), `Conflict` (too many resumes pending on the stream), `forbidden` (a project or viewer refused), `StorageError` |
| Delivery | replies are never dropped: when the client reads slowly the server stops reading its requests; events come from the hub stream, which reports what it drops as `stream.gap`. A stream the hub closes (a reader too far behind) ends the connection with close code 1013 (try again later); reconnect and resume with `since` |
| Account scope | the shared projects of `projects` are rechecked every 60 s; one the caller lost (or whose namespace changed) is revoked with `stream.revoked {project}`; a project is checked on every round while any subscription holds it, and one the resolver fails to answer for 3 consecutive rounds is revoked too. At most 32 projects per subscribe |
| Token recheck | every topic stream, in either scope, looks at its token again every 60 s (see *The token's projects*): a token gone ends the connection with close code 1013, a narrowed one revokes the projects it lost |
| Viewer (clued server) | account: the token's `account_id`; project: the socket's project; namespace: that project's key (`NamespaceCtx`). Account scope without `projects` delivers the account's own events of every project; each slug of `projects` is checked like a request to it (slug, the token's `projects`, `NamespaceCtx`), and one that fails refuses the whole subscribe |

**SSE topic mode** (`GET /api/v1/events`; the clued server, and `mind-palace serve`, whose hub is single-tenant).

| Item | Detail |
|---|---|
| Selecting topic mode | any of the query parameters `topics`, `types`, `subjects`, `scope`, `projects`, `since` (before a palace is resolved). Without them the legacy stream of section 7.5 is unchanged, frame for frame; with any of them but no `topics` the answer is 400 `BadRequest` (`no topics`), where the WebSocket and MCP `watch` fall back to their legacy mode; a server without a hub answers topic mode 400 `BadRequest` |
| `topics`, `types`, `subjects`, `projects` | comma-separated lists (a parameter may also repeat): the same values as the WebSocket's `subscribe` params (`topics` required; `"*"` excludes `hook` and `transcript`; `types` exact or one trailing `*`; at most 32 `projects`) |
| `scope` | `project` (the default) or `account`, as on the WebSocket, with the same confinement of a ticketed request to its ticket's project |
| `since` | `<epoch>:<seq>`: replay what the hub's ring still holds after it, then `stream.resumed`, or `stream.gap` when it cannot. The `Last-Event-ID` request header, which an `EventSource` sends on reconnect, takes the same form and wins over `since` |
| Response | `200`, `Content-Type: text/event-stream`, `Cache-Control: no-cache`, `X-Accel-Buffering: no`; a comment line `: keepalive` every 25 s while idle |
| `ready` | the first frame: `event: ready` and `data: {"epoch", "seq", "topics", "scope"}` (`epoch` and `seq`: the position the stream is complete through; `scope` defaulted), no `id:` |
| Events | each hub event is `event: <type>`, `id: <epoch>:<seq>` (its `cluedepoch` and `cluedseq`) and `data: <CloudEvent JSON>` on one line. Control events (`stream.gap`, `stream.resumed`, `stream.revoked`) are sent with no `id:` line, so `Last-Event-ID` always names the last real event |
| Errors | before the stream starts, in the envelope: 400 `BadRequest` (unknown topic, scope or type, no `topics`, more than 32 `projects` or `projects` without scope `account`, a malformed `since` or `Last-Event-ID`, topic mode not enabled), 403 `forbidden` (the viewer, or a project of `projects`, refused), 500 `StorageError` (the resolver failed). A ticketed request answers `Access-Control-Allow-Origin: *`, failures included |
| End of stream | the client going away closes the hub stream; a stream the hub closes (a reader too far behind) ends the response, and the `EventSource` reconnects with `Last-Event-ID` |
| Account scope | the shared projects of `projects` are rechecked every 60 s, as on the WebSocket; one the caller lost is revoked with `stream.revoked {project}` |

**Tickets and cross-origin access** (browsers: a `WebSocket` or `EventSource` cannot set `Authorization`).

| Item | Detail |
|---|---|
| `POST /api/v1/events/ticket` | bearer-authenticated; the project from `X-Clued-Project` or `?project=`, checked like a request to it without opening its store (400 `invalid`, 403 `forbidden`, or `NamespaceCtx`'s own error); answers `200 {"ok": true, "result": {"ticket", "expires_at", "project"}}` with `Cache-Control: no-store`; 429 `rate_limited` when the principal already holds 20 live tickets, its account 100 (all its tokens together) or the server 10 000 |
| Ticket | 32 random bytes in unpadded base64url, held in memory only and never logged; valid 5 minutes for the principal and the project it was minted for, or until the minting token expires when that comes first, and reusable within them (several sockets, `EventSource` reconnects); after expiry mint a new one and resume with `since`. Each use rechecks the minting token by its identity (the token file: still present, not revoked, not expired, still allowed the project), so a revoked or narrowed token stops its tickets at once; a stream already open follows the token at its next 60 s recheck, as a bearer stream does (a revoked token ends it, a narrowed one revokes the projects it lost) |
| Confinement | a ticketed connection is for its project only: on `/ws` it carries events alone (`ping`, `subscribe`, `unsubscribe`, legacy or topic mode); every service operation, read or write, answers `ok: false` with `forbidden` and the socket stays open. An account-scope subscription is confined to the ticket's project: `projects` naming any other project fails with `forbidden`, and without `projects` it is that project alone (the account's own events of it and its shared events) |
| `GET /ws?ticket=…`, `GET /api/v1/events?ticket=…` | the ticket stands in for the bearer header; the ticket's project applies, whatever `X-Clued-Project` or `?project=` the request sends; an unknown or expired ticket is 401 `unauthorized` ("unknown or expired ticket"). A `ticket` parameter on any other route or method is no credential (401 without a bearer) |
| CORS | `POST /api/v1/events/ticket`, its `OPTIONS` preflight (204, `Access-Control-Allow-Methods: POST, OPTIONS`, `Access-Control-Allow-Headers: Authorization, X-Clued-Project, Content-Type`, `Access-Control-Max-Age: 600`) and a ticketed `GET /api/v1/events` answer `Access-Control-Allow-Origin: *`, failures included; never `Access-Control-Allow-Credentials` |
| WebSocket origin | a ticketed `/ws` upgrade is accepted from any `Origin`; without a ticket the same-host rule of section 7.6 applies, and a foreign `Origin` is 403 |

**`code` and `github` topics** (the clued server's `code.Store` decorator,
`code/codeevents`, applied to every store `CluedOptions.Code` opens, with
`cluedproject` the request's project slug). A GitHub-backed worktree (a
`gh_` id and source `github`, which only the GitHub sync writes) is shared
with the project whoever it is stamped with (the sync stamps the claiming
account); any other worktree is private to its owner whatever its id (a
`gh_` worktree without source `github` included); an ownerless worktree
that is not GitHub-backed publishes nothing. A commit to a `gh_` worktree
is routed by the stored worktree, not by the change's owner.

| Type | When | `data` | Visible to |
|---|---|---|---|
| `code.committed` | `Commit` | `worktree`, `ref`, `seq`, `session_id`, `upserts`, `deletes`, `full`, `paths` (repository-relative, at most 100), `truncated` | the worktree's owner; a GitHub-backed worktree's commit (`gh_` id and source `github`, whatever its owner) is shared with the project and carries counts only (no `paths`, no `session_id`) |
| `code.worktree_updated` | `PutWorktree` | `worktree`, `source`, `default_branch`, `refs` | the owner (shared for a GitHub-backed worktree) |
| `code.worktree_removed` | `RemoveWorktree` | `worktree` | the owner (shared for a GitHub-backed worktree) |
| `code.ref_removed` | `RemoveRef` | `worktree`, `ref` | the owner (shared for a GitHub-backed worktree) |
| `github.activity` | one per entry of `AppendEvents` | `kind` (the entry's kind) and the entry's allow-listed fields: `delivery`, `worktree`, `repo`, `ref`, `commit`, `before`, `commits`, `forced`, `actor`, `pr`, `base_ref`, `base_commit`, `merged`, `merge_commit`, `name`, `status`, `conclusion`, `url`, `doc_kind`, `doc_id`, `path`, `action`, `problems` (empty ones left out) | the project (shared) |

**`github` topic, sync and installation events** (`ghsync.Service`; set
`ghsync.Options.Events` and `Route`, the host's mapping of a claimed target
and project slug to the shared route; nil either publishes nothing, and `New`
wraps every store `Options.Code` opens with `code/codeevents` so the commits
and `github.activity` above come from the same stores). Plan and story events
of a docs sync come from the palace bus, not from here. All are shared (no
account) and published after the work they report.

| Type | Data | Published |
|---|---|---|
| `github.sync_started` | `repo`, `worktree`, `ref`, `run` (`code`, `docs` or `import`) | a push, a created branch or a pull request's head imported (`code`), a docs sync (`docs`), an import or reconcile job (`import`; a reconcile reports `code`), once the repository's config is read |
| `github.sync_completed` | as `sync_started`, plus `report`: `code` `{changed, full}`, `docs` `{created, updated, conflicts, archived, problems}`; none for `import` | the run succeeded |
| `github.sync_failed` | as `sync_started`, plus `error`: `github_unavailable`, `rate_limited`, `not_found`, `conflict` or `internal`; never the error text, which stays in the log | the run failed (each retry of a job publishes again) |
| `github.import_queued` | `installation`, `repository` | an installation created, unsuspended or given new permissions, or repositories added, queued an import; one per repository the host has a claim for |
| `github.import_completed` | `repo`, `worktree` | an `import` run succeeded |
| `github.installation_changed` | `installation`, `action`, `repository` | an installation or installation_repositories delivery named the repository; one per claimed repository (an unclaimed one publishes nothing) |

**`graph` topic** (the code graph indexer, `codeindex.Service`; set
`codeindex.Options.Events` and `Route`, which `server run --graph` does with
the server's hub). A run whose lease finds no change publishes nothing.

| Type | Data | Published |
|---|---|---|
| `graph.index_started` | `layer` (`*`), `pending` (changes past the cursor, at most 10 000) | a consumer run took the lease and has work |
| `graph.index_progress` | `layer`, `applied` (changes consumed this run), `pending` (left) | after a batch wrote the layer; at most once per second per project and layer |
| `graph.index_completed` | `layer` (`*`), `cursor`, `files` (files written), `duration_ms` | the run succeeded |
| `graph.index_failed` | `layer` (`*`), `error` (a code: `graph_unavailable`, `store_unavailable`, `parse_failed`, `lease_lost` or `internal`; never the error text, which stays in the server log), `retry_in_ms` (the run loop's back-off, 0 for a `Sync`) | the run failed; a lease held elsewhere or a shutdown does not count |
| `graph.rebuilt` | `project`, `seq`, `changes`, `layers`, `files` (the rebuild result) | `Rebuild` finished |
| `graph.checked` | `ok` (false), `mismatched_layers`, `repaired` | a check found a mismatch, or repaired one; a clean or behind check publishes nothing |

**`session` topic** (the `session.Store` decorator `session/sessionevents`, wired
by `capturing` inside the redaction decorator, so the events carry redacted
values; `server run` passes it the server's hub, the daemon its own hub, and
every other command in local mode a forwarder to the daemon's `POST /publish`,
"Local writers" below; in remote mode the other commands pass none).
Session events are routed by account (`Route.Account` from the write's account
argument or the record's `account_id`; a write without one publishes nothing)
and carry `cluedproject` when the session's project is known. Events are
published only after the inner write succeeded; the project comes from a bounded
cache filled by `UpsertSession` and `SetGitInfoIfMissing`, and an event of a
session whose project is unknown waits (at most 64 per session, 16 MiB
across sessions, past which the session's events go out at once with no
project) for one background `GetSession` or a later upsert, then goes out with
no project after 2 s. A session whose project stayed unknown is remembered for
60 s: its events go out at once, with no project and no lookup, until an upsert
names its project or `SetGitInfoIfMissing` fills its origin. Closing the store
publishes what is still waiting (with the cached project, else none) before
the pending transcript batches. The idempotent writes made under
`session.WithReplay` (what `session backfill` writes, the history replayed:
upserts of sessions, lines, subagent lines and blobs, hook event, memory,
limits and OpenTelemetry inserts, meta writes) publish nothing; deletes
(`DeleteSessions`, `DeleteMemory`) and `SessionStateChanged` publish whatever
the mark says. Over the session transport the mark travels as
`X-Clued-Replay: 1` (section 7.3).

| Type | Data | Published |
|---|---|---|
| `session.started` | `state` (the first live state), `at` | the first `SessionStateChanged` of a session (its `from` is empty), before its `session.state_changed` |
| `session.state_changed` | `from`, `to`, `reason`, `at` | a `SessionStateChanged` hook event (a real change only) |
| `session.model_changed` | `from`, `to`, `at` | a `ModelChanged` hook event |
| `session.updated` | `fields` (the fields `SetSessionMeta` set) | `SetSessionMeta` with at least one field |
| `session.deleted` | none (`{}`); the session is in `subject` and `cluedsession` | `DeleteSessions`, one per forgotten session |

**`hook` topic** (high volume: delivered only when a subscription names `hook`,
`topics: ["*"]` excludes it; the same `session.Store` decorator as the `session`
topic). Every `InsertHookEvent` of a real hook event (not the synthetic
`SessionStateChanged`, `ModelChanged`, `LimitsSampled`, `MemorySaved` and
`ContextCollected`) publishes after the inner write succeeded, routed by account,
with the session in `subject` and `cluedsession`. The full `data` is the stored
hook record without `account_id`; when its encoding exceeds 16 KiB the event is a
`preview` with `hook_event_name`, `tool_name`, `tool_use_id`, `created_at`,
`agent_event` (`{"kind": <neutral kind>, "tool": {"name": <tool name>}}`, as the
agent's adapter decodes the record; `tool` only for an event with a tool; absent
for a record no adapter decodes),
`excerpt` (the first 512 characters of the JSON of `tool_input`, or of `prompt`)
and `fetch` (`{"mcp": {"tool": "get_activities", "args": {"session_id": ...}}}`).

| Type | Data | Published |
|---|---|---|
| `hook.config_change` | the hook record | a `ConfigChange` hook event |
| `hook.cwd_changed` | the hook record | a `CwdChanged` hook event |
| `hook.elicitation` | the hook record | a `Elicitation` hook event |
| `hook.elicitation_result` | the hook record | a `ElicitationResult` hook event |
| `hook.file_changed` | the hook record | a `FileChanged` hook event |
| `hook.instructions_loaded` | the hook record | a `InstructionsLoaded` hook event |
| `hook.notification` | the hook record | a `Notification` hook event |
| `hook.permission_denied` | the hook record | a `PermissionDenied` hook event |
| `hook.permission_request` | the hook record | a `PermissionRequest` hook event |
| `hook.post_compact` | the hook record | a `PostCompact` hook event |
| `hook.post_tool_batch` | the hook record | a `PostToolBatch` hook event |
| `hook.post_tool_use` | the hook record | a `PostToolUse` hook event |
| `hook.post_tool_use_failure` | the hook record | a `PostToolUseFailure` hook event |
| `hook.pre_compact` | the hook record | a `PreCompact` hook event |
| `hook.pre_tool_use` | the hook record | a `PreToolUse` hook event |
| `hook.session_end` | the hook record | a `SessionEnd` hook event |
| `hook.session_start` | the hook record | a `SessionStart` hook event |
| `hook.setup` | the hook record | a `Setup` hook event |
| `hook.stop` | the hook record | a `Stop` hook event |
| `hook.stop_failure` | the hook record | a `StopFailure` hook event |
| `hook.subagent_start` | the hook record | a `SubagentStart` hook event |
| `hook.subagent_stop` | the hook record | a `SubagentStop` hook event |
| `hook.task_completed` | the hook record | a `TaskCompleted` hook event |
| `hook.task_created` | the hook record | a `TaskCreated` hook event |
| `hook.teammate_idle` | the hook record | a `TeammateIdle` hook event |
| `hook.user_prompt_expansion` | the hook record | a `UserPromptExpansion` hook event |
| `hook.user_prompt_submit` | the hook record | a `UserPromptSubmit` hook event |
| `hook.worktree_create` | the hook record | a `WorktreeCreate` hook event |
| `hook.worktree_remove` | the hook record | a `WorktreeRemove` hook event |
| `hook.other` | the hook record (`hook_event_name` names it) | a hook event not registered in `hooks/hooks.json` |

**`memory`, `limits` and `usage` topics** (the same `session.Store` decorator,
`session/sessionevents/derived.go`; none is high-volume). Delivery is at least
once: a `MemorySaved` the store drops by hash, and a WAL replay, publish again.

| Type | Data | Published |
|---|---|---|
| `memory.saved` | `kind`, `hash`, `id`, the scope fields the record carries (`day`, `month`, `session_id`) and `text`; over 16 KiB a preview with `excerpt` (the first 1 KiB, cut on a rune boundary) instead of `text`, and `fetch` `{mcp:{tool:"search_memory"}}` | a `MemorySaved` event (any kind: entry, session-summary, day, recent, archive, note, handoff, pinned, checkpoint, digest); routed to the record's session when it has one, else to the account. The text is what the inner store received, so redaction outside the decorator has already run |
| `memory.forgotten` | `count` (at least 1) | `DeleteMemory` that deleted records; account scope, no session |
| `limits.sampled` | the stored `LimitsSampled` record without `account_id` (`session_id`, `cwd`, `sampled_at`, `model`, `context_window`, `rate_limits`, `cost`, ...) | a `LimitsSampled` hook event |
| `usage.recorded` | `session_id`, `received` (the session's events in the batch), `stored_in_batch` (what the store reported for the whole batch; it does not say which events were new, so there are no sums); read the totals with `get_session_context` (the `fetch` hint `{mcp:{tool:"get_session_context", args:{session_id}}}` is carried only if the event were cut to a notice) | `InsertOtelEvents` that stored at least one event: one notice per distinct (account, session) of the batch, routed by each event's own account; events with no account are skipped |

**`context` topic** (the `ContextCollected` hook event, handled by
`session/sessionevents` in the same decorator; owner-private, routed by account;
a snapshot without an account publishes nothing). The decorator keeps the last
snapshot of each session (or of each `cwd` when there is no session) as section
name to SHA-256, per account, in an LRU of 1 024 entries, and publishes only
after the inner write succeeded. The subject is the session id, else the `cwd`.

| Type | Data | Published |
|---|---|---|
| `context.changed` | `session_id` (when known), `cwd`, `initial` (no earlier snapshot was held), `changed` and `removed` (section names), `sections` (name to `{body, truncated}` for the changed ones only; a body is cut at 4 KiB on a rune boundary). Over 16 KiB the preview keeps `session_id`, `cwd`, `initial`, `changed` and `removed` without the bodies, with `fetch` naming `get_session_context` (`{session_id}`), or `prime_context` (`{cwd}`) when there is no session | a `ContextCollected` event whose sections differ from the last snapshot, or the first one; an identical snapshot publishes nothing |

**`transcript` topic** (high volume: delivered only when a subscription names
`transcript`, `topics: ["*"]` excludes it; the same `session.Store` decorator,
`session/sessionevents/transcript.go`). Events are published after the inner write
succeeded, from the values the inner store received (already redacted), routed by
the account of the record; a record with no account publishes nothing. Delivery is at
least once: re-sent lines publish again. The daemon's tailer writes one line per call,
so lines are coalesced per (account, session): a batch goes out when 250 ms passed
since its first line, at 50 lines, when another call's lines would exceed the 8 KiB
excerpt budget, when 4 096 sessions have a pending batch (the oldest goes first), or
when the store is closed.

| Type | Data | Published |
|---|---|---|
| `transcript.lines_appended` | `session_id`, `from_seq`, `to_seq`, `count`, `lines` (`[{seq, type, excerpt}]`, the excerpt is the first 512 characters of the line's text, of a Codex line that of its messages, thoughts, calls and results, without the base64 of a picture; lines are listed until 8 KiB of excerpts, then `truncated` is `true` and the rest are counted only) and `truncated`; over 16 KiB a preview without `lines`; `fetch` `{rest:"POST /api/v1/session/transcript-lines/query", mcp:{tool:"get_lines", args:{session_id, from_seq, to_seq}}}` | `UpsertTranscriptLines`, coalesced as above |
| `transcript.subagent_lines_appended` | `session_id`, `subagent_id`, `seq` | `UpsertSubagentLine` |
| `transcript.blob_stored` | `session_id`, `path` (`<blob_type>/<name>`) | `UpsertBlob` |

**MCP `watch` topic mode.** The `watch` tool (section 5) takes the selector of
a WebSocket subscribe, `topics`, `types`, `subjects`, `scope`
(`project` default, or `account`) and `projects` (at most 32), and `since`:
the string `<epoch>:<seq>` or the object `{"epoch", "seq"}` that `next`
returns. Only `topics` selects topic mode: without it the other selector
arguments are ignored and the call is the legacy `watch`. A call with
`topics` opens a stream for its viewer, resumes it from
`since` (from now when absent), collects events until `timeoutSeconds`
(default 30, max 600) and closes the stream; after the first event it waits
100 ms more for the ones that arrived with it, and it returns at most 500.
The result (inside the usual `{"ok": true, "result": ...}` envelope):

```json
{"events": [ /* CloudEvents, oldest first */ ], "next": {"epoch": "…", "seq": 42}, "timedOut": false}
```

`next` is the position after the last event delivered, to pass as `since` to
the next call; events beyond the 500 stay in the ring for it, so successive
calls lose nothing and repeat nothing. Control events do not move `next`:
`stream.gap` (reason `restart`, `too_old` or `invalid` for a `since` the ring
cannot serve; the selector then continues live from now, and `next` is that
position) and `stream.revoked` are returned in `events`; `stream.resumed` is
not. `timedOut` is true when `events` is empty. The viewer is the principal
of the request and its `X-Clued-Project` header (the project the endpoint
serves), checked as for the WebSocket; account scope follows the same access
rules. Errors are tool errors: `BadRequest` for a bad selector, `since`,
more than 32 projects or `projects` without scope `account`, or when the server has no event hub; `forbidden` for a
refused viewer or project; `StorageError` otherwise. `mind-palace mcp` (stdio)
serves topic mode for the `plan`, `story` and `template` topics of its palace.

**Daemon event socket (local mode).** `mind-palace session daemon` publishes
what it captures (the session-derived topics: `session`, `hook`, `transcript`,
`memory`, `limits`, `usage`, `context`) to an in-process hub and serves it on
its own HTTP listeners: its Unix socket (only the user can open it; what
the daemon's own clients use) and its TCP port (editors and browsers).
Plans and stories in local mode come from
`mind-palace serve`, which has its own `/ws`.

| Item | Detail |
|---|---|
| Routes | `GET /ws` (topic mode as above; subprotocol `clued.events.v1`), `GET /api/v1/events` (SSE topic mode as above), `POST /api/v1/events/ticket`. `POST /event` is unchanged and keeps refusing every `Origin` |
| Loopback | on TCP every event route answers `403` `forbidden` unless the connection's remote address parses as a loopback IP (`127.0.0.0/8`, `::1`, or an IPv4-mapped loopback), since `--addr` may bind elsewhere; a ticket does not change that |
| Token file | `<config dir>/events.token` (next to `config.json`): 32 random bytes in hex, created by the daemon when missing or empty (mode `0600`, through a temporary file), tightened to `0600` when its mode is wider; a path that is not a regular file stops the daemon. It is read on every check, so replacing it ends the old token and every ticket minted with it. Never logged |
| Publish token file | `<config dir>/events.publish.token`: a second token, made ready by the daemon with the same rules (32 random bytes in hex, `0600` through a temporary file and a rename, a path that is not a regular file stops the daemon, a wider mode tightened). It is the bearer of `POST /publish` only, so the local writers that forward events never hold the stream token. Never logged |
| Bearer | `Authorization: Bearer <token>`, compared in constant time; missing, malformed or wrong answers `401` `unauthorized` with `WWW-Authenticate: Bearer` |
| `POST /api/v1/events/ticket` | the bearer is required and a request with any `Origin` (a preflight included) answers `403`, so tickets are minted by non-browser code (an editor's extension host, a CLI) and handed to the page. The project (`X-Clued-Project` or `?project=`) is required and must be a valid slug (`400` `invalid`). Result `{ticket, expires_at, project}`, `Cache-Control: no-store`; 5 minutes, reusable, `429` `rate_limited` past 20 live tickets; other methods `405` |
| `GET /ws`, `GET /api/v1/events` | with `?ticket=`: a live ticket serves the request from any `Origin`, event-only (service operations refused) and confined to the ticket's project (`ticket` and `project` are removed, the project header set to the ticket's); an unknown or expired one answers `401` (`/api/v1/events` with `Access-Control-Allow-Origin: *`, never with credentials). Without a ticket a request carrying `Origin` answers `403`, and the bearer is required. Other methods `405` |
| Viewer | account: the daemon's account; project: `X-Clued-Project` or `?project=` (a ticket's own), empty when none is named, `forbidden` when it is not a valid slug; no namespace. Project scope with no project sees the events of sessions without one; account scope sees every event of the daemon (narrowed by `projects`); nothing is shared, so `projects` never needs access checks and no `stream.revoked` is sent |
| `/ws` without a palace | service operations and the legacy `subscribe` answer `ok: false` with kind `unavailable`; `ping`, the legacy `unsubscribe` and topic mode work |
| Shutdown | open event streams are ended when the daemon stops |
| Local writers | the commands that write to MongoDB themselves in local mode (the stdio session MCP tools such as `remember`, `forget_memory` and `forget_session`, and the `session` commands; not the daemon, not `server run`) publish through `events.HTTPPublisher`: `Publish` enqueues (256 events; a full queue drops and counts) and never blocks, one goroutine posts `{"events": [CloudEvent…]}` bodies of at most 1 MiB to `/publish` over the daemon's Unix socket (`socketPath`; `http://127.0.0.1:<port>/publish` on Windows only; 2 s per post; each post checks that the socket is the user's and not a symlink, and a missing socket fails the post: the daemon is down) with `Authorization: Bearer <token>` read from `events.publish.token` next to the config at each post (never `events.token`, which reads events), and the command flushes it on exit for at most 500 ms. Without a readable publish token the forwarder fails closed: it posts nothing and counts the events as failed, so it sends nothing until the daemon has created `events.publish.token`. Failures are counted, never logged or returned: with no daemon running, or no token file, nothing happens |
| `POST /publish` | on the daemon's socket, or on TCP from loopback clients on Windows only (elsewhere TCP answers `403` `forbidden`), any `Origin` refused with `403` (the rule of `/event`), and the publish-only token of `<config dir>/events.publish.token` as the bearer, compared in constant time (missing, malformed or wrong `401` `unauthorized`, the stream token `events.token` included; `503` while the token files are not ready), so another user of the host cannot inject events. The publish token is accepted on this route only: `/ws`, `/api/v1/events` and the ticket mint answer it `401`. The whole body is checked before anything is published: each event's `type` must be in the catalogue under a session-derived topic, `cluedpayload` one of `full`, `preview`, `notice`, `data` present and at most 16 KiB, `cluedproject` empty or a valid slug, `cluedsession` empty or one path element; otherwise `400` `BadRequest`. Past 1 MiB `413` `too_large`; other methods `405`. The daemon builds the route itself (account: its own, whatever the writer claimed; project from `cluedproject`; session from `cluedsession`), recomputes `source`, `cluedtopic` and `dataschema`, ignores the posted `id`, `cluedseq` and `cluedepoch` (its hub stamps its own), stores nothing and answers `{"published": n}`. Served only when the daemon has its hub |
| `events tail --daemon` | reads the token file and the daemon's `socketPath` from the clued config (`--session-config`), connects to `/ws` over the socket (each dial checks that it is a socket of the user's, not a symlink; `ws://127.0.0.1:<port>/ws` on Windows only), so the stream token never goes to the TCP port (topics `*` unless `--topics`, account scope unless `--scope`) and prints one CloudEvent per line; after a drop it reconnects with `since` set to the last event printed (section 9) |

### 7.16 Repository settings: `GET /api/v1/projects/{project}/client-settings` (Clued Cloud)

What Clued Cloud sets for one repository: configuration values, notes and
guidance, resolved for the token's account. `{project}` is the slug (section
7.2). The path, the answer's type, the allow-list and the check of a value are
in `mind-palace/session/reposettings`, one definition for the client and Clued
Cloud. No released version of Clued Cloud serves the route yet.
`mind-palace server run` does not serve it. A server
that does not know the route answers 404, as the table of statuses below says.
Section 8 says when a client asks.

The answer is the `result` of the envelope of section 1.1:

```json
{
  "project": "github.com__acme__shop",
  "workspace": "Acme",
  "workspace_id": "w1a2b3",
  "revision": "9f2c…",
  "settings": {
    "redactAtCapture": {"value": true, "from": "policy"},
    "codeSync": {"value": true, "from": "project"},
    "excludePaths": {"entries": [{"value": "fixtures/customers", "from": "workspace"}]}
  },
  "notes": [
    {"from": "workspace", "name": "Acme", "text": "…", "updated_at": "<RFC3339>"},
    {"from": "project", "name": "github.com/acme/shop", "text": "…", "updated_at": "<RFC3339>"}
  ],
  "guidance": [
    {"from": "workspace", "name": "Acme", "text": "…", "updated_at": "<RFC3339>", "updated_by": "Dana"}
  ]
}
```

| Field | Value |
|---|---|
| `workspace`, `workspace_id` | the workspace the project is bound to; absent for a personal project. The id is at most 128 visible ASCII characters, without a space |
| `revision` | a hash of everything else in the answer; 1 to 128 visible ASCII characters without a double quote |
| `settings` | always an object, `{}` when nothing is set, by the name of a configuration key (section 11.1). A key has `value` and `from`; a joined list (`redactPatterns`, `excludePaths`, `codeSyncExclude`) has `entries`, each with its own `value` and `from` |
| `notes`, `guidance` | lists of texts, the workspace's first; `[]` without any |
| `from` | the source: `project`, `workspace`, or `policy` for what an enforced policy of the user sets |

The keys that can be set are `redactAtCapture`, `redactPatterns`,
`excludePaths`, `captureContent`, `captureLinks`, `codeSync`,
`codeSyncMaxFileBytes`, `codeSyncExclude`, `ticketProjects`, `primeOnStart`,
`primeTemplate`, `peerGuard` and `memory.budgetTokens`. A client leaves out any
other key, and a value of the wrong type or from an unknown source, and takes
the rest. Of a joined list it keeps each entry that is valid alone. An entry of
`excludePaths` or `codeSyncExclude` that is longer than 4,096 bytes is not, and is left out. An
`excludePaths` entry of a workspace or a project is a folder of the repository,
relative to its top folder and written with slashes; one of a policy is an
absolute path or begins with `~`.

A request can carry `If-None-Match: "<revision>"`, the revision in double
quotes. While the answer still has that revision, the server answers 304
without a body. A client sends the revision it holds only when the same version
of the client and the same login stored it.

What a client does with each status is below. It clears the answer it holds only
on an answer in the server's envelope (section 1.1, with an `error` that has a
`kind`), a 401 or 403 of the exchange of an environment key (section 7.11)
included, since a proxy's page can have the same status. What it holds of another server
or login it never uses, and drops at the first fetch as the new one, whatever
that fetch brings; the rows below are about an answer of the same server and
login:

| Status | The client |
|---|---|
| 200 | keeps the answer in place of the one it had. One that is not the envelope above, has no `revision` as above, a `workspace_id` that is not as above or no `settings` object, or is over 1 MiB counts as a failure: nothing of it is applied, shown or stored |
| 304 | keeps the answer it has, as confirmed now when its revision is still the one the request sent |
| 401, 403 with the envelope, also of the exchange of an environment key | drops the answer it has |
| 404 with the envelope | drops the answer it has and asks again after an hour |
| 404 without the envelope: a server that does not know the route (`mind-palace server run` answers the plain text `404 page not found`), or something in between | keeps the answer it has, as not confirmed: nothing changes but the time of the check. Without one it asks again after an hour |
| any other, a 401 or 403 without the envelope, any other failure of the exchange of an environment key, or no answer in time | keeps the answer it has, as not confirmed |

## 8. The remote client

`remote.Client` (`remote/client.go`) is what every remote adapter uses:

- Sends `Authorization: Bearer <token>`, `User-Agent: clued/<version>`
  (`dev` for an unstamped build), `Accept: application/json` and
  `Content-Type: application/json` on bodies; ten seconds per call.
- Accepts `https://` always and `http://` only for `localhost`,
  `127.0.0.0/8` or `::1`, or when `serverInsecure` is set; anything else is
  refused before a connection is made ("remote: plain http:// server URL is
  only allowed for localhost or with serverInsecure"). `serverCaFile` adds
  a PEM certificate to the system pool. TLS 1.2 or newer.
- Decodes the envelope into typed errors: 401 `ErrUnauthorized`, 403
  `ErrForbidden`, 413 `ErrTooLarge` together with the `*Error` (its
  `Problems` name the lines of section 7.3), kind `not_found`/`NotFound`
  `ErrNotFound`, any other failure an `*Error{Status, Kind, Message,
  Problems}`. The session adapter maps these to `session.ErrNotFound` and
  `session.ErrTooLarge` or, when lines are named, `session.LinesTooLarge`;
  the store adapter to `store.ErrNotFound`. A 401 or 403 without an error that
  has a `kind`, a proxy's page, also matches `ErrForeign`.
- The storage plugin `clued` takes the options `url`, `token`, `project`,
  `caFile` and `insecure` (and `key` with `tokenCache` for an environment
  key, section 7.11); `clientcfg.Open` appends it as a secondary store
  in remote mode so no write misses the server.

**When the client asks for the settings of a repository** (section 7.16). The
hooks do (section 2.6), for the repository of the event, before their listeners
run:

- at each session start, in the run that the agent waits for;
- in the background run of any event, when there is no copy, or the copy is of
  another server or login, or the last request ended more than 10 minutes ago. While the
  copy has no answer since the server gave none (a 5xx, no answer in time), each such run asks
  again once a minute has passed (below). After a 401 or 403 the client waits the 10 minutes, and after a 404 that left the copy
  without an answer an hour.

The background run also asks for another repository before it sends something of it (a waiting
event, a line of a transcript or of a rollout file), when the server has given this login no
answer about that repository: there is no copy, or one of another server or login, or one
without an answer. After a 401 or 403 it asks again after 10 minutes, and after a 404 after an hour. It asks
once for a project in one process, and a request has the same 1.8 seconds. A checkout for which nothing
is asked (below) does not count: another one of the project still asks. Without an answer
the machine's own configuration applies, as in a hook of that repository. When the time of the
capture is over, the data waits. A copy that
cannot be read is not asked for again here, and what goes by it waits until a hook in that
repository has had an answer (below). One with an answer, however old, is used as it is.

Commands and MCP servers ask for the repository of their working directory (section 9, "The settings of the repository"):
in a detached process of its own when the copy is missing or the last request ended more than 10
minutes ago, and, before they store or send what sessions hold, in the process itself, by the rule of the paragraph above.

After a request that brought no answer (a 5xx, no answer in time, a broken connection) nothing on this machine asks for the
settings of that repository again for one minute: no hook, not the one of a session start either, no command and no tool.
Within the minute each goes on as if it had asked and got no answer in time (the table below). The time is in the copy
(`checked` with `failed`), and for a copy that cannot be read in `<config dir>/repositories/<slug>.failed`; another
login does not count it, and neither does a machine on which the copy was removed since. Where the folder `repositories` cannot be written nothing records
a request, answered or not: then each background hook in a repository without a present copy asks, and so does each command that stores or sends.

So on a linked machine these contact the server for a repository's settings, and tell it the name of the project (its slug):

- every command and MCP server, also one that only reads, through that detached process. The exceptions are in section 9;
- `session repo-settings` with `--refresh`, and with `--allow` or `--deny` when no copy says whose settings they are, also in a folder in no repository;
- every command and tool that stores or sends, when it has no answer for its repository;
- `session backfill`, which each session start runs, and `session import`: for each repository without an answer that a
  transcript, a rollout file or an imported session names;
- `session memory run`, which a hook starts at the end of a session and before a compaction, `session digest` and `memory edit`:
  for each repository without an answer that the sessions they go by name, and for that of a project whose text they store (section 9).

The requests go to the server that the machine is linked to, and to nobody else. In a repository without an origin and without a
`remote.project`, and in a folder in no repository, the slug is made from the folder's name, as it is in the store's routes (section 7.2).
The detached process and the memory run of a hook have the folder on their command line (`--cwd`), where other users of the machine can see it.

A request, with the exchange of an environment key before it (section 7.11), has
what is left of the first 1.8 of the 2 seconds before the listeners. Nothing is
asked:

- in local mode;
- with `CLUED_NO_CAPTURE=1`, a memory engine's own run. What its agent remembers goes by the settings of the run that
  started it (section 5). Anything else that is stored there goes by the copy on disk, and where that would need an answer that is not
  there nothing is stored: it cannot be asked now (the table below);
- for a folder that the machine's own `excludePaths` cover (section 11.1, without
  what Clued Cloud adds to them): the event's `cwd` or the top folder of its
  repository, by its name or by where its symlinks lead. The copy on disk still applies there.
  When it cannot be told, as the file system does not answer, nothing is asked now.

**When the data waits.** With a copy that has an answer for this server and login, the capture goes by that, however the request
ends. Without one, the end of the request decides, for the repository of the event and for another one:

| What happened | The data |
|---|---|
| Nothing is asked about this folder (the list above), or the project's slug is no file name | goes out under the machine's own configuration |
| It cannot be asked now: another process holds the lock of the copies for 500 ms, the time was used up before the request, no request can be sent with the configured server, or whether the machine's own `excludePaths` cover the folder cannot be told | waits for a later call |
| The server was asked and gave no answer in time, or one that is no answer (a 5xx, a page of something in between) | goes out under the machine's own configuration; `hook.log` and the prime report say so (section 2.6), unless the server refused the login, knew no such project or had no such route when it was asked before |
| The server answered, also with a 401, 403 or 404, and that could not be written, for whatever reason (another process held the lock of the copies, the folder `repositories` cannot be written), or may not be, since the number of the request was removed while the answer was on its way (`repositories.seq` by hand, or a `session logout --keep-config`) | goes out by that answer, as if it had been written: the same settings, folders and yes. It counts for this call alone, and `hook.log` says that it could not be kept. Of an answer that may not be written nothing else is written either: not its folders, and not what was told of it, which is told again |
| The request took longer than the call waits for it, for another repository than the event's | waits for a later call |
| The lock or the number of the fetch cannot be written beside the config file, so that no request is sent, for a lasting reason (section 2.6) | goes out under the strictest settings (below), until it can |
| The same for a reason that can pass, as a full disk | waits for a later call |
| git fails in the repository, so that nobody can be asked about it (section 2.6, "When git fails") | goes out under the strictest settings, until git works there |

In a checkout that needs a yes and has none (section 2.6, step 4), and so in a folder that is in no repository, nothing of an
answer would apply, and nothing waits for one. When the decisions about checkouts cannot be read it can have one.

A copy that is there and cannot be read may have had settings that protect. Only the server's own word (an answer, or a 401,
403 or 404 with the envelope) replaces it; after a request that brought none the file stays as it is, and the data of the repository
waits, its own hooks' too. Their background runs ask again, at most once a minute. Removing the file ends the wait too, and then the machine's own configuration applies until the server answers. The
data waits as well when the copy has an answer that counts only with a yes for the checkout, and the decisions cannot be read.

When the login changes during a call, all of the call waits, whatever copy is there: it was prepared for a login that the
machine does not have any more. The hook compares the login that the call began with after the request and with the
configuration that it built. The next call begins with the new login. When this is found while the data of another repository is
looked at, or that the excluded folders changed, what was sent before stays sent, and nothing more of the call goes
out: no waiting event, also none that names no folder, no line and no blob, no trace at a session's end and no code sync. The events, lines and blobs go out with the
next call, which begins with the changed list. Where `repositories-folders.json` can never be replaced (an immutable file, a bind mount, a folder whose sticky bit keeps another
user's file) the folders that it lacks are new in every call that comes to data of their repository from another one. Each such call sends its own event, tries once to write the file, and then stops in this way, so all waiting events, and all new lines of a
session that was in that repository, stay on this machine until the file can be replaced. The call after that writes it, and the next one sends them. The code sync runs again at the next event that starts one, and the trace only at another end of
the session (`session otel-export` sends it by hand).

**A file that cannot be read.** Three files beside the config file make data wait, and a command refuse, while they are there and cannot be read,
or are damaged. Nothing ends that but the file: the line in `hook.log`, the message of the command and the `problem` of `session repo-settings` name
it and say `remove the file to end this`, with what is lost:

| File | Removing it |
|---|---|
| `repositories/<slug>.json`, the copy of a repository's settings | the copy is fetched again |
| `repositories-folders.json`, the excluded folders | the folders are kept again at the next hook in each checkout; those of a checkout without one, and the retired ones, are not excluded until then |
| `repositories-allowed.json`, the decisions about checkouts | the decisions must be made again |

**The folder `repositories` can be such a thing too**: it is there, and this user cannot list it or read what is in it, as after a run as root or in a container that
mounts the config folder. Copies that mask or exclude can be in it, so the data of each repository without an answer in hand waits, unless it can be told that there is no copy for it, as does all that goes by the strictest settings, and a command
refuses. The command itself does not ask the server for that repository then; the detached process that a command starts when the copy of its repository is missing (section 9, "The settings of the repository") does, when it can: not while the number of the fetch or the lock is another user's too. The same three places name the folder, and no file in it:
`the folder repositories cannot be read (<why>); make the files repositories.lock and repositories.seq beside it this user's again and then the folder, or remove all three in that order and the copies are fetched
again`, and that either usually needs the rights of whoever made them. The folder alone is not enough: a fetch of the other user leaves the two files as well, and while they cannot be read and written this user's hooks cannot ask the server.
The two files come first, since the data waits only as long as the folder cannot be read: with the folder mended and a file not, a hook in between sends the data of a repository without a copy under the strictest settings known (a lasting reason, section 2.6).
A hook that gets an answer of the server goes by it all the same (the table above). After the three are repaired, the next call sends what waited.

**The strictest settings.** For data of which nothing will ever tell the repository (section
4.2.1 has the cases), or not before someone repairs something (section 2.6, "A lasting reason"), a hook takes the machine's own configuration with the excluded folders, and
on top of it the most care that any copy on this machine asks for: `redactAtCapture` is on when one sets
it, `captureContent` and `captureLinks` are off when one turns them off, and the `redactPatterns` of
all are joined. So it is with `codeSync` and `codeSyncExclude`, and `codeSyncMaxFileBytes` is the smallest of all when that is below the machine's own. Environment variables still win. It counts each copy for the present server and login
that has an answer, however old, and also without the yes of its checkout, and an answer that this call has and could not write. Without one the machine's
own configuration is left. When a copy, the folder `repositories` or the excluded folders cannot be read, the data waits. What a repository sets that this
machine could never fetch does not apply to such data. The policy of the account still does: it is in the
machine's own configuration (`session config-pull`), and the server applies it to what it takes.

The copy is `<config dir>/repositories/<slug>.json`, mode 0600. It holds the
answer, when it was given and the server's address with a hash of the credential,
never the credential itself. `fetch` is the number of the last request with the server's own word; `others_fetch` says that it was to
another login, and that this one has had none yet, so that the copy says nothing of the folders that it excludes.
It also holds what this machine told of the answer (section 2.6, the listener `cloud-settings`): `announced`, the values that loosen and that the user was told of,
each with its key, value, source and session, and with the event that told of it, its turn and when (`event`, `turn`, `at`); `guidance_shown`, a hash of the guidance that was shown last; and `asked_session`, the last session in which a
prompt asked about the checkout or named folders. A value of `announced` that a later answer no longer has is dropped, and an answer of another workspace or account drops all of them.

**Excluded folders.** A folder that Clued Cloud excludes in one repository is
excluded in every process of the machine, as an entry of its own `excludePaths` is:
a session that was in it stores nothing, whichever repository its later events are
in. That begins when a hook has run in that checkout with the copy there, since only then the folder is known by its path. `<config dir>/repositories-folders.json`, mode 0600, keeps these folders:

```json
[{"identity": {"server": "https://cloud.example", "credential": "<hash>"}, "root": "/src/shop", "slug": "github.com__acme__shop",
  "folders": ["/src/shop/fixtures/customers"], "retired": [{"folder": "/src/shop/old", "since": "<RFC3339>", "told": [{"event": "<hash>", "at": "<RFC3339>"}]}]}]
```

- There is one entry for each server and login, checkout (`root`, its top folder) and
  project (`slug`). A checkout can answer for more than one project, as with a
  `remote.project` of its own in a subfolder; none changes the entry of another.
- `folders` is every folder that the copy excludes there, also one that the machine's own
  `excludePaths` has: a workspace's or project's entry below `root`, a policy's as it is
  written. Left out when there is none. The file holds no note, no guidance and no other
  setting.
- A path that is no valid UTF-8 is `{"base64": "<its bytes>"}` in place of the text, in `root` and in both lists.
- `retired` is the folders that it excluded before and does not now, with the time; left
  out when there is none. They are excluded all the same: a session that was in one would
  else be sent, with its lines from there, and nobody was told. One that is excluded again
  goes back to `folders`. The listener `cloud-settings` lets one go with the message that names it, or without a word when something else
  excludes the folder all the same (section 2.6), and so does `session repo-settings --accept` with its output (section 9): the entry gets `told`, the events that said so, their turns and when (`event`, `turn`, `at`). It is then excluded only in the calls that go without what these told,
  and the next write after 10 minutes removes it. Another login ends it, as its entry then counts for nothing, and `session logout`, which removes the file.
- A hook writes the file, under the lock of the copies, when the copy for the repository of
  its event gives other folders than the entry has. A copy that the server cleared, one
  that excludes nothing and a checkout without the yes it needs give none, which retires
  those of the entry. A copy or a yes that cannot be read changes nothing, nor
  does a copy about which the server has said nothing yet. A checkout that is not there any
  more keeps its entries. Those of another server or login count for nothing, and a write drops them.
- In remote mode every hook, command and MCP server reads it beside the config file (of a relative `--config`, the one that the command's working directory gives), a hook
  again after it found its repository; one that goes on running reads it again when it has changed. `excludePaths` is then the machine's own entries in their order,
  followed by the folders of all entries, retired or not, sorted, without those that the machine's
  entries hold. The list, and the hash of it that the capture keeps with what it knows of a
  session (section 4.4), is therefore the same in every repository. A change of this list
  is a change of `excludePaths`.
- When it cannot be written, the hook still excludes the folders of its own checkout.
- When it is there and cannot be read, or any part of it is damaged, the excluded folders of other
  repositories are not known. Each process then goes on with the machine's own list, in a
  repository also with the folders of its own checkout, and writes one line to `hook.log` that names the
  file. A command or MCP tool that stores or sends what sessions hold refuses (section 9, "The settings of the repository"). A hook sends nothing of any session then, because it could be one that was in such a
  folder: its event goes into the write-ahead log, and what waits there and in the files of
  the sessions stays (section 2.6, "A call that cannot tell its repository"). Nothing writes over it, so this lasts until the file can be read again or is removed.
  Without the file there are no such folders.
- In local mode nothing reads it.

## 9. The command line

`mind-palace` (and the thin wrappers `plan` and `story`) prints the envelope
of section 1.1 on stdout and exits with the code of section 1.2; 0 on
success, 1 for an untyped failure. The hooks of section 2.6 are the
exception. Global flags: `--config` (default `$MIND_PALACE_CONFIG`, then
`mind-palace.config.yaml` or `.json` in the working directory), `--dir` /
`--plans-dir`, `--stories-dir`, `--format json|yaml|text` (`text` prints
content and templates raw) and `--compact` (single-line JSON).

Plans and stories (`mind-palace plan …`, `mind-palace story …`; `<doc>` is
an id or path):

```
create --input <file.json> [--template id]       get <doc>            list [--type --status --priority --plan --story --tag --milestone --assignee --archived]
update <doc> --content <body.md> [--expected-updated <updated>]
delete <doc> [--force]                           validate <doc>
schema                                           ops                                    template get|list|create|update|delete
set-title <doc> <title> [--rename]               set-purpose <doc> <purpose>            set-type <doc> <type>
set-status <doc> <status> [--force]              transitions <doc>                      set-priority <doc> <p>
set-effort <doc> <e>                             clear-effort <doc>                     set-tags <doc> [a,b]
add-tag | remove-tag <doc> <tag>                 set-milestone <doc> [m]                set-due-date <doc> [YYYY-MM-DD]
set-planned <doc> [--start] [--end]              set-order <doc> <n>                    set-assignee <doc> [provider:handle]
patch <doc> [--title …] [--json '{…}']           link | unlink <doc> <target> [relation]  link-plan | unlink-plan …              link-story | unlink-story …
plan-sections <doc> <plan> [sections]            add-spec | remove-spec <doc> <spec>    set-web <doc> <label> <url> | remove-web <doc> <label>
set-repo … | clear-repo <doc>                    add-file | remove-file <doc> <path>    progress <doc> | set-progress … | progress-story | progress-unstory
criteria <doc>                                   check <doc> <position> [state]         add-criterion <doc> <text> [--kind verify|manual] | remove-criterion <doc> <position>
set-checkbox <doc> <index> [state] [--text <expected>] [--count <n>]
log <doc> <entry>                                claim <doc> <provider:handle> [--force]   dependencies <doc>
ready [--limit n] [--milestone m] [--tag t] [--unassigned]                         remove-progress <doc> <section>
```

Plans only, for a review by other AI models:

```
plan review <plan> --reviewer name[:model] [--reviewer …] [--focus "…"] [--timeout 5m] [--repository] [--unconfined] (--dry-run | --expect <digest>)
plan review <plan> --results <digest>
plan reviewers
plan review-key set|remove openai|anthropic|gemini
```

They are commands only: no operation, MCP tool or route does the same. Which
reviewers, models, keys, limits, prices and masking patterns apply comes from
the plugin config (`planReview`, `redactPatterns` and `modelPrices`, section
11.1), never from `mind-palace.config.yaml`. The `plan` wrapper takes
`plan review` for the top-level `review`, which lists finished documents
whose status is still open; write `mind-palace plan review`.

`plan review` sends a design (type `dsgn` or `drft`; any other is
`BadRequest`) to the named reviewers at the same time, masked with the
built-in rules, the `<private>` spans and `redactPatterns`. Nothing is sent,
and the error is `BadRequest`, when a pattern is invalid or when the private
tags of the plan or of the focus, also those written with escapes (section
11.1), do not pair up (a span never closed, one inside another, a closing tag
alone, or a `<private>` that only an escaped tag closes); the message names the line. `--reviewer`
takes a name that `plan reviewers` lists (`codex`, `claude`, `antigravity`,
`openai`, `gemini`, `anthropic`), with an optional model that
wins over `planReview.models`. `--focus` says what to look at most.
`--timeout` is the time limit of each reviewer (default
`planReview.timeoutSeconds`; when that is not set, the reviewer's own: 15
minutes for `gemini`, 5 for the others). At the limit, and when the command is
interrupted, a reviewer of kind `cli` is killed with its process group and
every process below it, whatever group or session that is in: on Linux found
in `/proc`, on macOS with `ps`, on Windows with `taskkill /T`, which follows
only the parents. Not ended are a process outside the group whose parent has
ended (on Windows any whose parent has ended), one of another user, and those
outside the group when the processes can not be listed within a second. After
a reviewer that ends by itself only what is left in its group, and below that,
is ended, and on Windows nothing. `--expect` takes the `digest` of a dry run
with the same flags, and nothing is sent without it (`BadRequest`, exit 2).
When the plan, the text to send, a reviewer, its model, who gets the text, the
folder that `--repository` opens or `--unconfined` is not what that dry run
showed, nothing is sent, no reviewer is checked or
started, and the error is `Conflict` (exit 9). No option, config key or
variable turns this off. A reviewer of kind `cli` gets the masked text
alone: it starts in a new empty folder (mode 0700) that is removed when it has
ended. With `--repository` it starts in the repository and can read every file
there, unmasked. The flag is for one run: no config key and no variable does
the same, and for `antigravity` and an `api` reviewer it opens nothing. `repository` in the
result says which of the two it was, and so does the prompt. `--unconfined`
starts a reviewer that is `not_confined` (below) all the same, also for one
run and with no key or variable for it: Codex then runs with `--sandbox
read-only`, which stops writes and the network but no reads, and its review
has a `warning`, whatever its `status`. For a reviewer that is confined the
flag changes nothing. It prints:

```json
{"ok": true, "result": {"plan": "0043-abc", "updated": "<RFC 3339, of the plan that was sent>", "digest": "sha256:<64 hex digits>", "masked": ["<masking rule that fired>"], "repository": false, "unconfined": false,
 "reviews": [
  {"reviewer": "codex", "model": "…", "status": "ok", "duration_ms": 41200, "usage": {"input_tokens": 9000, "cache_read_input_tokens": 0, "cache_write_input_tokens": 0, "output_tokens": 1200}, "cost_usd": 0.02,
   "verdict": "ready|needs_changes|rethink", "summary": "…",
   "findings": [{"severity": "blocker|major|minor", "section": "…", "title": "…", "problem": "…", "evidence": "…", "suggestion": "…"}],
   "questions": ["…"]},
  {"reviewer": "openai", "model": "…", "status": "failed", "reason": "…", "duration_ms": 0}]}}
```

`digest` names what was sent and to whom. It is the SHA-256 of a list of
parts, each written as its length in bytes in decimal, a colon and the part.
The first part is the version, `clued plan review v4`, the second the plan's
id. Then comes one part for each different reviewer and model, sorted by their
bytes, which is itself such a list of eight parts: the reviewer's name; its
company; the provider that gets the text in place of the company, empty for
the company itself; the address variables that the CLI is given, again such a
list, of the name and the whole value of each one in the order below, empty
without any; the model
it is asked for; the absolute path, with links followed, of the folder that
`--repository` opens, empty without the flag; `true` or `false` for
`--unconfined`; and the masked prompt with the plan and the focus in it. The
model is the one named in
`--reviewer`, else the one of `planReview.models`, else the reviewer's
default, so a changed setting changes the digest; the order of the
`--reviewer` flags and one given twice do not. The digest covers neither
`--timeout` nor the content of the files that a `cli` reviewer reads. The
address variables are `OPENAI_BASE_URL` for `codex`, and for `claude` those of
the provider in use: `ANTHROPIC_BASE_URL` for Anthropic itself;
`ANTHROPIC_BEDROCK_BASE_URL`, `ANTHROPIC_BEDROCK_MANTLE_BASE_URL`,
`AWS_ENDPOINT_URL_BEDROCK_RUNTIME` and `AWS_ENDPOINT_URL` for Amazon Bedrock;
`ANTHROPIC_VERTEX_BASE_URL` for Google Cloud; `ANTHROPIC_FOUNDRY_BASE_URL` and
`ANTHROPIC_FOUNDRY_RESOURCE` for Microsoft Foundry. Other ways to send a CLI's
text elsewhere, such as its own settings files, a proxy or
`ANTHROPIC_UNIX_SOCKET`, are not bound, nor is the account or region of a
cloud. `claude` looks once
more as its review starts: when the provider is not the bound one, the review
is not started and is `failed`.

`reviews` is in the order asked for. `status` is `ok`; `failed` (also a
reviewer that is not ready, which is not contacted, a login or key that is
not accepted, a rate limit, and a plan too large for the model); `timeout`;
`refused` (by the model); or `invalid_answer` (twice not in the asked format;
`answer` holds the text). `warning` is there only when the reviewer could read
every file of the user's (`--unconfined`). Any status but `ok` has a `reason` and no `verdict`,
`summary`, `findings` or `questions`. What a reviewer wrote (`summary`, the
texts of `findings`, `questions`, `answer`) is masked before it is printed,
with the rules that masked the plan and against what the plan's private spans
hold: a reviewer that reads files can quote a secret or a private span. In these
texts and in `reason`, `<repository>` stands for the path of the folder that
`--repository` opened, where a reviewer wrote it out. `model` is left out when it is not
known, `usage` when no tokens were reported, and `cost_usd`, an estimate in US
dollars, when the model's price is not known. In `usage` the input, cache
read and cache write counters do not overlap, and the two cache counters are
left out when zero. The estimate uses `modelPrices` and the built-in price
table, never the price of a long prompt.

The exit code is 0 when at least one review is `ok`. When none is, the same
result is printed on stdout with `"ok": false`, an error of the kind
`NoReview` on stderr, and the exit code is 1. What stops the command before
anyone is contacted prints only the error: `BadRequest` (exit 2) for no
`--reviewer` (the message lists the ready ones), no `--expect`, an unknown reviewer, an
invalid masking pattern, a plugin config file that can not be read, or an
`--expect` that is no digest or stands beside `--dry-run`, `NotFound` (exit 4)
for an unknown plan, and `Conflict` (exit 9) for a send that is not the one of
`--expect`.

`--dry-run` contacts nobody and prints the exact text that a run with the same
flags would send, and what its `digest`, for `--expect`, binds: that text,
`recipients` (each different reviewer with its company and model, sorted),
`repository`, `repository_path` and `unconfined`. `repository_path` is the
folder that `--repository` opens, the root of the git repository or else the
working folder, as an absolute path with links followed; it is there only with
the flag, and only in a dry run. A recipient has a `provider` when somebody
else than its company gets the text (`Amazon Bedrock`, `Google Cloud`,
`Microsoft Foundry`, or another that Claude Code names), and a `gateway`, the
host of each address variable above that the CLI is given (several stand with
a comma between them), or the name of the Foundry resource. For `claude` the dry
run asks `claude --restricted auth status`, once or, with a cloud switched on,
twice, which contacts nobody; without an answer there is no `provider`. `bytes` is the size of `prompt`; `reviewers`
are the `--reviewer` values as typed. Without a `--reviewer` it prints the
text all the same, with empty `recipients` and no `digest`, because no send
could be confirmed with it:

```json
{"ok": true, "result": {"plan": "0043-abc", "updated": "…", "reviewers": ["codex", "openai:<model>"], "prompt": "…", "bytes": 21874, "masked": [], "digest": "sha256:<64 hex digits>",
 "recipients": [{"reviewer": "codex", "company": "OpenAI", "model": "…"}, {"reviewer": "openai", "company": "OpenAI", "model": "<model>"}], "repository": false, "unconfined": false}}
```

With `--repository`, and with a cloud and a gateway for `claude`, the last lines
are:

```json
 "recipients": [{"reviewer": "claude", "company": "Anthropic", "provider": "Amazon Bedrock", "gateway": "gateway.example.com", "model": "…"}], "repository": true, "repository_path": "/path/to/repository", "unconfined": false}}
```

Each review is kept as it finishes, masked, in
`<config dir>/plan-reviews/<the 64 hex digits of the digest>.json` (0600,
folder 0700; Windows does not enforce modes), so that a command that is ended
from outside loses none that was in. The key of a run is the digest of its dry
run, the one in `--expect`. The file holds what the result prints, the start
and each reviewer's time limit, never the prompt, the plan's text, the focus,
a key, or what only the dry run shows (`repository_path`, `provider`,
`gateway`):

```json
{"plan": "0043-abc", "updated": "…", "digest": "sha256:<64 hex digits>", "masked": [], "repository": false, "unconfined": false, "started": "<RFC 3339>",
 "reviewers": [{"reviewer": "gemini", "model": "…", "timeout_ms": 900000}, {"reviewer": "codex", "model": "…", "timeout_ms": 300000, "review": {"<an entry of `reviews`>": "…"}}]}
```

It is replaced as a whole, under the lock of `plan-reviews/.lock`. A new run
with the same digest starts it afresh. The command removes it once it has
printed its result; every run and every `--results` also removes the files of
the folder that are older than 24 hours. A file that can not be written stops
no review: the result then has a `warning` of its own, beside `reviews`.
On SIGINT, SIGTERM and SIGHUP (not when that is ignored, as under `nohup`)
the reviewers are ended, those without an answer are `failed` with the reason
`the review was cancelled`, the result is printed and the file stays. After
SIGKILL it has the reviews that were in.

`--results <digest>` prints what that file has. It is no send: it contacts
nobody, reads neither the plan nor the config file, and takes no other flag of
the command, so neither `--expect` nor `--reviewer`:

```json
{"ok": true, "result": {"plan": "0043-abc", "updated": "…", "digest": "sha256:<64 hex digits>", "masked": [], "repository": false, "unconfined": false, "reviews": ["<the entries that are in, as above>"],
 "ended": false, "unfinished": [{"reviewer": "gemini", "model": "…", "status": "running|stopped"}]}}
```

`unfinished` has the reviewers without a result: `running`, or `stopped` when
the time limit has passed by more than a minute, so that the run was ended and
none will come. `ended` is true when none is `running`; the file is then
removed after it was printed, so it can be read once. A reviewer of a command
that got SIGKILL is `running` until then. The exit code is 0 while the run goes
on, and otherwise that of the run: 0 with a review that is `ok`, else 1 with
`"ok": false` and `NoReview`. The errors are `BadRequest` (exit 2) for a value
that is no digest, which never becomes part of a path, or another flag beside
it, `NotFound` (exit 4) when nothing is kept under the digest or it is of
another plan, and `StorageError` (exit 10) when the file can not be read.

`plan reviewers` sends nothing of any plan and exits 0. It contacts nobody,
but for `antigravity` in one case (below):

```json
{"ok": true, "result": {"reviewers": [
  {"name": "codex", "company": "OpenAI", "kind": "cli", "state": "ready", "notice": "…", "timeout_seconds": 300, "preselected": false},
  {"name": "claude", "company": "Anthropic", "kind": "cli", "state": "not_installed", "reason": "…", "fix": "<command>", "timeout_seconds": 300, "preselected": false},
  {"name": "antigravity", "company": "Google", "kind": "cli", "state": "no_login", "reason": "…", "fix": "agy login", "timeout_seconds": 300, "preselected": false},
  {"name": "openai", "company": "OpenAI", "kind": "api", "state": "ready", "timeout_seconds": 300, "preselected": true, "key_source": "OPENAI_API_KEY"}],
 "unknown_preselected": ["<name in planReview.reviewers that no reviewer has>"]}}
```

`kind` is `cli` for a reviewer that runs on this machine, `api` for one that
is sent the text over the network. `codex` and `claude` can read the
repository with `--repository`; `antigravity` and every `api` reviewer see
only the text sent. A `cli` reviewer runs
without the variables of the environment that look like a secret by name or
by value. Without a stored login it keeps those that sign it in, and its
`notice` then names them, never a value: for `codex` `CODEX_API_KEY` and
`CODEX_ACCESS_TOKEN`; for `claude` `ANTHROPIC_API_KEY`,
`ANTHROPIC_AUTH_TOKEN` and `CLAUDE_CODE_OAUTH_TOKEN`. One of them makes it
`ready`; with a stored login they are removed. A cloud stays with or without
a stored login, as in Claude Code itself: with `CLAUDE_CODE_USE_BEDROCK`,
`CLAUDE_CODE_USE_MANTLE`, `CLAUDE_CODE_USE_VERTEX` or
`CLAUDE_CODE_USE_FOUNDRY` on, `claude` keeps that switch and the credentials
of that cloud, the text goes to that cloud and not to Anthropic itself, and
the `notice` says so, by the `apiProvider` that `claude --restricted auth
status` prints with the environment of the review. Claude Code's own settings
files count neither for the login nor for the cloud: a review runs with
`--restricted`, which leaves them unread. Every other variable that starts
with `CLAUDE_CODE_USE_`, and `ANTHROPIC_FEDERATION_RULE_ID` and
`ANTHROPIC_ORGANIZATION_ID`, are removed.
The
commands that Codex runs get only `HOME`, `PATH` and the like, and read
nothing outside the folder it starts in but the system folders and Codex's own
package. That is a permission profile, which `plan reviewers` and, before each
review, `plan review` try with `codex sandbox`, which asks no model: when a
file beside a temporary folder can be read, or none in it, Codex is
`not_confined`, is not started without `--unconfined`, and its review is
`failed`.
`antigravity` runs `agy` in an empty temporary folder with `--settings` that
deny every file, command, URL and MCP server and set `toolPermission` to
`strict`; an `agy` that does not know one of these settings ends before the
plan is sent. `plan reviewers` looks for its login with `agy models` and a proxy
that is not there, which takes up to 3 s and contacts nobody. Only when `agy`
then says that it is not signed in, which it also says of a login whose token
ran out after an hour, does it run `agy models` once more with the network:
that reaches Google and sends nothing of a plan. `plan review` runs `agy
models` with the network before it sends the plan, and removes the
conversation that `agy` saved.
`state` is `ready`,
`not_installed`, `no_key`, `no_login` or `not_confined`, whose `fix` is a text
and no command. `reason`, `fix`, `notice` (to tell the
user before the first use), `key_source` (the provider's variable or
`config.json`, for an `api` reviewer with a key) and `unknown_preselected` are
left out when empty. `codex`, `claude`, `antigravity` and `gemini` have a `notice`. `timeout_seconds` is the time limit of a review by it without `--timeout`. `preselected`: the name is in `planReview.reviewers`.

`plan review-key set` reads the key from the terminal without echo, or the
first line of stdin when that is no terminal, and stores it in the plugin
config file; a key given as an argument is `BadRequest`. `remove` deletes the
stored key; `removed` says whether there was one. Neither prints a key:

```json
{"ok": true, "result": {"provider": "openai", "stored": true}}
{"ok": true, "result": {"provider": "openai", "stored": false, "removed": true, "overridden_by": "OPENAI_API_KEY", "note": "…"}}
```

`stored` says whether the file now holds a key for the provider.
`overridden_by` and `note` are there when the provider's own variable is set,
which wins over a stored key. Bad arguments and an empty key exit 2, a config
file that can not be read or written 10.

Cross-kind: `sync --from <store> --to <store> [--on-conflict error|skip|overwrite|newer]` (aliases: `fail`, `abort`; `report`; `force`, `source`; `latest`),
`call <operation> [--kind plan|story] [--params '{…}'|file|-]`, `ops`,
`config`, `schema [--kind]`, `stores`, `serve [--addr] [--no-http] [--no-ws] [--no-mcp] [--allow-any-origin] [--mcp-tool-prefix] [--no-session-tools]` (the plan and story
service API, WebSocket and MCP over HTTP for one repository, without
authentication), `mcp [--mcp-tool-prefix] [--no-session-tools] [--tools core|full]`, `review`
(what the `status-review` listener reports), `context <probe>` and `context prime
[--no-store] [--no-docs] [--no-snapshot]` (the context collector; `prime`
posts the report to the daemon's socket as a `ContextCollected` event
unless told not to, when the daemon answers there; the CLUED section's
`daemon:` line and `context daemon-status` report the socket's health and the OTLP receiver's state,
whatever answers on the port).

The context templates (section 4.8 and
[docs/context-templates.md](docs/context-templates.md)). All four print plain
text or JSON, not the envelope, and take `--root`, `--config` and, except
`data`, `--limit n` (the first n lines, which can drop `render`'s
unavailable footer):

```
context render <template> [--var k=v]… [--session id] [--max-chars n] [--budget d] [--strict]
context templates
context refresh
context data
```

The built-in templates are `prime`, `git-brief`, `review-brief` (the
branch against its base: commits, files, stories and plans, the sessions
that edited it, its checks, the changed symbols with callers outside the
branch's files and its pull request), `verify` (each build or test
command's last run here and whether the code changed since), `work`,
`peers` (the other live agents of the repository's origin in the last 30
minutes and the files they edited; a peer whose agent is not Claude Code
shows it as `[codex]` after its session id), `budget` (the context fill, the
five-hour and seven-day limits and the costs) and `impact` (the symbols the
branch changed and their callers outside the changed files, through
`graph/impact`, section 7.14).
`render` prints the filled template and exits 0. A template that is unknown
or fails prints `[FALLBACK: template <name>: <reason>]`; without a template
name, `[FALLBACK: render]`. An unavailable source used by the template is
named in a last line `[context unavailable: <source> (<cause>), …]` unless the
template sets `handlesUnavailable`. With `--strict` either case exits 1,
after the text. A `--var` without `=` is `BadRequest`. Defaults: `--budget`
the template's, else `2s` (sources and template each get it); `--max-chars`
the template's `maxChars` (a repository template's held to at most 8000),
else 8000; `.Vars.session` is `--session`, else
`--var session=`, else `CLAUDE_SESSION_ID`. `templates` prints
`<name>\t<layer>\t<description>` or `…\tignored: <reason>` per file.
`refresh` collects every source again, ignoring cached values, caches what can
be cached and prints `refreshed`. `data` prints every
source as one JSON object keyed by field (`Env`, `Git`, …), uncut.

Sessions (`mind-palace session …`, `--config` names the clued config file):

```
daemon [--addr host:port]                 mcp [--mcp-tool-prefix p]              whoami
find [--project-path re] [--git-origin re] [--query re] [--title re] [--live-state s] [--hotness h] [--agent claude-code|codex] [--limit n]
search-commands <pattern> [--session id] [--git-origin re] [--include-rejected] [--limit n]
search-memory [pattern] [--kind k] [--project key] [--include-private] [--session id] [--git-origin re] [--project-path re] [--limit n]
memory run [--project p | --cwd d | --all] [--session id [--checkpoint]] [--engine extract|claude|hosted|off] [--model m] [--delay d] [--quiet]
memory status|show|edit|remember|forget|export|import   (see section 5 and docs/memory.md)
search <words…> [--session id] [--git-origin re] [--project re] [--limit n]
usage [--by session|model|day] [--session id] [--git-origin re] [--project re] [--since day] [--until day] [--limit n]
forget [--session id]… [--project re] [--before day|time] [--limit n]
export [--session id]… [--project re] [--since day|time] [--format md|html|jsonl|zip] [--out path] [--force] [--raw]
import <file.jsonl|export.zip>
otel-export [--session id]… [--project re] [--since day|time]
limits [--session id] [--git-origin re] [--project-path re] [--since t] [--limit n]
links [session] [--add ref [--kind k] [--title t]]… [--remove ref]…
activities [--session id] [--git-origin re] [--project-path re] [--kind k]… [--since t] [--include-rejected] [--limit n]
report [--day YYYY-MM-DD | --from d --to d] [--include kinds] [--format markdown|json] [--project-path re] [--git-origin re]
digest [--day YYYY-MM-DD | --from d --to d] [--engine claude|none] [--model m] [--force] [--show] [--include kinds] [--project-path re] [--git-origin re] [--template-dir d]
context <session>                         full <session>                         transcript <session> [--offset n] [--limit n]
restore <session> [--project-path p] [--projects-dir d] [--codex-sessions-dir d]
backfill [--codex]                        status
migrate agent-events [--requeue-skipped]                                        migrate session-agents [--dry-run]
memory-ingest …                            (retired: a hidden no-op that exits 0)
login --server URL [--name NAME] [--ca-file PEM] [--insecure] [--wait 15m]      logout [--keep-config]      config-pull [--quiet]
repo-settings [--cwd dir] [--refresh] [--allow | --deny] [--accept]
code-sync [--full] [--dry-run] [--path DIR]                                      code-sync status [--path DIR]
otlp-env      otlp-trust [--check | --remove] [--dry-run]
```

**The settings of the repository.** On a machine that is linked to a server (section 8) every command, and both
MCP servers, go by the configuration of the repository of their working directory: the machine's own, with what
the copy of the settings of that repository says on top, and with the excluded folders of every repository. Which
project that is, and whether its copy applies, is told as in a hook (section 2.6), also where there is no `.git`: a bare
repository has the settings of its origin's project, and a folder in no repository those of the project that its
configuration or its own name gives, once there is a yes for it. Without a yes it has the machine's own configuration with the excluded folders. Git
and the file system get a second for it. A command that only reads goes on without the
repository when that is not enough or something cannot be read, with the machine's own configuration and the
folders, and never waits for the server. An MCP server looks at the files at each call, and again at the repository
when one of them changed, and after 10 minutes at the latest (after a minute where the repository could not be told).

When the copy is missing or older than 10 minutes, the process starts `session repo-settings --refresh --cwd <dir>
--config <file>` detached, without output and at most once in 10 minutes, and does not wait for it. It starts none in the commands that contact nobody, ask the server nothing or read only what is
on this machine, which go by the copy that is there: `plan reviewers`, `plan review` with `--dry-run` or `--results`,
`session code-sync --dry-run`, `code-sync status`, `session status` and `session otlp-trust`. Nor for a
folder in no repository (no `.git` from it up, no origin from git and no yes), one that the machine's own `excludePaths` cover, and with `CLUED_NO_CAPTURE=1`. It
does for a checkout that needs a yes and has none (section 2.6, step 4), though nothing of the copy applies there.

A command that stores or sends what sessions hold goes by the rule of the hooks (section 8, "When the data
waits"): without an answer of the server it asks first, for at most 1.8 s, but not where nothing of an answer could
apply, for want of a yes. Where the data of a hook would wait, it stores and sends nothing and
fails with `StorageError`, exit 10, and a message `nothing was stored or sent: <reason>`. The reasons are
those of section 2.6, "A call that cannot tell its repository", and `repositories-folders.json` that cannot be read, also in
a folder in no repository. For a file that cannot be read the message names it and says what removing it does, and for the folder `repositories` what ends that (section 8).

| Goes by this rule | The folder |
|---|---|
| `session import`, `backfill`, `links` with `--add` or `--remove`; `plan review` (not `--dry-run`) | the working directory |
| `session memory remember`; `memory edit` without `--project` | `--cwd`, else the working directory |
| `session memory run`, `digest` (not with `--show` or `--engine none`, nor when a stored digest answers), `memory edit --project`, `memory import` | those that their data names (below) |
| `session otel-export` | none: it stores no text, and goes by the strictest settings (section 8) without asking. When a copy on this machine cannot be read the reason names its file, or the folder `repositories` |
| `session code-sync` (not `--dry-run`) | `--path`, else the working directory |
| the snapshot of `context prime`, a sample of `hook status` | `--root`; the input's `cwd`. The report and the line are printed all the same, the reason is a note on stderr and the exit code is 0 |
| the tools `remember` and `session_links` with `add` or `remove`, and the snapshot of `prime_context` | that of the call (section 6.1), also when `remember` names a `project`: a key does not say whose settings apply, so it fails where that folder cannot be told. The reason is the tool's error; for the snapshot it is in the server's log |

`session import` and `session backfill` also find the settings of each folder that the sessions name, as a hook does for the data of
another repository. In a backfill of Claude Code's transcripts and of rollout files each line goes by those of its folder, and the session's record by
those of its first. An imported session goes as a whole by those of its folders, and by the strictest settings (section 8) when these differ,
when it names none, and when it is from another machine or names a folder on the network. Each write under the strictest settings goes by the
copies that are there then, also those that the same load has fetched for another line or another session. What it wrote before stays as it is. A session with a
folder whose settings cannot be told is left out: a zip has it in `failed`, a backfill counts it in `untold`, and with `--codex` has the file in
`stopped` as `settings-unknown`. The result is then printed with `"ok": false`, the first reason is the
error on stderr, and the exit code is 10. Run the command again.

**A command that makes a text from sessions, or stores one again,** first collects the folders that its data names on this machine:

| Command | The folders |
|---|---|
| `memory run` | `--cwd`, else the working directory, and the `cwd` in the record of each session of the project that needs a note |
| `memory run --session` | `--cwd`, which a hook gives with the folder of its event, and the `cwd` of the session's record |
| `memory run --project`, `--all` | `--cwd` when it is given, and the `cwd` in the record of each session that needs a note; for a project that has none of these, the `cwd` of its latest session of this machine |
| `memory edit` | `--cwd`, else the working directory |
| `memory edit --project` | `--cwd` when it is given, and the `cwd` of the project's latest session of this machine |
| `digest` | the `cwd` in the record of each session of the period |
| `memory import` | none |

To them come, in every run, the folders of the text's projects that any of their sessions of this machine names, those whose own key, made as
that of `--cwd`, is the project's. When `--cwd`, or the working directory where that is the folder, is of the project, it stands for it.

Each is looked at by the rule above, so a repository without an answer is asked for, once in the run, and where the data of one would
wait the command fails with that reason before an engine or an editor runs. Then:

- **Masking** is always that of the strictest settings (section 8), of the copies that are there after the looks: the
  `redactPatterns` of all repositories on this machine together with the machine's own, and the stricter `redactAtCapture` and
  `captureLinks`. That is so also when all of the data is of one repository.
- **Content.** Where the strictest settings keep content, the text is stored. Where they say `captureContent: false`, for one
  repository or for the machine, it goes by the project that the text is of: the memory key (`memory.project`) of the note or the
  roll-up, and for a digest that of each session in it. What counts is the `captureContent` that applies in a folder of that
  project. The `cwd` of a record is where the session's last event was and can be in another
  project; it then says nothing about this one. With `false` the text is stored empty, as that repository's own rule, but never in the place of one that is there (section 5), and else as it is.

The command fails with `StorageError`, exit 10, before an engine or an editor runs, and nothing is stored or replaced, when the strictest settings say
`captureContent: false` and

| What | The way out that the message names |
|---|---|
| no folder is of the project: its sessions are of other machines, or ended elsewhere or in a folder that is gone or on the network | for `memory run` and `edit`, `--cwd` with a checkout of it; none for `digest` |
| git does not tell of a folder that was looked at which project it is of | none: run it again |
| two such folders differ | for `memory run`, `--session` with `--cwd`; for `memory edit`, `--cwd`; none for `digest` |
| two projects of one run come out differently, as a process stores by one value | for `memory run`, one project at a time with `--cwd`; for `digest`, `--project-path` or `--git-origin` |
| the data names no project that could be told: `memory import`, a digest of a range that a stored digest of a day goes into | none |

The message names the project, or the two.

The run keeps to the sessions and projects that it looked at. What came since is for the next one. `--delay` is waited before the folders are
collected.

`session daemon` is a `BadRequest` (exit 2) on a linked machine, where the hooks send the sessions. In local mode none of this
applies. `session logout` and `config-pull` always go by the machine's own.

`session logout [--keep-config]` revokes the token (section 7.9), takes the server keys out of the config file, and removes what this machine keeps of the settings of
repositories, whichever login it is from (section 11.3); with `--keep-config` only the config file stays as it is. When that request fails nothing else is done; a token that the server no longer knows and a server without the route are no failure. When
something of the last step cannot be removed, the token is revoked and the config written all the same: the exit code is 10 and the message names the files to remove by hand. A request
for settings that was running meanwhile writes nothing afterwards, also on a machine that stays linked. There the call that made it still goes by the answer (section 8, "When the data waits").
There is one exception on a machine that stays linked: the numbers of the requests begin again at 1 after the logout, and when they have reached that of the request that was running before it ends, that one writes its copy, unless one with the same or a higher number has done so.

`session repo-settings [--cwd dir] [--refresh] [--allow | --deny] [--accept]` prints what Clued Cloud sets for the repository of `--cwd` (the working
directory by default), and what of it applies there:

```json
{"ok": true, "result": {
  "project": "github.com__acme__shop", "source": "origin", "root": "/src/shop", "workspace": "Acme", "authority": "workspace:w1", "allowed": "origin",
  "state": "fresh", "last_answered": "<RFC3339>",
  "settings": [
    {"key": "codeSync", "value": true, "own": false, "from": "project", "applies": false, "held": true, "why": "it lets more leave this machine, so it waits until you were told of it: …"},
    {"key": "excludePaths", "value": ["/src/own", "/src/shop/secret"], "own": ["/src/own"], "from": "workspace", "applies": true, "held": false}],
  "cloud_context": true,
  "notes": [{"from": "project", "name": "github.com/acme/shop", "text": "…", "updated_at": "<RFC3339>"}],
  "guidance": [{"from": "workspace", "name": "Acme", "text": "…", "updated_at": "<RFC3339>", "updated_by": "Dana"}],
  "folders": [
    {"folder": "/src/shop/secret", "root": "/src/shop", "project": "github.com__acme__shop", "retired": false},
    {"folder": "/src/shop/old", "root": "/src/shop", "project": "github.com__acme__shop", "retired": true, "still_excluded": false}]
}}
```

| Field | What it holds |
|---|---|
| `project`, `source`, `root` | The slug, what names it (`origin`, `config` for `remote.project`, `directory` for the folder's name), and the top folder of the checkout without symlinks. Left out when they cannot be told |
| `workspace`, `authority` | Whose settings the copy has: the name of the workspace (none in the user's own account), and `workspace:<id>` or `personal`. Left out without an answer for this login |
| `allowed` | `origin` (the project is that of the git origin, which needs no yes), or for this checkout, project and authority `yes`, `no` or `undecided`. Left out where it is not `origin` and no answer for this login names an authority, also when a yes is on record |
| `state` | `local` (local mode), `none` (no answer), `other` (the answer is for another server or login), `undecided` (only a yes for the checkout would make it count, and there is none or a no), `fresh` or `expired` (older than 24 hours) |
| `last_answered` | When the server last gave or confirmed the answer, `null` for never |
| `settings` | Each key that the answer sets, in the order of the allow-list: its value (of the three joined lists the machine's own entries and then those of the answer), the machine's own value, and the sources (`workspace`, `project`, `policy`). `applies` says whether the value is in force, `held` that it waits until the user was told of it, and `why`, where there is one, the reason: held, expired, no yes, a no, a policy's value that would let more out, a variable that overrides it, or the same value on the machine itself; also which entries clued cannot use. In the state `undecided` it is what a yes would bring, and nothing applies |
| `cloud_context` | The config key `cloudContext`. When it is off, `notes` and `guidance` are empty |
| `notes`, `guidance` | The texts, of the workspace and then of the project, in the states `fresh` and, as long as there is no no, `undecided` |
| `folders` | Each folder that the copy excludes in this checkout, and each retired one of any checkout of this login (section 8, "Excluded folders"), with `still_excluded`: whether something else excludes it |
| `capture`, `capture_reason` | There when what is captured here may not go out under these settings, or goes out under the machine's own since the server gave no answer about them, in the words of the `capture:` line of a context report (section 2.6, `prime`). Without a request they say what is true outside a hook. When the command has asked the server, they say what that settled, as for the background run of a hook. Left out where nothing is captured: in a folder that `excludePaths` cover and with `CLUED_NO_CAPTURE=1` |
| `accepted` | With `--accept` (below) |
| `refresh` | What came of a request, or with `--refresh` why there was none |
| `problem` | What could not be read, written or told; with `--refresh` it is in `hook.log` too |

Without another flag it only reads: it writes no file, also not the folders of the copy to `repositories-folders.json`, and sends nothing.
So `folders` lacks one that the copy excludes no longer when nothing has retired it yet, although it is still excluded: a hook, a command that stores, `--refresh` or `--accept` in the checkout does that, and the two flags show it.

- `--refresh` asks the server first, for at most 10 seconds. Nothing is asked in local mode, on a machine that is not linked, less than a minute after a request that brought no answer, and
  for a folder in no repository or in the machine's own `excludePaths`. In a checkout that needs a yes and has none it asks and keeps the answer, and `refresh` adds that nothing of it applies there.
- `--allow` and `--deny` record the yes or no for a checkout whose project is not from its git origin, in `repositories-allowed.json`: for the server and login, `root`, `project` and `authority`, as they are printed.
  They hold in every folder of the checkout that has the same project. When no copy says whose settings they are, the server is asked first, also in a folder in no repository, and without an answer nothing is recorded.
- `--accept` stands in for the notice of a session start, for an agent without hooks (section 2.6, the listener `cloud-settings`). `accepted` has `settings`, the keys of the values that are new to the user, with their `notice`, and `freed`, the
  line for the folders that are captured again: at most ten, and how many are named when the command is run again. Only after the output was written does it record these values as announced (with an empty session and
  no event, and the time), the guidance as shown when it printed one, and the named folders as free, and with them those that something else excludes. They hold from the next call on, and a call that was running goes without them. What is in the other fields is from before that.
  It can go with `--allow`, which is recorded first.
  In a checkout that needs a yes and has none it accepts no value and no guidance. It names and frees the folders all the same, as a session start does: that needs no yes, since nothing of the copy applies by it. `accepted` then has
  `not_accepted`: why no value is accepted (no yes is recorded, a no is, or no answer names whose settings they are and why not, or a file cannot be read), and the command that ends that, where one does.

It exits with 0 in every state. `BadRequest` (exit 2) is `--allow` with `--deny`, `--deny` with `--accept`, `--allow`, `--deny` or `--accept` in local mode or on a machine that is not linked, `--allow` or `--deny` where the project is from the git origin,
and `--accept` in a checkout that needs a yes and has none when there is no folder to free either; the message says what `not_accepted` would. `StorageError` (exit 10) is a repository that cannot be told with one of these three flags, no answer that names whose settings they are, an output that cannot be written (nothing is recorded as accepted then, but a yes or no of `--allow` or `--deny` in the same command stands, and the message says so), and
a record that cannot be written: what was not recorded does not apply, and the folder stays excluded. The output never holds the token. It does hold the texts of the answer and paths of folders, and what goes to `hook.log` holds none of the three.

`session otlp-env` makes the daemon's OTLP receiver certificate ready under
`<config dir>/otlp-tls/` (the rules of section 4.1; a symlinked or foreign
folder or file is `StorageError`) and prints
`{"ok": true, "result": {"endpoint": "https://127.0.0.1:<otlpPort>", "ca":
"<config dir>/otlp-tls/ca.pem", "cert_dir": "<config dir>/otlp-tls",
"expires": "<server certificate end, RFC 3339>", "env": {…}}}`, `env`
being the block `hooks/otlp-settings --on` writes into Claude Code's
settings (section 2.1). Running it again keeps the CA.

`session otlp-trust` makes the same certificate ready and installs its CA
in the system's trust store, under its own name (`clued OTLP CA <first 12
hex of the SHA-256 fingerprint>`, file `clued-otlp-ca-<…>.crt`): the macOS
login keychain as a trusted root (`security add-trusted-cert`; macOS may ask
for the password), the Linux system store (`update-ca-certificates`,
`update-ca-trust` or p11-kit `trust`; root, run as is when root or through
`sudo -n` when that works, otherwise left as a command line), or the
Windows user Root store (`certutil -user -addstore`). No browser database
is touched. It prints `{"ok": true, "result": {"ca": "<path>",
"fingerprint": "<hex>", "steps": [{"store", "commands", "needs_root",
"done", "error"}], "pending": ["<shell line>"], "notes": ["…"],
"trusted": bool, "trust_error": "…"}}`; `trusted` says whether the
receiver's certificate verifies for `127.0.0.1` with the system's roots
alone. `--check` only computes `trusted` and changes nothing (no
certificate is made); `--remove` takes the CA out of the same store
(`removed: true`, no `trusted`; nothing to do without a CA file);
`--dry-run` lists the steps in `pending`.

`session status` asks the running daemon how its capture goes (`GET /status`,
section 4.1) and opens no store. It prints

```json
{"ok": true, "result": {"running": true, "codex": {"capture": true, "sessions_dir": "/home/me/.codex/sessions",
 "hooks_missing": ["<session_id>"], "stopped": [{"session_id": "…", "thread_id": "…", "file": "2026/12/23/rollout-….jsonl", "reason": "rewritten"}]}}}
```

Section 4.3.1 explains the lists. Without a daemon `running` is `false`, the
lists are empty and `capture` is what the config says; the exit code is 0. A
daemon that is older than the route is `StorageError`, exit 10.

`session code-sync` runs the code sync of section 4.4.1 for the worktree
containing `--path` (the working directory by default) with no time or
size budget: a first import of a large repository, or a repair. Without
`--full` it looks at what `git status` reports, the files the state holds
as dirty and the pending queue (a changed ref, a missing state or a last
full reconcile 6 hours old still makes it a full reconcile); `--full`
reconciles every file; `--dry-run` works out what would be sent and sends
and saves nothing (no server request at all). It needs remote mode
(`BadRequest`, exit 2, "code sync needs remote mode: …" otherwise; a
`--path` that is missing or not a directory is exit 2 too); a failed run is
`StorageError`, exit 10, with the work left pending. It prints

```json
{"ok": true, "result": {"summary": "code sync wt_…@main: 12 upserts, 1 deletes, 3 uploaded (2048 bytes), 0 pending, full",
 "worktree": "wt_…", "root": "…", "project": "…", "ref": "main", "head": "…", "full": true, "full_committed": true,
 "upserts": 12, "deletes": 1, "hashed": 3, "hashed_bytes": 2048, "uploaded": 3, "uploaded_bytes": 2048,
 "refused": 0, "pending": 0, "seq": 7, "backed_off": "quota", "dry_run": false}}
```

(`backed_off` only after a refusal: `unsupported`, `forbidden` or
`quota`). When the run skipped, the result is `{"summary": "code sync
skipped: <reason>", "skipped": "<reason>", "dry_run": …}` and the exit code
0; the reasons are `code sync is off` (no `codeSync`, or `captureContent`
false), `no capture (CLUED_NO_CAPTURE=1)`, `not in a git repository`,
`repository opted out (codeSync: false)`, `worktree matches excludePaths`,
`project has no origin or remote.project (directory-name slug)`, `no branch
and no commit`, `another run holds the worktree's lock` and `backed off
until a refusal expires`. Settings it cannot apply (a bad glob) are
`warning: …` lines on stderr.

`session migrate agent-events [--requeue-skipped]` runs one pass of the
`agent_event` fill job now (`agentstore.Filler`: it pages the hook events
without `agent_event` in `_id` order, 500 at a time, writes each projection
with `SetHookEventFieldIfAbsent`, so several fillers never write an event
twice). The same job runs by itself every 10 minutes (first pass at start)
in the daemon, only when the store is not remote, and in `server run`, each
in its own goroutine, so a first pass over a large store never delays the
socket, `/health` or the enrichment loop. The job logs `agent_event fill:
filled N events (first pass)` at Info when its first pass ends, even with
N 0; a later pass's count at Info, or at Debug when it filled none; a
failed pass at Warn. The command prints `filled N` to
stderr every 10 000 events and answers `{"ok":true,"result":{"filled":N}}`;
`--requeue-skipped` first calls `RequeueSkipped("hook_events", account, name)`
for `bash-binaries`, `bash-outcome`, `tool-classifier` and `prompt-features`
(the Codex events they skipped before they decoded through the adapters) and
adds `"requeued":{name:count}`. In remote mode it exits 2 (`BadRequest`) with
`the server fills its own store`; a store error is exit 10 (`StorageError`).

`session migrate session-agents [--dry-run]` relabels the sessions hook
capture stored without their agent (Codex sessions captured before ingest
recorded it, which list as `claude-code`), over every account of the store:
for each agent a session record carries (`codex`), `AgentEventSessions`
lists the account and session ids of the hook events whose
`agent_event.agent` or `clued_agent` is that agent, and each such session whose record has
no `agent` gets it through `SetSessionMeta`, with the `project_path` its
`cwd` gives (section 4.2) when the record has none. A record that names an
agent, a Claude Code session and a stored `project_path` are left as they
are, so a second run relabels nothing. `--dry-run` writes nothing and
reports what a run would. It answers
`{"ok":true,"result":{"dry_run":false,"agents":[{"agent":"codex","relabelled":[{"account_id","session_id"}…],"project_paths":N,"already_labelled":N,"missing":N}]}}`
(`project_paths`: the relabelled sessions that also got a `project_path`;
`missing`: sessions with such events and no record). Matching
`clued_agent` as well means it does not wait for the agent_event fill. The
scan of `hook_events` has no index (a one-off migration): on a large store
run `--dry-run` first, off-peak, which also shows how long a run takes.
Like `agent-events` it runs where the store is:
in remote mode it exits 2 (`BadRequest`) with `run it where the server's
store is: …`; a store error is exit 10 (`StorageError`).
`session code-sync status` reads only the state files (it asks the server
nothing) and prints `{"enabled", "remote", "state_dir", "worktrees": [{"worktree",
"root", "project", "ref", "head", "upstream", "ahead", "default_branch",
"files", "synced", "dirty", "unpushed", "pending_upserts": […],
"pending_deletes": […], "refused": […], "last_full"?, "unsupported_until"?}]}`;
with `--path`, only the worktree containing that directory (an empty list
when it was never synced; exit 2 outside a git repository).

`session restore` writes a captured session of the current account back to this
machine. The `agent` of the session record decides how. For Claude Code it writes
the transcript, the subagents' transcripts, the tool-result blobs and the
file-history backups under `projectsDir` (`--projects-dir`) and `fileHistoryDir`.
The files of a subagent whose id is `<run>.agent-<id>` (section 4.3) go to
`subagents/workflows/<run>/agent-<id>.jsonl` and `.meta.json`, all others to
`subagents/`. A clued from before this rule writes them to `subagents/` under
the whole id. An id or name that is not a single path element is not written,
and is named in `missing`.
`--codex-sessions-dir` has no effect on such a session.

For Codex it writes rollout files under `codexSessionsDir`, or the folder of
`--codex-sessions-dir`, also with `codexCapture` off and in remote mode.
`--project-path` and `--projects-dir` are refused for such a session. It writes:

- every file in the session's `rollout_files`: those of its own thread and of its
  subagents;
- for a file that goes on from another thread (`history_base` in the first line
  of a fork), the files of that thread, and so on to the first ancestor, unless a
  file below the sessions folder has the place that `history_base` names. Such a
  file stays as it is.

A file goes to `<YYYY>/<MM>/<DD>/<name>`, by its recorded name and the day in it.
It is the `original` of each line from the entry's `first_seq` to the next entry
of the thread, each with a newline after it. That is the file byte for byte, as
far as it was captured. Four things are not known, and the command does not
report them:

- A last line without a newline was never stored, so it is missing. Every stored
  line had its newline.
- Empty lines, and lines that were too large to store, at the very end of a
  thread's last file. Anywhere else they are a gap, which is refused.
- Lines that Codex wrote and that were not captured yet.
- What masking hid. The marks (`[REDACTED:<rule>]`, `[PRIVATE]`) are in the file,
  and a text with a mark can have its JSON escapes written in another way.

The command reads and checks all lines first. Then it writes each file under a
temporary name in its folder, and gives the files their names when all of them are
written. New files have mode `0600` and new folders `0700`; a file has the
time of its last line. A failure, SIGINT or SIGTERM removes the new files and
folders again. A process that is killed can leave `.clued-restore-….tmp` files,
which neither Codex nor clued reads.

A file of the same name that is there already, in this or another folder below the
sessions folder, plain or as `.jsonl.zst`, is never replaced. With the same content
it stays and counts as restored (`unchanged`). It prints

```json
{"ok": true, "result": {"files_written": 2, "bytes_written": 81230, "missing": [],
 "files": [{"path": "/home/me/.codex/sessions/2026/12/20/rollout-….jsonl", "thread_id": "…"}, {"path": "…", "thread_id": "…", "unchanged": true}],
 "resume_command": "codex resume <session id>", "notice": "…"}}
```

`files`, `resume_command` and `notice` are there for a Codex session only, and
`notice` only when a file has a line with marks of redaction. It says how many.
`files_written` and `bytes_written` leave out the unchanged files.

Nothing is written, and the error (`StorageError`, exit 10) names the cause, when:

- a line is stored without its `original`, or is missing between the others: it was
  too large for the store, or empty;
- no rollout file of the session is stored, or its list does not fit its lines;
- a fork goes on from a thread that is neither a session of its own under this
  account nor below the sessions folder, or from a byte where no line of that
  thread's files ends. A subagent's thread is stored under its session: restore
  that session first, and the subagent's file is there for the fork;
- a file goes on from an earlier file of its own thread that was never captured, as
  one that was there only as `.jsonl.zst`, and is not below the sessions folder;
- masking moved the place in a file from which another file goes on: `history_base`
  counts bytes. The place is there when a line ends at that byte and has the
  ordinal that `history_base` says. When one of the two gives no ordinal, no line up
  to there may have changed its length. So a file that goes on from the restored,
  masked file is restored, and so is one that goes on from before the first line that
  changed its length;
- a file of that name is there with other content;
- a name in the list is no rollout's, has no day, was masked, or names another
  thread than its entry;
- a folder on the way below the sessions folder is a symlink or no folder. The
  sessions folder itself may be a symlink;
- the server does not have the capability `transcriptLines` (section 7.3).

`session export` writes one session as Markdown (`md`), a self-contained
HTML page (`html`, inline CSS, no scripts) or the agent's JSONL (`jsonl`,
one stored line per row), or any number of sessions
as a `zip` holding, per session, `<id>/session.json` (format
`clued-session/1`: the session record, its transcript and subagent lines,
blobs with content and hook events), `<id>/<id>.jsonl` and `<id>/<id>.md`.
A row of the JSONL is the `original` of a line that has one, byte for byte,
else the decoded `line` as `restore` writes it. So the JSONL of a Codex
session is its rollout; the lines of a session with several rollouts follow
each other by `seq`, and its subagents' lines are only in the zip.
`session.json` has `original` and `original_bytes` (section 11.1, "Line
documents") beside each line that has them, and `rollout_files` in the
session record.
Every format holds only what was stored under the current account id: the
part of a session captured under `unknown` or an earlier account is left out
(section 4.2).
It is redacted with the capture rules and `redactPatterns` unless `--raw`,
also when capture is not: every string of the session record (its `title` and
each `thread_id`, `name` and `head` of `rollout_files` among them), of the
lines, the hook events and the text blobs. An `original` is masked in place,
as at capture, and `original_bytes` is set when that changes its length for
the first time. The file is
written with mode `0600`, and never replaces a file unless `--force`; the
command prints `{"path", "format", "sessions", "redacted"}`, and
`lines_without_original` when it is not zero: the lines of another agent than
Claude Code that the JSONL or the zip holds only as the decoded `line`,
masked as the rest, because they have no `original`, or one that is not UTF-8
or does not decode to the line. `md` and `html` hold no line as it was written
and count none. A Codex session on a server without the capability
`transcriptLines` (section 7.3) is not exported as `jsonl` or `zip`: the error
says that the server is too old. An export needs memory for the text that `md`
shows, not for the session: until it is whole it is in temporary files without
a name in the folder of `--out` (Windows shows them there as
`.clued-export-*`), which take about the size of the session uncompressed. An
export that fails while it reads the session writes no file and leaves the one
it was to replace. A session that is forgotten meanwhile is an error. A
`session.json` above 4 GiB, the most that `session import` reads, is an error that names the session, and no zip is
written.
`session import` reads
a JSONL transcript of Claude Code (the session id from the file name or the lines'
`sessionId`, the project from their `cwd`, `started_at` and `last_seen`
from their earliest and latest `timestamp`) or such a zip into the store
through the capture wrapper (so `redactAtCapture` and `excludePaths`
apply). A zip keeps the session's `agent` and `rollout_files` and each line's
`original` and `original_bytes` (the list replaces the stored one; section 4.3.1
says how capture goes on after that); a JSONL names no agent and is read as Claude
Code's, so import a Codex session from a zip. A JSONL with a Codex
`session_meta` line, or of a session stored for another agent than Claude
Code, is an error, and nothing is written. A `session.json` is read to its end
once to check it, and then again for each of its lists, transcript lines first;
no list is held in memory. One that is
above 4 GiB, is not JSON of the format `clued-session/1` or has a line whose
`seq` is not a whole number from 0 to 2147483647 is not imported, and nothing
of it is written; the other sessions of the zip are (see `failed` below).
A clued from before `original` reads a zip with Codex sessions
and reports success, but keeps only the decoded lines: it stores no
`original`, no `original_bytes`, and no `agent` or `rollout_files` of the
session. Upgrade before such an import. Lines and blobs are upserted, a
line that names its `agent` with it
and with the session's `cwd`, hook events are inserted only for a
session the store did not hold, and it prints `{"sessions", "lines",
"subagent_lines", "blobs", "hook_events"}`, and `too_large` when it is not
zero: the transcript and subagent lines skipped because they are too large to
store (section 7.3, "Large lines"), which the other counts leave out.
`left_out`, there only when it is not zero, counts the sessions the store does not
take, because they are excluded or, on a server, stored under another account
(section 7.3): the other counts leave them out, nothing of them is imported, and
one warning on stderr names the first. The exit code is 0.

Each count is of what was stored. Where the settings that apply store no content
(`captureContent: false`, from the machine's own configuration or, for the folders of a
session, from what Clued Cloud gives a repository), the lines and blobs are not stored.
`content_left_out`, there only when one of its counts is not zero, has them:

```json
{"ok": true, "result": {"sessions": ["a", "b"], "lines": 2, "subagent_lines": 1, "blobs": 1, "hook_events": 2,
 "content_left_out": {"lines": 2, "subagent_lines": 1, "blobs": 1}}}
```

The session's record and its hook events are stored without their content, and are in
`sessions` and `hook_events`. One line on stderr then says it too, and the exit code stays 0, since the command did what the
settings say (in local mode it says `in the store` in place of `on the server`, and does not name Clued Cloud):

```
mind-palace: content was left out and is not on the server (transcript lines: 2, subagent lines: 1, blobs: 1), because the settings that apply on this machine store no content: captureContent is off in the machine's own configuration or in the settings that Clued Cloud gives a repository. Keep the file.
```

A clued up to v1.2.122 counts these lines and blobs as stored and says nothing.

With `excludePaths`, whether a session is excluded is told before anything of it is
stored, its record included, by the rule of `session backfill`: by its markers (section 4.3)
and the events that wait in the write-ahead log, by the `cwd` and `project_path` of its
record, and by each transcript line, subagent line and hook event. Of a zip
these are the lists of `session.json`, which is read once more for that; without
`excludePaths` it is not. A JSONL has the lines of the transcript only, and the marker is what
can tell of a subagent or an event. A session whose record names no agent is
asked for in the markers of Claude Code and of Codex. The folder of a Codex command that is no whole path
is taken below that of its turn and below that of the session. What was stored of an excluded session before stays, and
the import adds nothing to it. When it cannot be told whether a session is excluded,
because its marker cannot be read or the file system of a folder does not answer, nothing of
it is stored: a zip has it in `failed`, with a reason that names no folder, and goes on; for a JSONL it is
the error. The same goes for a session that turns out to be excluded only while it is stored, because the file system of a
pattern answers then for the first time; what was stored until then stays. The folders of a session from another machine, and those on the network, go by
their names only (section 4.3, "Symlinks"). A server with `excludePaths` of its own judges each
part as it comes, so it can keep what it got before the first line that names such a folder.

A session of a zip that cannot be imported does not end `session import`: the
sessions are read in the order of their names in the zip, and those after it
are still imported. The command then prints the result on stdout with
`"ok": false`, the error on stderr, and exits 10:

```json
{"ok": false, "result": {"sessions": ["a", "c"], "lines": 210, "subagent_lines": 0, "blobs": 3, "hook_events": 41,
 "failed": [{"file": "b/session.json", "session_id": "b", "reason": "session b: a line has the seq -1, which is not a whole number from 0 to 2147483647"}]}}
```

```json
{"ok": false, "error": {"kind": "StorageError", "message": "1 of 3 sessions are not imported, or not to their end; the first is b/session.json: session b: a line has the seq -1, which is not a whole number from 0 to 2147483647"}}
```

`failed` names each session that is not imported, or not to its end: `file` is
its path in the zip, `session_id` is there only when the file could be read,
and `reason` is the error. The counts leave such a session out, also when a
part of it was stored before the store refused the rest. Import it again to
add what is missing. Its hook events are the exception, because the store then
holds the session: for those, `session forget` it first.

A failure that every session would meet stops the import at once: the login is
refused (401 or 403 from the server, code 13 or 18 from MongoDB), or the store
does not answer. After any other error of the store, the command asks it for a
session that does not exist, and goes on only when it answers that there is
none. The output and the exit code are as above; the last entry of `failed` is the session at which the import stopped, the
message starts with `the import stopped at <file>`, and `not_tried` is the
number of sessions that were left. `failed` and `not_tried` are there only
when they are not empty or zero. When no session could be tried (the file
cannot be read, a zip holds no `session.json`, a JSONL is refused) or the one
session of a JSONL fails, only the error is printed, with nothing on stdout.
The exit code is 10 there too, and when the store cannot be opened.

`session backfill` upserts every transcript under `projectsDir` (Claude Code's
only) and prints
`{"sessions", "lines", "left_out"}`, and `too_large` and `content_left_out` as `session import`
does, the latter with the line on stderr, which ends in `Keep the transcript files.`
(`subagent_lines` and `blobs` are 0 in it, as this command loads neither). `left_out` counts the sessions the store
does not take, for the same reasons as in `session import`; they are not in
`sessions`, nothing of them is stored, and one warning on stderr names the
first. `lines` counts the lines sent, without the too large ones and those of `content_left_out`; a line
number the server holds for
another account is left out there and only logged on the server. A file that fails is reported on stderr and still counted in
`sessions`. The exit code is 0 in both cases.

On a linked machine it asks the server for the settings of each repository that a transcript names and that has no
answer on this machine, also when a session start runs it ("The settings of the repository" above). That tells the server the
name of the project (its slug), and nobody else.

With `excludePaths`, whether a session is excluded is told before anything of it is stored,
its record included: by the folder of its transcript, by a line of the transcript or of those of
its subagents, and by `<session_id>-excluded.json` and an event that
waits in the write-ahead log (sections 4.3 and 4.4). A session that was outside at first and entered the
folder later is left out as a whole; what the daemon, the hooks or an earlier run stored of it stays. When a
file that has to be read for this cannot be, or the settings of one of its folders cannot be told ("The settings of the repository" above), the session is not stored in this run: stderr has
the reason, and `untold`, there only when it is not zero, counts it, not `sessions` or `left_out`.

`session backfill --codex` stores Codex's rollout files under
`codexSessionsDir` instead, by the rules of section 4.3.1 and by the marker of Codex (section 4.3) and
the events that wait, and reads nothing
under `projectsDir`; a file whose marker cannot be read, or that names a folder whose file system does not answer, is in `stopped` as `unreadable`; without the flag nothing under `codexSessionsDir` is opened
or listed. The two are separate commands because every session start runs the
first one, and only the second depends on what a server can store. It prints

```json
{"ok": true, "result": {"sessions_dir": "/home/me/.codex/sessions", "files": 120, "sessions": 95, "lines": 48210, "subagent_lines": 3120,
 "left_out": 2, "compressed": 14, "stopped": [{"session_id": "…", "thread_id": "…", "file": "2026/12/23/rollout-….jsonl", "reason": "rewritten"}]}}
```

`files` are the `.jsonl` rollouts found, `sessions` the sessions they belong to
without those left out and those of files not tried, `lines` and `subagent_lines` what this run wrote (a second
run writes little or nothing), and `compressed` the `.jsonl.zst` files, which are
skipped. `left_out` counts the sessions in an excluded folder and those of
another account, with one warning as above. `stopped` names each file that is not
stored, or not to its end, with the `reason` of section 4.3.1; its session
still counts in `sessions`. A folder that cannot be read is there too, with its path
in `file` and the reason `unreadable`, and is not in `files`. `too_large` and `content_left_out` are as
above (the line on stderr ends in `Keep the files of Codex.`), `unfinished` counts the files whose first line has no end yet, and
`not_tried` those that were left when the store did not answer; the four are
there only when they are not zero. An error of the file system or the store is on
stderr too. The exit code is 0 in all these cases, but for a file in `stopped` as `settings-unknown`.

In remote mode the command asks `GET /capabilities` first. A server without
`transcriptLines: 1` is `StorageError`, exit 10, and nothing is sent to it. So is a
folder that cannot be listed; one that does not exist holds no files.

Events (`mind-palace events …`, the event protocol's reference client and
conformance suite; section 7.15):

```
tail [--daemon] [--topics t,…] [--types t,…] [--subjects s,…] [--scope project|account] [--projects p,…] [--since epoch:seq] [--session-config file]
conformance --url URL --token TOKEN --project SLUG [--other-token TOKEN]
```

`events tail` follows `GET /api/v1/events` (SSE topic mode) of the server in
the clued config (`--session-config`, default
`~/.claude/plugins/data/clued/config.json`; `serverUrl`, `serverToken` or
`serverKey`, `serverCaFile`, `serverInsecure`, and their `CLUED_*`
overrides) for the repository's project (`remote.project` of the
`--config` file, else the git origin, else the directory name) and prints
every event, control events included, as one line of CloudEvent JSON on
stdout. `--topics` defaults to `*`; lists are comma-separated or repeated.
When the stream ends or the connection fails it reconnects (after 250 ms,
doubling to 30 s; a note on stderr) and resumes with `Last-Event-ID` set to
the id of the last event it printed, starting from `--since` when given, so
nothing is printed twice and nothing the ring still holds is missed. It runs
until interrupted (exit 0). Without remote mode it is `BadRequest`, exit 2;
a refused stream request ends it: 401 `unauthorized` and 403 `forbidden`
(exit 1), 400 `BadRequest` (exit 2), 404 `NotFound` (exit 4).

`events tail --daemon` follows the local session daemon instead (local
mode, no `serverUrl` needed): `/ws` over the daemon's Unix socket
(`socketPath` from the same config; `ws://127.0.0.1:<port>/ws` on Windows) and the bearer token from `events.token` next to it (section
7.15, "Daemon event socket"). The flags are the same; `--topics` defaults to
`*` and `--scope` to `account`. When a connection that had subscribed drops
it reconnects (after 100 ms, doubling to 5 s) and resumes with `since` set
to the last event it printed. A malformed `--since` is `BadRequest` (exit 2);
a missing token file or a daemon that is not running is `ConnectError`
(exit 1); a refused token is `unauthorized` or `forbidden` (exit 1); a
refused subscription keeps the daemon's kind.

`events conformance` runs the conformance suite (`events/eventstest.Check`)
against a server: the catalogue and schema routes without credentials, the
ticket route and its preflight from a foreign origin, a ticketed WebSocket
(which must refuse a service operation) and SSE stream from that origin, a
bearer WebSocket (subprotocol `clued.events.v1`) and SSE stream, a story
created through `POST /api/v1/stories` (`story.created` expected on all
four), a session written through the session transport (`session.updated`
on the bearer socket, account scope), a resume from just before
`story.created` (the replayed event, then `stream.resumed`), and, with
`--other-token` (a token of another account allowed the project), that the
other account's socket receives the `session.updated` of a session that
account writes (so a socket that delivers nothing fails) and no event of the
first session, `session.deleted` included. It deletes the story and the
sessions at the end (`story.deleted`, `session.deleted`). Every
frame must pass the envelope and data schemas, and each stream's `cluedseq`
must strictly increase. It prints `{"ok", "result": {"url", "project",
"failures": [{"check", "detail"}]}}` on stdout and exits 1 when `failures`
is not empty; the tokens are never printed.

Server (`mind-palace server …`):

```
run [--addr host:port] [--tls-cert file --tls-key file | --behind-proxy] [--tokens file] [--session-config file] [--store memory] [--code-store mongo|memory|off] [--graph redis://…|memory|off] [--events-ring n] [--events-ring-bytes n] [--events-queue n] [--events-health-stats] [--version v]
graph rebuild <project>… [--wait 2m] [--graph redis://…] [--code-store mongo] [--session-config file]
graph status <project>… [--check [--repair]] [--graph redis://…] [--code-store mongo] [--session-config file]
token create --name <name> [--project <slug>]… [--account <id>] [--environment [--ttl 24h]] [--tokens file]
token list | token revoke <name> | token grant <name> --project <slug>…
device list | device approve <code> [--name n] [--project slug]… | device deny <code>   (each takes --server, --token, --ca-file, --insecure; defaults from the clued config)
init [--dir ~/.clued-server] [--runtime auto|compose|apple] [--proxy nginx|none] [--port 8443] [--host name]… [--name token] [--project slug]… [--no-tls] [--force] [--new-ca] [--no-token] [--account id] [--image ref] [--nginx-image ref] [--mongo-image ref] [--falkordb-image ref]
trust [--dir ~/.clued-server] [--ca file] [--url https://localhost:8443] [--remove] [--dry-run]
```

`token create` prints the raw token once in
`{"ok": true, "result": {"name", "account_id", "projects", "created", "token", "file"}}`;
`list`, `revoke` and `grant` print the stored records (hashes, never
tokens). `device …` acts on a server's device login over its API (section
7.9) as a machine already linked to it. `init` writes the container stack for the runtime (`--runtime auto`, the
default, is `compose` when `docker` is on the PATH, else `apple` on a Mac
with the `container` CLI, else `compose`): `docker-compose.yml` with the
top-level project name `clued` and literal values (no `${VAR:-default}`),
or `up.sh`, `down.sh` and `launchd/com.robbiebyrd.clued-server.plist` for
Apple Containers; plus `stack.json` (the runtime and the commands),
`nginx/clued.conf`, `mind-palace.config.yaml`, a private CA and certificate
under `tls/` and the first token in `tokens.json`. The other runtime's
files are removed. The stack runs a FalkorDB container for the code graph
(`--falkordb-image`, default `falkordb/falkordb:v4.22.1`: no published
port, no browser, an append-only file on the volume `clued_falkordb_data`)
and the server with
`CLUED_SERVER_CODE_STORE=mongo` and `CLUED_SERVER_GRAPH` from `graph.env`,
started once FalkorDB is healthy. Three files carry FalkorDB's password,
all mode 0600 and never in the compose file, a command line or the result:
`falkordb.password` (32 random bytes as hex, generated once and kept on
reruns; a kept one must be 16 or more letters and digits, `BadRequest`
otherwise), `falkordb.env` (`REDIS_ARGS=--requirepass <password> --save
--appendonly yes --appendfsync everysec` and `REDISCLI_AUTH=<password>` for the health check) and
`graph.env` (`CLUED_SERVER_GRAPH=redis://default:<password>@falkordb:6379`;
`up.sh` renders `run/graph.env` with FalkorDB's address of that start). It
prints `{"dir", "runtime", "compose_file" (compose only), "proxy", "port",
"server_url", "ca_file", "hosts", "tls", "ca", "ca_fingerprint", "token",
"up", "down", "logs", "health", "graph", "written", "kept", "notes"}`;
`graph` is `generated` or `kept` for FalkorDB's password; `up` starts the
stack, `down` stops it (the data stays),
`logs` shows the server's log. `tls` is `generated`, `kept`, `supplied` (`--no-tls`)
or `none` (`--proxy none`) for the certificates; `ca` is `generated` or `kept` for the CA and `ca_fingerprint`
its SHA-256 (hex). The CA is name-constrained to `hosts` (critical DNS name
constraints, one `/32` or `/128` per address). Without `--force` existing
certificates are kept; `--force` reissues the server certificate and keeps
the CA while it covers every host and has more than 30 days left; `--new-ca`
replaces the CA too. A replaced CA adds a note that every machine trusting
the old one must trust the new one.

`trust` installs the CA (`<dir>/tls/ca.pem`, or `--ca`) in this machine's
trust stores, or takes it out with `--remove`: the macOS login keychain
(`security add-trusted-cert -r trustRoot`), the Windows user Root store
(`certutil -user -addstore Root`), on Linux the system store
(`update-ca-certificates`, `update-ca-trust` or `trust anchor`, the file named
`clued-server-ca-<first 12 hex of the fingerprint>.crt`) and every NSS
database of Chrome (`~/.pki/nssdb`) and Firefox (`cert9.db` profiles,
nickname `clued server CA <12 hex>`). It prints
`{"ca", "subject", "fingerprint", "removed", "steps": [{"store", "commands",
"needs_root", "done", "error"}], "pending", "notes", "url", "verified",
"verify_error"}`. A step with `needs_root` runs when the process is root or
`sudo -n true` succeeds (then each command runs as `sudo -n …`); otherwise,
like a user step that failed, its shell line is added to `pending` (always an
array). `notes` names stores it cannot reach (no `certutil`, no system tool,
an unknown OS). When nothing is pending and it did not remove, it GETs
`<url>/health` (default the stack's `https://localhost:<port>`) with the
system roots alone and sets `verified` (and `verify_error`). `--dry-run`
lists the steps and runs nothing. Exit 0 with pending steps; a CA file that
cannot be read or is not a CA is `NotFound` (exit 4).

`run --events-ring` (`CLUED_SERVER_EVENTS_RING`, default 10000) and
`--events-ring-bytes` (`CLUED_SERVER_EVENTS_RING_BYTES`, default 33554432)
cap the event hub's replay ring, the events a client can resume over;
`--events-queue` (`CLUED_SERVER_EVENTS_QUEUE`, default 256) caps each
stream's live queue, past which the stream reports `stream.gap` (section
7.15). The server builds one hub for every transport and producer; a value
below 1, or a variable that is not an integer, is `BadRequest`, exit 2.
`--events-health-stats` (`CLUED_SERVER_EVENTS_HEALTH_STATS`, a boolean; the
flag wins) adds the hub's counters to the unauthenticated `/health`; it is
off by default because they sum every account's traffic.

`run --code-store` (`CLUED_SERVER_CODE_STORE`) chooses the code store behind
the code transport (section 7.12): `mongo` (the default, and what `server
init`'s stack sets) keeps it in the session config's MongoDB, `memory` (the
default with `--store memory`) in the process, and `off` serves no code
routes (each answers 404). Another value is `BadRequest`, exit 2.

`run --graph` (`CLUED_SERVER_GRAPH`) turns on the code graph: a FalkorDB
URL, `redis://[user:password@]host:port[/db]` (`rediss://` for TLS), or
`memory` (in the process, for tests); empty or `off` leaves it off. The
server then runs the indexer (`codeindex.Service`: each namespaced project's
change log in batches of 500 under a one-minute lease and a cursor, woken by
every commit to the code transport and polling every 2 s, parsed with
`codeparse` and resolved per layer; a consistency check that repairs
drift, hourly, at start and whenever FalkorDB's `run_id` changes, asked
every 10 s once FalkorDB has loaded its data) and serves the graph read routes (section 7.14). Cursors and
leases live in the session MongoDB's `code_index_cursors` under
`--code-store mongo`, and parsed facts in its `code_parses` parse cache
(30-day TTL after last use, shared with `graph rebuild` and `graph
status`); both are in memory otherwise. The URL is not dialled at start:
an unreachable FalkorDB makes the indexer back off (up to 5 minutes, the
cursor not moving) and the routes answer 503. `--graph` with `--code-store
off`, or a value that is none of these, is `BadRequest`, exit 2 (the error
never repeats the URL, which may hold the password).

`graph rebuild` and `graph status` work on the graphs of a running server's
projects, from another process against the same stores: the code stores
and cursors in the session config's MongoDB (`--session-config`,
`CLUED_MONGO_URL`, `CLUED_DB_NAME`) and the FalkorDB of `--graph` (default
`$CLUED_SERVER_GRAPH`; required, `BadRequest` without it).
`--code-store` (default `$CLUED_SERVER_CODE_STORE`, then `mongo`) must be
`mongo` (`BadRequest` otherwise). A project is its namespaced key as the
code store names it (on `server run`, the slug). Each takes the project's
lease, so it never writes while the server's indexer does. `rebuild` drops
each graph and writes it again from the project's current trees, then
moves the cursor to the end of the log; a project leased by another worker
is retried every second until `--wait` (default 2 minutes) runs out, then
`Conflict`, exit 9. It prints `{"ok": true, "result": [{"project", "seq",
"changes", "layers", "files"}]}` (`seq` the new cursor, `changes` the log
entries read past the old one, `layers` and `files` what the graph now
holds, tombstones included). `status` prints `{"ok": true, "result":
[{"project", "seq", "updatedAt", "pending", "pendingMore", "holder",
"leaseUntil", "trees", "layers": [{"layer": {"id", "kind", "parent",
"owner", "ref", "commit", "updated"}, "files", "tombstones", "hash"}],
"check"}]}` (`pending` counts the changes past the cursor, at most 10,000);
`--check` adds `check`: `{"project", "seq", "behind", "layers": [{"layer",
"files", "hash", "graphFiles", "graphHash", "node", "ok"}], "consistent",
"repaired"}`, comparing each layer's file count, file hash and layer node
with the selection of the current trees (a project whose log is ahead of
its cursor is `behind` and not compared), and `--repair` writes the
difference (`--repair` without `--check` is `BadRequest`). A leased
project is `Conflict`, exit 9; an invalid project key `BadRequest`, exit
2; an unreachable FalkorDB or MongoDB `ConnectError`, exit 1; another
failure `StorageError`, exit 10.

`run` reads the machine's plugin config for capture settings but clears its
`serverUrl`, `serverToken` and `serverCaFile`: the server stores what it
receives itself and never relays to another server (or to itself).

`report` prints the activity report as Markdown (`--format json` puts its
structure in the envelope: `period`, `from`, `to`, `sessions` with their
`rows`, `tokens`, `warning`); `digest` prints the stored or generated
digest in the envelope, `--engine none` prints the report, a `---` rule
and the prompt instead and stores nothing, `--force` replaces the stored
digest of the period (not one that has text, where content is left out), and `--show` prints the stored digest or fails with
`NotFound` (section 5.2).

The agent guide block (what the `clued-setup` and `clued-uninstall` skills
and `hooks/uninstall` run):

```
agent-guide add [--file f] [--record-file f] [--dry-run]
agent-guide remove [--record-file f] [--dry-run]
```

`agent-guide add` puts a short block into an agent instruction file. It
starts with the line `<!-- clued agent guide: start -->`, ends with the line
`<!-- clued agent guide: end -->`, and names the clued tools to use and the
public address of `docs/agents/using-clued.md`. Without `--file` the file is
the repository's `AGENTS.md`; its `CLAUDE.md`, else `.claude/CLAUDE.md`, when
there is no `AGENTS.md`; a new `AGENTS.md` when there is none of them; and
outside a repository `${CLAUDE_CONFIG_DIR:-~/.claude}/CLAUDE.md`. It prints
`{"ok": true, "result": {"file", "target", "action", "dryRun", "block"}}`:
`action` is `created`, `appended` (at the end, after one blank line),
`replaced` (an older block, in place) or `unchanged` (the current block is
there; nothing is written or recorded), `target` the file behind a symlink
and `block` the text, with `--dry-run` only. The block takes the line end of
the file's first line; every other byte, the mode and a symlink stay.

Each changed file is listed in `--record-file` (default
`~/.claude/plugins/data/clued/agent-guide.json`): `{"files": [{"path",
"created", "separator"}]}`, `separator` being what was put between the
file's text and the block. `agent-guide remove` takes the block and, when no
text follows it, the separator out of each (whole line ends, LF or CRLF
whichever is there now, and none when the blank line is no longer there),
deletes a file that `add` created
and that holds nothing else (never a symlink), then deletes the record. It
prints `{"ok": true, "result": {"files": [{"file", "target", "action"}],
"dryRun"}}`, `action` being `removed`, `deleted`, `missing` (no such file) or
`absent` (no block in it); without a record `files` is empty.

A file with one marker but not the other, with more than one of either, with
them in the wrong order or not on lines of their own, one in UTF-16, and one
that is not a regular file (for `add` also a dangling symlink) is left as it
is: `Conflict`, exit 9. `remove` still does the other files and keeps the
refused ones, and those it cannot write (`StorageError`, exit 10), in the
record. It then prints the error on stderr as usual and, on stdout, every
file: `{"ok": false, "result": {"files": […], "dryRun"}}`, where a file that
failed has the `action` `failed` and an `error`. `--dry-run` does the same.
Only a record that cannot be read gives no list.

Hooks (`mind-palace hook run --agent claude-code|codex [--background]`)
and the status line command (`mind-palace hook status`) are section 2.6,
as are `hook generate --agent claude-code [--out file]` and
`hook install|check|uninstall --agent codex`. `mind-palace completion
bash|fish|powershell|zsh` prints the shell's autocompletion script.

## 10. The document model

Plans and stories are Markdown files with YAML front matter, kept under
`docs/plans/` and `docs/stories/` by file storage (and under other stores
by the storage plugins). The kinds differ only by flags in `kind/`.
Documents are read with any line endings and handled as LF; the file
store writes a file back with CRLF when its first line ends in CRLF (a
Windows checkout), and with LF otherwise.

- Ids are `NNNN-xxx`: a four-digit sequence and a three-character random
  suffix, for example `0019-v59`. Files are named `<id>-<type>-<slug>.md`;
  `setType` renames the type part and `setTitle --rename` the slug.
- Front matter: `id`, `title`, `purpose` (stories), `type`, `status`,
  `priority`, `effort`, `created`, `updated`, `started` (stories, set when
  the status enters `in_progress`), `completed`, `tags`, `milestone`,
  `due_date`, `planned_start`, `planned_end`, `order`, `assignee`
  (stories), `links`, `progress`, `sessions`. Timestamps are RFC 3339 with
  milliseconds; dates are `YYYY-MM-DD`. The managed fields `id`, `created`,
  `updated`, `completed`, `sessions` (and `started` for stories) cannot be
  patched.
- `sessions`: the ids of the Claude Code sessions that wrote the document
  (each `^[A-Za-z0-9-]{8,64}$`, unique), in the order they first wrote it;
  omitted when empty. A write by the CLI or the `mind-palace` MCP server
  appends the id in `CLAUDE_CODE_SESSION_ID` once (an id of another shape
  is not stamped) when the repository's `sessionIds` allows it (section
  11.2); a read stamps only when it sends a hand edit of a shared project's
  file to the server, and an id already in the list stays whatever
  `sessionIds` says. `create` ignores the field in its
  input, `patchFrontMatter` rejects it (`ImmutableField`) and `update` keeps
  the stored list. The HTTP and WebSocket server, the clued server's store
  API and the GitHub sync stamp nothing.
- `links`: `repo` (`remote`, `local`; stories also `pull_request` and
  `files`), `specs` (each a file path with an extension, an `http://` or
  `https://` URL, or an scp-style `user@host:path` address, the same for
  plans and stories), `web` (label to URL), `plans` and
  `stories` (lists of `[id, relation]`, a story's plan link optionally
  `[id, relation, sections]`).
- `progress`: a map from numbered heading to `{status}`, with a `stories`
  list on a plan's entries; a plan's key is a phase or section (`2`, `1.1`),
  a story's a step at any depth (`2.1.3`). The headings of the body must
  match it (stories reject a body update that orphans a key).
- Statuses: `pending`, `validated`, `ready`, `in_progress`, `complete`,
  `blocked`, `rejected`, `archived`, each with synonyms (`done` for
  `complete`, `approved` for `ready`, …). The default workflow:

  | From | To |
  |---|---|
  | `pending` | `blocked`, `rejected`, `validated` |
  | `validated` | `ready`, `pending`, `blocked`, `rejected`, `archived` |
  | `ready` | `in_progress`, `validated`, `blocked`, `rejected` |
  | `in_progress` | `blocked`, `rejected`, `complete`, `ready` |
  | `blocked` | `pending`, `ready`, `rejected` |
  | `rejected` | `blocked`, `archived`, `pending`, `ready` |
  | `complete` | `archived`, `in_progress` |
  | `archived` | `pending`, `ready` |

  A story cannot become `complete` while an acceptance criterion is open,
  and moves to `complete` on its own when its last step completes.
- Types: plans are `drft`, `dsgn` or `impl`. A design is a `dsgn` plan
  (`drft` while incomplete); `plan create` refuses an `impl` plan that
  links no design: it needs a path in `links.specs` or a `parent` link in
  `links.plans` to a `dsgn` plan (`ValidationError` naming both).
  A `dsgn` plan needs `decisions`, `components`, `testing` and `scope`: in
  the stored Markdown, text under `## Decisions`, `## Design`, `## Testing`
  and `## Scope` (headings, rules and HTML comments are not text), whatever
  template wrote it. `validate` names each part that is missing, and
  `setType` and `patchFrontMatter` refuse to make a plan without one a
  `dsgn` plan. `update` and the other writes do not check the parts, and the
  GitHub sync takes a design that lacks one. Stories are `bugs`, `feat`,
  `impr`, `chor` or `task`, with synonyms such as `bug`, `feature`,
  `refactor`, `chore`. Priority is 0–5 or a label (`P1`, `Critical`);
  effort is `XS` (2 points), `S` (3), `M` (5), `L` (8) or `XL` (13), set by
  name, label or points. All of these are configurable.
- A story's body carries `## Acceptance Criteria` (items `- [ ]`, `- [x]`,
  `- [~]`, optionally prefixed `VERIFY:` or `[MANUAL]`) and an append-only
  `## Work Log` of `### <timestamp> - <entry>` headings.
- The write guard (section 2.6) blocks hand edits of these files; every
  change goes through the operations.

## 11. Configuration files

### 11.1 The plugin config: `~/.claude/plugins/data/clued/config.json`

Per machine, mode 0600 (it holds a token). Defaults, then the file, then
the environment:

| Key | Env | Default | Meaning |
|---|---|---|---|
| `mongoUrl` | `CLUED_MONGO_URL` | `mongodb://localhost:27018` | the local store |
| `dbName` | `CLUED_DB_NAME` | `claude_sessions` | its database |
| `port` | `CLUED_PORT` | `8085` | the daemon's loopback port (the event routes, health; capture data only on Windows; OTLP is refused there) |
| `otlpPort` | `CLUED_OTLP_PORT` | `8087` | the daemon's OTLP receiver, HTTPS on `127.0.0.1` with the certificate under `<config dir>/otlp-tls/` (section 4.1); an invalid value means the default, and a value equal to `port` means 8087 (8088 when `port` is 8087), with a warning |
| `socketPath` | `CLUED_SOCKET_PATH` | `<config dir>/daemon.sock` | the daemon's Unix socket, where local clients send capture data and read the event stream (section 4.1): an absolute path or `~/…` (a relative one is ignored with a warning, for the default) in a folder of its own that is already `0700` and the user's (only the default config folder is tightened); ignored on Windows |
| `projectsDir` | `CLUED_PROJECTS_DIR` | `~/.claude/projects` | where transcripts live |
| `fileHistoryDir` | `CLUED_FILE_HISTORY_DIR` | `~/.claude/file-history` | file-history backups |
| `enabledEnrichers`, `disabledEnrichers` | | `[]` | enricher names or groups to switch on or off |
| `claudeAppConfigPath` | `CLUED_CLAUDE_APP_CONFIG_PATH` | `~/Library/Application Support/Claude/config.json` | where the account id is read |
| `walPath` | `CLUED_WAL_PATH` | `<config dir>/events.wal` | the write-ahead log, where hooks buffer events the daemon or the server did not take: an absolute path or `~/…`. A relative key is ignored with a warning, for the default; a relative variable is refused by the daemon (section 4.1). On Windows an absolute path starts with a drive (`C:/…`) or a share (`//server/share/…`); Git Bash's `/c/…` counts as relative. Its folder must be the user's, writable for the user and not writable by everyone: beside the log clued makes its lock files and event files, and without them no event can wait. Only the log moves: the other state stays in `<config dir>`. Restart the daemon after a change; events still in the old file are not moved |
| `serverUrl` | `CLUED_SERVER_URL` | | remote mode when set |
| `serverToken` | `CLUED_SERVER_TOKEN` | | the bearer token |
| `serverKey` | `CLUED_SERVER_KEY` | | an environment key: with no `serverToken`, the client exchanges it for a short-lived token (section 7.11), cached in `<config dir>/server-token.json` |
| `serverCaFile` | `CLUED_SERVER_CA_FILE` | | extra CA certificate (PEM) |
| `serverInsecure` | `CLUED_SERVER_INSECURE` | `false` | allow `http://` off loopback |
| `primeOnStart` | `CLUED_PRIME_ON_START` | `true` | the `prime` listener of `hook run` adds the prime report to every session start |
| `primeTemplate` | `CLUED_PRIME_TEMPLATE` | `prime` | the context template the `prime` listener renders: a user or built-in one (section 2.6); a value that is not a template name means `prime` |
| `peerGuard` | `CLUED_PEER_GUARD` | `true` | the `peer-guard` listener of `hook run` warns before an edit to a file another live agent edited (section 2.6); the variable takes a boolean or `on`, `off`, `yes`, `no`, and an unreadable value leaves the file's |
| `cloudContext` | `CLUED_CLOUD_CONTEXT` | `true` (absent) | `false` keeps the guidance and the notes that Clued Cloud holds for a repository out of the sessions on this machine: no guidance at a session start (section 2.6, `cloud-settings`) and no section CLOUD NOTES in a context report (section 2.6, `prime`), and neither text in `session repo-settings`. The settings stay, and so does the notice of a value that lets more leave this machine; the variable takes a boolean or `on`, `off`, `yes`, `no`, and an unreadable value leaves the file's |
| `redactAtCapture` | `CLUED_REDACT_AT_CAPTURE` | off (absent); `/clued-setup` writes `true` | Mask secrets before anything captured is written (the local store, or the request to the server): the rules `private-key` (PEM private keys; of one without its `-----END` line, the first line and the text of the key that follows it, when that has 20 characters or more in a row), `api-key` (`sk-…`), `aws-key` (`AKIA…`), `jwt`, `github-token` (`ghp_…`, `github_pat_…`), `slack-token` (`xox?-…`), `url-login` (the login in an address, below), each match replaced by `[REDACTED:<rule>]`, also right after a written escape (below; the escape stays), and `<private>…</private>` spans by `[PRIVATE]`. Spans nest: one runs from its opening tag to the closing tag that pairs with it, spans inside it included, and gives one mark; when no closing tag pairs with it, it runs to the end of the text, also where the text only names the opening tag. A closing tag with no opening tag before it masks nothing and stays, unless it stands in a credential. A tag also counts when signs of it are written as escapes, as in JSON or a program held in the string (the `arguments` of a Codex call, a script): `<` as `\u003c`, `\u{3c}` (with any zeros before it), `\x3c`, `\74` or `\074`, `>` as the same with `3e` and `76`, and the `/` of a closing tag as `\/` or the same with `2f` and `57`; hexadecimal digits in either case, one or more backslashes before each, which are masked with the tag, and each sign in its own way. Nothing is decoded for this, so a span that runs over the end of a string in such a text leaves it invalid. The word `private` counts only as it is, and no percent code or HTML entity counts. An escaped closing tag ends only what an escaped opening tag began: a span that `<private>` opened runs on to the `</private>` that pairs with it among the tags without escapes, or to the end. The rules read a string with a tag in it, a closing tag alone included, in three ways: with the marks in the place of its spans; without its tags but with what they hold, so that a credential with a tag written into it is one again; and as it is, for a rule that matches the signs of a tag. What any of these readings finds is masked at its place in the string, and so is what the spans hold. A match within a span gets the mark of the span, a span within a match that of the rule, and where the two overlap otherwise both marks stand side by side in the order of the text: `https://me:pa<private>ss@host and more</private> tail` becomes `https://[REDACTED:url-login][PRIVATE] tail`. In a line of a patch or a diff (below), what a reading adds to the first is masked line by line, so the line breaks, the signs and the starts of the headers stay. The rules read each string alone, also where a span runs on from an earlier one. A span that its string leaves open runs on through the later strings of the same list, in order, whether or not it is closed there, and each string wholly inside it becomes one `[PRIVATE]`, so the list keeps its length: the strings that are items of the list (the arguments of a command) and the field `text` of the items that are objects (the content blocks of a message or of a tool's result). It also runs on through the `lines` of all hunks of one `structuredPatch`. There the first character of a line (`+`, `-`, a space or `\`) stays, as in `+[PRIVATE]`, and the removed lines and the added ones are read apart, each with the unchanged lines: a line with `-` neither opens nor closes a span for a line with `+`, and an unchanged line is masked when it is private in either. The string `unified_diff`, in which Codex records the change of one file, is read line by line by the same rule, from its first line to its last: its line breaks and its hunk headers (`@@ -a,b +c,d @@`) stay, text after such a header is an unchanged line, and a line that begins with `---` or `+++` is a removed or an added one. No span runs on into it or out of it. It is known by its key alone. The patch that Codex's tool `apply_patch` is called with (`*** Begin Patch`) is read line by line too, in two places, each known by the name of the tool beside it, wherever the object stands and in any order of its fields: `input` beside `name` `"apply_patch"` (the call in a rollout) and `tool_input.command` beside `tool_name` `"apply_patch"` (a hook event). In a `*** Update File:` part its lines are read by the same rule, `@@` stays and text after it is an unchanged line; in an `*** Add File:` part every line is an added one. A blank line and the `***` lines stay, but the name of a file is masked as a text of its own, as it is in `agent_event`. A span ends with the part of its file, so the masked patch has the same files, hunks and line counts. In the script that Codex's tool `exec` is called with, which can call `apply_patch`, a span never ends: everything from the first opening tag to the end of the script becomes one `[PRIVATE]`, whatever closing tags follow, so the rest of the script is not stored; what is before the tag stays. The script is known in the same way: the string `input` beside `name` `"exec"` (the call in a rollout; no hook event holds the script). Any other text that holds a diff or a patch (a patch in a shell command, the output of `git diff`) is read as one text, in which the closing tag of a removed line ends the span for the added lines too. No span runs on from one field of an object to another, to any other field of a block, into or out of a list inside the list, or from one record to the next. An `original` ("Line documents", below) is masked in the same way. Every string of a hook event, transcript and subagent line, text blob, OpenTelemetry attribute and fact read from the lines (the session's title, for one) is masked, and the keys of their objects by the same built-in rules (not by `redactPatterns`, which could match a field's name); a key that is then the same as another one gets ` (2)`, ` (3)`, … in the order of the original keys, so no entry is lost. A written escape is one such as `\n`, `\012`, `\x0A`, `\u003c` or `\U0000000a` in JSON or a program held in a text, or `%0A` in an address (a percent code counts when it holds a digit). `\a` does not count before `sk-`, so a folder or branch written `\ask-…` stays as it is; a Windows folder such as `\nsk-…` does not, when 20 or more letters, digits, `-` or `_` follow `sk-`. A credential right after a terminal colour code, `\cJ`, `\xA` or `\u22` is not recognised. `url-login` masks the user name and password of `scheme://user:password@host`, and what is before the host of an http or https address (`https://token@host`). Scheme, host and path stay: `https://me:secret@host/a.git` becomes `https://[REDACTED:url-login]@host/a.git`. The user name alone of another address (`ssh://git@host`) stays too. Each sign of the address can be written as itself, as an escape (`\/`, `\:`, `\u002f`, `\x2f`) or as a percent code of one to three levels (`%2F`, `%252F`, `%25252F`), also `://` in part: `https:\/\/`, `https\://`, `https%3A%2F%2F`, `https%3A//` and `https:%2F%2F` are all read. A login ends where an address in a text does, so write a password with special characters with their percent codes, as git expects them (`%5C` for a backslash). A password is not recognised when it has one of these as it is: a space, a control or invisible character, `"`, `<`, `>`, `/`, `?`, `#`; a backslash that begins no escape; a `%` before the number of a control character (`%0A`); `&quot;`, `&lt;` or `&gt;`; one of `'`, `` ` ``, `[`, `]` or a punctuation mark that is not ASCII (`§`, `–`), unless an ASCII letter or digit or one of `@!$%*^~_-` follows; or, after one to five digits at its start, which can be a port, one of `,` `;` <code>&#124;</code> `(` `)` `[` `]` `{` `}` `'` `` ` `` or a character that is not ASCII (in an address with percent codes also `&` or `+`). A user name, or a token alone, is recognised when it has only letters, digits and `-._~!$&*+=^%{}`, a token alone only those of ASCII. The `git_branch` of a session is stored as it is; only the link made from it obeys the rules (section 4.7.1). A masked document records the rules that fired under `redacted`. Code sync masks each file's content the same way before hashing and uploading it. `server run` applies its own config's setting to what clients send |
| `redactPatterns` | | `[]` | Extra regular expressions masked with `redactAtCapture` (`[REDACTED:pattern-<n>]`), in texts only, not in the keys of an object; one that does not compile is logged and skipped. They and the built-in rules read a string as it is. A string that is a JSON object under the key `arguments`, `input` or `output`, or as an item or the `text` of an item of a list there (the `arguments` of a Codex call, the `input` of a custom tool, an `output` of older versions), is read in two ways, in each reading of a string with a private tag (above, `redactAtCapture`): as it is, and by the decoded text of each string and key in it that has an escape. What either finds is masked where it stands in the string: a match that begins or ends inside an escape (`\n`, `\u0041`, a surrogate pair) takes all of it, matches that overlap get one mark, that of the longest, and no other byte changes. The object stays valid JSON, unless a match in the string as it is goes over the end of one of the strings in it; such a match that only a private tag brings about is masked string by string, a number in it as a string. The decoded texts are read one by one, so no match in them goes from one into the next. A string that is no valid JSON object, a script for the tool `exec` and JSON that is quoted inside one of the decoded texts are not decoded |
| `excludePaths` | | `[]` | Globs (`filepath.Match`, `~` for the home directory) over a session's cwd and project path; a session in a matching directory, or below one, is never stored: its session record, hook events, lines and blobs are dropped. On the user's machine symlinks are followed, in the directory and in the patterns; a server goes by the names only (section 4.3, "Symlinks"). A server applies it per account: a session excluded for one account is not excluded for another. A transcript or subagent line counts by the folder it names itself (its record's `cwd`, its own `cwd`, its `payload.cwd`, `payload.item.cwd` and `payload.thread_settings.cwd`, the `cwd` of each environment in `payload.state.environments.environments`, and the `workdir` or `working_directory` of a command) and by the `cwd` sent with it, which a Codex line always has (section 11.1): an absolute path, since a relative one matches no absolute glob, or a `file:` address, which is matched as the path it stands for, with `/` between the folders of a Windows path. That includes the address Codex gives a path that has none (`file:///%00/bad/path/<base64>`). A folder in the line that is no absolute path is below the `cwd` sent with it, or without one below the session's `cwd`. An address that cannot be decoded, a relative folder with neither, and a command with an `environment_id` that names no absolute path count as a matching directory, because the folder may be one; without `excludePaths` it changes nothing. So a server applies its own globs to a Codex line without a hook event of its session. One line in a matching directory drops its session's whole batch and, in that process, all that follows of the session from the same account (of one person's store, from any). What was stored before stays. A daemon that was started again knows it from the session's transcript, which it reads before it stores anything of the session, and from the marker that it writes when a hook event named the directory (section 4.3), and a hook in remote mode from the same files and from what earlier hooks found (section 4.4); a server that was started again does not. The daemon stores a session's record a moment after its first event; when a hook event from a matching directory comes in between, the record is still stored if there is none, as the first event made it: its `session_id`, `cwd`, `transcript_path` and time, the account and host, and the git origin and branch of that `cwd`. That is so only when the first event that the daemon saw named a directory that does not match, and not for a Codex session; a server that gets the record after such an event drops it. For a rollout file, the capture of Codex goes by the same folders before it sends a line: it stores nothing more of the session, its hook events included, also in later processes (sections 4.3.1 and 4.4.2). Code sync also matches it against each file's absolute path, and skips a worktree whose root matches, both by the name only |
| `captureContent` | `CLUED_CAPTURE_CONTENT` | `true` (absent) | `false` makes capture metadata-only: transcript and subagent lines and artifact files are not written or sent, hook events lose their content (`session.WithoutContent`: `prompt`, `tool_response`, `message`, `last_assistant_message`, `custom_instructions`, `tool_input` except `file_path`, a `MemorySaved` record's `memory.text`, the `privacy-redact-memory` enrichment) and a session's `title`, `title_kind`, `links` and `user_links` are not set; sessions, event and tool names, ids, file paths, timestamps, models, OpenTelemetry events and limit samples are still captured. In remote mode it is the server's hint, written by `session config-pull` from `GET /api/v1/me/config` and removed when the server sends no boolean; the server enforces its own policy whatever the client sends. `server run` applies its own config's setting to what clients send and serves it to them |
| `captureLinks` | `CLUED_CAPTURE_LINKS` | `true` (absent) | `false` stops the detection of the tickets, pull requests and documents that a session names (section 4.7.1); those the user adds are stored all the same. The variable takes a boolean |
| `ticketProjects` | `CLUED_TICKET_PROJECTS` | `[]` | The ticket projects (`["ACME", "OPS"]`; the variable: `ACME,OPS`) whose bare keys (`ACME-123`) count as tickets. Empty: every key does whose project is not a known other name such as `UTF` or `SHA`. The address of a ticket always counts |
| `codeSync` | `CLUED_CODE_SYNC` | off (absent) | `true` turns on code sync (section 4.4.1): in remote mode, `hook run --background` uploads the source of every git repository Claude Code works in (tracked and untracked-but-not-ignored files, after the deny list, `excludePaths`, `codeSyncExclude` and the capture redaction) to the server's code store. It needs remote mode, and `captureContent: false` turns it off; a repository opts out with `codeSync: false` in its `mind-palace.config.yaml` (section 11.2). The variable takes a boolean (`1`, `true`, `0`, `false`); `session config-pull` writes the server's `codeSync`, `codeSyncMaxFileBytes` and `codeSyncExclude` when it sends them |
| `codeSyncMaxFileBytes` | `CLUED_CODE_SYNC_MAX_FILE_BYTES` | `1048576` | The content cap per file; a larger file is sent as path and size only. The server's `capabilities` limit wins when it is lower. Must be a positive whole number |
| `codeSyncExclude` | | `[]` | Extra globs (`path.Match` syntax) relative to the worktree root kept out of code sync: without a slash a glob matches a file or directory name at any depth (`*.gen.go`, `testdata`), with one it is anchored at the root (`web/dist`); a matching directory excludes everything below it. A glob that does not compile is skipped with a warning |
| `retentionDays` | | `0` (keep) | MongoDB deletes captured documents that many days after they were stored (TTL indexes `retention_ttl` on `created_at`, and on `last_seen` for sessions); `0` drops the indexes |
| `otelEndpoint` | `CLUED_OTEL_ENDPOINT` | (none) | An OTLP/HTTP collector (`http://localhost:4318`; `/v1/traces` is appended unless present). Each session's trace is sent when it ends: by the daemon 5 s after `SessionEnd` is stored or put into the write-ahead log, by `hook run --background` right after its catch-up in remote mode, or by `session otel-export`. The trace: a root span `invoke_agent <agent>`, `claude-code` or `codex` (`gen_ai.operation.name`, `gen_ai.agent.name`, `gen_ai.conversation.id` = the session id, `clued.project_path`, `clued.git_origin`, …), a `turn` span per `UserPromptSubmit` (to the next one or the session's last event; `clued.turn.index`, `clued.prompt.chars`, and `gen_ai.usage.input_tokens`, `output_tokens`, `cache_read.input_tokens`, `cache_creation.input_tokens`, `gen_ai.response.model` from the `usage` enrichment, each message once; the session span holds the totals), an `execute_tool <name>` span per tool use from `PreToolUse` to `PostToolUse` or `PostToolUseFailure` (`gen_ai.tool.name`, `gen_ai.tool.call.id`; a failure has status error and `error.type`), and an `invoke_agent <agent_type>` span per subagent. Resource: `service.name` is that agent. Trace and span ids derive from the account and session, and `<config dir>/otel/<session>.json` records the spans sent, so each span is sent at most once and a resumed session adds only its new spans. A collector that is down costs a log line (the daemon log, or `hook.log`), never a hook; nothing is retried until the session is exported again |
| `otelHeaders` | | `{}` | Headers sent with every OTLP request (`{"Authorization": "Bearer …"}`); secrets, never logged |
| `memory.engine` | `CLUED_MEMORY_ENGINE` | `extract` | the memory engine: `extract`, `claude`, `hosted` or `off` (section 5) |
| `memory.model` | | `haiku` | the `claude` engine's model |
| `memory.maxRunsPerDay` | | `20` | engine calls a UTC day before the rest falls back to `extract`; negative: no cap (the `hosted` engine has none: the cloud's allowance applies) |
| `memory.minPrompts` | | `2` | fewest prompts a session needs for a note |
| `memory.budgetTokens` | `CLUED_MEMORY_BUDGET` | `1500` | the MEMORY bundle's budget (four characters a token) |
| `memory.exclude` | | `[]` | project path globs (the `excludePaths` syntax) whose sessions get no note |
| `planReview.reviewers` | `CLUED_PLAN_REVIEW_REVIEWERS` | `[]` | the reviewers preselected when a plan review is offered (`["codex", "gemini"]`; the variable: `codex,gemini`), shown to the user and never used without asking: `codex`, `claude`, `antigravity`, `openai`, `gemini`, `anthropic`. Loading the file does not check the names. Nothing in `planReview` can be set by `mind-palace.config.yaml` (section 11.2), where it is an unknown key and so an error, and `session config-pull` neither sends it nor takes it from a server |
| `planReview.models` | `CLUED_PLAN_REVIEW_MODELS` | `{}` | the model a reviewer uses instead of its default, by reviewer (`{"<reviewer>": "<model>"}`). The variable, `<reviewer>=<model>` pairs separated by commas, replaces the whole map; a pair without both parts is skipped, and with no usable pair the file's map stays |
| `planReview.timeoutSeconds` | `CLUED_PLAN_REVIEW_TIMEOUT_SECONDS` | (unset) | the time limit of every reviewer, a whole number of seconds. Unset, each reviewer has its own: 900 for `gemini`, 300 for the others. A value that is not positive means unset in the file and is ignored in the variable |
| `planReview.keys` | `OPENAI_API_KEY`, `ANTHROPIC_API_KEY`, `GEMINI_API_KEY` | `{}` | API keys by provider (`openai`, `anthropic`, `gemini`), stored by `plan review-key set`. The provider's own variable, when not blank, wins over the stored key; there is no `CLUED_*` variable. Secrets: never printed, logged or sent to a clued server |
| `statusLine` | `CLUED_STATUS_LINE` | `false` | `register-hooks` makes `hook status` the Claude Code status line, keeping the previous command in `statusline.json` to run after each sample, and puts it back when unset |
| `codexCapture` | `CLUED_CODEX_CAPTURE` | `false` | `true` has the lines of Codex's rollout files stored: by the daemon in local mode (section 4.3.1), by Codex's hooks in remote mode (section 4.4.2), on a server with the capability `transcriptLines`. Off, nothing in `codexSessionsDir` is opened or listed, but by `session backfill --codex`. Codex hook events are captured through `hook install --agent codex` either way (section 2.6). Every daemon that shares the store must know Codex's lines, so upgrade all machines first |
| `codexSessionsDir` | `CLUED_CODEX_SESSIONS_DIR` | `$CODEX_HOME/sessions` (`CODEX_HOME` defaults to `~/.codex`) | where Codex keeps its rollout files. A leading `~` is expanded, and a relative path (`CODEX_HOME` too) is below the home folder, never the daemon's working folder; the default only builds the path, it never stats or creates the folder |
| `modelPrices` | | | Prices for the `usage` estimates, by model id prefix, in US dollars per million tokens: `{"<prefix>": {"input": n, "output": n, "cacheRead": n, "cacheWrite": n, "longPromptTokens": n, "longPrompt": {"input": n, "output": n, "cacheRead": n, "cacheWrite": n}}}` (`cacheRead` defaults to 0.1× `input`, `cacheWrite` to 1.25×; one-hour cache writes always cost 2×; `longPrompt` prices messages whose prompt is over `longPromptTokens`, by default 100,000). The longest matching prefix wins and these come before the built-in table, whose entries match only their own model ids and those ids' dated or platform forms (`claude-opus-4-1-20250805`, Bedrock's `anthropic.claude-sonnet-4-5-20250929-v1:0`, `us.`/`global.` inference profiles and ARNs, Vertex's `claude-opus-4-1@20250805` and publisher paths, a `[1m]` tag, OpenAI's `gpt-5.5-2026-04-23`), never a newer model whose id starts with them; a prefix matches the id as reported or its normalized form (`claude-opus-4-1`) |
| `devRepoPath` | | | read by the shim and `session-start` only: build from this checkout |

Session collections in MongoDB: `sessions`, `hook_events`,
`transcript_lines`, `subagent_lines`, `blobs`. `hook_events` carries indexes
for the `agent_event` projection: `{agent_event.v, _id}` (the fill's scan, a
null equality that finds a missing field), `{account_id, agent_event.kind,
created_at}`, `{account_id, agent_event.tool.files.path}` and `{account_id,
agent_event.tool.kind, created_at desc, _id}` (the `_id` key lets the index
serve `BashEvents`' sort, newest first, ties by `_id`).

**Line documents.** A document of `transcript_lines` or `subagent_lines`
holds the line as the agent wrote it (`line`), its keys, `account_id`,
`host`, `redacted`, `created_at`, `enrichments` and:

| Field | Written by | Read by |
|---|---|---|
| `agent` | the client that sends the line: the agent whose format `line` has (`"codex"`). Absent for Claude Code, whose documents are unchanged: a line sent with `"claude-code"` is stored without it | every read of whole lines and `POST /error-lines`, on a line that has it |
| `agent_line` | the process that stores the line, never a client (it is not in the JSON of a line, and a server computes its own): the short form of the line's neutral record (`session/agentline/record`), its facts without the text `line` holds. `linestore` makes it from the masked line. A line it cannot fully read is stored all the same, with what could be read; its agent and type, each cut at 64 characters, never its content, are logged once per process, for at most 100 types: the lines of all others are counted together. The daemon logs the counts when it stops. A record above 1 MiB of JSON is stored without its `events` and counted the same way | no read of whole lines: `POST /transcript-lines/query`, `POST /subagent-lines/query`, `POST /error-lines`, `GET /sessions/{id}/full` and the `session_full` view leave it out |
| `cwd` | the client, on a line of another agent than Claude Code: the folder the session was in at that line | the session API, which refuses a line of another agent without it (400, section 7.3), and the `excludePaths` check (above); it is not stored, so no read returns it |
| `original` | the client, on a line of another agent than Claude Code: the exact text of the line, whose bytes `line` does not keep (the order of the keys, the spaces, the way a number is written). Redaction masks it in place: the strings and keys that change in `line` change in it in the same way, a key with the number it gets there, and every other byte stays. A store that masks drops an `original` that does not decode to the masked `line`, as one that is not valid UTF-8, and keeps the line | only `POST /transcript-lines/originals`; the reads that leave out `agent_line` leave it out too, and so do the enrichment reads |
| `original_bytes` | the store that masks `original`, when that changes its length: the length before. A store that masks again keeps the number it received | as `original` |

`line`, `agent`, `agent_line`, `original` and `original_bytes` are one unit: every write of a line sets
those it has and removes those it has not; `created_at` and `enrichments`
stay. A line that is too large to store with `original` and `agent_line` is
written without them and `original_bytes` (section 7.3, "Large lines"). A
write that is left out because the line or its session is another
account's (section 7.3) does neither: the line keeps its `agent`,
`agent_line`, `original` and `original_bytes`.

A server from before one of these fields does not know it, and leaves it as
it was when it writes the line again. So after a rollback, a line that the
older server wrote again can have the `original` of its earlier content
beside it, and that text can hold what is masked in `line` since then. The
newer server does not return it: it compares each `original` with the stored
`line` when it is read, and answers one that does not decode to it (nor does
a text that is not JSON) as empty, without `original_bytes`, as for a line
without one. The old text is still stored, and the line has lost its own. So
send every line written during the rollback again through the newer server,
also one that has no `original`: that write sets or removes the whole unit.

Code sync keeps its state in `<config dir>/codesync/` (section 4.4.1); the
server's code collections are listed in section 7.12.

### 11.2 The repository config: `mind-palace.config.yaml`

Per repository (`MIND_PALACE_CONFIG`, the legacy `PLAN_CONFIG`, or `--config` override the location). Without them the first of `mind-palace.config.yaml`, `.yml`, `.json`, `.mind-palace.yaml`, `.mind-palace.json`, `plan.config.yaml`, `.yml`, `.json`, `.plan.yaml`, `.plan.json` found in the working directory or an ancestor (no higher than the home directory) is read; an unknown key is an error, and the legacy top-level `plansDir`, `types`, `statuses`, `workflow`, `priorities` and `efforts` still apply to plans:

```yaml
plans:    {dir: docs/plans,   types: […], statuses: […], workflow: {…}, priorities: […], efforts: […]}
stories:  {dir: docs/stories, types: […], statuses: […], workflow: {…}, priorities: […], efforts: […]}
storage:                     # every store writes fan out to; the first is the primary
  - {name: file, kind: file, enabled: true, options: {dir: …, plansDir: …, storiesDir: …}}   # the default store; `enabled` defaults to true
  - {name: clued-server, kind: clued, options: {url: …, token: … (or key: …), project: …, caFile: …, insecure: …, tokenCache: …}}
server:   {addr: 127.0.0.1:8087}                 # the default of `mind-palace serve`
remote:   {project: github.com__owner__repo}   # overrides the project slug derived from the git origin
codeSync: false                                # keeps this repository out of code sync (section 4.4.1), whatever config.json says
sessionIds: auto                               # auto, always or never: when a write adds the session's id to `sessions` (below)
github:   {branches: active, activeDays: 14, maxBranches: 200}   # the GitHub App's branch policy (below)
```

`sessionIds` (case and surrounding space ignored; another value is an
error) decides whether a write adds its session's id to the document's
`sessions` (section 10). It never removes an id:

| Value | The id is written |
|---|---|
| `auto` (default) | When the files are in no git repository, in one without a remote, or in one whose every remote is known to be private. A remote that is public, internal to an enterprise, or of unknown visibility leaves it out |
| `always` | Always; no remote is asked about |
| `never` | Never |

A clued from before this key, client or server, refuses a config file that
has it as it refuses every unknown key; on a server that is a
`plan_sync_problem`, and the GitHub App syncs none of the repository's plans
and stories until the server is updated.

Under `auto` the client (`repovis.Checker`) reads the fetch and push URLs
of `git remote -v` in the folder the file store keeps the kind's documents
in, not in the working directory, and the URLs in `branch.*.remote`,
`branch.*.pushRemote` and `remote.pushDefault` (`git push -u <url>` names no
remote). That folder decides also when `GIT_DIR`, `GIT_WORK_TREE`,
`GIT_COMMON_DIR`, `GIT_INDEX_FILE` or `GIT_CONFIG` in the environment (a git
hook's) names another repository; only a folder in no repository is unknown
while `GIT_DIR` is set. A github.com remote is asked about with
`gh repo view github.com/<owner>/<name> --json visibility`, all of them at
once and at most 2 s for the whole question. Any other host (GitHub
Enterprise Server and ssh host aliases included), no `gh`, no login, no
access, no answer in time or a git failure is unknown. Every write by a
session asks, before it reads the document or allocates a number, so that it
does not overwrite what is written while it waits. On a shared project it
first compares the files of the document and of the plans it links with their
records (section 7.4), so a hand edit is found before the wait and sent after
it, or refused with `Conflict` when another member wrote the document
meanwhile. A read asks only when it is the one that sends a hand edit of a
shared project's file to the server, which is a write. No failure reaches
the write or a log, but an operation cancelled while it asks ends with a
`StorageError` of the cancellation and reads and writes nothing more.

The answer is kept in `<config dir>/repo-visibility/<hash>.json`
(`{"visibility": "private" | "public" | "unknown", "checkedAt": "<RFC
3339>"}`, 0600, folder 0700; `<hash>` is the first 32 hex digits of the
SHA-256 of `github.com/<owner>/<name>` in lower case, so neither a
credential in the URL nor the repository's name is in it) and used for 24
hours when private, 7 days when public and 15 minutes when unknown.

Every store of the repository gets the same document, so `sessionIds`
decides for the copy on a clued server too, also when the server is the
primary store: the client always keeps files next to it, and copies that
differed would read as edits.

`github:` is read only by the GitHub App sync (`ghsync.ParseRepoConfig`,
from the file on the repository's default branch); the client validates it
(`mind-palace config` fails on a bad value) and ignores it otherwise. Each
key it sets wins over the setting on Clued Cloud's Integrations page, and
an unset key falls back to that page, then to the default:

| Key | Default | Meaning |
|---|---|---|
| `github.branches` | `active` | `active`: the default branch plus every branch with an open pull request from the repository or a push within `activeDays`; `default`: the default branch only; `all`: every branch, the `maxBranches` most recently pushed (case and surrounding space ignored) |
| `github.activeDays` | `14` | How recent a push keeps a branch active; a positive whole number |
| `github.maxBranches` | `200` | The most branches synced under `all`, the default branch included; a positive whole number |

A value out of range makes the file invalid for the sync: code sync from
GitHub is held back and a `plan_sync_problem` is recorded until the file
is fixed. The same sync honours `codeSync: false` and `remote.project`
from the default branch's file, and reads `plans.dir` and `stories.dir`
there to find the documents it mirrors ([docs/github-app.md](docs/github-app.md)).

Storage kinds: `file`, `memory`, `mongodb` (alias `mongo`), `webdav`
(alias `dav`), `firestore`, `clued`, `sqlite` (alias `sqlite3`), `postgres`
(aliases `postgresql`, `pgx`), `mysql` (alias `mariadb`) and `clickhouse`.
`mind-palace stores` lists the configured stores and the registered
plugins.

### 11.3 The settings of repositories: files beside the plugin config

What a machine keeps of the settings that Clued Cloud gives repositories (section 8) is in the folder of `config.json`. Each file has the mode
0600 and is put in place whole, under the lock; the folder `repositories` has 0700. None holds the token: a login is a hash of it, with the address of the server.

| File | What it holds | When it goes |
|---|---|---|
| `repositories/<slug>.json` | The copy for one project: the answer with its texts, the login it is for, the number of the request, when the server last answered and was last asked, and what the user was told of it (`announced`, `guidance_shown`, `asked_session`) | A 401, 403 or 404 of the server empties it, and the answer to another login replaces it. Removed by hand it is fetched again |
| `repositories/<slug>.failed` | The login and the time of a request that brought no answer, when the copy is there and cannot be read | With the next copy that is written |
| `repositories.seq` | The number of the last request, as text. An answer counts only when no later one was written | Removed by hand, it goes on from the highest number of the copies, and a request that runs meanwhile writes nothing (with the exception that section 9 has at `session logout`). Its call goes by the answer all the same, and the next one asks again |
| `repositories.lock` | Nothing; whoever writes one of the others holds it | Never, not at a logout either, which holds it while it removes the others. (On Windows it is there only while it is held) |
| `repositories-allowed.json` | Each yes or no for a checkout: `[{"identity": {…}, "root", "slug", "authority", "allowed", "at"}]` | An entry only when the same question is answered again. Removed by hand, the decisions must be made again |
| `repositories-folders.json` | The folders that the copies exclude, by checkout and project, and the retired ones (section 8, "Excluded folders") | An entry with the last of its folders, or with the first write for another login |

`session logout` removes all but the lock, for whichever login they are, with what a write that was cut off left (`<name>.<digits>.tmp`). In the folder `repositories` it takes only files with these endings, and the folder when nothing else is in it.
In local mode nothing reads any of them.

Every version of clued on the machine reads and writes these files, and two can run side by side, as with two agents that were not updated together. v1.2.122 knows the files, but not the fields that say by which event, in which turn and when the user was told:
`event`, `turn` and `at` of a value in `announced`, and `told` of a retired folder (sections 2.6 and 8). It ignores them, and drops them when it rewrites a file. So:

- A process of v1.2.122 applies a value that loosens as soon as a newer one has recorded that the user was told, also in the event and the turn that told.
- After it has rewritten a copy, a newer process does the same, as the record no longer says what told.
- It goes on excluding a folder that was freed.
- After it has rewritten `repositories-folders.json`, a freed folder is excluded again for every version, until a session start (with Codex the first prompt) or `session repo-settings --accept` names it again.
