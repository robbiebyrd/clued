# clued in other agents

clued is built as a Claude Code plugin, but its two MCP servers and its
skills are plain open standards, so any agent that speaks MCP over stdio can
use them. This page shows how, one agent at a time. It covers the MCP servers
and the skills only: **it does not set up session capture** for the other
agent (see [What works without capture](#what-works-without-capture)). Codex
has a guide of its own, with capture: [clued in Codex](codex.md).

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

[clued in Codex](codex.md) is the guide: the plugin, which brings these two
servers and the skills, the hooks, and the record of Codex sessions. This
section is the other way to name the servers, without the plugin.

Add to `~/.codex/config.toml` (user level), one table per server
([config source](https://github.com/openai/codex/blob/main/codex-rs/config/src/mcp_types.rs);
format read 2026-12-21, checked with codex-cli 0.179.0). `codex mcp add
clued -- /path/to/mind-palace session mcp` writes the same entry for you. A
server registered here starts in the session's working directory, so every
tool, resources and `watch` included, works on the repository you have open.
Use these with the binary from [Install the binary](#1-install-the-binary),
not together with the plugin's servers of the same names.

```toml
[mcp_servers.clued]
command = "/home/you/.local/bin/mind-palace"
args = ["session", "mcp"]

[mcp_servers.mind-palace]
command = "/home/you/.local/bin/mind-palace"
args = ["mcp", "--no-session-tools", "--tools", "core"]
```

On Windows write the path as a TOML literal string, `'C:\Users\you\bin\mind-palace.exe'`.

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
`clued-prime`, `clued-remember`, `clued-link`, `clued-brainstorm`,
`plan-storage`, and `clued-context`), each with a `SKILL.md`. An agent that
supports Agent Skills picks them up when each folder is copied or symlinked
into one of its skills locations (or when the agent is pointed at the
`skills/` folder, where it has a setting for that).
Skill locations, read 2026-12-21:

| Agent | Skill folders it reads |
|---|---|
| Codex | The plugin's own ([clued in Codex](codex.md)); without the plugin `~/.agents/skills` (user) and `~/.codex/skills`; Codex also reads `.agents/skills` in a repository |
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
  directory or, for the Codex plugin, the directory Codex names in each call
  ([PROTOCOL.md](../PROTOCOL.md#64-the-repository-of-a-tool-call)).
- **Reading sessions Claude Code captured**: the session tools (`find_sessions`,
  `search_transcripts`, `search_memory`, `get_session_context`, `usage`,
  `prime_context` and the rest) read whatever store the machine's config
  points at, so a second agent can search and restore Claude Code's sessions
  and memory.

- **The settings and notes of Clued Cloud** for the repository
  ([what they are](session-capture.md#settings-that-clued-cloud-gives-a-repository)),
  on a linked machine: the servers and commands go by the settings, and the
  report of `prime_context` has the notes. The guidance is not added to a
  session, since that is what a hook does; `session repo-settings` prints it.

On a machine where no agent has clued's hooks nobody tells you two things, so they wait
until you ask: a value that lets more leave this machine than your own, and a
folder that Clued Cloud no longer excludes. Run this in the repository:

```bash
mind-palace session repo-settings --accept
```

It prints both in `accepted` and records that you were told. From the next call
on the values apply and the folders are captured again. Ten folders are named
at most; run it again for the others. When an agent runs it for you, have it show
you `accepted`: nobody else tells you. An agent that runs `--accept` by itself has
accepted for you. Without `--accept` the command changes
nothing. It shows the values that wait, but a folder only once a hook, a command
that stores something or `--refresh` has run in the repository since Clued Cloud
let it go: to see all that waits first, run it with `--refresh`. In a checkout whose project is not from its git
origin the values need your yes, `--allow`, first; the folders do not.

What does not work: **nothing records the other agent's own sessions**. There
are no hooks, no transcript tailing and no usage or limits for Cursor, Gemini
CLI or Copilot, so they never show up as sessions of their own. Codex is the
exception: its sessions are recorded once you turn that on
([clued in Codex](codex.md#4-turn-the-record-on)).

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
