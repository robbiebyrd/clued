# Working on clued

`clued` is a Claude Code plugin (bash hooks, a shim and the skills at
the repository root) plus one Go module, `mind-palace/`, that holds all the
logic: the session-capture daemon, the session MCP tools, and the plan and
story service. `scripts/clued` runs the `mind-palace` binary. The only Node
code is `vscode-extension/`, a VSCode side panel over the `mind-palace` CLI,
released on its own. This page is the long form of the root `AGENTS.md`: the
repository-level layout, every convention in full, and the checklists for
adding things. The packages of `mind-palace/` are mapped once, in
[`mind-palace/README.md#layout`](../../mind-palace/README.md#layout).

## Layout

| Path | What it is |
|---|---|
| `hooks/hooks.json`, `hooks/` | The plugin's hook registrations, generated from the listener registry by `mind-palace hook generate --agent claude-code` (`go generate ./cli`; a test fails when the file is stale) (the only ones: Claude Code loads `hooks/hooks.json`, never a root `hooks.json`) and the bash hooks (`event-relay`, `session-start`, `check-setup`, `register-hooks`, `otlp-settings`, `remove-remember-listener`, `settings-cleanup`, `uninstall`; `lib/settings.sh`, the settings.json write they share) |
| `scripts/eval-codesearch.sh` | Manual, paid run of the code graph evaluation (`mind-palace/eval/codesearch`) in headless `claude -p` sessions per arm; `--verify-only` checks the ground truth without sessions |
| `scripts/verify-prime.sh` | Manual check, on each release, that the prime report reaches the model once with the plugin's hooks, the settings mirror, an upgrade and a resume (real `claude -p` sessions; `plugin/verify_prime_test.go` runs it only with `CLUED_VERIFY_PRIME=1`) |
| `scripts/verify-codex.sh` | Manual check of clued with the real Codex and a stand-in for the model (`mind-palace/plugin/verifycodex`): hooks and trust, capture, prime, write guard, usage, restore, plugin upgrade. Run it when Codex or clued's Codex code changes; `plugin/verify_codex_test.go` runs it only with `CLUED_VERIFY_CODEX=1` |
| `scripts/clued` | Shim that locates `mind-palace` (dev checkout via `devRepoPath`, then the release pinned by `.claude-plugin/plugin.json`'s `version`, downloaded once into `~/.claude/plugins/data/clued/bin/releases/v<version>/`, then PATH, then `~/.claude/plugins/data/clued/bin/mind-palace`); `--locate` prints the choice |
| `mind-palace/session/agents/codex/`, `mind-palace/agenthook/codex/` | The Codex adapter: its session files and its hooks (`## Conventions`, [The Codex adapter](#the-codex-adapter)) |
| `CONTRIBUTING.md`, `SECURITY.md`, `TRADEMARKS.md` | Contributor terms (DCO 1.1 sign-off, `## Sign-off`), private security reports to `security@clued.cloud`, the trademark note; `scripts/check-dco.sh` and `.github/workflows/dco.yml` enforce the sign-off on pull requests |
| `LICENSE`, `NOTICE` | Apache-2.0 (verbatim) and the NOTICE (`Copyright 2026 Space Hippo, LC`), with byte-identical copies in `mind-palace/` so the Go module zip carries them; `plugin/license_test.go` checks both pairs |
| `AGENTS.md`, `.claude/CLAUDE.md` | The agents' entry file (what every agent reads; under 150 lines, the rules first) and Claude Code's file (under 30 lines), which imports it with `@../AGENTS.md` and adds Claude Code-only notes; it lives under `.claude/` because a `CLAUDE.md` at the plugin root fails `claude plugin validate . --strict` (`plugin/license_test.go` runs it when `claude` is installed); `plugin/docs_test.go` keeps the line caps, the import line and the split (no session tool usage in `AGENTS.md`) |
| `.claude-plugin/plugin.json` | The plugin manifest; its `version` names the GitHub release (`v<version>`) whose binaries the shim downloads |
| `scripts/build-binaries.sh` | Reproducible cross-compile of `mind-palace` for 7 platforms plus `SHA256SUMS` into a directory (`dist/` by default, git-ignored); `--target os/arch` builds one (CI's per-target matrix), `--sums DIR` writes the checksums over collected binaries (the release job), `--licenses DIR` saves every linked module's licence with `go-licenses` as `THIRD_PARTY_LICENSES/` and `THIRD_PARTY_LICENSES.tar.gz` (a release asset, and `/usr/share/licenses/clued-server/` in the image; CI's `go-licenses check` refuses forbidden, restricted and unknown licences); never committed |
| `plugin.json`, `mcp.json`, `.agents/plugins/marketplace.json` | The Codex plugin (codex-cli 0.179.0; facts in `mind-palace/session/agents/codex/testdata/README.md`): `plugin.json` is the portable manifest (agent-plugins.org 1.0.0 schema, Codex options under `extensions.com.openai`) and must exist (without it Codex reads `.claude-plugin/plugin.json` as a legacy plugin and loads `hooks/hooks.json`); its `extensions.com.openai.hooks` is `[]`, so Codex loads no hooks from the plugin (Codex hooks go into `~/.codex/hooks.json`, plan 0037-krm); `mcp.json` (required `$schema`, `type` on each server) runs the servers of `.mcp.json` as `./scripts/clued`, which Codex resolves against the plugin folder, never the session cwd (never `${…}` or a bare relative path); plugin MCP servers start with cwd = the plugin folder, so both servers choose the repository of each tool call from the call's `_meta` (`mind-palace/mcprepo`: they advertise the experimental capability `codex/sandbox-state` and take its `sandboxCwd`, else the single `x-codex-turn-metadata` workspace, else their cwd, refused inside a Codex plugin cache; PROTOCOL.md 6.4; `config.toml` registration, `docs/other-agents.md`, still works); `.agents/plugins/marketplace.json` is the marketplace `clued` with the plugin `clued` at `./` and no version; `plugin.json` carries the version of `.claude-plugin/plugin.json` and the release job bumps three (`.claude-plugin/plugin.json`, the root `plugin.json` and `.claude-plugin/marketplace.json`; a version later added to the Codex marketplace is bumped and checked too); `plugin/manifest_test.go` validates `plugin.json` and `mcp.json` against `plugin/testdata/agent-plugins-{plugin,mcp}.schema.json` and checks all of the above |
| `.mcp.json` | The two stdio MCP servers the plugin registers: `clued` (session tools) and `mind-palace` (plan and story tools) |
| `skills/` | Agent Skills (`skills/<name>/SKILL.md`; front matter `name`, `description`, optionally `argument-hint` and `disable-model-invocation`): `clued-setup` and `clued-uninstall` (both `disable-model-invocation: true`, each with an `agents/openai.yaml` that sets `allow_implicit_invocation: false`), `clued-prime`, `clued-remember`, `clued-link`, `clued-brainstorm`, `clued-context` and `plan-storage`; a skill is also the slash command `/clued:<name>`, so no `commands/` folder; `plugin/skills_test.go`; `plugin/brainstorm_skill_test.go` ties `clued-brainstorm` to the plan schema (its checklist has a required row for each part a `dsgn` plan requires), to the tools the plugin's servers serve and to the CLI commands and flags of its Fallbacks table |
| `mind-palace/` | The Go module (`github.com/robbiebyrd/clued/mind-palace`); see its README for the package map |
| `docs/events/asyncapi.yaml` | The AsyncAPI 3 description of the event stream (`/ws`, subprotocol `clued.events.v1`, one message per type); kept in step with the catalogue by a test |
| `Dockerfile.server` | The clued server image (`ghcr.io/robbiebyrd/clued-server`, published by the release workflow); it compiles nothing and copies `mind-palace_linux_<arch>` from `BINARIES` (`dist/` by default) |
| `PROTOCOL.md` | The protocol reference: every entrypoint (hooks, shim, daemon, MCP servers, the server's HTTP API, CLI) with its exact JSON, routes, parameters and exit codes; update it when an entrypoint changes |
| `README.md`, `docs/*.md` | The pages for people; README.md is the front door and its Guides table links every page: `docs/plugin.md` (what the plugin installs, hook registration, the shim, the hooks the binary serves), `docs/session-capture.md` (daemon, data model, enrichers, session tools and commands, configuration, live events), `docs/codex.md` (clued for people who use Codex: setup, what is recorded, import and restore, differences, what does not work yet; the one home of these facts), `docs/memory.md`, `docs/plans-and-stories.md`, `docs/context.md` and `docs/context-templates.md` (the prime report and the templates), `docs/code-sync.md`, `docs/development.md` (build, test, CI, releases) |
| `docs/agents/` | The pages for agents: `working-on-clued.md` (this page) and `using-clued.md` (how an agent uses clued from any repository; self-contained, importable) |
| `.github/workflows/` | `mind-palace.yml` (lint, tests, binaries, image, release; runs only on its `paths`), `docs.yml` (the docs tests on Markdown-only changes), `vscode-extension.yml` (the extension's semantic-release), `dco.yml`, CodeQL |
| `docs/other-agents.md` | Using clued from agents other than Claude Code: the MCP servers in each agent's config (Codex's `config.toml` snippet too; the rest about Codex is in `docs/codex.md`), skills locations, what works without capture |
| `docs/server.md` | Running the clued server (binary, or the container stack from `server init`: Docker Compose, or Apple Containers), tokens, TLS, nginx and other front-ends, the HTTPS `/mcp` endpoint |
| `docs/code-graph.md` | The code graph: layers and views, what the `code_*` tools return, privacy, the languages per plan 0012 and their state, rebuild and checks, FalkorDB in the stack |
| `docs/github-app.md` | The clued GitHub App: permissions, events, claims, branch policy, code, plans and stories sync and conflicts, the activity log, what is stored, uninstall and deletion |
| `vscode-extension/` | VSCode side panel for plans and stories (TypeScript, esbuild, vitest): Plans and Stories trees that group, sort, hide the statuses and types checked in a Show/Hide menu (archived documents apart), advance a status and archive the Complete group, and a webview preview of one document whose checkboxes save with `set-checkbox` (`src/preview/`, `media/`), a Sessions section that filters both trees by the `sessions` front matter field, all through the `mind-palace` CLI (`list`, `config`, `get`, `transitions`, `set-status`, `set-checkbox`, `session find`); checked by `.github/workflows/vscode-extension.yml` and released from main by semantic-release (`release.config.mjs`, `release/vsce.mjs`) to the Visual Studio Marketplace; see its README |
| `docs/assets/` | The clued icon in light and dark (`clued-icon-light.svg`, `clued-icon-dark.svg`), shown above the README's title; the extension's `media/icon.png` (Marketplace), `media/tab-*.png` (preview tab) and `media/clued.svg` (activity bar line art) are drawn from them |
| `docs/plans/`, `docs/stories/` | This repository's own plans and stories, managed by `mind-palace`. The plans tagged `historical` are the design documents and the TypeScript implementation plans that lived under `docs/superpowers/` until December 2026, converted into `dsgn` and `impl` plans; the write guard still denies writes under `docs/superpowers/plans/` and new files under `docs/superpowers/specs/` |

## Conventions

### Code style

Keep `gofmt` clean and `go vet` silent, for Windows too
(`GOOS=windows go vet ./...`); CI fails on any of them. A test file that
uses Unix-only calls (`syscall.Kill`) starts with `//go:build unix`.

A test that needs a port to give away, or one where nothing answers, takes
it from `porttest`, never from a listener it has closed: another process can
get such a port before the test uses it. It checks that nothing answers
only where `porttest.Kept`.

### MCP tool text

Tool descriptions, parameter descriptions and server instructions of both
MCP servers are budgeted for Codex's cap on plugin tools
(`TestCodexPluginToolBudget`, `plugin/codex_budget_test.go`: 57,500 bytes
as Codex counts them at most, 120 bytes of instructions per server): keep
them short, put a rule on the tool it applies to, never in the
instructions (Codex repeats those in every tool). Codex 0.179.0 hides,
without a word, a plugin tool whose spec (name, description, input schema,
server instructions) is over 8,000 bytes and every tool past 64,000 bytes
for all installed plugins together, so the budget leaves 6,500 for other
plugins. The test starts both servers as `mcp.json` does inside a plugin
cache and counts each tool as Codex does but never lower.

### Where rules live

Business rules live in `service/` (plans and stories), `session/`
(capture, with `session/ingest` and `session/catchup` for the relay) and
`hookguard/` (hook decisions); entrypoints (`cli/`, `server/`,
`sessionmcp`) only translate. One exception for now: the rules by which a hook or a command takes a repository's settings are partly in
`cli/` (`hook_repo.go`, `session_repo.go`, `session_strictest.go`, `session_texts.go`) and move to `session/` next. Hooks the binary serves are one command,
`mind-palace hook run --agent <agent> [--background]`, registered in
`hooks/hooks.json` as `"${CLAUDE_PLUGIN_ROOT}/scripts/clued" hook run
--agent claude-code`: it decodes the payload with the agent's adapter
(`agenthook/claudecode`, `agenthook/codex`), runs the listeners of
`App.hookRegistry` in `cli/hook_listeners.go` (sync: `write-guard`,
`peer-guard`, `stop-guard`, `status-review`, `prime`; background:
`daemon-start` (Codex's session start only; the start rules are in
`session/daemonstart`), `capture`, `context-warm`, `old-markers`, `codex-long-try` (Codex only), which `hooks/event-relay`
and `hooks/session-start` run with `--background`) and prints the agent's
encoded reply, bare hook JSON, not the `{"ok": …}` envelope. It always
exits 0 and logs problems to `<config dir>/hook.log` (it replaces the `relay.log` of older versions). `hook generate` writes `hooks/hooks.json`; `hook install|check|uninstall` install, report and remove clued's entries in Codex's `~/.codex/hooks.json`; `hook status` is the status line.

The clued server (`server/auth`, `server/sessionapi`, `server/storeapi`,
`server/projects`, wired in `server/clued.go`) is the bare transport: it
authenticates, stamps the token's account, namespaces by project and
persists; it holds no plan or story rules. Clients open their services
through `clientcfg.Open` so no write misses the server in remote mode.

### The Codex adapter

What Codex writes and sends is known only from recordings of one pinned
version. The facts, with how each was found, are in
[`mind-palace/session/agents/codex/testdata/README.md`](../../mind-palace/session/agents/codex/testdata/README.md);
read it before you change the adapter, and add what you learn there.

| Part | What it does |
|---|---|
| `mind-palace/session/agents/codex` | Reads a rollout, Codex's session file: `codex.go`, `items.go`, `messages.go`, `tools.go` and `refusals.go` give each line its neutral record (`agent_line`; the line itself is stored as Codex wrote it), `limits.go` picks the usage-limits sample, `rollout.go` decides which session and `seq` a file's lines go to and when a file is not stored further. `Capture.Pull` there is the one implementation of PROTOCOL.md 4.3.1, for the daemon, the remote relay and the import; `restore.go` reads what a restore needs of a stored line |
| `mind-palace/agenthook/codex` | Reads and answers a hook call: `codec.go` (payload to neutral event and back), `capability.go` (what Codex honours per event), `patch.go` (the files of an `apply_patch`), `entry.go` (`EntryTimeout`), `trust.go` (`DefinitionHash`, the hash by which Codex trusts an entry) |
| `mind-palace/agenthook/register` | `hook generate` for Claude Code; for Codex the entries in `hooks.json`, their trust rows in `config.toml`, and `hook install\|check\|uninstall` over both |
| `mind-palace/session/daemon/codex.go`, `codexgate.go`, `mind-palace/session/daemonstart` | The daemon's watch over `codexSessionsDir`; what keeps the hook events of excluded sessions out (`ingest.Service.MayStore`); the daemon's start from a Codex session start |
| `mind-palace/session/catchup/codex.go`, `codexstate.go`, `codexlong.go` | Remote mode, where no daemon runs: each Codex hook sends the new lines of the rollouts within 3 s, and keeps on disk how far each file is. What needs longer gets a try of up to 60 s at the end of a hook (`codexlong.go`) (PROTOCOL.md section 4.4.2) |
| `mind-palace/session/backfill/codex.go` | `session backfill --codex`: every rollout under `codexSessionsDir`, as a replay |
| `mind-palace/session/restore/codex.go`, `files.go` | `session restore` and `restore_session` for a Codex session: checks every line and file first, then writes all or nothing and never replaces a file (PROTOCOL.md section 9) |

- **Hooks.** Codex reads its hooks from `~/.codex/hooks.json`, never from the
  plugin. `hooks/register-hooks --codex` writes the launcher and runs
  `mind-palace hook install --agent codex`; `hook check --agent codex` reports
  each entry and `hook uninstall --agent codex` takes them out. `hook install`
  alone writes no launcher, so its entries stay `unreachable` until
  `register-hooks` has run once.
- **Entry timeout.** Codex runs every hook synchronously and kills it after the
  entry's timeout. The synchronous listeners of one Codex event must add up to
  at most `codex.EntryTimeout` (10 s), or
  `TestCodexSyncDeadlinesFitTheEntryTimeout` (`cli/hook_run_test.go`) fails.
  `session.start` uses 9 s (the step that finds the repository's settings 2 s, `status-review` 3 s, `prime` 4 s). The launcher, the
  shim, the decoding and the detached background run need the rest, so leave
  room. Put slow work in a background listener.
- **A change of an entry** (command, timeout, `async`) changes its trust hash. The
  next `register-hooks --codex` writes the new entry and its trust row; a row
  that does not fit its entry makes Codex skip the hook until a review. Keep
  the command stable: anything that moves goes behind the launcher.
- **Fixtures.** `testdata/rollouts/` and `testdata/hooks/` are recordings
  that `testdata/redact.sh` has cleared of user, host, account and paths;
  `testdata/synthetic.txt` holds invented lines for what no recording showed.
  The golden records are rewritten with `go test ./session/agents/codex -run
  TestGoldenRecords -update`; read the diff before you commit it. Record
  again, and check the trust hash in `/hooks`, when the pinned Codex version
  moves.
- **Unknown lines** are stored all the same, and their record notes that the type
  is unknown. A new Codex must never cost a line.

### Document kinds

Document kinds (plan, story) are described in `kind/`; a behaviour that
differs between kinds belongs there as a flag, not as a type switch
elsewhere.

### Store plugins

Store plugins persist what they are given and must pass `store/storetest`;
session stores pass `session/sessiontest`. The remote adapters
(`store/remotestore`, `session/remotesession`) run those suites over
`httptest` against `server/storeapi` and `server/sessionapi`.

### Configuration and secrets

The config file read by the plugin (`~/.claude/plugins/data/clued/config.json`,
`CLUED_*` env overrides) is per machine and must keep its existing keys;
`serverUrl` and `serverToken` (plus `serverCaFile`, `serverInsecure`) put
it in remote mode, so `/clued-setup` writes it with mode `0600` and nothing
may log the token. `mind-palace.config.yaml` is per repository (its
`remote.project` key overrides the project slug on the server). The hooks
detect the mode the same way: `serverUrl` from the file, overridden by
`CLUED_SERVER_URL`. In local mode the hooks and every local command that
posts capture data to the daemon (`/event`, `/publish`) do it over its
Unix socket (`socketPath`, default `<config dir>/daemon.sock`, through
`session.Config.DaemonEndpoint`), never over its TCP port, which another
local user could bind while the daemon is down; only Windows uses TCP.

### Hooks

Each hook is registered exactly once, in `hooks/hooks.json`
(`plugin/hooks_layout_test.go`). `hooks/register-hooks` writes no hook
into `settings.json` by default and removes an older clued's mirror (a
hook registered in both places runs twice); `--settings` mirrors
`hooks/hooks.json` through the launcher
`${CLAUDE_PLUGIN_DATA:-~/.claude/plugins/data/clued}/bin/clued-hook`
(which reads `plugin-root`, so a moved plugin root does not strand it),
for setups where the plugin's hooks are not loaded. Otherwise settings
keep two kinds of clued entries: the status line, and the `env` keys
`hooks/otlp-settings` writes for Claude Code's telemetry to the daemon
(an HTTPS endpoint and clued's CA; what `--on` changed is recorded in
`<config dir>/otlp-settings.json` so `--off` puts it back, and a key the
user set is never overwritten). Every settings write goes through
`hooks/lib/settings.sh` (mode kept, symlink written through, nothing
left on a jq failure). See [plugin.md](../plugin.md#where-the-hooks-are-registered) and
anthropics/claude-code#16538.

### Paths from hook requests

Paths that come from hook requests are validated inline with
`filepath.IsLocal` / `filepath.Clean` + prefix checks (CodeQL needs to see
the guard at the point of use).

### Plans and stories

Do not write under `docs/superpowers/plans/`, do not create files under
`docs/superpowers/specs/`, and do not write or edit the files under
`docs/plans/` and `docs/stories/` by hand: the `write-guard` hook denies
it. A design (a brainstorm's output) is a `dsgn` plan, and the `impl`
plan that executes it links it as `["<id>", "parent"]` in `links.plans`.
Plans for work in this repo are created with the `plan_*`
MCP tools (or `mind-palace plan create`), stories with `story_*`, and both
change through the setters (`plan_setStatus`, `story_setCriterion`, …) or
`plan_update` / `story_update` for the content.

### Sign-off

Every commit is signed off under the DCO (`git commit -s`;
CONTRIBUTING.md#sign-off): the `DCO` workflow (`scripts/check-dco.sh`)
fails a pull request with a commit whose author has no matching
`Signed-off-by:`. An agent committing as Robbie Byrd adds
`Signed-off-by: Robbie Byrd <me@robbiebyrd.com>` alongside the
`Co-Authored-By:` trailer; an agent committing under its own identity
signs off as that identity (what `git commit -s` writes). Security
reports go to `security@clued.cloud` (SECURITY.md), licensing to
`legal@clued.cloud`; the code is Apache-2.0 (LICENSE, NOTICE), the
names and logo are Space Hippo, LC's (TRADEMARKS.md).

### Releases

Releases are automatic; never push a `v*` tag or edit the version for a
patch by hand. `scripts/release-plan.sh` decides what a run releases: a
version in `.claude-plugin/plugin.json` with no release yet (a minor or
major bumped by hand) as it is; on a push to main whose version is
already released, the next patch version; a release with missing assets
is completed. The `version` job runs it first so the `binaries` matrix
stamps that version into the binaries as `remote.Version`. The `release`
job of `.github/workflows/mind-palace.yml` runs on every push to main
after `lint`, `test`, `binaries` and `image` passed, on the latest main: it skips
when a path that `mind-palace.yml` watches changed on main after the pushed
commit (the later push's run releases it; a later push of documents or stories
does not count, `scripts/release-plan.sh --later`), otherwise bumps the
patch version in `.claude-plugin/plugin.json`, the root `plugin.json` and `marketplace.json` (all must agree;
`go test ./plugin/` checks it) and commits that to main as
`Release v<next> [skip ci]` (`scripts/release-bump.sh`; when the push is
rejected because main moved, it takes the new main, asks the plan again,
`--later` included, and pushes again, five tries in all; any other failure of
the push fails the job at once), collects the matrix's binaries
(`scripts/build-binaries.sh --sums`), or rebuilds them in the job when
the plan changed since the builds (a release finished in between took
the version they carry), assembles and pushes
`ghcr.io/robbiebyrd/clued-server:v<version>` (and `:latest`) from the
Linux ones and creates the release `v<version>`, tag included, with the
`mind-palace_<os>_<arch>` assets and `SHA256SUMS` that `scripts/clued`
downloads on first use, plus `THIRD_PARTY_LICENSES.tar.gz`. A manual run of the workflow completes a release
with missing assets but bumps nothing. The job pushes to main with the
workflow's token, so a branch rule that blocks it fails the release.

### Protocol reference

`PROTOCOL.md` is the protocol reference: every entrypoint (hooks, shim, daemon, MCP servers, the server's HTTP API, CLI) with its exact JSON, routes, parameters and exit codes. Update it in the same commit as any entrypoint change; `docs/events/asyncapi.yaml` describes the event stream and a test keeps it in step with the catalogue.

## Adding things

A language for the code graph (`mind-palace/codeparse/`):

1. `codeparse/queries/<lang>/profile.yaml` and `tags.scm` drive the tree-sitter engine for the language; `codeparse/grammars/<lang>.go` registers the grammar (gotreesitter, pure Go).
2. Goldens in `codeparse/testdata/<lang>/` pin the facts the parser emits; `codeparse/queries/README.md` lists the capture names.
3. A rule set for the resolver, when the language family has none yet: `codeindex/resolvers/<family>.go`.
4. `docs/code-graph.md` names the language and its state.

A storage plugin (plans and stories, or sessions):

1. A `store.Store` implementation under `mind-palace/store/<name>store/`, registered as a plugin; it must pass `store/storetest` (the conformance suite).
2. A `session.Store` implementation under `mind-palace/session/<name>session/` must pass `session/sessiontest`.
3. The conformance suite runs against a real server only when its `MIND_PALACE_TEST_*` DSN is set; the in-memory run is unconditional.

An event type (`mind-palace/events/`), all in one commit:

1. A catalogue row (`catalog*.go`), a JSON Schema under `events/schemas/v1/` (`$id` = `dataschema`), a golden under `events/testdata/golden/`.
2. An AsyncAPI message in `docs/events/asyncapi.yaml` (a test keeps it in step with the catalogue).
3. A row in PROTOCOL.md section 7.15.

A hook behaviour: a listener in `mind-palace/cli/hook_listeners.go` (sync or background, priority, timeout), with its rules in `hookguard/`; then `go generate ./cli` (`mind-palace hook generate --agent claude-code`) rewrites `hooks/hooks.json`. The synchronous listeners of one Codex event must fit Codex's [entry timeout](#the-codex-adapter).

A reviewer for `plan review` (`mind-palace/planreview/`), all in one commit (`runfile.go`, which keeps the reviews of a run for `--results`, needs no change for it):

1. For a CLI, try it out first, without a terminal, and record in `planreview/testdata/README.md` its version, flags, output, exit codes, how a login shows offline and which files it can read, with redacted fixtures beside it. What was not seen is marked as not observed.
2. `planreview/<name>.go` implements `Reviewer`, with `<name>_test.go` beside it: a fake executable on `PATH` for a CLI, `httptest` for an API. `Model` returns the model that `Review` uses when none is named; the digest of a dry run binds it. A reviewer whose text can go to somebody else than its company implements `redirectable` (`destination.go`), and `Review` sends nothing when it finds another provider than `Request.Provider`. No test contacts a provider or runs an installed CLI.
3. In `settings.go` the `Name*` constant and its case in `Kind`, one in `TimeLimit` when 5 minutes is not the right limit, and a `Company*` and `Provider*` constant when they are new; one line in `All` (`reviewers.go`), in the order of the `Name*` constants. A new key provider also goes into `PlanReviewProviders` and `PlanReviewKeyEnv` (`session/plan_review.go`).
4. `Check` contacts nobody, unless that is the only way to tell a login that ran out from none (`antigravity`), and sends nothing of a plan in any case. It gives a reason and, where a command helps, the `Fix`; a reviewer that can read more than the text it is sent, or whose provider's terms matter to the user, has a `Notice`. A CLI whose confinement can be tried without a model and does not hold is `StateNotConfined`; `Review` then starts it only with `Request.Unconfined`, and sets `Answer.Warning`.
5. `Review` sends the prompt once, neither retries nor cuts it, and returns soon after its context is done. A CLI goes through `runCLI`, in the folder `Request.Dir` (an empty one, or the repository with `--repository`; `Run` decides, the adapter does not), with the prompt on stdin and its environment from `childEnv`, which drops every variable that looks like a secret apart from those you name: the CLI's own login variables, only when it has no stored login, with the `Notice` naming them (`loginNotice`) and their values taken out of its output (`cliResult.hide`); an API goes through `apiCall.post`.
6. Failures are mapped to `ErrRefused`, `ErrUnauthorized`, `ErrRateLimited`, `ErrTooLarge` and `ErrInvalidAnswer` (from `ParseAnswer`). No error text holds a key, the prompt or a response body.
7. `Usage` counters do not overlap: take cached tokens out of `InputTokens` when the provider counts them in it, and count reasoning as output. Set the model and the usage also beside an error.
8. PROTOCOL.md (section 9, and `planReview` in 11.1), the reviewers' table in [plans-and-stories.md](../plans-and-stories.md#who-receives-what) and the names in [session-capture.md](../session-capture.md#configuration).

## Build, test, CI and release

The commands are in `AGENTS.md`; CI, the shards, the extension's release and the plugin release job are described for people in [development.md](../development.md) and its [Release binaries](../development.md#release-binaries) section.
