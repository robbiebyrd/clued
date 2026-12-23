<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/clued-icon-light.svg">
    <img src="docs/assets/clued-icon-dark.svg" alt="clued" width="128" height="128">
  </picture>
</p>

# clued

A Claude Code plugin that gives an agent a memory of its own work (its MCP
servers and skills also run in other agents), backed by one
Go binary, `mind-palace`:

- **Session capture.** Every hook event Claude Code emits (all but
  `SessionStart`, which starts the daemon instead of being relayed), every
  transcript line, subagent transcript, tool-result blob and file-history
  backup is mirrored into MongoDB in real time by a local daemon, enriched with
  structured metadata, and searchable from any machine that shares the
  database. A session can be restored to disk elsewhere and resumed. In
  [remote mode](#remote-mode) the same data goes to a clued server over
  HTTPS instead, and the machine needs neither MongoDB nor a daemon.
- **Plans and stories.** Design/implementation plans and issue-tracker
  stories are stored as Markdown with YAML front matter under `docs/plans`
  and `docs/stories`, validated against JSON Schemas, moved through a status
  workflow and linked to each other, with the same operations over a CLI,
  HTTP, WebSockets and MCP.

Both are exposed as MCP tools (to Claude Code the plugin registers them itself;
any MCP client can use them, see [Other agents](#other-agents)). The
plugin is bash hooks, a shim (`scripts/clued`) and the skills; everything
else is the `mind-palace` binary. See [`mind-palace/README.md`](mind-palace/README.md)
for the plan and story service in depth.

## Prerequisites

- [Claude Code](https://claude.ai/code).
- A MongoDB instance for session capture (local, Docker or remote; MongoDB
  4.2 or later, as the live-state write is a conditional pipeline update),
  or a clued server (`mind-palace server run`, see [Remote mode](#remote-mode))
  and a token for it. The setup command walks you through installing a
  MongoDB; plans and stories do not need either.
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
4. Configure: `/clued-setup`. The wizard detects your platform and asks
   where the data goes: a local MongoDB, a clued server in containers on
   this machine, a clued server someone else runs, or Clued Cloud, the
   hosted service at https://clued.cloud. In a Claude Code cloud container
   (Claude Code on the web) it offers only Clued Cloud and a clued server, and
   links the environment instead of the container: `CLUED_SERVER_URL` and
   `CLUED_SERVER_KEY`, an environment key each container trades for a
   token of its own that expires within a day, in the environment's
   settings link every new container without a config file or a browser
   approval
   ([details](docs/server.md#claude-code-cloud-containers)). For a MongoDB it asks how
   to run it (local binary, Docker or remote), installs and starts it,
   installs `mind-palace`, writes `~/.claude/plugins/data/clued/config.json`
   and starts the daemon. For the server in containers it runs
   `mind-palace server init` (the server, its MongoDB and an nginx HTTPS
   front-end under `~/.clued-server`, with a private CA and a first token,
   with Docker or, on a Mac without Docker, Apple Containers), first
   checking that no other stack, clued cloud or daemon holds its ports,
   starts the stack, offers to trust the CA on this machine
   (`mind-palace server trust`: the keychain, the system store, Chrome and
   Firefox) and fills the config from the result, asking before it replaces
   another server's. A developer can run the server from a source checkout
   with the same certificates instead. For a server
   elsewhere it asks for the URL and the token. In both server modes the
   config is written at `0600`, the token is checked with `mind-palace
   session whoami`, the hooks are registered and no daemon starts.
5. Start a new Claude Code session so the MCP servers connect.

Verify (local mode; in remote mode `scripts/clued session whoami` instead of
the health check):

```bash
curl -sf --unix-socket ~/.claude/plugins/data/clued/daemon.sock http://daemon/health && echo "daemon running"
mind-palace session find --limit 3
```

Remove it again with `/clued-uninstall`, which detects what is present and
asks before stopping the daemon (local mode only) or the server stack,
removing the config and downloaded binary, the relay's catch-up state and
log, and (optionally) the MongoDB binaries, the containers and volumes of
the server stack, and the data. It does not remove the plugin itself; finish
with `/plugin uninstall clued@clued` (and `/plugin marketplace remove clued`),
then `/reload-plugins`.

## Other agents

The two MCP servers and the skills also run in Codex, Cursor, Gemini CLI and
VS Code with Copilot, without session capture: see
[`docs/other-agents.md`](docs/other-agents.md) for the binary install and each agent's
config. Codex can also install the skills as a plugin from this repository's Codex
marketplace (`codex plugin marketplace add robbiebyrd/clued`, then
`codex plugin add clued@clued`); its MCP servers still go in
`~/.codex/config.toml`.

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

## Remote mode

Remote mode replaces the MongoDB and the daemon on each machine with one
clued server that several machines (or one cloud container that can only
make HTTPS requests) share: `mind-palace server run` serves the session
transport, the per-project plan and story transport and `/api/v1/whoami`
over HTTPS, every route behind bearer tokens that the operator mints with
`mind-palace server token create --name <name> --project <slug>` and can
revoke or extend (`token revoke`, `token grant`) without a restart. Sessions
are stored under the token's account in the server's MongoDB; plans and
stories are namespaced per project, a slug derived from the repository's git
origin (`github.com__owner__repo`), and the token lists the projects it may
use (`*` for all). Enrichment runs on the server. The server is hosted on a
machine of your own with the Compose stack `mind-palace server init`
generates (the server, `mongo:8` and an nginx front-end that terminates
TLS with a generated CA, name-constrained to the stack's hosts, that
`mind-palace server trust` installs in this machine's trust stores, or
`--proxy none` for a terminator of your own) or from the binary; running it
either way, from a source checkout, next to a local clued cloud, TLS and reverse-proxy setups, token
management and the HTTPS `/mcp` endpoint are described in
[`docs/server.md`](docs/server.md).

A client is in remote mode as soon as `config.json` has `serverUrl` set (or
`CLUED_SERVER_URL` is in the environment); `serverToken` carries the token,
and `/clued-setup` writes the file with mode `0600` for that reason. The URL
must be `https://`; a plain `http://` URL is accepted only for a loopback
host, or with `serverInsecure`. `mongoUrl`, `dbName` and `port` stay in the
file but are not used.

What runs on the client:

| | Local mode (`serverUrl` empty) | Remote mode (`serverUrl` set) |
|---|---|---|
| Storage | MongoDB at `mongoUrl` | The server, over `remotesession` (sessions) and the `clued-server` store (plans and stories) |
| Resident process | `mind-palace session daemon` on its socket and `127.0.0.1:<port>`, started by `session-start` | None |
| Per hook event | `event-relay` POSTs to the daemon's socket, WAL when the socket is missing or the post fails | `event-relay` runs `scripts/clued hook run --agent claude-code --background`: stores the event, pushes the transcript delta and changed artifact files (catch-up state under `~/.claude/plugins/data/clued/catchup/`), replays the WAL and, with `codeSync` on, syncs the worktree's code ([Code sync](docs/code-sync.md)); failures go to `~/.claude/plugins/data/clued/hook.log`; 5 s budget, never fails the hook |
| Session start | Starts or restarts the daemon, then `session backfill` | Relays the SessionStart event, then `session backfill` against the server |
| `check-setup` | Config file and binary present | Also `session whoami`: warns once per session when the server is unreachable, the token is rejected, or the token does not cover this repository's project (with the `server token grant` command to run) |
| Plans and stories | Files in the repository, plus the stores of `mind-palace.config.yaml` | Files stay primary; every write also goes to the server, and `mind-palace sync --from file --to clued-server` reconciles after an outage. A project a Clued Cloud workspace shares is server-primary: the files are copies, and a hand edit of a body is sent to the server by the next `mind-palace` command on that document (see below) |
| Enrichers | In the daemon, from `enabledEnrichers`/`disabledEnrichers` | On the server, from the server's config |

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
