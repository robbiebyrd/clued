# clued in other agents

clued is built as a Claude Code plugin, but its two MCP servers and its
skills are plain open standards, so any agent that speaks MCP over stdio can
use them. This page shows how, one agent at a time. It covers the MCP servers
and the skills only: **it does not set up session capture** for the other
agent (see [What works without capture](#what-works-without-capture)).

Configuration formats below were checked against each vendor's current
documentation on **2026-12-21**. Vendors change these often; if a snippet no
longer loads, the vendor's page wins.

## 1. Install the binary

Everything is the `mind-palace` binary. In Claude Code a shim downloads it;
other agents have no shim, so install it once by hand from the GitHub release
of [robbiebyrd/clued](https://github.com/robbiebyrd/clued/releases) (tag
`v<version>`). The assets are named `mind-palace_<os>_<arch>`, with `.exe` on
Windows, plus a `SHA256SUMS` file:

| Platform | Asset |
|---|---|
| macOS, Intel | `mind-palace_darwin_amd64` |
| macOS, Apple Silicon | `mind-palace_darwin_arm64` |
| Linux, x86-64 | `mind-palace_linux_amd64` |
| Linux, arm64 | `mind-palace_linux_arm64` |
| Linux, 32-bit arm | `mind-palace_linux_arm` |
| Windows, x86-64 | `mind-palace_windows_amd64.exe` |
| Windows, arm64 | `mind-palace_windows_arm64.exe` |

Download the asset and `SHA256SUMS`, verify, and put the binary on your
`PATH` (Linux and macOS shown; `<version>` is the release number, for example
`1.2.41`):

```bash
V=<version>
A=mind-palace_linux_amd64          # the asset for your platform
curl -fLO "https://github.com/robbiebyrd/clued/releases/download/v$V/$A"
curl -fLO "https://github.com/robbiebyrd/clued/releases/download/v$V/SHA256SUMS"
grep " $A\$" SHA256SUMS | sha256sum -c -      # macOS: shasum -a 256 -c -
install -m 0755 "$A" ~/.local/bin/mind-palace  # any directory on your PATH
mind-palace --help
```

On Windows, download the `.exe`, compare `Get-FileHash <file>` with its line
in `SHA256SUMS`, and put it in a folder on your `PATH`. Prefer the release
asset: `go install github.com/robbiebyrd/clued/mind-palace/cmd/mind-palace@latest`
also works, but the module has no `mind-palace/v*` tags, so it builds the
current `main` as a development version, not a release.

In every snippet below, `command` is either the bare name `mind-palace` (when
it is on the `PATH` that the agent itself inherits; desktop apps often do not
inherit your shell's `PATH`) or the **absolute path** to the binary, such as
`/home/you/.local/bin/mind-palace` or `C:\Users\you\bin\mind-palace.exe`.
Prefer the absolute path. Do not use a relative path such as
`./scripts/clued`: an agent may resolve it against whatever repository is
open, and a cloned repository could then run its own binary.

## 2. The two servers

clued registers two stdio MCP servers; each is the same binary with other
arguments:

| Server name | Arguments | Tools |
|---|---|---|
| `clued` | `session mcp` | The session tools (`find_sessions`, `search_transcripts`, `search_memory`, `remember`, `prime_context`, and the rest; the `code_*` tools are listed only when the config names a clued server that has indexed the project) |
| `mind-palace` | `mcp --no-session-tools --tools core` | The plan and story tools (`plan_*`, `story_*`) |

Register either or both. Replace the placeholder path with yours.

### Codex

Two ways: the clued plugin from the repository's Codex marketplace, or the
servers in `~/.codex/config.toml`. Checked with codex-cli 0.179.0
(2026-12-22).

**Plugin.** Add the marketplace and install the plugin:

```bash
codex plugin marketplace add robbiebyrd/clued   # or the path of a checkout
codex plugin add clued@clued
```

(`codex plugin remove clued@clued` and `codex plugin marketplace remove
clued` undo it.) Codex copies the plugin to
`~/.codex/plugins/cache/clued/clued/<version>` and reads three files of it:

- `.agents/plugins/marketplace.json`: the marketplace `clued`, one plugin
  `clued` at the repository root.
- `plugin.json`: the Agent Plugins manifest. Its
  `extensions.com.openai.hooks` is `[]`, so Codex loads **no hooks** from the
  plugin (`/hooks` shows 0 for every event). Claude Code's `hooks/hooks.json`
  is never offered to Codex; Codex's hooks are installed separately, below.
- `mcp.json`: the same two servers as `.mcp.json`, started as
  `./scripts/clued`. Codex resolves a `./` command against the installed
  plugin folder, never the session's working directory, so a repository you
  open cannot put its own `scripts/clued` in its place. The shim downloads
  the release binary the plugin's version pins, as in Claude Code (into
  `~/.claude/plugins/data/clued/bin/`), so no binary install is needed.

`/mcp` then lists `clued` and `mind-palace` as connected. Codex also reads
the plugin's `skills/` folder.

**Codex's cap on plugin tools.** Codex 0.179.0 hides a plugin's MCP tool
whose spec (name, description, input schema and the server's instructions,
which it repeats in every tool's spec) is over 8,000 bytes, and every tool
past 64,000 bytes for all installed plugins together, without a word. So
clued keeps its tool descriptions, parameter descriptions and server
instructions short: `TestCodexPluginToolBudget`
(`mind-palace/plugin/codex_budget_test.go`) starts both servers as
`mcp.json` does inside a plugin cache, counts each tool as Codex does but
never lower (the longer, environment-qualified namespace; the input schema
with Codex's additions and every keyword kept) and fails over 57,500 bytes
for the two servers, which leaves 6,500 for other plugins, or over 120
bytes of instructions for a server. Today that count is about 56,000
bytes, 82 tools; Codex's own count, with its default namespace, is at least
1,100 lower.

**Which repository the plugin's servers act on.** Codex starts a plugin's
MCP servers in the plugin's cache folder, not in your repository, and says
nothing about the session when it starts them. It names the session's
directory on every tool call instead, in the call's `_meta`, so clued's
servers choose the repository per call: they advertise the experimental
capability `codex/sandbox-state` and take the directory Codex then sends
(`codex/sandbox-state` `sandboxCwd`), else the single workspace of the turn
(`x-codex-turn-metadata` `workspaces`), else their own working directory
([PROTOCOL.md](../PROTOCOL.md#64-the-repository-of-a-tool-call)). The plan,
story, prime, context and code tools therefore work on the repository you
have open. A server that finds no directory while it runs in the plugin
cache (a Codex that sends none of this) refuses those tools with an error
that says to register the servers in `config.toml` (below) instead; the
tools over the store (`find_sessions`, `search_transcripts`,
`search_memory`, …) work either way. Resources (`plan://…`) and `watch` are
not offered from the plugin cache: they would show the plugin's copy.

**config.toml.** Add to `~/.codex/config.toml` (user level), one table per
server ([config source](https://github.com/openai/codex/blob/main/codex-rs/config/src/mcp_types.rs);
format read 2026-12-21). `codex mcp add clued -- /path/to/mind-palace session mcp`
writes the same entry for you. A server registered here starts in the
session's working directory, so every tool, resources and `watch`
included, works on the repository you have open without any metadata. Use
these with the binary from [Install the binary](#1-install-the-binary), not
together with the plugin's servers of the same names.

```toml
[mcp_servers.clued]
command = "/home/you/.local/bin/mind-palace"
args = ["session", "mcp"]

[mcp_servers.mind-palace]
command = "/home/you/.local/bin/mind-palace"
args = ["mcp", "--no-session-tools", "--tools", "core"]
```

On Windows write the path as a TOML literal string, `'C:\Users\you\bin\mind-palace.exe'`.

#### Codex hooks (opt-in)

`hooks/register-hooks --codex` (it runs `mind-palace hook install --agent
codex`) writes one entry per event clued listens to (14) into
`~/.codex/hooks.json` (`$CODEX_HOME`), each running the launcher's
`hook run --agent codex` with a 10 s timeout (3 s on `SessionEnd` and
`Interrupt`, the most Codex allows them), after your own entries. Their
content is kept, but the file is rewritten with its formatting normalised
(two-space indent, top-level keys and event names sorted). Every entry runs
the launcher `~/.claude/plugins/data/clued/bin/clued-hook`, which reads the
plugin root from `plugin-root` next to it; every Claude Code session start
rewrites that file, so a plugin update needs no Codex change. If you use only
Codex, with clued installed as a Codex plugin, its MCP servers repair the file
when they start and the folder it names is gone (an update removed it). Hooks
that run before the servers have started still do nothing, and so do the hooks
of a session during which an update removes the folder, until the next session
starts the servers.

The same listeners as in Claude Code answer: the write guard (it checks Codex's
`apply_patch` hunks too), the peer and stop guards, the status review, the
prime report and the capture of the session.

- **Daemon.** In local mode a Codex session start starts the capture daemon
  when none answers, as a Claude Code session start does, so Codex works
  without Claude Code running: the binary comes from the launcher, the
  daemon's output goes to `~/.claude/plugins/data/clued/daemon.log`, and a
  daemon left from an older release or an older dev build is replaced. It is
  not started in remote mode, with `CLUED_NO_CAPTURE=1`, on Windows, or before
  the hooks are installed (no `codex-hooks.json`). Until a daemon answers, events wait in `events.wal`.

- **Trust.** Codex runs a hook only once its definition hash is trusted, so the
  install also writes a `[hooks.state."<key>"]` table with `trusted_hash` per
  entry into `~/.codex/config.toml` (every other byte stays). The command prints
  `notTrusted`, the number of entries left `untrusted` or `modified` afterwards
  (`0` is fine; an `unreachable` launcher is `hook check`'s to report); an
  entry you edited gets no trust row, so Codex asks for its review in `/hooks`.
  The hash is clued's reimplementation of Codex's: `hook check` compares the
  table with that same hash, so it catches a missing, stale or edited row but
  cannot see a Codex that hashes differently (Codex then skips the entry
  silently). The proof is `/hooks` in Codex listing every clued entry as
  Active with no review asked for; check it once after installing.
- **Check.** `mind-palace hook check --agent codex` reports each event as `ok`,
  `missing`, `outdated`, `unreachable` (the launcher's `plugin-root` names no
  clued plugin any more), `untrusted`, `modified` or `foreign` with the next step;
  it exits 0 whatever the states are. `hooks/check-setup` runs it at a Claude
  Code session start when the record `codex-hooks.json` exists and `codex` and
  `jq` are installed, and prints the entries that are not `ok`; the prime
  report's `CLUED` section ends with a `codex hooks:` line (`context prime` and
  the prime listener print it; the `prime_context` MCP tool omits it).
- **Uninstall.** `mind-palace hook uninstall --agent codex` (and
  `hooks/uninstall` and the `clued-uninstall` skill) removes the entries that
  are still as clued wrote them and their trust rows. The record of what was written is
  `<config dir>/codex-hooks.json`.
- Problems of any hook are one line each in `<config dir>/hook.log`; `hook run`
  always exits 0, so a failing listener never blocks Codex.

Registering the MCP servers (above) and installing the hooks are independent.
Without the hooks, no Codex event is captured. The transcripts of Codex sessions
are captured when `codexCapture` is on: in local mode by the daemon, apart from the
hooks; in remote mode by the hooks
([Codex sessions](session-capture.md#codex-sessions)). `mind-palace session backfill
--codex` imports past ones, and `mind-palace session restore <session>` writes the
files of one back for `codex resume`
([Restore a Codex session](session-capture.md#restore-a-codex-session)).

### Cursor

Add to `~/.cursor/mcp.json` (all projects) or `.cursor/mcp.json` (one project)
([MCP docs](https://cursor.com/docs/mcp); format read 2026-12-21):

```json
{
  "mcpServers": {
    "clued": {
      "type": "stdio",
      "command": "/home/you/.local/bin/mind-palace",
      "args": ["session", "mcp"]
    },
    "mind-palace": {
      "type": "stdio",
      "command": "/home/you/.local/bin/mind-palace",
      "args": ["mcp", "--no-session-tools", "--tools", "core"]
    }
  }
}
```

Use the user-level file if you would rather not commit a machine-specific
path into a repository.

### Gemini CLI

Add to `~/.gemini/settings.json` (user) or `.gemini/settings.json` (project)
under `mcpServers`
([MCP server docs](https://github.com/google-gemini/gemini-cli/blob/main/docs/tools/mcp-server.md);
format read 2026-12-21):

```json
{
  "mcpServers": {
    "clued": {
      "command": "/home/you/.local/bin/mind-palace",
      "args": ["session", "mcp"]
    },
    "mind-palace": {
      "command": "/home/you/.local/bin/mind-palace",
      "args": ["mcp", "--no-session-tools", "--tools", "core"]
    }
  }
}
```

Merge the `mcpServers` key into the file if it already has other settings.

### VS Code with GitHub Copilot

Current VS Code documentation reads the portable `mcpServers` format from
`.mcp.json` at the workspace root, or from `~/.copilot/mcp-config.json` for
your user (`$COPILOT_HOME/mcp-config.json` when `COPILOT_HOME` is set)
([MCP configuration reference](https://github.com/microsoft/vscode-docs/blob/main/docs/agents/reference/mcp-configuration.md);
format read 2026-12-21). Prefer the user file, which keeps the absolute path out
of the repository:

```json
{
  "mcpServers": {
    "clued": {
      "type": "stdio",
      "command": "/home/you/.local/bin/mind-palace",
      "args": ["session", "mcp"],
      "tools": ["*"]
    },
    "mind-palace": {
      "type": "stdio",
      "command": "/home/you/.local/bin/mind-palace",
      "args": ["mcp", "--no-session-tools", "--tools", "core"],
      "tools": ["*"]
    }
  }
}
```

The same docs say to use those native destinations "for new Copilot
configurations, not `.vscode/mcp.json` or profile `mcp.json`" (the older
editor-managed `.vscode/mcp.json` has the top-level key `servers`, otherwise
the same fields); it still works for an existing setup.

### Any other MCP client (generic stdio)

Register two stdio servers; whatever the client's file looks like, the
launch lines are these, with the binary's absolute path:

```text
clued:        /home/you/.local/bin/mind-palace session mcp
mind-palace:  /home/you/.local/bin/mind-palace mcp --no-session-tools --tools core
```

No environment variables are needed. The client speaks MCP over the process's
standard input and output.

## 3. Skills

clued's slash commands are also [Agent Skills](https://agentskills.io): the
folders under [`skills/`](../skills) (`clued-setup`, `clued-uninstall`,
`clued-prime`, `clued-remember`, `plan-storage`, and `clued-context`), each
with a `SKILL.md`. An agent that supports Agent Skills picks them up when each
folder is copied or symlinked into one of its skills locations (or when the
agent is pointed at the `skills/` folder, where it has a setting for that).
Skill locations, read 2026-12-21:

| Agent | Skill folders it reads |
|---|---|
| Codex | `~/.agents/skills` (user) and `~/.codex/skills`; Codex also reads `.agents/skills` in a repository |
| Gemini CLI | `~/.gemini/skills` or `~/.agents/skills` (user); `gemini skills link <dir>` links a skill folder |
| VS Code with Copilot | `~/.agents/skills`, `~/.copilot/skills`, `~/.claude/skills` in your home; more through the `chat.agentSkillsLocations` setting |

Link the skills only into a user-level folder, never a repository-level
`.agents/skills`: the skills run `scripts/clued` from the checkout named by
`CLAUDE_PLUGIN_ROOT`, and a repository you clone controls its own `.agents`
folder, so a skill link there could point at a planted binary.

Set the checkout first (an absolute path, symlinks resolved), then link the
skills, for example for Codex or Gemini CLI:

```bash
export CLAUDE_PLUGIN_ROOT=/absolute/path/to/clued
mkdir -p ~/.agents/skills
for s in "$CLAUDE_PLUGIN_ROOT"/skills/*/; do ln -s "$s" ~/.agents/skills/"$(basename "$s")"; done
```

Cursor's skills location is not covered here because it was not checked.

`clued-setup` and `clued-uninstall` begin with Claude Code `!` pre-run lines;
another agent runs those commands itself, with `CLAUDE_PLUGIN_ROOT` set to the
plugin checkout (the skill says so). Their scope is Claude Code's hooks,
daemon and config, so they are of little use for MCP-only setups; the plan,
story and memory skills are the useful ones.

## What works without capture

With the MCP servers registered and no hooks:

- **Plans and stories**: the `plan_*` and `story_*` tools of the `core` set
  (the one Claude Code registers too), on the repository the agent is working
  in, exactly as in Claude Code
  ([Plans and stories](plans-and-stories.md)): the server's working
  directory or, for the Codex plugin, the directory each call's `_meta`
  names ([Codex](#codex)).
- **Reading sessions Claude Code captured**: the session tools (`find_sessions`,
  `search_transcripts`, `search_memory`, `get_session_context`, `usage`,
  `prime_context` and the rest) read whatever store the machine's config
  points at, so a second agent can search and restore Claude Code's sessions
  and memory.

What does not work: **nothing records the other agent's own sessions**. There
are no hooks, no transcript tailing and no usage or limits for Cursor, Gemini
CLI or Copilot, so they never show up as sessions of their own. Codex has
opt-in hooks ([Codex hooks](#codex-hooks-opt-in)), which record its hook events,
and with `codexCapture` on its transcripts are stored too
([Codex sessions](session-capture.md#codex-sessions)).

## Pointing the servers at a store

The servers read the same per-machine config as the Claude Code plugin,
`~/.claude/plugins/data/clued/config.json`, with `CLUED_*` environment
overrides ([Configuration](session-capture.md#configuration)). Without the file they
use a local MongoDB for the session tools and the repository's own
`mind-palace.config.yaml` for plans and stories.

To share a clued server (or [Clued Cloud](https://clued.cloud)) with Claude
Code, put the server's URL and a token in that file
([Remote mode](../README.md#remote-mode), [Client setup](server.md#client-setup)):

```json
{
  "serverUrl": "https://clued.example.com",
  "serverToken": "<token from mind-palace server token create>"
}
```

The token is a secret: create the file with mode `0600` (`chmod 600
~/.claude/plugins/data/clued/config.json`) and never paste it into an agent's
MCP config or a repository. `CLUED_SERVER_URL` and `CLUED_SERVER_TOKEN` set
the same two values from the environment of the agent process. Without
Claude Code, `mind-palace session login` links a machine to a server by
device approval instead of copying a token (see
[Device login](server.md#device-login)).
