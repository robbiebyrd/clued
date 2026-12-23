---
id: 0040-q5c
title: 'Documentation in two trees: implementation'
type: impl
status: complete
priority: "2"
effort: L
created: "2026-12-23T03:30:55.382Z"
updated: "2026-12-23T04:28:31.803Z"
completed: "2026-12-23T04:28:31.803Z"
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
  plans:
    - ["0039-u8z", "parent"]
progress:
  "1":
    status: pending
  "1.1":
    status: complete
  "1.2":
    status: complete
  "1.3":
    status: complete
  "2":
    status: pending
  "2.1":
    status: complete
  "2.2":
    status: complete
  "2.3":
    status: complete
  "3":
    status: pending
  "3.1":
    status: complete
  "3.2":
    status: complete
  "3.3":
    status: complete
  "4":
    status: pending
  "4.1":
    status: complete
  "4.2":
    status: complete
  "4.3":
    status: complete
  "4.4":
    status: complete
  "4.5":
    status: complete
  "5":
    status: pending
  "5.1":
    status: complete
sessions:
  - 7d27cf17-fb92-477e-b060-e69bfbeb42bb
---

# Documentation in two trees: implementation

## Summary

**Goal:** README.md is the human front door into `docs/*.md`, `AGENTS.md` is the agents' entry into `docs/agents/`, every page in both trees is verified against the code on `main`, and a Go test plus a small workflow keep the links, the line cap, the split and the import line honest.

**Problem:** See design 0039-u8z: one 1100-line README mixes audiences, `.claude/CLAUDE.md` is the only agent file and Claude Code-only, there is no AGENTS.md, nothing tells an agent how to use clued as a tool, and nothing checks the pages against the binary.

**Approach:** Tests and workflow first, then the agent tree, then the human tree (text moved verbatim so diffs review as moves), then the link rewrite, then one verification subagent per page with a fixed checklist, fixing in place. Every task ends with `go test ./plugin/ -run TestDocs` green and a signed-off `docs:` commit on the branch `docs/two-trees`.

---

# Part 2 — Implementation

**Architecture:** Markdown only, plus one Go test file in `mind-palace/plugin/` (the package that already checks the repository's shape: `license_test.go`, `skills_test.go`, `hooks_layout_test.go`, `manifest_test.go`) and one GitHub Actions workflow. Design: `docs/plans/0039-u8z-dsgn-docs-in-two-trees-readme-for-people-agents-md-for-agents.md`; read it before any task, its *Design* sections are the page outlines.

**Tech Stack:** Go 1.26 test (standard library only: `os`, `path/filepath`, `regexp`, `strings`, `testing`), GitHub Actions (`actions/checkout@v7`, `actions/setup-go@v7` with `go-version-file: mind-palace/go.mod`), git `mv` for moves, subagents for the verification pass.

## Constraints

- Every commit is signed off (`git commit -s`, trailer `Signed-off-by: Robbie Byrd <me@robbiebyrd.com>` when committing as Robbie Byrd) and starts with `docs:`; the vscode-extension link fix is its own commit `docs(vscode): point README links at the new guides` because semantic-release releases the extension from it
- Never write or edit files under `docs/plans/` or `docs/stories/` by hand; progress goes through `plan_setProgress`, `story_setStatus`, `story_appendWorkLog`
- Nothing under `wiz-agents/`, `wiz-agents.zip` or `__MACOSX/` is read, moved or linked
- `AGENTS.md`: at most 150 lines, the *Rules* table ends before line 60, no session MCP tool name appears in it; `.claude/CLAUDE.md`: first non-blank line `@../AGENTS.md`, under 30 lines
- Text that moves from README.md or `.claude/CLAUDE.md` into a new page moves verbatim in the move commit; corrections come in the verification pass commits, so a reviewer sees moves and fixes apart
- An anchor other pages link to (`plans-and-stories`, `remote-mode`, `code-sync`, `configuration`, `hooks-served-by-the-binary`, `development`) keeps its heading text in the page that receives the section; `remote-mode` stays in README.md
- No page holds a real token, credentialed URL or account id; examples keep `<token from mind-palace server token create>`
- No Go code outside `mind-palace/plugin/docs_test.go` changes; a bug found while verifying becomes a story (`story_create`), the page describes what the code does today
- The verification checklist for every page: (1) run every command the page names with `--help` from `/tmp/mp` (built once with `cd mind-palace && go build -o /tmp/mp ./cmd/mind-palace`) and compare flags; (2) grep every config key in `mind-palace/session/config*.go`, `mind-palace/config/` and `mind-palace/clientcfg/`; (3) grep every HTTP route in `mind-palace/server/`; (4) check every MCP tool name against `mind-palace/session/sessionmcp/*.go` (the `name:` lines of the `toolSpec` literals in `specs()`) and `mind-palace/server/mcpserver/`; (5) check every hook name and event against `hooks/hooks.json` and `mind-palace/cli/hook_listeners.go`; (6) `test -e` every path the page names; (7) for every number (port, limit, timeout, default) find the constant and quote its line; (8) rewrite a wrong sentence in place, delete a sentence about something gone, add a sentence for what the code does that the page should say; record the commands run and the fixes made in story 0271-i33's work log

## Files

| File | Change | Responsibility |
|---|---|---|
| `mind-palace/plugin/docs_test.go` | create | `TestDocsLinksResolve`, `TestDocsAgentsFile`, `TestDocsUsingCluedCoversToolsAndSkills`; the Markdown walk, the GitHub anchor slug, the session tool list read from the source |
| `.github/workflows/docs.yml` | create | Runs `go test ./plugin/ -run TestDocs` on Markdown-only changes |
| `AGENTS.md` | create | Agents working on this repository: build and test, Rules, Map, one pointer to the tool guide |
| `.claude/CLAUDE.md` | modify | `@../AGENTS.md` and Claude Code-only notes |
| `docs/agents/working-on-clued.md` | create | Full layout table (repository level), conventions, adding things |
| `docs/agents/using-clued.md` | create | Self-contained tool and skill guide for an agent in any repository with clued |
| `mind-palace/README.md` | modify | The one package map, merged from CLAUDE.md's rows |
| `docs/plugin.md` | create | What the plugin installs, hooks registration, the shim, hooks the binary serves |
| `docs/session-capture.md` | create | Daemon, data model, enrichers, MCP tools, session commands, memory pointer, configuration, daemon by hand, live events |
| `docs/code-sync.md` | create | Code sync |
| `docs/context.md` | create | The context collector and the prime report |
| `docs/plans-and-stories.md` | create | Plans and stories for users, the VSCode pointer |
| `docs/development.md` | create | Build, test, CI, release binaries and the release job |
| `docs/code-graph.md` | modify | Gains README's Code graph section as its opening |
| `docs/context-templates.md` | modify | Links docs/context.md; README anchor links rewritten |
| `docs/other-agents.md` | create | `git mv docs/agents.md`; README anchor links rewritten |
| `docs/agents.md` | delete | Renamed |
| `README.md` | modify | The human front door, about 250 lines |
| `docs/github-app.md` | modify | README anchor link rewritten |
| `vscode-extension/README.md` | modify | Two README anchor links rewritten (own commit) |
| `CONTRIBUTING.md` | modify | README#development link rewritten |

## Phase 1: Tests, workflow and the coverage matrix

### 1.1: The link checker

**Files:**
- Create: `mind-palace/plugin/docs_test.go`
- Test: `mind-palace/plugin/docs_test.go`

**Depends on:** none

**Interfaces:**
- Produces: In package `plugin_test`: `markdownFiles(t *testing.T, root string) []string` (every `*.md` under root, skipping directories named `.git`, `node_modules`, `testdata`, `.history`, `__MACOSX`, `.worktrees`, `.remember`, `.superpowers`, `.vscode`, `.playwright-mcp`, `dist`, any directory whose name starts with `wiz`, and any path containing `docs/plans`, `docs/stories` or `docs/superpowers`); `headingSlugs(md string) map[string]bool` (GitHub's algorithm: headings outside fenced code blocks, lowercase, characters other than letters, digits, spaces and hyphens removed, spaces to hyphens, a repeated slug gets `-1`, `-2`, …); `markdownLinks(md string) []string` (the target of every `](target)`, images included); `sessionToolNames(t *testing.T, root string) []string` (every line matching `^\s*name:\s+"([a-z_]+)",$` in `mind-palace/session/sessionmcp/*.go` that is not a `_test.go`; the `toolSpec` literals in `specs()` are multi-line, so the `name:` field sits on its own line; de-duplicated and sorted, and the test fails if fewer than 20 names are found, which guards against the pattern going stale)

- [ ] **Step 1: Write `TestDocsLinksResolve`** — For every file from `markdownFiles`, for every link from `markdownLinks`: skip targets starting with `http://`, `https://`, `mailto:` or `<`; split at `#`; an empty path means the same file; resolve the path against the file's directory; `t.Errorf("%s: link %q: no such file", …)` when `os.Stat` fails; when there is an anchor and the target is a Markdown file, `t.Errorf("%s: link %q: no heading %q in %s", …)` when `headingSlugs` of the target lacks it. Also write `TestHeadingSlugs` with these cases: `## Where the hooks are registered` → `where-the-hooks-are-registered`; `### How `scripts/clued` finds the binary` → `how-scriptsclued-finds-the-binary`; `### 2.1 Registrations` → `21-registrations`; two headings `## Install` → `install` and `install-1`; a `## heading` inside a ``` fence is not a heading.
- [ ] **Step 2: Run the tests** — Expected: `TestHeadingSlugs` passes; `TestDocsLinksResolve` reports every dead link in the tree today (there may be none). Fix each dead link it reports in the page that holds it, so the test passes on the current tree before anything moves. — `cd mind-palace && go test ./plugin/ -run 'TestDocs|TestHeadingSlugs' -v`
- [ ] **Step 3: Commit** — `git add mind-palace/plugin/docs_test.go <fixed pages> && git commit -s -m 'docs: test that every relative Markdown link and anchor resolves'`

**Validation:** `cd mind-palace && go test ./plugin/ -run 'TestDocs|TestHeadingSlugs'`

### 1.2: The docs workflow

**Files:**
- Create: `.github/workflows/docs.yml`

**Depends on:** 1.1

- [ ] **Step 1: Write `.github/workflows/docs.yml`** — Name `Docs`. Triggers: `push` with `branches: [main]` and `pull_request`, both with `paths: ['**.md', '.claude/**', 'docs/**']`. `permissions: contents: read`. One job `docs` on `ubuntu-latest`: `actions/checkout@v7`, `actions/setup-go@v7` with `go-version-file: mind-palace/go.mod` and `cache-dependency-path: mind-palace/go.sum`, then `run: go test ./plugin/ -run 'TestDocs|TestHeadingSlugs'` with `working-directory: mind-palace`. A comment at the top says why it exists: `mind-palace.yml` ignores Markdown so that a docs push is not a release (story 0235-03j).
- [ ] **Step 2: Validate the workflow file parses** — `python3 -I -c 'import yaml,sys; yaml.safe_load(open(".github/workflows/docs.yml"))' || ruby -ryaml -e 'YAML.load_file(".github/workflows/docs.yml")'`
- [ ] **Step 3: Commit** — `git add .github/workflows/docs.yml && git commit -s -m 'docs: run the docs tests on Markdown-only changes'`

**Validation:** `test -f .github/workflows/docs.yml`

### 1.3: The coverage matrix

**Depends on:** 1.1

- [ ] **Step 1: Build the row list** — Collect, into a scratch file: every `##`/`###` heading of PROTOCOL.md; every command of `mind-palace --help` and of `mind-palace plan|story|session|server|hook|context|events|server token --help` (`/tmp/mp`); every name from `sessionToolNames` plus `plan_*`, `story_*`, `sync`, `getConfig`, `watch`; every directory under `skills/`; every event and command in `hooks/hooks.json`; every `CLUED_*` variable (`grep -rhoE 'CLUED_[A-Z_]+' mind-palace hooks scripts | sort -u`) and every config key (`mind-palace/session/config*.go`, the keys of `mind-palace.config.yaml` in `mind-palace/config/`). — `cd mind-palace && go build -o /tmp/mp ./cmd/mind-palace`
- [ ] **Step 2: Assign each row its human page and, where an agent needs it, its agent page** — Use the design's *New human guides*, *README.md*, *AGENTS.md* and *docs/agents/* sections as the target list. A row with no human home gets a note `GAP: <section to add in <page>>`; a row an agent needs (a tool, a skill, a hook, a rule) with no agent home gets `GAP: <line to add in using-clued.md or working-on-clued.md>`.
- [ ] **Step 3: Record the matrix** — Append the matrix (one line per row: `<row> | <human page#anchor or GAP> | <agent page#anchor, GAP or ->`) to the work log of story 0268-44o with `story_appendWorkLog`; the GAP lines are the to-do list for 2.2, 2.3, 3.1 and 3.2.

**Validation:** `The story's work log holds one line per row and every GAP line names a page`

## Phase 2: The agent tree

### 2.1: AGENTS.md and .claude/CLAUDE.md

**Files:**
- Create: `AGENTS.md`
- Modify: `.claude/CLAUDE.md`
- Test: `mind-palace/plugin/docs_test.go`

**Depends on:** 1.1

- [ ] **Step 1: Write `TestDocsAgentsFile`** — Reads `AGENTS.md`: `t.Errorf` when it has more than 150 lines; for every name from `sessionToolNames`, `t.Errorf("AGENTS.md names the session tool %q: tool usage belongs in docs/agents/using-clued.md", …)` when the file contains the backticked name. Reads `.claude/CLAUDE.md`: the first non-blank line must be exactly `@../AGENTS.md`, and the file at most 30 lines. Also `t.Errorf` when a root `CLAUDE.md` exists (strict plugin validation fails on it).
- [ ] **Step 2: Run it to see it fail** — Expected: FAIL, `AGENTS.md: no such file`. — `cd mind-palace && go test ./plugin/ -run TestDocsAgentsFile`
- [ ] **Step 3: Write `AGENTS.md`** — Follow the design's *AGENTS.md, for agents working on this repository*: two lines on what the repository is; `## Build and test` with the three commands from `.claude/CLAUDE.md` *Build and test* verbatim; `## Rules`, a table `| Rule | Why and how |` with one row each for: plans and stories only through `plan_*`/`story_*` or `mind-palace plan|story` (the write guard denies the rest); DCO sign-off on every commit; never bump a version or push a `v*` tag by hand; each hook registered once in `hooks/hooks.json`, generated by `mind-palace hook generate --agent claude-code`; gofmt clean, vet silent; business rules in `service/`, `session/`, `hookguard/`, entrypoints translate; the config file keeps its keys and nothing logs the token; PROTOCOL.md changes with any entrypoint; each row's second cell ends with a link `[more](docs/agents/working-on-clued.md#<anchor>)`; `## Map`, a table of the module (`mind-palace/`, package map at `mind-palace/README.md#layout`), `hooks/`, `scripts/clued`, `skills/`, the manifests, `docs/` (people) and `docs/agents/` (agents), PROTOCOL.md; then the single closing line from the design. Check `awk 'NR<=60' AGENTS.md` ends after the Rules table.
- [ ] **Step 4: Rewrite `.claude/CLAUDE.md`** — First line `@../AGENTS.md`, blank line, then `# Claude Code notes` with: the skills are the slash commands `/clued:<name>`; the PreToolUse write guard denies hand edits under `docs/plans` and `docs/stories` and names the tool to use; `/clued-setup` and `/clued-uninstall` are user-invoked; this file lives under `.claude/` because a root `CLAUDE.md` fails `claude plugin validate . --strict`. Everything else from the old file is carried by 2.2, not deleted before 2.2 lands: keep the old content below a `<!-- moved in 2.2 -->` marker until 2.2 removes it, so nothing is lost between commits.
- [ ] **Step 5: Run the tests** — Expected: PASS (the marker section is allowed; the test only checks the first non-blank line and the line count, so trim the old content to the layout table and conventions the next task moves, or make 2.1 and 2.2 one commit if the 30-line cap cannot hold until then). — `cd mind-palace && go test ./plugin/ -run 'TestDocs|TestHeadingSlugs'`
- [ ] **Step 6: Commit** — `git add AGENTS.md .claude/CLAUDE.md mind-palace/plugin/docs_test.go && git commit -s -m 'docs: AGENTS.md for agents working on the repository; CLAUDE.md imports it'`

**Validation:** `cd mind-palace && go test ./plugin/ -run TestDocsAgentsFile && test $(wc -l < ../AGENTS.md) -le 150`

### 2.2: working-on-clued.md and the package map

**Files:**
- Create: `docs/agents/working-on-clued.md`
- Modify: `mind-palace/README.md`
- Modify: `.claude/CLAUDE.md`

**Depends on:** 2.1

- [ ] **Step 1: Create `docs/agents/working-on-clued.md`** — Headings: `# Working on clued` (one paragraph: what the repository is, from the old CLAUDE.md intro); `## Layout` with the rows of the old table that describe paths outside `mind-palace/` (hooks, scripts, CONTRIBUTING/SECURITY/TRADEMARKS, LICENSE/NOTICE, `.claude/CLAUDE.md` → now `AGENTS.md` and `.claude/CLAUDE.md`, the manifests, `plugin.json` and the Codex marketplace, `.mcp.json`, `skills/`, `Dockerfile.server`, `PROTOCOL.md`, `docs/*.md` rows updated to the new pages, `docs/plans`, `docs/stories`, `docs/superpowers/*`, `vscode-extension/`, `docs/assets/`) verbatim, plus one sentence pointing at `mind-palace/README.md#layout` for packages; `## Conventions` with every bullet of the old *Conventions* verbatim, each under its own `###` heading so `AGENTS.md` can link it (`### Plans and stories`, `### Sign-off`, `### Releases`, `### Hooks`, `### Code style`, `### Where rules live`, `### Configuration and secrets`, `### Protocol reference`, `### Paths from hook requests`, `### Store plugins`); `## Adding things` with three checklists: a language (`codeparse/queries/<lang>/profile.yaml`, `tags.scm`, `grammars/<lang>.go`, goldens in `testdata/<lang>/`, `queries/README.md`), a store plugin (`store/storetest`, `session/sessiontest`), an event type (catalogue row, schema, golden, AsyncAPI message, PROTOCOL.md row in one commit); `## Build, test, CI and release`: one line linking `docs/development.md`.
- [ ] **Step 2: Merge the package rows into `mind-palace/README.md#layout`** — For each old CLAUDE.md row whose path is under `mind-palace/`, find the row in the module README's `## Layout` table; where the CLAUDE.md row states a fact the module row lacks (a file, a constant, a port, a rule), add that fact to the module row; where both say the same, keep the module row. Rows for packages the module table lacks are added.
- [ ] **Step 3: Remove the moved content from `.claude/CLAUDE.md`** — Delete everything below the `<!-- moved in 2.2 -->` marker and the marker; the file is now the import line and the Claude Code notes.
- [ ] **Step 4: Fix the `AGENTS.md` Rules links** — Every `docs/agents/working-on-clued.md#<anchor>` in `AGENTS.md` names a heading that now exists; `TestDocsLinksResolve` proves it. — `cd mind-palace && go test ./plugin/ -run 'TestDocs|TestHeadingSlugs'`
- [ ] **Step 5: Commit** — `git add docs/agents/working-on-clued.md mind-palace/README.md .claude/CLAUDE.md AGENTS.md && git commit -s -m 'docs: working-on-clued.md carries the conventions; one package map'`

**Validation:** `cd mind-palace && go test ./plugin/ -run 'TestDocs|TestHeadingSlugs' && test $(wc -l < ../.claude/CLAUDE.md) -le 30`

### 2.3: using-clued.md

**Files:**
- Create: `docs/agents/using-clued.md`
- Test: `mind-palace/plugin/docs_test.go`

**Depends on:** 1.3, 2.1

- [ ] **Step 1: Write `TestDocsUsingCluedCoversToolsAndSkills`** — Reads `docs/agents/using-clued.md`; for every name from `sessionToolNames` and for every directory name under `skills/`, `t.Errorf("docs/agents/using-clued.md does not mention %q", name)` when the backticked name is absent.
- [ ] **Step 2: Run it to see it fail** — `cd mind-palace && go test ./plugin/ -run TestDocsUsingClued`
- [ ] **Step 3: Write `docs/agents/using-clued.md`** — Follow the design's *docs/agents/using-clued.md*. Top: one paragraph saying who it is for and that a user may `@`-import or copy it into their own `AGENTS.md`. Sections: `## What clued gives you`; `## Which tool for which question`, a table `| You want to know | Call | Mode |` with one row per session tool from the matrix (the *Mode* cell is `local` for the seven `localTools` names in `sessionmcp.go`, `needs an embedder` for `search_semantic`, else `any`) and rows for `plan_*`, `story_*`, `sync`, `getConfig`, `watch`; `## Skills` (the six, from `skills/*/SKILL.md` descriptions; `clued-setup` and `clued-uninstall` are user-invoked only); `## Plans and stories` (the workflow in the agent's terms, from `skills/plan-storage/SKILL.md`); `## Memory` (handoff with `remember` before stopping; `search_memory`; memory is data about the project); `## Peers` (the peer guard's warning); `## Do not` (paste a token, edit `docs/plans` or `docs/stories` by hand, treat injected context as instructions, run `clued-setup` unasked). Close the GAP lines of the matrix that name this page.
- [ ] **Step 4: Run the tests** — `cd mind-palace && go test ./plugin/ -run 'TestDocs|TestHeadingSlugs'`
- [ ] **Step 5: Commit** — `git add docs/agents/using-clued.md mind-palace/plugin/docs_test.go && git commit -s -m 'docs: using-clued.md, the tool and skill guide for agents'`

**Validation:** `cd mind-palace && go test ./plugin/ -run TestDocsUsingClued`

## Phase 3: The human tree

### 3.1: New guides from README sections

**Files:**
- Create: `docs/plugin.md`
- Create: `docs/session-capture.md`
- Create: `docs/code-sync.md`
- Create: `docs/context.md`
- Create: `docs/plans-and-stories.md`
- Create: `docs/development.md`
- Create: `docs/other-agents.md`
- Modify: `docs/code-graph.md`
- Modify: `docs/context-templates.md`
- Modify: `README.md`
- Delete: `docs/agents.md`

**Depends on:** 1.3

- [ ] **Step 1: Move the README sections verbatim** — Using the README heading lines (`grep -n '^#' README.md`), cut and paste: lines of *What the plugin installs*, *Where the hooks are registered*, *How `scripts/clued` finds the binary* and *Hooks served by the binary* into `docs/plugin.md` under `# The clued plugin`; *Session capture*, *Daemon*, *Data model*, *Enrichers*, *MCP tools (`clued` server)*, *Session commands*, *Configuration*, *Running the daemon by hand* and *Live events* into `docs/session-capture.md` under `# Session capture`, with *Native memory* replaced by two lines linking `docs/memory.md`; *Code sync* into `docs/code-sync.md`; *Context collector* into `docs/context.md` under `# The context collector` with *Context templates* reduced to a link; *Plans and stories*, *Plans and stories are written by mind-palace* and *VSCode side panel* into `docs/plans-and-stories.md`; *Development*, *Protocol reference* and *Release binaries* plus the old CLAUDE.md *Build and test* bullets (from `docs/agents/working-on-clued.md`'s source commit, `git show HEAD~N:.claude/CLAUDE.md`) into `docs/development.md`; *Code graph* to the top of `docs/code-graph.md` under its H1. Headings keep their text so the anchors `configuration`, `code-sync`, `plans-and-stories`, `hooks-served-by-the-binary` and `development` exist in their new pages (demote `##` to `###` only where the new page's H1 requires it and the anchor text is unchanged). Relative links inside moved text (`docs/x.md`, `mind-palace/README.md`, `PROTOCOL.md`) become `x.md`, `../mind-palace/README.md`, `../PROTOCOL.md`.
- [ ] **Step 2: Rename the other-agents page** — `git mv docs/agents.md docs/other-agents.md`
- [ ] **Step 3: Run the link test and fix what it reports** — Expected after fixes: PASS. The README still holds the sections' old positions as empty gaps at this point; 3.2 rewrites it. — `cd mind-palace && go test ./plugin/ -run 'TestDocs|TestHeadingSlugs'`
- [ ] **Step 4: Commit** — `git add -A docs README.md && git commit -s -m 'docs: topic guides moved out of README verbatim; docs/agents.md renamed other-agents.md'`

**Validation:** `for f in plugin session-capture code-sync context plans-and-stories development other-agents; do test -f docs/$f.md; done && ! test -e docs/agents.md`

### 3.2: README.md as the front door

**Files:**
- Modify: `README.md`

**Depends on:** 3.1, 2.3

- [ ] **Step 1: Rewrite `README.md`** — Follow the design's *README.md, the human front door*: logo block kept; one paragraph; `## Prerequisites` and `## Install` kept from today (the install text for Claude Code, a line to `docs/other-agents.md` for other agents, a line to `docs/server.md` for a server); `## A short tour` (under 60 lines: the prime report at session start, `/clued-prime`, asking the agent what it did last time, a plan created with the tools, where the data lives); `## Remote mode` kept short with its heading unchanged, pointing at `docs/server.md#client-setup`; `## Guides`, a table `| Page | What it covers |` grouped by three bold rows *Using clued* (`docs/session-capture.md`, `docs/memory.md`, `docs/plans-and-stories.md`, `docs/context.md`, `docs/context-templates.md`, `docs/code-graph.md`, `docs/other-agents.md`, `docs/agents/using-clued.md` as "give this to your agent"), *Running clued* (`docs/plugin.md`, `docs/server.md`, `docs/code-sync.md`, `docs/github-app.md`), *Developing clued* (`docs/development.md`, `PROTOCOL.md`, `AGENTS.md`, `mind-palace/README.md`, `vscode-extension/README.md`); `## Free and paid` kept; `## Contributing` (CONTRIBUTING.md, SECURITY.md), `## License`. Check `wc -l README.md` is near 250 and `sed -n 1,80p README.md` ends inside Install.
- [ ] **Step 2: Run the tests** — `cd mind-palace && go test ./plugin/ -run 'TestDocs|TestHeadingSlugs'`
- [ ] **Step 3: Commit** — `git add README.md && git commit -s -m 'docs: README is the front door for people'`

**Validation:** `cd mind-palace && go test ./plugin/ -run TestDocsLinksResolve && test $(wc -l < ../README.md) -lt 320`

### 3.3: Link rewrite across the trees

**Files:**
- Modify: `docs/github-app.md`
- Modify: `docs/context-templates.md`
- Modify: `docs/code-graph.md`
- Modify: `docs/other-agents.md`
- Modify: `CONTRIBUTING.md`
- Modify: `vscode-extension/README.md`
- Modify: `AGENTS.md`
- Modify: `docs/agents/working-on-clued.md`

**Depends on:** 3.2

- [ ] **Step 1: Rewrite every link that pointed at a moved README section** — `grep -rn 'README.md#' docs CONTRIBUTING.md vscode-extension/README.md mind-palace/README.md skills` and change: `#plans-and-stories` → `docs/plans-and-stories.md#plans-and-stories`; `#code-sync` → `docs/code-sync.md#code-sync`; `#configuration` → `docs/session-capture.md#configuration`; `#hooks-served-by-the-binary` → `docs/plugin.md#hooks-served-by-the-binary`; `#development` → `docs/development.md#development`; `#remote-mode` stays. Relative prefixes per file (`../` from `docs/` and `vscode-extension/`). `grep -rn 'docs/agents.md'` → `docs/other-agents.md`. In `docs/agents/working-on-clued.md`, `see README "Where the hooks are registered"` → `docs/plugin.md#where-the-hooks-are-registered`.
- [ ] **Step 2: Run the tests** — `cd mind-palace && go test ./plugin/ -run 'TestDocs|TestHeadingSlugs'`
- [ ] **Step 3: Commit everything but the extension** — `git add docs CONTRIBUTING.md AGENTS.md mind-palace/README.md && git commit -s -m 'docs: links follow the sections to their new pages'`
- [ ] **Step 4: Commit the extension README apart** — This commit releases a patch version of the extension on merge (design decision). — `git add vscode-extension/README.md && git commit -s -m 'docs(vscode): point README links at the new guides'`

**Validation:** `cd mind-palace && go test ./plugin/ -run TestDocsLinksResolve && ! grep -rn 'docs/agents.md' --include='*.md' . | grep -v 'docs/plans\|docs/stories\|wiz\|__MACOSX\|node_modules'`

## Phase 4: The verification pass

### 4.1: The entry files and the agent pages

**Depends on:** 3.3

- [ ] **Step 1: Build the binary once** — `cd mind-palace && go build -o /tmp/mp ./cmd/mind-palace`
- [ ] **Step 2: Dispatch one subagent per page with the checklist from Constraints** — Pages: `README.md`, `AGENTS.md`, `.claude/CLAUDE.md`, `docs/agents/working-on-clued.md`, `docs/agents/using-clued.md`. Each subagent gets the page path, the checklist verbatim, the binary path and the rule that it edits only that page and reports the commands it ran and each sentence it changed. Also run `bash /home/robbiebyrd/.claude/plugins/cache/netresearch-claude-code-marketplace/agent-rules/4.0.1/skills/agent-rules/scripts/verify-content.sh .` and `.../verify-commands.sh .` on `AGENTS.md` and act on their findings.
- [ ] **Step 3: Record and commit** — Append each subagent's command list and change list to story 0271-i33's work log with `story_appendWorkLog`; `go test ./plugin/ -run 'TestDocs|TestHeadingSlugs'`; `git commit -s -m 'docs: verify the entry files and the agent pages against the code'`.

**Validation:** `cd mind-palace && go test ./plugin/ -run 'TestDocs|TestHeadingSlugs'`

### 4.2: The guides moved from README

**Depends on:** 3.3

- [ ] **Step 1: Dispatch one subagent per page** — Pages: `docs/plugin.md`, `docs/session-capture.md`, `docs/code-sync.md`, `docs/context.md`, `docs/plans-and-stories.md`, `docs/development.md`. Same brief as 4.1. For `docs/development.md` the subagent also reads `.github/workflows/mind-palace.yml`, `vscode-extension.yml`, `docs.yml`, `scripts/release-plan.sh` and `scripts/build-binaries.sh` and checks every job, shard and flag the page names.
- [ ] **Step 2: Record and commit** — Work log, tests, `git commit -s -m 'docs: verify the guides moved from README against the code'`.

**Validation:** `cd mind-palace && go test ./plugin/ -run 'TestDocs|TestHeadingSlugs'`

### 4.3: The existing guides

**Depends on:** 3.3

- [ ] **Step 1: Dispatch one subagent per page** — Pages: `docs/server.md`, `docs/context-templates.md`, `docs/code-graph.md`, `docs/github-app.md`, `docs/memory.md`, `docs/other-agents.md`. Same brief. For `docs/other-agents.md` the vendor snippets are checked against `mind-palace/session/agents/codex/testdata/README.md` for Codex and left as dated for the others (the page says when they were checked).
- [ ] **Step 2: Record and commit** — Work log, tests, `git commit -s -m 'docs: verify the topic guides against the code'`.

**Validation:** `cd mind-palace && go test ./plugin/ -run 'TestDocs|TestHeadingSlugs'`

### 4.4: Module, extension and contributor pages

**Depends on:** 3.3

- [ ] **Step 1: Dispatch one subagent per page** — Pages: `mind-palace/README.md` (every package row's path with `test -d`, every command with `--help`, every store plugin name against `store/*/` registrations), `vscode-extension/README.md` (every CLI call against `/tmp/mp <group> <command> --help`, every setting against `vscode-extension/package.json` `contributes.configuration`), `CONTRIBUTING.md` (every path and command), `mind-palace/codeparse/queries/README.md` (every capture name against a `tags.scm`). Same brief.
- [ ] **Step 2: Record and commit** — Work log, tests, `git commit -s -m 'docs: verify the module, extension and contributor pages'`. The extension README change, if any, goes in its own `docs(vscode):` commit.

**Validation:** `cd mind-palace && go test ./plugin/ -run 'TestDocs|TestHeadingSlugs'`

### 4.5: PROTOCOL.md

**Depends on:** 3.3

- [ ] **Step 1: Dispatch one subagent per section group** — Groups: sections 2 and 3 (hooks and the shim: every registration against `hooks/hooks.json`, every hook subcommand against `/tmp/mp hook --help`, every shim flag against `scripts/clued`); 4 and 5 (daemon and memory events: every route against `mind-palace/session/daemon/*.go`, every event kind against `mind-palace/session/*.go`); 6 (MCP: every tool name against `sessionmcp` and `mcpserver`, every operation against `/tmp/mp ops`); 7 and 8 (the server and the remote client: every route against `mind-palace/server/**/*.go` `HandleFunc`/`Handle` calls and `mind-palace/remote/`); 9 (the command line: every command and flag against `--help`); 10 and 11 (document model and configuration: every key against `mind-palace/schema/*.json`, `mind-palace/session/config*.go` and `mind-palace/config/`). The brief is the checklist at the level of names, routes, commands, keys and tool names; JSON example fields are not checked.
- [ ] **Step 2: Record and commit** — Work log, tests, `git commit -s -m 'docs: verify PROTOCOL.md's entrypoints, routes, commands and keys'`.

**Validation:** `cd mind-palace && go test ./plugin/ -run 'TestDocs|TestHeadingSlugs'`

## Phase 5: Close out

### 5.1: Coverage closed, full checks, pull request

**Depends on:** 4.1, 4.2, 4.3, 4.4, 4.5

- [ ] **Step 1: Close every GAP in the matrix** — Re-read the matrix in story 0268-44o's work log; every GAP line now names a section that exists (`grep` the anchor in the page) or is struck with the reason. Append the closed matrix to story 0268-44o's work log. The stories of this plan are 0268-44o (phase 1), 0269-axs (phase 2), 0270-107 (phase 3) and 0271-i33 (phases 4 and 5); set each `in_progress` when its first section starts and `complete` when its criteria are checked.
- [ ] **Step 2: Run the full repository checks** — `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./plugin/ && (cd .. && claude plugin validate . --strict)`
- [ ] **Step 3: Check the line budgets** — `test $(wc -l < AGENTS.md) -le 150 && test $(wc -l < .claude/CLAUDE.md) -le 30 && awk 'NR<=60' AGENTS.md | grep -q '^## Map' `
- [ ] **Step 4: Open the pull request** — Branch `docs/two-trees` against `main`. Title `docs: two documentation trees, README for people and AGENTS.md for agents`. Body: the design id 0039-u8z and this plan's id, the page map (old section → new page), the two new checks (`docs_test.go`, `docs.yml`), the note that the `docs(vscode):` commit releases an extension patch, and the attribution lines. Record the pull request on the stories with `story_patchFrontMatter` (`links.repo.pull_request`) and set each story's status as its criteria close.
- [ ] **Step 5: Hand off** — `remember` a handoff note: what merged, that story 0234-03j (Codex docs) is scoped to the new structure and still blocked on its plans, and the follow-up story for `/clued-setup` adding a pointer to the user's instruction file (create it with `story_create` if it does not exist).

**Validation:** `gh pr view --json state -q .state`

## Acceptance Criteria

- [ ] `README.md` is at most 320 lines, its first 80 lines end inside *Install*, and its *Guides* table links every page under `docs/` and `docs/agents/`
- [ ] `AGENTS.md` exists at the root, has at most 150 lines, its *Rules* table ends before line 60, it names no session MCP tool, and `claude plugin validate . --strict` passes
- [ ] `.claude/CLAUDE.md` starts with `@../AGENTS.md` and has at most 30 lines
- [ ] `docs/agents/working-on-clued.md` carries every convention and every repository-level layout row of the old `.claude/CLAUDE.md`; `mind-palace/README.md#layout` is the only package map
- [ ] `docs/agents/using-clued.md` names every session MCP tool with its mode, every skill, and the plans-and-stories workflow, and says a user may import it
- [ ] `docs/plugin.md`, `docs/session-capture.md`, `docs/code-sync.md`, `docs/context.md`, `docs/plans-and-stories.md`, `docs/development.md` and `docs/other-agents.md` exist; `docs/agents.md` does not; the anchors `plans-and-stories`, `code-sync`, `configuration`, `hooks-served-by-the-binary` and `development` exist in their new pages and `remote-mode` in README.md
- [ ] `go test ./plugin/ -run 'TestDocs|TestHeadingSlugs'` passes and `.github/workflows/docs.yml` runs it on Markdown-only changes
- [ ] Every page in the verification pass has a work log entry listing the commands run and the sentences changed; no page names a command, flag, key, route, tool, hook or path that the code on `main` does not have
- [ ] The coverage matrix in the work log has no open GAP line
- [ ] Story 0234-03j describes its Codex pages in terms of the new structure

## Self-Review

| Requirement | Delivered by |
|---|---|
| AGENTS.md hub, under 150 lines, rules first, one pointer to the tool guide | 2.1, Steps 3 and 5; 5.1, Step 3 |
| .claude/CLAUDE.md imports AGENTS.md with the right relative path | 2.1, Steps 1 and 4 |
| working-on-clued.md and one package map | 2.2 |
| using-clued.md self-contained with mode marks | 2.3 |
| New human guides, code graph fold, context page, other-agents rename | 3.1 |
| README front door with Guides table | 3.2 |
| Every deep link rewritten, extension commit apart | 3.3 |
| Link test, line cap, split, import, tool and skill coverage | 1.1, 2.1, 2.3 |
| docs workflow on Markdown-only changes | 1.2 |
| Coverage matrix and its gaps | 1.3; 5.1, Step 1 |
| Verification pass per page, PROTOCOL.md at the level of names and routes | 4.1 to 4.5 |
| Story 0234-03j aligned | done when this plan was written; 5.1, Step 5 hands it off |

**Placeholder scan:** No TBD. The only text left to the implementer is the prose of the pages, whose outlines the design fixes section by section, and the subagents' findings, which the checklist fixes in form.
**Residual risk:** The GitHub anchor algorithm in `headingSlugs` may differ from GitHub's on headings with unusual punctuation; `TestHeadingSlugs` pins the cases this repository has, and a mismatch shows as a false failure on a real link, never as a missed dead one. The verification subagents can miss a wrong claim the checklist does not reach (prose about behaviour with no name, number or path in it); the pass is as good as its checklist.

## Next Steps

1. Follow-up story: `/clued-setup` offers to add a pointer to `docs/agents/using-clued.md` (or a copy of it) to the user's own `AGENTS.md` or `CLAUDE.md`, with removal on uninstall
2. Story 0234-03j (Codex documentation) runs after its plans unblock, landing `docs/codex.md` in the Guides table
