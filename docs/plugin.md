# The clued plugin

What `/clued-setup` installs and registers, where the hooks live, how the shim finds the binary, and the hooks the binary itself serves.

## What the plugin installs

| Piece | Role |
|---|---|
| `hooks/hooks.json` | Registers the hooks below for every Claude Code hook event, once each: it is the file Claude Code loads from an installed plugin (a `hooks.json` at the plugin root is never loaded), so no `settings.json` entry is needed (see [Where the hooks are registered](#where-the-hooks-are-registered)) |
| `hooks/check-setup` | SessionStart: prints one system message when the config file (and an environment that names a server) or the `mind-palace` binary is missing, or when a Claude Code cloud container has no server; in remote mode also when the server is unreachable, rejects the token, or the token does not cover this repository's project; in local mode also when Claude Code's telemetry points at the daemon but the system's trust store does not accept the daemon's CA (`CLUED_OTLP_TRUST=off` skips that check); and, when `register-hooks --codex` left its record and `codex` is on the PATH, every Codex hook entry `hook check --agent codex` reports as not ok |
| `hooks/session-start` | SessionStart (async): re-runs `register-hooks --quiet` (the launcher's `plugin-root`, a stale settings mirror), runs `remove-remember-listener` once, rebuilds a dev checkout when `devRepoPath` is set, restarts the daemon when the binary it runs changed, starts `mind-palace session daemon` if its health check fails, sends the SessionStart event through `scripts/clued hook run --agent claude-code --background` (the one event `event-relay` is not registered for), then runs `mind-palace session backfill`. In remote mode, and in a Claude Code cloud container, it starts no daemon: in remote mode the event and the backfill go to the server and `session config-pull` applies the client settings a clued cloud keeps per account (a no-op against a plain server); in a cloud container without a server it does nothing more |
| `hooks/remove-remember-listener` | Run once by `session-start` (a stamp in the data directory) and again by `uninstall`: deletes the `70-clued-ingest.sh` listener older clued versions installed into [claude-remember](https://github.com/Digital-Process-Tools/claude-remember), recognised by its marker line, and touches nothing else (see [Native memory](session-capture.md#native-memory)) |
| `hooks/event-relay` | Every other event: runs `scripts/clued hook run --agent claude-code --background`, whose capture listener POSTs the hook JSON to the daemon's socket (local mode; if the daemon is unreachable the event is appended to a write-ahead log the daemon replays later) or stores it on the server (remote mode); if the binary cannot run, the event waits in a file of its own beside the write-ahead log (`events.wal.<pid>-<random>.event` next to the config file, or beside the file `walPath` or `CLUED_WAL_PATH` names), which the replay of the log takes too; in a Claude Code cloud container with no server it drops the event instead, since that disk is thrown away. At SessionEnd that run also starts `session memory run --session <id>` detached (the session's memory note), at PreCompact the same with `--checkpoint`, unless `memory.engine` is `off` or the session was started with `CLUED_MEMORY=off`; with `CLUED_NO_CAPTURE=1` (a memory engine's own `claude -p`) it exits at once |
| `scripts/clued hook run --agent <agent> [--background]` | The one entry point of the binary's hooks. Without `--background` it runs the synchronous listeners that select the event (write guard, peer guard, stop guard, status review, the settings of Clued Cloud, prime) and prints the agent's reply; with `--background` it runs the capture (local mode: posts to the daemon, falling back on the WAL; remote mode: stores the event on the server, pushes the transcript lines and artifact files written since the previous hook, replays the WAL, syncs the code) and the cache warming. It never fails the hook and logs problems to `hook.log` (see [Hooks served by the binary](#hooks-served-by-the-binary) and [Remote mode](../README.md#remote-mode)) |
| `scripts/clued hook status` | The status line, when the config sets `statusLine: true` (or `CLUED_STATUS_LINE` is on): prints the line (the previous status line command's output, kept in `statusline.json` next to the config file, or `ctx 37% of 1M · 5h 12% · 7d 40% · Fable 5.1`) and records the context window's fill, the five-hour and seven-day usage limits, the model, the Claude Code version and the cost as `LimitsSampled` events, when the sample is worth keeping: the first of the session, a change of a point in the fill or of a usage window, or five minutes since the last one, never within fifteen seconds of it |
| `hooks/register-hooks` | Run by `session-start` on every session start and by `/clued-setup` when `jq` is present: writes the hook launcher `~/.claude/plugins/data/clued/bin/clued-hook` and `plugin-root` next to it (under `$CLAUDE_PLUGIN_DATA` too when set; Codex's entries always run the one in `~/.claude/plugins/data/clued`), removes the clued entries an older clued mirrored into `~/.claude/settings.json`, and sets or restores the status line; `--settings` mirrors every `hooks/hooks.json` registration into `settings.json` through the launcher instead (for running the hooks without the plugin's hooks loaded), `--plugin` removes that mirror, `--codex` also installs the hooks into Codex's `hooks.json`. It ends by running `otlp-settings --keep` |
| `hooks/otlp-settings` | Claude Code's own OpenTelemetry export, in the `env` block of `settings.json`: `--on` (what `/clued-setup` runs, local mode only) points it at the daemon's HTTPS receiver `https://127.0.0.1:<otlpPort>` (8087 by default; `/v1/logs`) with the clued CA as its certificate, records what it replaced in `otlp-settings.json` next to the config file and puts the CA in the system's trust store (`session otlp-trust`); `--off` puts it back and takes the CA out again; `--keep` (every `register-hooks` run) only moves a stale endpoint at the daemon's plain port to HTTPS. It, `register-hooks` and `settings-cleanup` rewrite `settings.json` through `hooks/lib/settings.sh`, which keeps the file's mode, writes a symlink through and leaves the file as it was when `jq` fails (see [Daemon](session-capture.md#running-the-daemon-by-hand)) |
| `hooks/settings-cleanup` | Puts back the status line clued replaced and removes a `settings.json` hook mirror; run by `uninstall` and by `/clued-uninstall` |
| `hooks/uninstall` | Non-interactive cleanup used by `/clued-uninstall` |
| `scripts/clued agent-guide add\|remove` | The one thing setup puts into your own instruction files, and only after you say yes: a block of about ten lines, between `<!-- clued agent guide: start -->` and `<!-- clued agent guide: end -->`, that tells an agent which clued tools to use and links [the guide](agents/using-clued.md). `/clued-setup` names the file and asks each time: the repository's `AGENTS.md`, its `CLAUDE.md` when only that exists, or `~/.claude/CLAUDE.md` outside a repository. Running it again replaces an older block in place. The files are listed in `agent-guide.json` next to the config file, and `/clued-uninstall` and `hooks/uninstall` take the block out of them again, leaving the rest of each file as it is ([PROTOCOL.md](../PROTOCOL.md#9-the-command-line)) |
| `scripts/clued` | Shim that finds and runs `mind-palace` (resolution order below) |
| `.mcp.json` | Two stdio MCP servers: `clued` (`scripts/clued session mcp`, the session tools) and `mind-palace` (`scripts/clued mcp --no-session-tools --tools core`, the core tier of the plan and story tools) |
| `plugin.json`, `mcp.json`, `.agents/plugins/marketplace.json` | The Codex plugin (`codex plugin marketplace add robbiebyrd/clued`, `codex plugin add clued@clued`): the same two MCP servers through `./scripts/clued` and the skills. Codex starts the servers in the plugin's cache folder, so they take the repository of each tool call from the call's `_meta` (they advertise `codex/sandbox-state`; [PROTOCOL.md](../PROTOCOL.md#64-the-repository-of-a-tool-call)) and refuse the repository tools when it names none. Started there, the servers also point the hook launcher's `plugin-root` at their folder when the one it names is gone ([PROTOCOL.md](../PROTOCOL.md#65-the-hook-launchers-plugin-root)). No hooks in the plugin (`extensions.com.openai.hooks` is `[]`; `register-hooks --codex` installs clued's entries into `~/.codex/hooks.json` and trusts them); registering the servers in `~/.codex/config.toml` instead still works; see [`docs/other-agents.md`](other-agents.md#codex) |
| `skills/` | Agent Skills (`skills/<name>/SKILL.md`; front matter `name` and `description`, plus optional `argument-hint` and `disable-model-invocation`). The skills are the slash commands (`/clued:clued-setup`, `-uninstall`, `-prime`, `-remember`, `-link`, `-brainstorm`); `clued-setup` and `clued-uninstall` also carry `agents/openai.yaml` so Codex never runs them implicitly; `clued-context` and `plan-storage` route context and plan storage through the plugin |

Events relayed to the daemon: `PreToolUse`, `PostToolUse`,
`PostToolUseFailure`, `PostToolBatch`, `Notification`, `UserPromptSubmit`,
`UserPromptExpansion`, `SessionEnd`, `Stop`, `StopFailure`, `SubagentStart`,
`SubagentStop`, `PreCompact`, `PostCompact`, `PermissionRequest`,
`PermissionDenied`, `Setup`, `TeammateIdle`, `TaskCreated`, `TaskCompleted`,
`Elicitation`, `ElicitationResult`, `ConfigChange`, `WorktreeCreate`,
`WorktreeRemove`, `InstructionsLoaded`, `CwdChanged` and `FileChanged`.

## Where the hooks are registered

Every hook is registered exactly once. The plugin's `hooks/hooks.json` is
the one registration: Claude Code loads it from the installed plugin and
delivers a hook's `additionalContext` (the prime report) from it, which
`scripts/verify-prime.sh`, run by hand on each release since CI has no
Claude credentials, checks (Claude Code 2.1.300: one
prime report with the plugin's hooks, with a resumed session, with the
settings mirror alone, and after an upgrade that removed an older mirror).
Older clued versions also mirrored the core hooks into
`~/.claude/settings.json` because plugin hook output was reported lost
([anthropics/claude-code#16538](https://github.com/anthropics/claude-code/issues/16538),
closed without a fix and not reproducible on 2.1.300); a hook registered in
both places runs twice, so `register-hooks` now removes that mirror on the
next session start. The clued entries `settings.json` keeps are the status line
(plugins cannot set one) and the OTLP `env` keys that `otlp-settings`
writes.

`register-hooks --settings` writes the mirror back, every registration of
`hooks/hooks.json` with its command run through the launcher
`~/.claude/plugins/data/clued/bin/clued-hook`, which reads the plugin root
from `plugin-root` next to it; every session start rewrites `plugin-root`,
so the entries survive a plugin root that moves (`clued` to `clued~g2`).
Use it only where the plugin's own hooks are not loaded (a checkout used
without installing the plugin, or a Claude Code build where
`verify-prime.sh` shows plugin hook output lost again): with the plugin
installed too, every hook runs twice. `register-hooks --plugin` removes it.

```bash
scripts/verify-prime.sh            # real claude -p sessions; needs Claude credentials
```

## How `scripts/clued` finds the binary

1. When `devRepoPath` is set in the config file, a build of
   `<devRepoPath>/mind-palace`, rebuilt whenever a `.go` file there is newer
   than the binary. This wins over everything below, so plugin developers run
   their own checkout.
2. The release the plugin pins: the `version` in `.claude-plugin/plugin.json`
   names the GitHub release `v<version>`, whose `mind-palace_<os>_<arch>[.exe]`
   asset for the `uname -s` / `uname -m` of this machine is downloaded on
   first use into `~/.claude/plugins/data/clued/bin/releases/v<version>/`
   and verified against the release's `SHA256SUMS`. A plugin update that
   bumps the version fetches the new release. After a download, the copies
   of other releases that were not used for about two days are removed, so
   two checkouts that pin different versions keep both of theirs. Needs
   `curl` or `wget` and `sha256sum` or `shasum`; a failed download is retried
   ten minutes later, not on every hook. Hooks that fire together at session
   start wait up to a minute for the one that holds the download lock.
   `CLUED_RELEASE_URL` points the download at a mirror (`off` disables it).
3. `mind-palace` on the PATH.
4. `~/.claude/plugins/data/clued/bin/mind-palace`, a binary placed there by
   hand (or by `/clued-setup` when the download is not possible).

`scripts/clued --locate` prints the path that would run (exit 1 when nothing
does); `--build-only` runs the dev build alone. The binary that runs gets
`CLUED_PLUGIN_VERSION`, the pinned `version`, in its environment (it names
the release the binary came from and the server image `server init` pins).
When nothing resolves the shim prints how to install the binary and exits 1;
`check-setup` uses `--locate` at
session start and warns when nothing resolves. `session-start` records the
path the daemon was started from and restarts the daemon when that path
changes (a plugin update downloads into a new version directory) or a dev
rebuild happened; relaunch Claude Code to reconnect the MCP servers to the new
build.

## Hooks served by the binary

Every hook of the binary is one command, `scripts/clued hook run --agent
<agent>`: it reads the agent's hook JSON on stdin, runs the listeners that
select the event and prints exactly what the agent expects. The listeners'
rules live in the Go module (`mind-palace/hookguard`, `service.Palace.Review`
and `mind-palace/cli/hook_listeners.go`), not in bash. `hook run` always
exits 0; every problem is one timestamped line in `hook.log` next to the
config file (it replaces the `relay.log` of older versions). In a memory engine's own `claude -p`
(`CLUED_NO_CAPTURE=1`) only the write guard runs. The listeners, in the
order they answer one event:

- **`stop-guard`** (Stop, blocking). When the assistant's last message
  contains a phrase that dodges ownership of a failure ("pre-existing",
  "unrelated to my changes"), calls something a known limitation or future
  work, quits because the session is long, defers work to a next session, or
  asks whether to continue work it was already asked to do ("shall I
  continue"), it answers `{"decision":"block","reason":"STOP HOOK VIOLATION:
  …"}` and the assistant is sent back to work with that correction. Patterns
  are matched case-insensitively, the first match wins, and the guard lets
  the assistant stop once it has already fired this turn
  (`stop_hook_active`), so it never loops. The rule table is in
  `mind-palace/hookguard/stop.go`.
- **`write-guard`** (PreToolUse of `Write`, `Edit`, `MultiEdit`,
  `NotebookEdit`, `Bash`, `EnterPlanMode` and `ExitPlanMode`, blocking).
  Keeps plans and stories under mind-palace's control; the rules are
  described in [Plans and stories are written by
  mind-palace](plans-and-stories.md#plans-and-stories-are-written-by-mind-palace)
  and live in `mind-palace/hookguard/write.go`. A panic inside it denies
  the call (every other listener fails open).
- **`peer-guard`** (PreToolUse on a file write or edit, synchronous, never
  blocking). Before an agent changes a
  file, warns it when another live agent of the same repository edited
  that file in the last 30 minutes: another session of the git origin, in
  any worktree or clone, a subagent of one, or another subagent of the same
  session (the agents launched with the Agent tool collide most often). A
  file is the same file in two worktrees when its path in the repository
  is. The live agents come from the session store (the local MongoDB, or
  the clued server in remote mode), kept for 20 seconds in
  `~/.claude/plugins/data/clued/peers/`; the lookup gets 400 ms (800 ms in
  remote mode), and past that the warning comes from a snapshot at most 2
  minutes old, or the edit proceeds without a word. What another agent
  recorded (paths, directories, host names) is escaped and capped before
  it reaches the warning or the `peers` report. An agent hears about a file at
  most once in 10 minutes. Set `peerGuard` to `false` (or
  `CLUED_PEER_GUARD=off`) to turn it off; the rules are in
  `mind-palace/hookguard/peerguard.go`.
- **`status-review`** (SessionStart; UserPromptSubmit at most once in 30
  minutes per directory). Reviews the plans and stories of the hook's `cwd`
  and, when
  a plan has all of its stories complete or a story has all of its steps
  complete and all of its acceptance criteria done while its status is still
  open, adds context asking the assistant to ask you whether to close them
  (the hook never changes a status itself). A directory without documents
  stays silent. The prompt throttle keeps one timestamp per directory under
  `~/.claude/plugins/data/clued/status-review/`; SessionStart is never
  throttled.
- **`cloud-settings`** (SessionStart; for Codex also UserPromptSubmit; only on a
  machine that is linked to a server). Tells you when Clued Cloud lets more leave this
  machine than your own settings do, which folders are captured again, and asks
  about a checkout whose project is not from its git origin; adds the repository's
  guidance to the agent's context. See
  [Settings that Clued Cloud gives a repository](session-capture.md#settings-that-clued-cloud-gives-a-repository).
- **`prime`** (SessionStart, synchronous, after the two above). Adds
  the prime report (the
  one `/clued-prime` prints) as context when a session starts, resumes, is
  cleared or comes back from compaction, so the branch, open PR, plans,
  stories, last session and build tool are known from the first turn. It is
  cut to what is left of the agent's 10,000-character context limit (the
  longest sections are trimmed first) and collected within 3 seconds; a
  store that is down costs a line, not the session start. Set
  `primeOnStart` to `false` to turn it off.
- **`daemon-start`** (Codex's SessionStart only, background, before the
  capture). Codex has no `session-start` script, so once its hooks are
  installed (the record `codex-hooks.json` exists) its session start starts
  the local daemon the way `hooks/session-start` does: it resolves the
  binary through the launcher (`bin/clued-hook --locate`), stops this
  config's daemon when that binary is not the one `daemon.binary` records
  or was built after the daemon started (a dev checkout, whichever run of
  the shim rebuilt it), finding it by `daemon.pid` and checking it is your
  `mind-palace session daemon`, and starts `bin/clued-hook session daemon`
  detached, in the data folder, its output added to `daemon.log`, when
  nothing answers on the socket. A lock file (`daemon.start.lock`) keeps session starts that run at
  once to one launch. Nothing is started in remote mode, with
  `CLUED_NO_CAPTURE=1`, in a Claude Code cloud container, for a `--config`
  other than the default one, or on Windows (the launcher is a bash script).
- **`capture`** and **`context-warm`** (background: `hook run
  --background`, run by `hooks/event-relay`; the capture on every event, the
  warming on the events that can change a project's context: SessionStart,
  UserPromptSubmit, a PostToolUse that wrote a file or ran a shell command,
  FileChanged, Stop and CwdChanged). The capture stores the event; in remote
  mode it gets 5 seconds end to end (the event, the transcript and artifact
  delta kept under `catchup/` next to the config file, the WAL replay, at
  SessionEnd the session's trace, and last the code sync with what is left,
  at most 3 seconds). The warming keeps the context cache of the event's
  project warm in remote mode (in local mode the daemon warms its own).
- **`old-markers`** (background, at a session's start): in remote mode it removes the
  files that mark sessions of excluded folders, once their transcripts are gone and
  30 days have passed (in local mode the daemon does). The agent does not wait for it.
- **`codex-long-try`** (background, Codex only, after the others): in remote mode it
  gives a transcript line that the capture had no time for up to 60 seconds. Codex
  does not wait for it.
