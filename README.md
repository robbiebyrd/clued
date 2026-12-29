<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/clued-icon-light.svg">
    <img src="docs/assets/clued-icon-dark.svg" alt="clued" width="128" height="128">
  </picture>
</p>


# clued

clued is a Claude Code plugin that gives an agent a memory of its own work.
Every session is captured as it happens (hook events, transcript, commands,
edits, errors, token usage) and can be searched, summarised, restored and
exported; the agent keeps notes and handoffs between sessions; plans and
stories live in the repository as Markdown and change through MCP tools;
and each session starts with a report of where the project stands. One Go
binary, `mind-palace`, does all of it, locally against MongoDB or against
a clued server you host. Its MCP servers and skills also run in Codex,
Cursor, Gemini CLI and VS Code with Copilot.

## Prerequisites

- [Claude Code](https://claude.ai/code).
- A MongoDB instance for session capture (local, Docker or remote; MongoDB
  4.4 or later, the oldest that the Go driver accepts), or a clued server
  (`mind-palace server run`, see [Remote mode](#remote-mode)) and a token for
  it. The setup command walks you through installing a MongoDB; plans and
  stories do not need either.
- `jq` (optional but recommended): the bash hooks use it to read the config
  file and to mirror the hook entries into `settings.json`.
- Nothing else: the `mind-palace` binary is downloaded on first use from the
  GitHub release the plugin pins, pre-built for macOS (Intel and Apple
  Silicon), Linux (amd64, arm64, 32-bit arm) and Windows (amd64, arm64), so
  no Go toolchain is needed (`curl` or `wget` fetches it). On another platform,
  or without access to github.com, install it with
  `go install github.com/robbiebyrd/clued/mind-palace/cmd/mind-palace@latest`
  (and put `$(go env GOPATH)/bin` on the PATH Claude Code inherits) or copy
  a release asset into place; `/clued-setup` covers both.

## Install

1. Add the marketplace: `/plugin marketplace add robbiebyrd/clued`
2. Install the plugin: `/plugin install clued@clued` and pick a scope:

   | Scope | Effect |
   |---|---|
   | **User** | Installs for you across all projects (recommended) |
   | **Project** | Installs for all collaborators in this repo (writes to `.claude/settings.json`) |
   | **Local** | Installs for you in this repo only (writes to `.claude/settings.local.json`) |

3. Reload if prompted: `/reload-plugins`
4. Configure: `/clued-setup`. The wizard detects your platform, asks where
   the data goes (see [Where the data goes](#where-the-data-goes)) and sets
   up that choice.
5. Start a new Claude Code session so the MCP servers connect.

### Where the data goes

`/clued-setup` offers four places. Pick one; the wizard does the rest.

| Choice | What the wizard does |
|---|---|
| **A local MongoDB** | Asks how to run it (local binary, Docker or remote), installs and starts it, installs `mind-palace`, writes the config and starts the daemon. |
| **A clued server in containers on this machine** | Runs `mind-palace server init`, with Docker or, on a Mac without Docker, Apple Containers: the server, its MongoDB, a FalkorDB for the code graph and an nginx HTTPS front-end under `~/.clued-server`, with a private CA and a first token. Checks that nothing else holds the ports, starts the stack, offers to trust the CA and fills the config, asking before it replaces another server's. [Details](docs/server.md#the-container-stack-mind-palace-server-init) |
| **A clued server someone else runs** | Asks for the URL and the token. |
| **Clued Cloud** ([clued.cloud](https://clued.cloud)) | Links this machine with a browser log-in (`mind-palace session login`); no token to paste. [Details](docs/server.md#clued-cloud-linking-without-a-token) |

In every server mode the config is written at `0600`, the token is checked
with `mind-palace session whoami`, the hooks are registered and no daemon
starts. The config file is `~/.claude/plugins/data/clued/config.json` in
every mode.

**In a Claude Code cloud container** (Claude Code on the web) the wizard
offers only Clued Cloud and a clued server, and links the environment rather
than the container: two environment settings, `CLUED_SERVER_URL` and
`CLUED_SERVER_KEY`, let every new container trade the key for a token of its
own (valid a day by default) with no config file and no browser approval.
[Details](docs/server.md#claude-code-cloud-containers)

The wizard can also add a short block to your `AGENTS.md` or `CLAUDE.md`
that tells agents how to use clued. It asks first and writes it only on a yes.

### Verify

In local mode (in remote mode run `scripts/clued session whoami` instead of
the health check):

```bash
curl -sf --unix-socket ~/.claude/plugins/data/clued/daemon.sock http://daemon/health && echo "daemon running"
mind-palace session find --limit 3
```

### Uninstall

Remove it again with `/clued-uninstall`, which detects what is present and
asks before stopping the daemon (local mode only) or the server stack,
removing the config and downloaded binary, the relay's catch-up state and
log, the block setup added to your `AGENTS.md` or `CLAUDE.md`, and
(optionally) the MongoDB binaries, the containers and volumes of the server
stack, and the data. It does not remove the plugin itself; finish
with `/plugin uninstall clued@clued` (and `/plugin marketplace remove clued`),
then `/reload-plugins`.

### Other agents

For an agent other than Claude Code (Codex, Cursor, Gemini CLI, VS Code with
Copilot) the two MCP servers and the skills install by hand, without session
capture except in Codex ([docs/codex.md](docs/codex.md)): see
[docs/other-agents.md](docs/other-agents.md). Codex can also
install the servers and the skills as a plugin from this repository's Codex
marketplace (`codex plugin marketplace add robbiebyrd/clued`, then `codex
plugin add clued@clued`): the servers then start in the plugin's folder and
take the repository of each tool call from the directory Codex names in the
call. To host a clued server for several machines, see
[docs/server.md](docs/server.md).

## A short tour

**Session start.** The plugin's `SessionStart` hooks start the local daemon
(local mode; Codex's session start does too once its hooks are installed)
and inject the prime report: the environment, the clued
config in use, the first lines of README.md, AGENTS.md and CLAUDE.md, the branch and
its divergence from the base branch, the last commits, the diff stat, the
open stories and plans, the last captured session, the linked tickets and
documents and the project's memory bundle, then the build tool it detected. Ask for it again with
`/clued-prime`; `/clued-context` answers one question from the same
collector instead of running ad-hoc shell commands.

**Yesterday.** Ask the agent what it did last time on this project. It
calls `find_sessions`, then `get_session_context` or `get_activities`, and
answers from the capture, not from memory of the conversation. "What did
we decide about X" goes through `search_transcripts` and `search_memory`.

**Memory.** Before it stops, the agent writes a handoff with `remember`
(`/clued-remember` asks for one); the next session starts with it. Notes
and a pinned note work the same way, and clued rolls them up on its own: a
note per day, one for the last 7 days and an archive per month
([docs/memory.md](docs/memory.md)).

**Linked work.** clued links each session to the tickets, pull requests and
documents that your prompts and commands name, and to the stories and plans it
works on; `/clued-link` asks you for the rest. The next session on the branch starts with them
([docs/session-capture.md](docs/session-capture.md#linked-artifacts)).

**From an idea to a design.** `/clued-brainstorm` looks up what clued already
knows about an idea, asks you for the rest one question at a time, and saves
the design as a plan
([docs/plans-and-stories.md](docs/plans-and-stories.md#from-an-idea-to-a-design)).

**Plans and stories.** "Write a plan for X" ends in `plan_create`, not a
loose file: the plan lands under `docs/plans/` with YAML front matter, a
status workflow and links to the stories that implement it; a hook denies
hand edits and names the tool to use. The VSCode side panel shows the same
documents ([docs/plans-and-stories.md](docs/plans-and-stories.md)).

**Where the data lives.** Local mode: sessions in the MongoDB that
`mongoUrl` names, the config at `~/.claude/plugins/data/clued/config.json`,
the daemon on a Unix socket in the same directory. Remote mode: on the clued
server, under the token's account. Plans and stories are always files in the
repository. `mind-palace session find --limit 3` lists what was captured;
`mind-palace session export --session <id> --format html` writes one session
as a page.

## Remote mode

Remote mode replaces the MongoDB and the daemon on each machine with one
clued server that several machines (or a cloud container that can only make
HTTPS requests) share. The server stores sessions under each token's
account, namespaces plans and stories per project (a slug derived from the
repository's git origin) and runs the enrichers itself; `mind-palace server
init` generates a container stack for it and `mind-palace server token
create` mints the tokens. Running a server is [docs/server.md](docs/server.md);
pointing a client at one is [Client setup](docs/server.md#client-setup), and
[What runs on the client](docs/server.md#what-runs-on-the-client) compares
the two modes side by side.

A client is in remote mode as soon as `config.json` has `serverUrl` set (or
`CLUED_SERVER_URL` is in the environment); `serverToken` carries the token,
and `/clued-setup` writes the file with mode `0600` for that reason. The URL
must be `https://`; a plain `http://` URL is accepted only for a loopback
host, or with `serverInsecure`. `mongoUrl`, `dbName` and `port` stay in the
file but are not used.

The session MCP tools (`find_sessions`, `restore_session`, …) and `mind-palace
session …` work the same in both modes, against a server from this client's
release or later. An older server, whose `/capabilities` has no
`agentEvents`, cannot answer the typed file and shell-command rows: there
`file_history` and `search_commands` fail with an error that asks to upgrade
the server, while what uses them only in part goes on without them, with a
note saying why: `get_session_context` (no `top_commands`, a `notes` line),
the prime report's SESSION (`commands: unavailable (…)`), the `peers`
template (`other agents: unavailable (…)`) and the peer guard (no warning,
a line in `hook.log`). `mind-palace session whoami` is the
connectivity probe: it prints the token's name, account and projects, exits
2 when no server is configured and 10 when the server is unreachable or
rejects the token.

## Free and paid

Everything in this repository is free and stays free: the plugin, the
`mind-palace` binary, the local daemon and a self-hosted clued server, with
every session tool, prime, the status line, the guard hooks, redaction,
OpenTelemetry export, restore, export and forget. Self-hosting has no limits
and needs no account.

Clued Cloud (https://clued.cloud) is the optional hosted service. Its free
plan keeps sessions for 30 days and links up to 3 clients and 1 environment
key, with full-text search, two-factor sign-in and the security log. Pro adds
longer retention, unlimited clients and environment keys, hosted AI
summaries and digests (a monthly allowance, then your own Anthropic key),
semantic search, personal analytics, share links and an uncapped export, and
starts with a 14-day free trial (card required). Team and Enterprise add
shared workspaces, SSO and compliance features. Plans, limits and prices are
on https://clued.cloud/pricing, which is the source of truth when this
summary and the page differ.

## Guides

| Page | What it covers |
|---|---|
| **Using clued** | |
| [docs/session-capture.md](docs/session-capture.md) | What is captured, the daemon, the data model, enrichers, the session MCP tools and commands, configuration, live events |
| [docs/memory.md](docs/memory.md) | Notes, handoffs, the pinned note, roll-ups, the engines and `session memory` |
| [docs/plans-and-stories.md](docs/plans-and-stories.md) | Plans and stories: the files, the tools, the workflow, the VSCode side panel |
| [docs/context.md](docs/context.md) | The context collector and the prime report |
| [docs/context-templates.md](docs/context-templates.md) | Writing a context template of your own |
| [docs/code-graph.md](docs/code-graph.md) | The code graph a clued server builds from collected code, and its six tools |
| [docs/codex.md](docs/codex.md) | clued in Codex: the plugin, the hooks, recording, importing and restoring Codex sessions, what differs and what does not work yet |
| [docs/other-agents.md](docs/other-agents.md) | Codex, Cursor, Gemini CLI and VS Code with Copilot |
| [docs/agents/using-clued.md](docs/agents/using-clued.md) | Give this to your agent: every tool, skill and rule, in its terms |
| **Running clued** | |
| [docs/plugin.md](docs/plugin.md) | What the plugin installs, where the hooks are registered, the shim, the hooks the binary serves |
| [docs/server.md](docs/server.md) | Hosting a clued server: the stack, TLS, tokens, device login, client setup, cloud containers |
| [docs/code-sync.md](docs/code-sync.md) | Mirroring a worktree's code to the server (opt-in, remote mode) |
| [docs/github-app.md](docs/github-app.md) | The GitHub App that keeps a server in step with a repository |
| **Developing clued** | |
| [docs/development.md](docs/development.md) | Build, test, CI, the release job and the release binaries |
| [PROTOCOL.md](PROTOCOL.md) | Every entrypoint: hooks, shim, daemon, MCP tools, server routes, CLI, config |
| [AGENTS.md](AGENTS.md) | The rules and map an agent working on this repository reads |
| [docs/agents/working-on-clued.md](docs/agents/working-on-clued.md) | The layout, the conventions behind those rules and how to add a language, a store plugin or an event type |
| [mind-palace/README.md](mind-palace/README.md) | The Go module: the plan and story service, storage plugins, the package map |
| [vscode-extension/README.md](vscode-extension/README.md) | The VSCode side panel |

## Contributing

Issues and pull requests are welcome; [CONTRIBUTING.md](CONTRIBUTING.md)
has the build, the tests and the sign-off rule (every commit carries a
Developer Certificate of Origin sign-off). Report security issues privately
as [SECURITY.md](SECURITY.md) says, never in a public issue.

## License

clued (the plugin, the `mind-palace` binary and Go module, the daemon and
the self-hosted clued server) is licensed under the
[Apache License 2.0](LICENSE); see [NOTICE](NOTICE). Copyright 2026 Space
Hippo, LC. Clued Cloud (clued.cloud) is a separate product under
FSL-1.1-ALv2 and is not part of this repository.

Native memory (`mind-palace/session/memory`, `mind-palace/session/summary`
and the hooks that run them) is clued's own code under the same Apache-2.0
licence; clued ships no code of claude-remember, whose features it was
modelled on, and writes nothing into it.

Contributions are accepted under the Developer Certificate of Origin: sign
off every commit (see [CONTRIBUTING.md](CONTRIBUTING.md#sign-off)).
Licensing questions go to `legal@clued.cloud`; report security issues
privately to `security@clued.cloud` (see [SECURITY.md](SECURITY.md)), never
in a public issue.
