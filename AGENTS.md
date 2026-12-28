# Working in this repository

`clued` is a Claude Code plugin (bash hooks, the `scripts/clued` shim and the
skills at the repository root) plus one Go module, `mind-palace/`, that holds
all the logic: the session-capture daemon, the session MCP tools, the plan
and story service and the clued server. `vscode-extension/` is a side panel
over the same CLI, released on its own.

## Build and test

Everything runs from `mind-palace/` with Go 1.26 (the toolchain downloads
itself; `mise.toml` pins it too):

```bash
cd mind-palace
test -z "$(gofmt -l .)" && go vet ./... && go build ./...
GOOS=windows go vet ./...
go test -race ./...
MIND_PALACE_TEST_MONGODB_URI=mongodb://127.0.0.1:27017 go test -race ./...   # also the MongoDB suites
```

CI runs exactly those commands; run them before pushing. Hook and shim
changes are tested by `go test ./plugin/` (real bash, skipped without `jq`).

## Rules

| Rule | Why and how |
|---|---|
| Plans and stories change only through the `plan_*` and `story_*` MCP tools or `mind-palace plan\|story …`. Never write or edit a file under `docs/plans/`, `docs/stories/` or `docs/superpowers/` by hand. | A hook denies the write and names the tool to use. A design is a `dsgn` plan; the `impl` plan that executes it links it as its parent. [more](docs/agents/working-on-clued.md#plans-and-stories) |
| Every commit is signed off under the DCO (`git commit -s`). | The `DCO` workflow fails a pull request whose author has no matching `Signed-off-by:`. An agent committing as Robbie Byrd adds `Signed-off-by: Robbie Byrd <me@robbiebyrd.com>`. [more](docs/agents/working-on-clued.md#sign-off) |
| Never bump a version or push a `v*` tag by hand. | Every push to main that touches the paths `mind-palace.yml` watches (the module, hooks, skills, scripts, manifests) is a release: CI bumps the patch version in the three manifests and tags it; Markdown-only pushes release nothing. A new minor or major is the only hand bump. [more](docs/agents/working-on-clued.md#releases) |
| Each hook is registered exactly once, in `hooks/hooks.json`, which `mind-palace hook generate --agent claude-code` writes from the listener registry. | A hook registered twice runs twice; a stale file fails a test. New hook logic is a listener in `cli/hook_listeners.go`, never a new script. [more](docs/agents/working-on-clued.md#hooks) |
| Codex's hooks go into `~/.codex/hooks.json` through `hooks/register-hooks --codex` (`mind-palace hook install\|check\|uninstall --agent codex`), never into the plugin. The synchronous listeners of one Codex event add up to 10 s at most. | Every hook is one command, `mind-palace hook run --agent <agent>`, for both agents. Codex kills a hook at its entry's timeout: `TestCodexSyncDeadlinesFitTheEntryTimeout` fails past it. [more](docs/agents/working-on-clued.md#the-codex-adapter) |
| What clued knows of Codex's files and payloads comes from recordings of one pinned version. | Read `mind-palace/session/agents/codex/testdata/README.md` before you change the adapter; record again when the version moves. [more](docs/agents/working-on-clued.md#the-codex-adapter) |
| `gofmt` clean, `go vet` silent, also with `GOOS=windows`. | CI's `lint` job fails on any of them. [more](docs/agents/working-on-clued.md#code-style) |
| Business rules live in `service/`, `session/` and `hookguard/`; `cli/`, `server/` and `sessionmcp` only translate. Behaviour that differs between plans and stories is a flag in `kind/`. | The clued server is a bare transport: it authenticates, namespaces and persists, and holds no plan or story rules. [more](docs/agents/working-on-clued.md#where-rules-live) |
| The plugin config file keeps its existing keys, `serverUrl` and `serverToken` put it in remote mode, and nothing may log the token. | `/clued-setup` writes it with mode `0600`; hooks and every local command reach the daemon over its Unix socket, never its TCP port (Windows, with no Unix socket, is the exception). [more](docs/agents/working-on-clued.md#configuration-and-secrets) |
| MCP tool text stays within Codex's budget: every tool's description and schema, and each server's instructions (120 bytes at most), count against 57,500 bytes in all. | Codex hides a plugin's tools past 64,000 bytes across all plugins and repeats the server instructions in every tool; `TestCodexPluginToolBudget` fails past the limit. Put a rule on the tool it applies to, never in the instructions. [more](docs/agents/working-on-clued.md#mcp-tool-text) |
| PROTOCOL.md changes in the same commit as any entrypoint: a hook, a shim flag, a daemon route, an MCP tool, a server route, a CLI command, a config key. | It is the protocol reference other implementations read. [more](docs/agents/working-on-clued.md#protocol-reference) |

## Map

| Path | What it is |
|---|---|
| `mind-palace/` | The Go module (`github.com/robbiebyrd/clued/mind-palace`); the package map is [`mind-palace/README.md#layout`](mind-palace/README.md#layout) |
| `mind-palace/session/agents/codex/`, `mind-palace/agenthook/codex/` | The Codex adapter: its session files (with the fixtures under `testdata/`) and its hook payloads, `hooks.json` entries and trust hash; Claude Code's are the `claudecode/` folders beside them |
| `hooks/hooks.json`, `hooks/` | Claude Code's hook registrations and the bash hooks (`event-relay`, `session-start`, `check-setup`, `register-hooks`, `otlp-settings`, `remove-remember-listener`, `settings-cleanup`, `uninstall`; `lib/settings.sh`) |
| `scripts/clued` | The shim that locates the `mind-palace` binary (dev checkout, pinned release, PATH, data dir); `scripts/build-binaries.sh`, `release-plan.sh`, `release-bump.sh`, `check-dco.sh`, `eval-codesearch.sh`, `verify-prime.sh`, `verify-codex.sh` beside it |
| `skills/<name>/SKILL.md` | The Agent Skills, also the slash commands `/clued:<name>` |
| `.claude-plugin/plugin.json`, `plugin.json`, `.mcp.json`, `mcp.json`, `.agents/plugins/marketplace.json` | The Claude Code manifest (its `version` names the release), the portable Codex manifest, the two stdio MCP servers for Claude Code and for the Codex plugin, the Codex marketplace |
| `.claude/CLAUDE.md` | Imports this file and adds Claude Code-only notes (a root `CLAUDE.md` fails strict plugin validation) |
| `PROTOCOL.md` | Every entrypoint with its exact JSON, routes, parameters and exit codes |
| `docs/*.md`, `README.md` | The guides for people; README.md is their front door |
| `docs/agents/` | The pages for agents: [`working-on-clued.md`](docs/agents/working-on-clued.md) (layout, conventions, adding things) and [`using-clued.md`](docs/agents/using-clued.md) (how an agent uses clued from any repository) |
| `docs/plans/`, `docs/stories/` | This repository's own plans and stories, managed by `mind-palace` |
| `vscode-extension/` | The VSCode side panel (TypeScript); its own README, tests and semantic-release |

Details for all of the above: [`docs/agents/working-on-clued.md`](docs/agents/working-on-clued.md).
Build, CI and the release job for people: [`docs/development.md`](docs/development.md).

To use clued's tools, memory and plans from any repository, read `docs/agents/using-clued.md`.
