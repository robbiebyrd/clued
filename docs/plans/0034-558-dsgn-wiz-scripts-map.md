---
id: 0034-558
title: 'Interactive map of wiz/scripts: lifecycle, contracts and dependencies'
type: dsgn
status: complete
priority: "4"
created: "2026-12-21T17:33:01.370Z"
updated: "2026-12-23T00:01:56.082Z"
completed: "2026-12-23T00:01:56.082Z"
tags:
  - wiz
  - diagram
  - docs
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    local: ~/clued/wiz-agents
sessions:
  - 53f2b596-dc79-42bb-bde1-eccbdda64c71
  - 59c992dc-7e02-4959-a73e-087c3c15b1de
---

# Interactive map of wiz/scripts: lifecycle, contracts and dependencies

## Summary

**Goal:** One offline HTML page that shows every script in `wiz-agents/wiz/scripts`: when it runs, what its contract is, and what it depends on, so Robbie can understand how wiz works by navigating instead of reading 34k lines.

**Problem:** wiz's backend is 125 non-test files under `scripts/` (about 34k lines of Node, plus `resolve-hud.cjs` and `refresh-wiz-conf.sh`). 23 hook registrations in `plugin.json` start some of them, a skill registers one more, about a dozen are hooks that other hooks run or load, and the CLIs are reached through `wiz-run` from commands and skills. `wiz-agents/wiz-scripts-reference.md` (9,900 lines, written 2026-12-15 from reading the code) documents each file, but as linear text: there is no way to see the shape of the whole, and its claims about who runs what were never checked mechanically.

**Approach:** A zero-dependency Node generator builds the map's structure from the code (registrations, which script runs or loads which, `wiz-run` callers, shared modules, daemon and outside-system use), takes each card's wording from the reference, flags the places where the two meaningfully disagree, and writes one self-contained HTML page with three linked views (lifecycle map, contract cards and dependency map), plus the lifecycle map as a Mermaid diagram in a Markdown file.

---

# Part 1 — Design

## Current State

- **Code:** `wiz-agents/wiz/scripts` (wiz plugin v5.3.1). `wiz-agents` is its own git repo and is git-ignored by clued. Since the reference was written only test files changed under `scripts/`.
- **Entry kinds:**
  1. Hooks registered in `wiz/.claude-plugin/plugin.json` (`hooks` → event → `{matcher, hooks:[{command, timeout}]}`, command `node ${CLAUDE_PLUGIN_ROOT}/scripts/<file> [args]`; a missing matcher means all tools, shown as `*`).
  2. Hooks registered in a skill's front matter while that skill is active: `skills/git-workflow/SKILL.md` registers `commit-lint.js` on PreToolUse `Bash`. (`skills/test-driven-development/SKILL.md` registers a Stop hook that is only an `echo`, not a script.)
  3. Hooks run by other hooks, as children (`user-prompt-submit-hook.js` keeps sibling script names in arrays and `spawn`s `node <scriptPath>`) or loaded in-process (`stop-hook.js` requires both `behavior-*-stop-hook.js`, `post-edit-hook.js` requires `secret-scanner.js`, `post-commit-hook.js` requires `post-commit-notify.js` and `yagni-auto-archive.js`, `workflow-gate.js` requires `dangerous-command-blocker.js` and `unattended-ask-hook.js`).
  4. CLIs called as `wiz-run <script>.js …` from `wiz/commands`, `wiz/skills`, `wiz/agents` and `wiz/shared/commands` (`wiz-context.js` 81 times, `stories-cli.js` 48). `wiz/bin/wiz-run` is the launcher.
  5. Library modules under `scripts/lib/` and `scripts/lib/wiz-jira/`.
  About 20 files have more than one of these roles (e.g. `budget-override.js` is a CLI and is required by `workflow-gate.js`; `session-start.js` and `compact-guard.js` are registered hooks and also libraries; `stories-cli.js`, `mdkb-bridge.js`, `jira-cli.js` are CLIs and libraries).
- **Daemon:** scripts reach the HUD daemon over `~/.claude/plugins/hud/sync/daemon.sock` through `lib/daemon-ipc.js`, directly or through `lib/notify-daemon.js` or `lib/jira-daemon-bridge.js`. The daemon's source is `wiz-agents/hud`.
- **Reference:** `wiz-agents/wiz-scripts-reference.md` has a hook map table, a CLI map, environment variable and state-file indexes, notable findings, and 126 per-file entries headed `### \`<path>\`` (mostly `scripts/…`, plus `bin/wiz-run` and `wiz/tools/…`) with bullet fields **Kind**, **Purpose**, **Invoked by**, **Usage**, **Input**, **Files read**, **Output**, **Behaviour** (and more on some). **Kind** and **Invoked by** are free prose ("CLI (through wiz-run) and Library", "Library (used by X). Its standalone main is not registered.", "mentions it in prose or comments only", test and doc files, group phrases). Per-file entries run from `## Session lifecycle, setup and compaction` (line 522) to just before `## Appendix: Lansweeper references` (line 5369); everything after that is quoted appendix material and must not be parsed as cards.

## Decisions

- **Mixed sources: structure from the code, card wording from the reference** — Chosen by Robbie. The map is what he navigates by, so its edges must be checked against the code; the reference already holds careful per-file prose that would be expensive to rewrite.
- **Three views on one page: lifecycle map as the entry, contract cards it links to, dependency map as a second view linking to the same cards** — Chosen by Robbie from mockups of all three.
- **Disagreements between code and reference are shown, not hidden** — Chosen by Robbie's goal of knowing which parts to trust: a badge on the affected card and one 'Mismatches' panel listing them all.
- **(Claude's call) A file has a set of roles, not one kind** — Roles: `registered-hook`, `skill-hook`, `child-hook` (spawned by a hook), `loaded-by-hook` (required in-process by a hook script), `cli` (called through `wiz-run`, or has `require.main === module` and reads argv), `library` (required by any other file), `unreferenced` (none of these). Roughly 20 files have two or more, and a single kind would misdescribe them. The card header shows all roles; the dependency map places a file in the leftmost column one of its roles belongs to.
- **(Claude's call) The cross-check flags only meaningful disagreements** — A raw diff of prose against code edges would bury the real ones. Rules are under Cross-check; anything that still proves noisy goes into a small hand-kept `accepted-mismatches.json` (each entry: file, rule, reason) that suppresses it and is listed on the panel as "accepted".
- **(Claude's call) Skill-registered hooks appear on the lifecycle map** — They are entry points. They sit in their event's lane, marked "while skill `<name>` is active". Only hooks whose command runs a file under `scripts/` are drawn.
- **(Claude's call) Cards show the reference's text as written, including its **Bug:** notes, with those notes highlighted** — They are among the most useful parts of the reference for understanding behaviour. Not checked against the code (out of scope).
- **(Claude's call) A zero-dependency Node generator writes one self-contained HTML file: inline CSS, JS and data, no CDN, no build step** — wiz is Node, so `node` is already there; one file opens offline from disk and can be regenerated by rerunning one command.
- **Also a Mermaid lifecycle map in Markdown** — Chosen by Robbie, so the lifecycle can be read where Mermaid renders (GitHub, VS Code's Markdown preview) without opening the page. The dependency map stays HTML-only: ~130 nodes in Mermaid are a tangle.
- **(Claude's call) Output and generator live in `wiz-agents/scripts-map/`, untracked; nothing is written inside `wiz-agents/wiz/`** — Keeps the vendored plugin untouched and sits next to the reference it reads. Committing it to the wiz-agents repo is Robbie's choice later.
- **(Claude's call) Kept local, not published** — wiz is a proprietary plugin (`license: PROPRIETARY`) and the reference quotes company material; publishing as a private artifact can be offered at the end, not done by default.

### Rejected alternatives

- **Render only from the reference** — Fastest, but every edge on the map would rest on an unchecked reading.
- **Rebuild everything from the code, agents rewriting all 126 cards** — Repeats work that already exists for little gain.
- **Mermaid or a graph library for layout** — Needs a CDN or bundling; auto-layout of ~130 nodes is unreadable. The lifecycle is naturally a list of lanes, and the dependency map works better as columns with highlight-on-select.
- **One primary kind per file** — Misdescribes the ~20 files with several roles and floods the cross-check.
- **Two-way diff of every name in Invoked by** — The field names tests, docs, comment mentions and groups; most differences would be noise.

## Design

### Extractor (code → facts)

Reads `wiz/.claude-plugin/plugin.json`; every non-test file under `wiz/scripts` (`.js`, `.cjs`, `.sh`; excluding `__fixtures__` and `*.test.js`); `wiz/bin/wiz-run`; and `wiz/commands`, `wiz/skills`, `wiz/agents`, `wiz/shared/commands` for `wiz-run` calls and skill front-matter `hooks:`. Produces `facts.json`:
- **files:** path, lines, roles (set, see Decisions), has `require.main === module`, exports.
- **registrations:** source (`plugin.json` or `skill:<name>`), event, matcher (`*` when absent), script, args (e.g. `--post`), timeout, in registration order.
- **edges:** `runs` (a file that calls `spawn`/`spawnSync`/`execFile*`/`fork` and names a sibling script file as a string literal anywhere in the file), `loads` (relative `require` of another file under `scripts/`), `called-by-command` (`wiz-run X.js` in a commands/skills/agents/shared file, with the file list and count).
- **contract signals from code:** reads stdin; argv/subcommands where cheaply visible; output kinds seen (`additionalContext`, `permissionDecision` values, `decision: 'block'`, `exit(2)`); `process.env.*` names; daemon use (requires `lib/daemon-ipc`, `lib/notify-daemon` or `lib/jira-daemon-bridge`, directly); outside programs from `execFileSync('<bin>'…)`/`spawn('<bin>'…)`; HTTPS hosts from literal URLs.
Comments are stripped before matching. Regex/line based, no parser dependency. Where a pattern can't be resolved (a name built at runtime) the fact is recorded as `unresolved` with file and line, not guessed. `.cjs` and `.sh` files get line counts and roles from who references them; their internals are not analysed.

### Reference parser (reference → cards)

Parses `wiz-scripts-reference.md` between the first per-file group heading and `## Appendix`. Each `### \`<path>\`` starts a card; top-level bullets `- **Label:** text` become fields, keeping nested bullets and numbered lists as Markdown. Also parses the hook map table (event, matcher, script, timeout, role) for the cross-check. Cards keep their original group (A–G) for grouping in the UI. Cards for files outside `scripts/` are kept only for `bin/wiz-run`; the `wiz/tools/` cards are dropped. A small Markdown-to-HTML subset (paragraphs, nested lists, bold, inline code, tables, links) renders card text; anything else is shown as escaped text.

### Cross-check

Lists each disagreement with both sides and a file:line where available. Rules:
1. **Registrations:** every `plugin.json` registration (event, matcher, timeout, args) against the reference's hook map table, both ways.
2. **Roles:** the card's **Kind** prose is mapped to roles by keyword (`Hook` with an event name → `registered-hook`; `Library`, `used by`, `standalone main is not registered` → `library`/`loaded-by-hook`, treated as the same thing; `CLI`, `wiz-run` → `cli`). A mismatch is a role the code shows that the prose names no equivalent of, or a hook registration the prose claims that the code lacks. `loaded-by-hook` and `library` never mismatch each other.
3. **Invoked by, one way:** a `runs` or `loads` edge or a hook registration found in code whose source file is not named anywhere in the card's **Invoked by** (or **Kind**) text. Names in the card that the code doesn't show are not flagged.
4. **Coverage:** non-test files with no card, and cards whose file does not exist.
5. **Accepted:** entries in `accepted-mismatches.json` are shown as accepted, not as open.
Prose claims (bugs, behaviour) are not checked.

### Lifecycle view (entry point of the page)

Lanes in session order: Setup, SessionStart, UserPromptSubmit, PreToolUse, PermissionDenied, PostToolUse, PreCompact, PostCompact, SubagentStart, SubagentStop, FileChanged, Stop. Each lane lists its registrations with matcher, timeout and args (skill hooks marked with their skill); under each, the scripts it runs (child process) and loads (in-process) as an indented tree, edge type marked, recursively. Daemon use shown as a marker on the script. A final lane, 'Called from commands and skills', lists the `wiz-run` CLIs with caller counts. Every script name is a link to its card.

### Contract cards

One card per file, addressed as `#card/<path>`. Header: path, roles, lines, mismatch badge. Two blocks: **From the code** (registrations, runs/runs-by and loads/loaded-by edges, stdin, output kinds, env vars, daemon, outside programs, libs it requires, each a link) and **From the reference** (Purpose, Usage, Input, Files read, Output, Behaviour and any other fields, rendered; **Bug:** notes highlighted). Files without a reference entry still get a card with the code block only.

### Dependency view

Three columns: entry points (registered and skill hooks, child hooks, CLIs) · shared modules (`lib/`, `lib/wiz-jira/`, plus top-level scripts whose roles are only `loaded-by-hook`/`library`) · outside wiz (HUD daemon socket, git, gh, claude, mdkb, Jira, OpenRouter and other hosts found, `~/.claude` files). A file with several roles sits in the leftmost column one of its roles belongs to. Selecting a node highlights what it uses and what uses it, with counts; each node links to its card. Usage counts sort the middle column.

### Mermaid lifecycle map

The generator also writes `wiz-agents/scripts-map/lifecycle.md` from the same facts: a short header (wiz version, generated time, a pointer to `index.html` for cards and the dependency map) and one `flowchart LR` block. One subgraph per event lane in session order; each registration is a node labelled with the script, matcher and args (skill hooks labelled with their skill); `runs` edges drawn solid (`-->|runs|`), `loads` edges dashed (`-.->|loads|`); daemon users get a `daemon` class. The `wiz-run` CLIs are left out of the Mermaid file (they are not part of the lifecycle and would double its size); the HTML lifecycle view keeps them. Node ids are derived from file paths with every character outside `[A-Za-z0-9_]` replaced, and labels are quoted, so names like `user-prompt-submit-hook.js` and `Edit|Write` matchers are safe. Script names do not link anywhere in Mermaid (GitHub strips `click` links).

### C4 and sequence diagrams (added 2026-12-21)

Robbie asked for C4 and UML-style diagrams and chose three: a C4 context diagram, a C4 component diagram and one UML sequence diagram per hook event. UML class diagrams are out (the scripts are CommonJS functions with almost no classes). All three come from the same facts, are regenerated on every build, and are Mermaid:

- `c4.md`: a `C4Context` block. It shows the developer, Claude Code, wiz (hook registrations, events and files counted), the HUD daemon when any file talks to it, one external system per host found, and one "Command-line programs" system that lists the programs, most used first. Relations are counted in scripts. Then a `C4Component` block, with the reference's groups (A–G, from the cards' `group` and `groupTitle`) as components inside a `wiz/scripts` boundary. Files without a card form a "Not in the reference" component. Externals are Claude Code, "Commands, skills and agents", the HUD daemon, programs and network hosts. Relations: Claude Code → group (hook registrations), commands → group (CLIs called), group → group (`runs` and `loads` edges that cross groups, counted), and group → externals (scripts counted).
- `sequences.md`: for each lifecycle lane, in session order, a `## <Event>` heading and a `sequenceDiagram`. Claude Code sends the event to each registered script, labelled with its matcher and args. Lanes with several registrations wrap each in `par … and … end`, because Claude Code runs matching hooks in parallel. The hook then reaches its lifecycle tree: `runs` as a message, `loads` as an in-process call, and an async message to the HUD daemon for daemon users. The reply to Claude Code lists the script's outputs (`additionalContext`, `permissionDecision:x`, `decision:x`, `exit:2`), or "no output".
- The page gets a **Diagrams** tab: lifecycle, C4 context, C4 components and every sequence diagram. `node build.js --svg` renders every diagram to SVG with mermaid-cli (`npx -y @mermaid-js/mermaid-cli`, one run over a Markdown file holding all blocks) and shows each as an `<img>` (so no SVG script can run). The pictures are written to `diagrams/<id>.svg` beside `index.html`, not embedded: with the call diagrams below, embedding them as data URIs made the page 38.5 MB, and as files it is about 1.7 MB, with the pictures loading lazily. With `--svg` the page therefore needs its `diagrams/` folder next to it; a plain build is still one self-contained file. Mermaid is told to use Arial for drawing and measuring, because its default font is not on the reader's machine and a wider fallback spills out of the boxes. A plain build stays dependency-free and shows each diagram's Mermaid source with a note to rebuild with `--svg`. If `--svg` is given and mermaid-cli fails, the build stops with its error.
- Mermaid's C4 support is marked experimental and its layout is basic; grouping to seven components keeps it readable.

### Functions and their contracts (added 2026-12-21)

Robbie asked for the functions inside the files: a diagram of how they connect, and docs on each function's contract. He chose **contracts from the code** (no hand-written prose) and accepted **`acorn`** as the map's one dependency (`package.json`, exact version), because regular expressions cannot find functions and calls reliably.

- **Inventory.** Each JavaScript file is parsed with acorn (`ecmaVersion: 'latest'`, script mode, hash-bang and top-level return allowed, comments collected). A file acorn cannot parse gets `parseError` and no functions; the build goes on. A function has:
  - a name;
  - its kind: declaration, `const` arrow or function, object or `module.exports` property, class method, or assignment such as `foo.bar = function`; a `get`/`set` accessor is a getter or setter, written `get A.v` / `set A.v(x)` and never the target of a call; inside the class, `this.v` used as a value links to the getter as a read and `this.v = …` to the setter as a set (`+=` and `++` both);
  - its line range, its parameters as written, and whether it is async;
  - its export name, if exported through `module.exports` or `exports`;
  - the function it is nested in, if any.
  Anonymous callbacks are not functions of their own; what they do belongs to the function that contains them.
- **Contract from JSDoc.** The `/** … */` block directly above the declaring statement or property gives the description, `@param {type} name - text`, `@returns`/`@return` and `@throws`. A function with no block is marked *undocumented*. A doc problem is flagged when an `@param` name is not a real parameter, or a real parameter is missing while the block documents others. Destructured parameters match by position.
- **Contract from the code.** Collected per function body, excluding nested named functions:
  - files read and written (`fs` calls, first argument as written);
  - processes started (child_process calls);
  - environment variables read;
  - `process.exit` codes;
  - stdout and stdin use;
  - network calls (`fetch`, `http(s).request`);
  - whether it throws.
- **Calls.** These are resolved:
  - calls to functions of the same file by name, and `this.m()` inside a class;
  - calls through a relative require (`x.fn()`, destructured `{ fn }`, and `require('./y').fn()`), resolved to the export of that file.
  A bare name resolves to the function of that name in the nearest enclosing scope (the caller's body, each function it is nested in, then the top level), and a parameter of that name hides the functions further out. When a file has two functions of one name, each is told apart by `name@line` (its id in links and diagrams). A function exported under several names (`{ warn: write, error: write }`) is found through any of them.
  Each function lists what it calls and what calls it. Unresolved calls to unknown names are not listed. When top-level code calls functions or has effects, the file gets a `(top level)` entry (described by the file's header comment), so a function called only from the script's main body still shows a caller.
- **Page.** Each card gets a *Functions* section: signature and badges (exported, async, undocumented, doc problem), the JSDoc text, parameters, returns, throws, the code-derived effects, and links to calls and callers. A function can be linked directly as `#card/<path>::<function>`. Each card with at least two functions, or any cross-file call, also gets a **call diagram**. This is a Mermaid flowchart of the file's functions, exported ones marked, with calls between them and calls out to other files' functions grouped by file. The diagrams are also written to `functions.md` and rendered with `--svg` like the others.

### Page shell

Top bar with the three views, a filter box that narrows every view by file name, and the Mismatches panel (open and accepted). Hash routing so the back button works between map and cards. Header line states the wiz version, the reference's date and when the page was generated.

### Error Handling

The generator fails loudly (non-zero exit, message naming the file) if `plugin.json` doesn't parse or the reference's per-file section can't be found; an individual unparseable card, skill front matter or unresolved edge is recorded and shown, not fatal.

### Edge Cases

- `workflow-gate.js` is registered twice (Pre, and Post with `--post`): one card, two registrations.
- `user-prompt-submit-hook.js` names its children in arrays, not at the `spawn` call: the 'string literal of a sibling script in a spawning file' rule covers it.
- `knowledge-capture.js` is loaded by both a child hook (`correction-detection-hook.js`) and a CLI (`plan-tracker.js`): it appears under both in the views.
- `wiz-run.js` is a copy of `bin/wiz-run` installed by `session-start.js`; it is a file like any other.
- Scripts mentioned only in comments must not become edges: strip comments before matching.

## Testing

`node:test`, no dependencies: unit tests for the extractor on small fixture folders (registration parsing incl. missing matcher, skill front-matter hooks, require edges, spawn-by-array, comment stripping, unresolved names, multi-role files) and for the reference parser and Kind-to-roles mapping on excerpts (fields, nested lists, stop at the appendix). An end-to-end check runs the generator on the real folder and asserts: all 23 `plugin.json` registrations and the `commit-lint.js` skill hook appear; every non-test file under `scripts/` has a card or appears in 'no card'; the known edges exist (`user-prompt-submit-hook.js` runs `session-title-hook.js`, `story-verification-hook.js`, `correction-detection-hook.js`; `stop-hook.js` loads both `behavior-*-stop-hook.js`; `post-edit-hook.js` loads `secret-scanner.js`; `workflow-gate.js` loads `dangerous-command-blocker.js`); and the page contains no external URL in a `src`/`href` that loads a resource. For `lifecycle.md`: a unit test checks node-id escaping and quoting on awkward names and matchers, and the end-to-end check asserts every registration appears as a node and the block parses with `@mermaid-js/mermaid-cli` (`npx -y @mermaid-js/mermaid-cli`) when it is available, skipped otherwise; Robbie checks it renders in VS Code's preview. The open mismatch count is printed so a noisy rule is visible at once. Robbie checks the page by eye.

## Scope

**In scope:**

- Every non-test file under `wiz-agents/wiz/scripts` (including `lib/`, `lib/wiz-jira/`, `.cjs` and `.sh`), plus `bin/wiz-run`
- The three views and the mismatch panel described above
- `lifecycle.md`, the lifecycle map as Mermaid
- A rerunnable generator command

**Out of scope:**

- The HUD daemon's internals (`wiz-agents/hud`) — Shown as one outside node with the scripts that use it; diagramming it is a separate job.
- Test files, commands, skills, agents and `wiz/tools/` as nodes — Commands and skills appear only as caller counts for CLIs and as the source of skill hooks.
- Checking the reference's prose claims (bugs, behaviour) — Only structure is checked against the code.
- Publishing or committing the page — Robbie decides after seeing it.
