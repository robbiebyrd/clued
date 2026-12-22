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
open, and a cloned repository could then run its own binary. (The Codex
plugin's `mcp.json` is the exception: Codex resolves its `./` commands
against the installed plugin folder; see [Codex](#codex).)

## 2. The two servers

clued registers two stdio MCP servers; each is the same binary with other
arguments:

| Server name | Arguments | Tools |
|---|---|---|
| `clued` | `session mcp` | The session tools (`find_sessions`, `search_transcripts`, `search_memory`, `remember`, `prime_context`, `code_search`, and the rest) |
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
  is never offered to Codex; Codex session capture will install its own
  hooks into `~/.codex/hooks.json` and is not built yet.
- `mcp.json`: the same two servers as `.mcp.json`, started as
  `./scripts/clued`. Codex resolves a `./` command against the installed
  plugin folder, never the session's working directory, so a repository you
  open cannot put its own `scripts/clued` in its place. The shim downloads
  the release binary the plugin's version pins, as in Claude Code (into
  `~/.claude/plugins/data/clued/bin/`), so no binary install is needed.

`/mcp` then lists `clued` and `mind-palace` as connected. Codex also reads
the plugin's `skills/` folder.

**Limitation of the plugin install:** Codex starts plugin MCP servers in
the plugin's folder, not in the session's working directory, and tells them
nothing about the session (no working directory, no MCP roots). The tools
that work on "the current repository" (`plan_*`, `story_*`,
`prime_context`, `render_context`) therefore see the plugin's own copy, not
your repository. Until clued can learn the session's directory, register
`mind-palace` in `config.toml` instead (below; a `config.toml` server
starts in the session's working directory) if you want plans and stories of
the repository you work in. The session tools that query the store
(`find_sessions`, `search_transcripts`, `search_memory`, …) are not
affected.

**config.toml.** Add to `~/.codex/config.toml` (user level), one table per
server ([config source](https://github.com/openai/codex/blob/main/codex-rs/config/src/mcp_types.rs);
format read 2026-12-21). `codex mcp add clued -- /path/to/mind-palace session mcp`
writes the same entry for you. Use these with the binary from
[Install the binary](#1-install-the-binary), not together with the plugin's
servers of the same names.

```toml
[mcp_servers.clued]
command = "/home/you/.local/bin/mind-palace"
args = ["session", "mcp"]

[mcp_servers.mind-palace]
command = "/home/you/.local/bin/mind-palace"
args = ["mcp", "--no-session-tools", "--tools", "core"]
```

On Windows write the path as a TOML literal string, `'C:\Users\you\bin\mind-palace.exe'`.

Neither way captures Codex sessions: Codex session capture is planned and
not built yet; there is no date.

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

- **Plans and stories**: every `plan_*` and `story_*` tool, on the repository
  the agent is working in, exactly as in Claude Code
  ([Plans and stories](../README.md#plans-and-stories)), when the server
  starts in the session's working directory (every `config.toml`-style
  registration above; not the Codex plugin, see [Codex](#codex)).
- **Reading sessions Claude Code captured**: the session tools (`find_sessions`,
  `search_transcripts`, `search_memory`, `get_session_context`, `usage`,
  `prime_context` and the rest) read whatever store the machine's config
  points at, so a second agent can search and restore Claude Code's sessions
  and memory.

What does not work: **nothing records the other agent's own sessions**. There
are no hooks, no transcript tailing and no usage or limits for Codex, Cursor,
Gemini CLI or Copilot, so they never show up as sessions of their own. Codex
capture is planned, as an opt-in; it is not built yet and has no date.

## Pointing the servers at a store

The servers read the same per-machine config as the Claude Code plugin,
`~/.claude/plugins/data/clued/config.json`, with `CLUED_*` environment
overrides ([Configuration](../README.md#configuration)). Without the file they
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
