---
id: 0039-u8z
title: 'Documentation in two trees: README.md for people, AGENTS.md for agents'
type: dsgn
status: complete
priority: "2"
effort: L
created: "2026-12-23T03:13:35.752Z"
updated: "2026-12-23T04:30:42.595Z"
completed: "2026-12-23T04:30:42.595Z"
tags:
  - docs
  - agents
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
sessions:
  - 7d27cf17-fb92-477e-b060-e69bfbeb42bb
---

# Documentation in two trees: README.md for people, AGENTS.md for agents

## Summary

**Goal:** A person opens README.md and finds how to install, use, operate and contribute to clued; an agent working on this repository opens AGENTS.md and finds only what that work needs; an agent that wants to use clued as a tool opens one separate page for that; every page in both trees is accurate against the code on `main` and nothing an entrypoint does is undocumented.

**Problem:** README.md (1085 lines) mixes the user guide with daemon internals, the data model, enrichers and release mechanics, so a person installing clued reads past 800 lines they do not need. `.claude/CLAUDE.md` (242 lines) is the only agent instruction file, is Claude Code-only, and 70 of its lines are a layout table that overlaps the package map in `mind-palace/README.md`; there is no AGENTS.md, so Codex and other agents working in the repository get no instructions, and nothing tells an agent in any repository how to use clued as a tool beyond the skills and tool descriptions. Pages have lagged the code before (the hooks moved from `hook relay` to `hook run --background` in v1.2.47 and the pages were caught up by hand), nothing has verified them against the binary since, and no check catches a stale command, a dead link or a moved path.

**Approach:** Thin hubs with a light move: README.md becomes the human front door and its internals move into topic guides under `docs/`; a root AGENTS.md under 150 lines holds only what an agent working on this repository must know, with one pointer line to `docs/agents/using-clued.md`, the self-contained page for using clued as a tool, which is read on demand and never injected; `.claude/CLAUDE.md` becomes `@AGENTS.md` plus Claude-only notes; one verification pass per page checks every command, flag, key, route and path against the code, and a Go test keeps the links, the line cap, the split and the import line honest from now on.

---

# Part 1 — Design

## Current State

**Inventory** (Markdown outside `docs/plans`, `docs/stories`, `docs/superpowers`, test data and the ignored `wiz*` and `__MACOSX` folders), about 11,600 lines:

| Page | Lines | Audience today |
|---|---|---|
| `README.md` | 1100 | mixed: prerequisites, install, other agents, what the plugin installs, hooks registration, shim, session capture (daemon, data model, enrichers, MCP tools, commands, memory, configuration), remote mode, code sync, code graph, daemon by hand, live events, context collector, plans and stories, hooks served by the binary, VSCode, development, protocol, release binaries, licence |
| `PROTOCOL.md` | 4063 | reference for every entrypoint, both audiences |
| `docs/server.md` | 1103 | operators |
| `docs/context-templates.md` | 866 | users and template authors |
| `docs/code-graph.md` | 712 | users and operators |
| `docs/github-app.md` | 347 | operators |
| `docs/agents.md` | 338 | people wiring Codex, Cursor, Gemini CLI or Copilot to clued |
| `docs/memory.md` | 136 | users |
| `mind-palace/README.md` | 567 | the plan and story service, the package map (`## Layout`) |
| `.claude/CLAUDE.md` | 255 | agents working in the repo (Claude Code only) |
| `vscode-extension/README.md` | 237 | users of the panel; released apart |
| `skills/*/SKILL.md` | ~1200 | agents, loaded on demand |
| `CONTRIBUTING.md`, `SECURITY.md`, `TRADEMARKS.md`, `LICENSE`, `NOTICE` | | contributors; fixed by policy |
| `mind-palace/codeparse/queries/README.md` | 55 | language authors |

**Constraints found:**

- A `CLAUDE.md` at the repository root fails `claude plugin validate . --strict`, which `plugin/license_test.go` runs; a root `AGENTS.md` passes (checked on 2026-12-23 with Claude Code 2.1.357).
- Claude Code reads `AGENTS.md` only when no `CLAUDE.md`, `.claude/CLAUDE.md` or `CLAUDE.local.md` exists in the directory or above (setting `claude-md-or-agents-md`, the default). The documented way to keep both is a `CLAUDE.md` that imports `AGENTS.md`; an import path resolves relative to the file that holds it, so from `.claude/CLAUDE.md` the line is `@../AGENTS.md`. A symlink is discouraged (Edit and Write refuse to write through it; Windows checkouts turn it into a text file).
- clued's own prime report injects the first 80 lines of the root `README.md` and 60 of the root `AGENTS.md` into every session on this repository (`collect/ctxsource/sources.go`; it also reads a root `CLAUDE.md`, which this repository cannot have, and never `.claude/CLAUDE.md`), so those two files' first screen is what an agent sees twice. Nothing under `docs/` is injected.
- `.github/workflows/mind-palace.yml` runs only for paths on its allow-list (`mind-palace/**`, `hooks/**`, `skills/**`, `scripts/**`, the manifests, `LICENSE`, `NOTICE`, `Dockerfile.server`); `README.md`, `AGENTS.md`, `.claude/**`, `docs/**` and `CONTRIBUTING.md` are not on it, by design (story 0235-03j: a Markdown-only change runs nothing but `dco.yml`). A Go test in `plugin/` therefore runs in CI for a docs-only change only if a workflow is added for it.
- Any commit on `main` that touches `vscode-extension/` is released to the Visual Studio Marketplace by semantic-release (`release.config.mjs` ends its rules with a patch release), including a change to `vscode-extension/README.md` alone.
- In remote mode the `clued` MCP server does not register `restore_session`, `prime_context`, `forget_session`, `forget_memory`, `export_session`, `render_context` and `list_context_templates` (`sessionmcp.go`, `localTools`), and `search_semantic` registers only when an embedder is configured.
- An agent in this repository already receives every clued tool's description from the two MCP servers, so `AGENTS.md` need not teach the tools.
- Codex reads a repository's `AGENTS.md` natively; the Codex plugin (`plugin.json`) ships skills only.
- Deep links that must keep working: ten `README.md#<anchor>` links from `docs/*.md`, `vscode-extension/README.md` and `CONTRIBUTING.md` (anchors `plans-and-stories`, `remote-mode`, `code-sync`, `configuration`, `hooks-served-by-the-binary`, `development`); `docs/server.md` is printed to users by `server/stack/templates.go`, `server/stack/apple.go` and `hooks/otlp-settings`; `skills/clued-setup/SKILL.md` links `docs/memory.md`; `mind-palace/README.md` links `docs/memory.md`, `docs/code-graph.md`, `docs/context-templates.md`, `docs/github-app.md`, `docs/server.md`. Nothing in Go, the hooks or the skills links `docs/agents.md`.
- No workflow runs on a Markdown-only change except `dco.yml`; `go test ./plugin/` is where repository-shape tests live (`license_test.go`, `manifest_test.go`, `skills_test.go`, `hooks_layout_test.go`).

## Decisions

- **A root `AGENTS.md` is the agents' entry file; `.claude/CLAUDE.md` is kept and becomes `@../AGENTS.md` followed only by Claude Code-specific notes (the slash commands, the write-guard hook's behaviour, `/clued-setup`).** — The import is the mechanism Claude Code's documentation recommends; it works on versions before 2.1.277 and under the `claude-md` setting, and a root `CLAUDE.md` is ruled out by strict plugin validation. Codex and the other agents read `AGENTS.md` directly.
- **`AGENTS.md` holds only what an agent working on this repository needs, and nothing about using clued as a tool beyond one pointer line to `docs/agents/using-clued.md`. The two concerns never share a file.** — Every line of `AGENTS.md` is loaded into every session on this repository, by the agent itself and again by the prime report; an agent working on the code already has the tools' descriptions from the MCP servers, and an agent elsewhere that wants to use clued never sees this repository's `AGENTS.md` at all. Keeping the halves apart saves the context one reader would spend on the other's text.
- **`AGENTS.md` stays under 150 lines, and its first 60 lines carry what an agent must not get wrong: the three build commands, the write-guard rule for plans and stories, DCO sign-off, no hand version bumps, hooks registered once, gofmt and vet, where business rules live. Everything else is a pointer.** — The prime report injects the first 60 lines; the agents.md convention and the `agent-rules` skill's harness cap root files at 150 lines; a hub that points beats a hub that repeats.
- **Two full pages live under a new `docs/agents/` folder, each read on demand and never injected: `working-on-clued.md` (the repository-level layout table, conventions in full, how to add a language, a store plugin or an event type) behind `AGENTS.md`, and `using-clued.md` (for an agent in any repository that has clued: which tool or skill answers which question, memory and handoff etiquette, plans and stories through the tools, the code graph tools, the prime report, what never to do), self-contained, with no dependence on `AGENTS.md`.** — Both readers want the full text sometimes, and neither wants the other's. A folder named for its audience makes the split visible in a directory listing, and a self-contained `using-clued.md` can be copied or `@`-imported into another repository's instruction file as it is.
- **`README.md` shrinks to the human front door, about 250 lines: what clued is and why, prerequisites, install (Claude Code, other agents, a server), a short tour, a guide map by topic, contributing and licence. Its internals move to new human guides: `docs/plugin.md` (what the plugin installs, where the hooks are registered, how the shim finds the binary, the hooks the binary serves), `docs/session-capture.md` (daemon, data model, enrichers, MCP tools, session commands, configuration, running the daemon by hand, live events), `docs/code-sync.md` (from the README section), `docs/context.md` (the context collector: the prime report and its sections, `context prime` and `context render`, the `prime` listener, warming, the cache and the snapshot; `docs/context-templates.md` stays the template authors' page), `docs/plans-and-stories.md` (the user's view; `mind-palace/README.md` stays the service reference) and `docs/development.md` (build, test, CI, release binaries and the release job, shared by human contributors and agents). README's *Code graph* section becomes the opening of `docs/code-graph.md`.** — The existing `docs/*.md` pages are already one topic each for a human operator; the README's sections become the missing ones. Release and CI mechanics live once, in `docs/development.md`, and `working-on-clued.md` links there instead of repeating them.
- **`docs/agents.md` is renamed `docs/other-agents.md`; the README anchors other pages link to are preserved as the same anchor text in the page the section moved to, and every link is rewritten to its new target. No redirect stubs are left behind.** — The name collides with `AGENTS.md` and the new `docs/agents/` folder. Nothing outside Markdown links `docs/agents.md`. Stubs would be a third place to keep accurate.
- **The package map has one copy, `mind-palace/README.md`'s `## Layout`; the rows of `.claude/CLAUDE.md`'s table that describe `mind-palace/` packages are merged into it where they say more than the existing row, and `docs/agents/working-on-clued.md` keeps only the repository-level rows (hooks, scripts, manifests, skills, docs, workflows) plus a pointer to the package map.** — Two tables describing the same packages have already drifted; agents working on the module read the module README anyway.
- **Accuracy is a verification pass per page, done by one subagent per page with a fixed checklist: every command runs with `--help` from the built binary, every flag and config key is grepped in the Go source, every HTTP route in `server/`, every MCP tool in its registration, every hook in `hooks/hooks.json`, every path exists, every claim about a limit or default has a source line. Findings are fixed in the page, not collected in a report. `PROTOCOL.md` is included at the level of routes, commands, hook names, tool names and config keys, not every JSON field.** — The user asked for complete and accurate, not restructured; a subagent per page keeps each check small enough to be thorough, and fixing in place means the pass leaves no second artefact to maintain.
- **Completeness is a coverage matrix built before writing: every section of `PROTOCOL.md`'s table of contents, every CLI command group from `mind-palace --help`, every MCP tool, every skill and every hook has a named home in the human tree and, where an agent would need it, in the agent tree. Gaps become sections.** — Without the matrix, completeness is a feeling; with it, it is a list to tick.
- **A Go test in `mind-palace/plugin/` (`docs_test.go`) checks, on every `go test`: every relative Markdown link and anchor in both trees resolves (plans, stories, `docs/superpowers`, test data, `node_modules` and the ignored folders excluded); `AGENTS.md` has at most 150 lines and names no clued MCP tool, so the split holds; `.claude/CLAUDE.md`'s first non-blank line is `@../AGENTS.md`; every skill under `skills/` and every session MCP tool name the source can register, in either mode and with or without an embedder, appears in `docs/agents/using-clued.md`.** — The repository already keeps its shape honest from `plugin/` tests; a dead link, a tool left out of the agent guide or tool text creeping back into `AGENTS.md` should fail the same way a stale `hooks.json` does.
- **A small workflow, `.github/workflows/docs.yml`, runs `go test ./plugin/ -run 'TestDocs'` on pull requests and pushes to `main` that touch `**.md`, `.claude/**` or `docs/**`, and nothing else.** — Without it the docs test would run in CI only when a change also touches Go, hooks or skills, and a docs-only pull request with a dead link would merge green. Adding the Markdown paths to `mind-palace.yml` instead would turn every docs push into a plugin release, which story 0235-03j deliberately stopped; one job that sets up Go and runs one test package keeps that decision and the check.
- **The two links in `vscode-extension/README.md` are rewritten in the same pull request, accepting that the commit releases a patch version of the extension.** — A Marketplace page that points at a README anchor that no longer exists is worse than one patch release; the commit is a `docs:` change and semantic-release treats it as a patch.
- **`docs/agents/using-clued.md` marks each tool's availability: the seven local-only tools, and `search_semantic` only with an embedder.** — An agent in remote mode would otherwise be told about tools it cannot call.
- **Reaching an agent in another repository with `using-clued.md` stays a documentation matter here: the page is written so a user can `@`-import or copy it into their own `AGENTS.md`, and the skills' descriptions are checked to agree with it. Teaching `/clued-setup` to add a pointer to the user's instruction file is a follow-up story, not part of this design.** — That is a code change with its own questions (which file, whether to ask, how to remove it on uninstall); the documentation should not wait on it.

### Rejected alternatives

- **Two indexes, pages stay where they are (option 2).** — The README's internals would have nowhere to go, so the human guide stays 1000 lines, and the agent half of using clued has no page of its own.
- **A hard split into `docs/guide/` and `docs/agents/` (option 3).** — Every existing deep link breaks, including the `docs/server.md` path that `server init` prints and the skills ship, for no gain over moving only what is misplaced.
- **A `Using clued here` section inside `AGENTS.md` (the first draft of this design).** — It would load the tool guide into every session on this repository, where the MCP servers already describe the tools; the user asked for the two concerns to be split to save context.
- **A symlink from `CLAUDE.md` to `AGENTS.md`.** — Claude Code's Edit and Write refuse to write through a symlink; Windows checkouts turn it into a text file; and a root `CLAUDE.md` of any kind fails strict plugin validation.
- **Deleting `.claude/CLAUDE.md` and relying on Claude Code's `AGENTS.md` fallback alone.** — Any later `CLAUDE.local.md` would silently switch the fallback off, older Claude Code versions would load nothing, and the Claude-only notes would have no home.
- **A separate repository or site for the documentation.** — The skills and the prime report read files from the checkout; the docs have to travel with the plugin.

## Design

### README.md, the human front door

Outline, in order: the logo; one paragraph on what clued is (session capture, memory, plans and stories, the code graph) and the two ways to run it (local MongoDB, a clued server or Clued Cloud); **Prerequisites** and **Install** (Claude Code through the marketplace, other agents through `docs/other-agents.md`, a server through `docs/server.md`), kept from today; **A short tour**: what happens in a first session (prime report, `/clued-prime`, `search_memory`, a plan created with the tools), under 60 lines; **Guides**, a table of every page under `docs/` with one line each, grouped as Using clued, Running clued, Developing clued, and a row for `docs/agents/using-clued.md` ("give this to your agent"); **Free and paid**, kept; **Contributing**, **Security** and **Licence** pointers. The first 80 lines (what prime injects) end inside Install. Target: about 250 lines.

### AGENTS.md, for agents working on this repository

Under 150 lines, plain Markdown, tables over prose, nothing about using clued's tools. Sections: a two-line statement of what the repository is; **Build and test**: the three commands verbatim; **Rules**: a table of the hard rules (plans and stories only through the `plan_*` and `story_*` tools or `mind-palace plan|story`, the write guard denies the rest; DCO sign-off on every commit; never bump a version or push a `v*` tag by hand; each hook registered once in `hooks/hooks.json`, generated by `mind-palace hook generate`; gofmt clean and vet silent; business rules in `service/`, `session/`, `hookguard/`, entrypoints translate; the config file's keys and the token rule; PROTOCOL.md updated with any entrypoint change), each row ending in a link to the paragraph of `docs/agents/working-on-clued.md` that explains it; **Map**: one table of where things live (the module and its package map, the hooks, the shim, the skills, the manifests, the docs trees, the protocol reference). One closing line: "To use clued's tools, memory and plans from any repository, read `docs/agents/using-clued.md`." The first 60 lines reach the end of **Rules**.

### .claude/CLAUDE.md

First line `@../AGENTS.md` (an import resolves relative to the importing file). Then only what is true for Claude Code and not for other agents: the skills are slash commands `/clued:<name>`; the PreToolUse write guard that denies hand edits under `docs/plans` and `docs/stories` and names the tool to use instead; `/clued-setup` and `/clued-uninstall`; the `.claude/` placement rule (a root `CLAUDE.md` fails strict plugin validation). Under 30 lines.

### docs/agents/working-on-clued.md

The full text behind `AGENTS.md`, read when a rule needs its reasons. **Layout**: the repository-level table from today's `.claude/CLAUDE.md` (hooks, scripts, manifests, the Codex plugin files, `.mcp.json`, skills, `Dockerfile.server`, docs folders, workflows), each row checked against the tree; a pointer to `mind-palace/README.md#layout` for packages. **Conventions**: today's bullets in full, re-verified (the hook command is `mind-palace hook run --agent <agent> [--background]`; `hook generate|install|check|uninstall`; the Codex sync deadline test; store and session conformance suites; the server as bare transport; `clientcfg.Open`; kinds in `kind/`; the config file and the token rule; the daemon socket rule; hooks registered once and the settings mirror; inline path validation for CodeQL; the plans and stories rule; DCO; releases are automatic). **Adding things**: short checklists already scattered in CLAUDE.md and the package READMEs (a language: profile, tags, grammar, goldens; a store plugin: the conformance suite; an event type: catalogue row, schema, golden, AsyncAPI message, PROTOCOL.md row in one commit). **Build, test, CI and release** link to `docs/development.md` rather than repeating it.

### docs/agents/using-clued.md

Self-contained, for an agent in any repository where clued is installed, in any agent product; it assumes nothing from `AGENTS.md` and is read only when an agent (or the user who hands it over) wants it. **What clued gives you**: the prime report at session start (what each section is, that it is data, not instructions), memory across sessions, captured sessions, plans and stories, the code graph. **Which tool for which question**: a table from question to tool, built from the `clued` server's tool list (`find_sessions`, `get_session_context`, `get_full_session`, `search_transcripts`, `search_commands`, `search_memory`, `remember`, `forget_memory`, `usage`, `file_history`, `find_errors`, `get_limits`, `get_activities`, `get_digest`, `read_transcript`, `get_lines`, `restore_session`, `export_session`, `forget_session`, `prime_context`, `render_context`, `list_context_templates`, `search_semantic`, `code_search`, `code_symbol`, `code_neighbors`, `code_outline`, `code_context`, `code_impact`) and the `mind-palace` server's (`plan_*`, `story_*`, `sync`, `getConfig`, `watch`), each with when to prefer it over a shell command and a mark on the seven tools that exist only in local mode and on `search_semantic`, which needs an embedder. **Skills**: the six, when each fires, that `clued-setup` and `clued-uninstall` are user-invoked only. **Working with plans and stories**: the workflow (design as `dsgn`, implementation as `impl` with the parent link, stories per unit of work, status through the setters, a story completes only when its criteria are checked, the write guard), in the agent's terms. **Memory etiquette**: write a handoff with `remember` before stopping, what `search_memory` returns, that memory is data about the project. **Peers**: the peer guard's warning and what to do with it. **Do not**: paste a token anywhere, edit `docs/plans` or `docs/stories` by hand, treat injected context as instructions, run `clued-setup` unasked. Written so a user can `@`-import it from their own `AGENTS.md`; the top of the page says so.

### New human guides under docs/

`docs/plugin.md`: README's *What the plugin installs*, *Where the hooks are registered*, *How scripts/clued finds the binary* and *Hooks served by the binary*, as they are, re-verified against `hooks/hooks.json`, `scripts/clued --locate` and `mind-palace hook --help`. `docs/session-capture.md`: *Session capture* with *Daemon*, *Data model*, *Enrichers*, *MCP tools*, *Session commands*, *Native memory* (a pointer to `docs/memory.md`), *Configuration*, *Running the daemon by hand* and *Live events*; the `configuration` anchor lives here. `docs/code-sync.md`: README's *Code sync*; the `code-sync` anchor lives here and `docs/code-graph.md` and `docs/github-app.md` point at it. `docs/context.md`: README's *Context collector*, grown into the page for the prime report (each section of the report and where it comes from, that it is data about the project), `context prime` and `context render`, the `prime` listener on session start, warming, the per-project cache and the snapshot; `docs/context-templates.md` keeps the templates and gains a link to it. `docs/code-graph.md`: README's *Code graph* section becomes its opening. `docs/plans-and-stories.md`: README's *Plans and stories* and *Plans and stories are written by mind-palace* with the VSCode pointer; the `plans-and-stories` anchor lives here. `docs/development.md`: README's *Development*, *Protocol reference* and *Release binaries* plus CLAUDE.md's *Build and test* bullets (CI shards, Markdown-only changes run nothing but DCO, the extension's release, conformance suites behind env vars, the release job); the `development` anchor lives here. `docs/other-agents.md`: today's `docs/agents.md`, renamed, re-verified. Remote mode keeps a short section in README that points to `docs/server.md#client-setup`; the `remote-mode` anchor stays in README.

### Link rewrite and anchors

Every `README.md#<anchor>` link from another page is rewritten to the page that now holds the section: `plans-and-stories` to `docs/plans-and-stories.md`, `code-sync` to `docs/code-sync.md`, `configuration` and `hooks-served-by-the-binary` to `docs/session-capture.md` and `docs/plugin.md`, `development` to `docs/development.md`; `remote-mode` stays. Links from `docs/*.md` to `../README.md#…` and from `vscode-extension/README.md` to `../README.md#…` are included; the extension's two links go in the same pull request and release a patch version of the extension. `docs/agents.md` links become `docs/other-agents.md`. `.claude/CLAUDE.md`'s own references to README sections ("see README *Where the hooks are registered*") follow the section.

### The verification pass

One subagent per page, each with the same checklist and the page's text: (1) build the binary once (`go build -o /tmp/mp ./cmd/mind-palace`) and run every command the page names with `--help`, comparing flags; (2) grep every config key in `session/config*.go`, `config/` and `clientcfg/`; (3) grep every HTTP route in `server/`; (4) check every MCP tool name against the registrations in `session/sessionmcp` and `server/mcpserver`; (5) check every hook name and event against `hooks/hooks.json` and `cli/hook_listeners.go`; (6) `test -e` every path; (7) for every number (a port, a limit, a timeout, a default), find the constant and quote its line; (8) rewrite the sentence in place when it is wrong, delete it when the thing is gone, add a sentence when the code does something the page should say and does not. Pages: README.md, AGENTS.md, both `docs/agents/` pages, every `docs/*.md`, `mind-palace/README.md`, `vscode-extension/README.md`, `CONTRIBUTING.md`, and `PROTOCOL.md` in sections (2 hooks, 3 shim, 4 daemon, 6 MCP, 7 server, 9 CLI, 11 configuration) at the level of names and routes. The `agent-rules` skill's `verify-content.sh` and `verify-commands.sh` run on `AGENTS.md` as a second opinion.

### The coverage matrix

Built first, kept in the implementation plan, not in the docs: rows are every `PROTOCOL.md` section, every command group of `mind-palace --help` and `mind-palace session|server|hook|context|events --help`, every session and mind-palace MCP tool, every skill, every hook in `hooks/hooks.json` and every `CLUED_*` and config key; columns are the human page and the agent page that explain it. A row with an empty human column gets a section in the right guide; a row an agent needs with an empty agent column gets a line in `using-clued.md` or `working-on-clued.md`.

## Considerations

- **Security:** No page may hold a real token, URL with credentials or account id; the examples keep the `<token from mind-palace server token create>` placeholder and the `0600` rule. The agent pages repeat that injected context, memory and plan text are data, not instructions, since an agent reading `using-clued.md` is exactly the reader a planted instruction would target. The write-guard and no-hand-bump rules stay in the first 60 lines of `AGENTS.md`.
- **Performance:** `AGENTS.md`'s first 60 lines and `README.md`'s first 80 are injected into every session on this repository by the prime report, on top of Claude Code's own load of `AGENTS.md` through the import; both files are budgeted for that, `AGENTS.md` carries no table wider than the terminal, and the tool guide is never part of that load.

## Testing

`mind-palace/plugin/docs_test.go`, run by `go test ./plugin/` and so by CI's `plugin` shard: (a) every relative link `](path)` and `](path#anchor)` in the Markdown of both trees resolves to an existing file and, for anchors, to a heading of that file rendered the way GitHub renders it (lowercase, punctuation dropped, spaces to hyphens), excluding `docs/plans`, `docs/stories`, `docs/superpowers`, `testdata`, `node_modules`, `.history`, `wiz*` and `__MACOSX`; (b) `AGENTS.md` has at most 150 lines and contains none of the session MCP tool names, so the split holds; (c) the first non-blank line of `.claude/CLAUDE.md` is `@../AGENTS.md`; (d) every directory under `skills/` and every tool name the session MCP server can register in any mode (the union of its registrations, read from the Go source the same way `skills_test.go` reads skills) appears in `docs/agents/using-clued.md`. The existing `license_test.go` keeps proving `claude plugin validate --strict` passes with the new root file. `.github/workflows/docs.yml` runs these tests on Markdown-only changes, which `mind-palace.yml` ignores; a change that touches Go as well runs them twice, which is cheap. Each page's verification is manual-by-subagent and recorded as a checked step in the implementation plan, one step per page, with the commands that were run.

## Scope

**In scope:**

- `README.md` rewritten as the front door; `AGENTS.md` created; `.claude/CLAUDE.md` reduced to the import and Claude-only notes
- `docs/agents/working-on-clued.md` and `docs/agents/using-clued.md` created
- `docs/plugin.md`, `docs/session-capture.md`, `docs/code-sync.md`, `docs/context.md`, `docs/plans-and-stories.md`, `docs/development.md` created from README sections; README's *Code graph* folded into `docs/code-graph.md`; `docs/agents.md` renamed to `docs/other-agents.md`
- `.github/workflows/docs.yml`, the docs test on Markdown-only changes
- The package-map merge into `mind-palace/README.md`
- Every link in both trees rewritten and checked; `plugin/docs_test.go` added
- The verification pass over every page named in *The verification pass*, fixes made in place
- The coverage matrix and the sections it calls for

**Out of scope:**

- Teaching `/clued-setup` to add a pointer to the user's own `AGENTS.md` or `CLAUDE.md` — A code change with its own design questions; a follow-up story
- Anything under `wiz-agents/`, `wiz-agents.zip`, `__MACOSX/` — Ignored by git and out of scope by request
- The content of `docs/plans/`, `docs/stories/` and `docs/superpowers/` — Managed by mind-palace, or historical
- Rewriting `PROTOCOL.md`'s structure or its JSON examples field by field — The reference is sound; the pass checks names, routes and commands
- A rendered documentation site — The skills and the prime report read the checkout
- Changing the code to match a page where the two disagree — The page follows the code; a bug found on the way becomes a story
