---
id: 0035-wb9
title: 'Build the wiz/scripts map: generator, HTML page and Mermaid lifecycle'
type: impl
status: complete
priority: "4"
created: "2026-12-21T17:42:53.830Z"
updated: "2026-12-23T00:02:06.935Z"
completed: "2026-12-23T00:02:06.935Z"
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
  plans:
    - ["0034-558", "parent"]
progress:
  "1":
    status: pending
  "1.1":
    status: pending
  "1.2":
    status: pending
  "2":
    status: pending
  "2.1":
    status: pending
  "3":
    status: pending
  "3.1":
    status: pending
  "4":
    status: pending
  "4.1":
    status: pending
  "4.2":
    status: pending
  "5":
    status: pending
  "5.1":
    status: pending
sessions:
  - 53f2b596-dc79-42bb-bde1-eccbdda64c71
  - 59c992dc-7e02-4959-a73e-087c3c15b1de
---

# Build the wiz/scripts map: generator, HTML page and Mermaid lifecycle

## Summary

**Goal:** `node build.js` in `wiz-agents/scripts-map/` writes `index.html` (lifecycle map, contract cards, dependency map, mismatches) and `lifecycle.md` (Mermaid) for every non-test file in `wiz-agents/wiz/scripts`.

**Problem:** Design 0034-558 describes the page; nothing builds it yet.

**Approach:** Small CommonJS modules with no dependencies, each tested with `node:test` on fixtures: extract facts from the code, parse the reference, cross-check, build the lifecycle model, render Mermaid and HTML; then run it on the real folder and look at the result.

---

# Part 2 — Implementation

**Architecture:** A pipeline of pure functions: `extractFacts(wizRoot)` → `Facts`; `parseReference(md)` → `Reference`; `crossCheck(facts, ref, accepted)` → `Mismatch[]`; `buildLifecycle(facts)` → `Lifecycle`; `renderMermaid(lifecycle, meta)` and `renderHtml(model)` → strings. `build.js` reads inputs, calls them in order and writes three files. Card Markdown is rendered to HTML at build time; the page's client script (`page/app.js`) only routes, filters and highlights.

Shared types (all paths relative to the wiz root `wiz-agents/wiz`, e.g. `scripts/workflow-gate.js`, `bin/wiz-run`):
- `Facts = { meta: {wizVersion}, files: {[path]: FileFacts}, registrations: Registration[], edges: Edge[], commandCalls: {[path]: {count, callers: string[]}}, unresolved: {file, line, text}[] }`
- `FileFacts = { path, lines, roles: string[], isMain, readsStdin, readsArgv, outputs: string[], env: string[], daemon, programs: string[], hosts: string[] }`
- `Registration = { source: 'plugin.json' | 'skill:<name>', event, matcher, script, args: string[], timeout: number|null }`
- `Edge = { from, to, type: 'runs'|'loads', line }`
- `Reference = { cards: {[path]: Card}, hookTable: HookRow[] }`; `Card = { path, group, groupTitle, fields: {label, md, html}[] }`; `HookRow = { event, matcher, script, args, timeout, role }`
- `Mismatch = { file, rule: 'registration'|'roles'|'invoked-by'|'coverage', code, reference, accepted, reason? }`
- `Lifecycle = { lanes: {event, entries: {registration, tree}[]}[], clis: {path, count, callers}[] }`; `TreeNode = { path, via: null|'runs'|'loads', daemon, children: TreeNode[] }`
- Roles: `registered-hook`, `skill-hook`, `child-hook`, `loaded-by-hook`, `cli`, `library`, `launcher` (only `bin/wiz-run`; builder's call, not in the design), `unreferenced`.

**Tech Stack:** Node.js 22 (installed: v22.23.1), CommonJS, `node:test` and `node:assert/strict`, only `node:` built-ins. Optional: `npx -y @mermaid-js/mermaid-cli` to parse-check the Mermaid file.

## Constraints

- No npm dependencies; only `node:` built-in modules. No `package.json` needed.
- Write only under `wiz-agents/scripts-map/`. Never write under `wiz-agents/wiz/`.
- Do not commit: `scripts-map/` stays untracked in the wiz-agents repo (design decision). Where a step would commit, run the whole suite instead.
- The page loads no external resource: no `src=` or `<link href=` to http(s). Links inside card text may point to the web.
- Run tests from `wiz-agents/scripts-map` with `node --test test/*.test.js` (explicit glob, so fixture files are never run as tests).
- Default inputs of `build.js`: `--wiz ../wiz`, `--reference ../wiz-scripts-reference.md`, `--out .`, resolved from the script's own folder.
- Event lane order: Setup, SessionStart, UserPromptSubmit, PreToolUse, PermissionDenied, PostToolUse, PreCompact, PostCompact, SubagentStart, SubagentStop, FileChanged, Stop (exported as `EVENT_ORDER` from `lib/lifecycle.js`).

## Files

| File | Change | Responsibility |
|---|---|---|
| `wiz-agents/scripts-map/lib/source.js` | create | `stripComments`, `listScriptFiles` |
| `wiz-agents/scripts-map/lib/extract.js` | create | `extractFacts`: registrations, edges, signals, roles |
| `wiz-agents/scripts-map/lib/markdown.js` | create | `mdToHtml`: the escaped Markdown subset for card text |
| `wiz-agents/scripts-map/lib/reference.js` | create | `parseReference`, `kindToRoles` |
| `wiz-agents/scripts-map/lib/crosscheck.js` | create | `crossCheck` |
| `wiz-agents/scripts-map/lib/lifecycle.js` | create | `EVENT_ORDER`, `buildLifecycle` |
| `wiz-agents/scripts-map/lib/mermaid.js` | create | `mermaidId`, `renderMermaid` |
| `wiz-agents/scripts-map/lib/html.js` | create | `renderHtml`: inlines CSS, JS and data |
| `wiz-agents/scripts-map/page/app.js` | create | Client: routing, the three views, cards, filter, highlight; exports `parseRoute` under Node |
| `wiz-agents/scripts-map/page/style.css` | create | Page styles |
| `wiz-agents/scripts-map/build.js` | create | CLI: read inputs, run the pipeline, write `facts.json`, `index.html`, `lifecycle.md`, print counts |
| `wiz-agents/scripts-map/accepted-mismatches.json` | create | Hand-kept accepted mismatches `[{file, rule, match?, reason}]` |
| `wiz-agents/scripts-map/test/` | create | One `*.test.js` per module, `e2e.test.js`, `fixtures/wiz-mini/` and `fixtures/reference-mini.md` |

## Phase 1: Facts from the code

### 1.1: Source helpers, file list and registrations

**Files:**
- Create: `wiz-agents/scripts-map/lib/source.js`
- Create: `wiz-agents/scripts-map/lib/extract.js`
- Create: `wiz-agents/scripts-map/test/source.test.js`
- Create: `wiz-agents/scripts-map/test/extract.test.js`
- Create: `wiz-agents/scripts-map/test/fixtures/wiz-mini/`

**Depends on:** none

**Interfaces:**
- Produces: `stripComments(src: string): string` (removes `//` and `/* */` comments, keeps string and template literal contents, keeps every newline so line numbers hold); `listScriptFiles(wizRoot: string): string[]` (sorted `scripts/…` paths of `.js`, `.cjs`, `.sh`, excluding `*.test.js` and `scripts/__fixtures__/`); `extractFacts(wizRoot: string): Facts` with `meta`, `files` (path, lines) and `registrations` filled in this section.

- [ ] **Step 1: Build the fixture** — `test/fixtures/wiz-mini/`: `.claude-plugin/plugin.json` (version `9.9.9`; PreToolUse with no matcher → `scripts/gate.js`, timeout 8; PostToolUse matcher `Edit|Write` → `scripts/gate.js --post`; UserPromptSubmit → `scripts/prompt-hook.js`, no timeout; Stop → `scripts/stop-hook.js`); `skills/git/SKILL.md` whose front matter `hooks:` registers PreToolUse `Bash` → `node ${CLAUDE_PLUGIN_ROOT}/scripts/lint.js`, and `skills/tdd/SKILL.md` whose Stop hook is `echo hi`; `scripts/` files named by later tests; `scripts/gate.test.js`; `scripts/__fixtures__/x.js`; `bin/wiz-run`.
- [ ] **Step 2: Write failing tests** — `stripComments`: `"a // b\nc"` → `"a \nc"`; `"x = 'http://h/p' // c"` keeps `'http://h/p'`; a `/* … */` spanning 2 lines leaves 2 newlines; a backtick string containing `//` survives. `listScriptFiles(fixture)` excludes `scripts/gate.test.js` and `scripts/__fixtures__/x.js`. `extractFacts(fixture).registrations` deep-equals, in order: `{source:'plugin.json', event:'PreToolUse', matcher:'*', script:'scripts/gate.js', args:[], timeout:8}`, the PostToolUse one with `matcher:'Edit|Write', args:['--post']`, UserPromptSubmit with `timeout:null`, Stop, then `{source:'skill:git', event:'PreToolUse', matcher:'Bash', script:'scripts/lint.js', args:[], timeout:null}`; no entry for the `echo` hook. `meta.wizVersion === '9.9.9'`; `files['scripts/gate.js'].lines` equals the fixture's line count.
- [ ] **Step 3: Run them and see them fail** — `node --test test/source.test.js test/extract.test.js`
- [ ] **Step 4: Implement `stripComments`, `listScriptFiles` and the registration part of `extractFacts`** — `stripComments` is a small character scanner with states code / single / double / template / line comment / block comment (no regex). Commands are parsed with `/scripts\/(\S+)((?:\s+\S+)*)$/` after `${CLAUDE_PLUGIN_ROOT}/`; a command without `scripts/` is skipped. Skill front matter: read the block between the first two `---` lines of each `skills/*/SKILL.md` and parse its `hooks:` with a minimal indentation-based reader for the shape above (no YAML library). A `plugin.json` that does not parse throws `Error('plugin.json: <message>')`.
- [ ] **Step 5: Run them and see them pass** — `node --test test/source.test.js test/extract.test.js`

**Validation:** `node --test test/*.test.js`

### 1.2: Edges, contract signals and roles

**Files:**
- Create: `more files under wiz-agents/scripts-map/test/fixtures/wiz-mini/`
- Modify: `wiz-agents/scripts-map/lib/extract.js`
- Modify: `wiz-agents/scripts-map/test/extract.test.js`

**Depends on:** 1.1

**Interfaces:**
- Consumes: `stripComments`, `listScriptFiles` (1.1).
- Produces: `extractFacts` now fills `edges`, `commandCalls`, `unresolved` and every `FileFacts` field including `roles`.

- [ ] **Step 1: Extend the fixture** — `prompt-hook.js` holds `const HOOKS = ['child-a.js']` and calls `spawn('node', [p])`; `child-a.js` does `require('./lib/kc')`; `stop-hook.js` does `require('./behave')`, reads stdin with `fs.readFileSync(0)`, prints `decision: 'block'` and `process.exit(2)`; `behave.js` has a comment `// see prompt-hook.js` and `require('./stop-hook')` (a cycle); `gate.js` requires `./lib/daemon-ipc`, uses `process.env.WIZ_X`, `permissionDecision: 'defer'`, `execFileSync('git', …)` and `'https://api.example.com/v1'`, and `require(path.join(__dirname, 'lib', 'dyn'))`; `lib/kc.js`, `lib/daemon-ipc.js`; `cli.js` with `require.main === module` and `process.argv`; `lonely.js` referenced by nothing; `commands/c.md` and `shared/commands/s.md` each containing `wiz-run cli.js list` (twice in `c.md`).
- [ ] **Step 2: Write failing tests** — Edges include `{from:'scripts/prompt-hook.js', to:'scripts/child-a.js', type:'runs'}`, `{from:'scripts/child-a.js', to:'scripts/lib/kc.js', type:'loads'}`, `{from:'scripts/stop-hook.js', to:'scripts/behave.js', type:'loads'}` (each with a `line`); no edge from `behave.js` to `prompt-hook.js` (comment). A string literal of a sibling script inside `require(...)` yields `loads`, never `runs`. `unresolved` has one entry for `gate.js` with the `path.join` line. `commandCalls['scripts/cli.js']` is `{count:3, callers:['commands/c.md','shared/commands/s.md']}`. `files['scripts/stop-hook.js']`: `readsStdin:true`, `outputs` includes `'decision:block'` and `'exit:2'`. `files['scripts/gate.js']`: `daemon:true`, `env:['WIZ_X']`, `outputs` includes `'permissionDecision:defer'`, `programs:['git']`, `hosts:['api.example.com']`. Roles: `gate.js` ⊇ `registered-hook`; `lint.js` = `['skill-hook']`; `child-a.js` ⊇ `child-hook`; `behave.js` ⊇ `loaded-by-hook`, `library`; `lib/kc.js` = `['library']` (lib files only ever get `library`); `cli.js` ⊇ `cli`; `lonely.js` = `['unreferenced']`; `bin/wiz-run` = `['launcher']`.
- [ ] **Step 3: Run them and see them fail** — `node --test test/extract.test.js`
- [ ] **Step 4: Implement edges, signals and roles in `extract.js`** — All matching runs on `stripComments` output. `loads`: `require('<relative literal>')` resolved against the file's folder with `.js`/`.cjs`/`/index.js` tried; non-relative literals ignored; a non-literal argument → `unresolved`. `runs`: only in a file that calls `spawn|spawnSync|execFile|execFileSync|fork(`; every quoted literal ending in a sibling script's basename that is not inside a `require(`, resolved by same folder first, then a unique basename under `scripts/`. Signals: `readsStdin` = `readFileSync(0` or `'/dev/stdin'` or `process.stdin`; `readsArgv` = `process.argv`; `outputs` from `additionalContext`, `permissionDecision: '<v>'`, `decision: '<v>'`, `exit(2)`; `env` = sorted unique `process.env.NAME`; `daemon` = loads any of `lib/daemon-ipc.js`, `lib/notify-daemon.js`, `lib/jira-daemon-bridge.js`; `programs` = first literal argument of `execFileSync|execFile|spawn|spawnSync` when it is not `node`/`process.execPath`; `hosts` = hostnames of `https?://` literals. `commandCalls` scans `commands`, `skills`, `agents`, `shared/commands` (`.md`) for `wiz-run (\S+\.js)`. Roles per the design's rules, computed to a fixpoint (a child of a child hook is a child hook); `cli` = in `commandCalls`, or `isMain && readsArgv` without a hook role; `.cjs`/`.sh` files get roles only from references; `unreferenced` when no other role.
- [ ] **Step 5: Run them and see them pass** — `node --test test/*.test.js`

**Validation:** `node --test test/*.test.js`

## Phase 2: The reference

### 2.1: Markdown subset and reference parser

**Files:**
- Create: `wiz-agents/scripts-map/lib/markdown.js`
- Create: `wiz-agents/scripts-map/lib/reference.js`
- Create: `wiz-agents/scripts-map/test/markdown.test.js`
- Create: `wiz-agents/scripts-map/test/reference.test.js`
- Create: `wiz-agents/scripts-map/test/fixtures/reference-mini.md`

**Depends on:** none

**Interfaces:**
- Produces: `mdToHtml(md: string): string`; `parseReference(md: string): Reference` (each field carries `md` and `html`); `kindToRoles(text: string): Set<string>`.

- [ ] **Step 1: Write the excerpt fixture** — `reference-mini.md` copies the real layout: a `## Hook map` table with rows `| PreToolUse | * | \`workflow-gate.js\` | 8 | … |`, `| PostToolUse | * | \`workflow-gate.js --post\` | 8 | … |`, `| UserPromptSubmit | * | \`user-prompt-submit-hook.js\` | – | … |`, `| PreToolUse | Edit\|Write | \`story-criteria-guard.js\` | 2 | … |`; two group headings (`## Session lifecycle, setup and compaction`, `## CI, launcher, daemon IPC and shared libraries`); cards `### \`scripts/a.js\`` (fields Kind, Purpose, Invoked by, Behaviour with a nested list and a 1./2. list and a `**Bug:**` item), `### \`scripts/lib/b.js\`` (with `- **Invoked by (required by):**`), `### \`bin/wiz-run\``, `### \`wiz/tools/\` (clippy)`; then `## Appendix: Lansweeper references` followed by a `### \`scripts/fake.js\`` that must not become a card.
- [ ] **Step 2: Write failing tests** — `mdToHtml`: `'<script>x</script>'` → contains `&lt;script&gt;` and no `<script`; `` '`<b>`' `` → `<code>&lt;b&gt;</code>`; `'**K:** v'` → `<strong>K:</strong> v`; `[t](https://x.y)` → `<a href="https://x.y">t</a>`; `[t](javascript:alert(1))` → plain text `t`; a 2-level `-` list → nested `<ul>`; `1.`/`2.` → `<ol>`; a pipe table → `<table>` with `\|` unescaped in cells; a list item starting `**Bug:**` gets `class="bug"`. `parseReference`: card keys are exactly `['bin/wiz-run','scripts/a.js','scripts/lib/b.js']`; `scripts/a.js` has `group:'A'`, `groupTitle:'Session lifecycle, setup and compaction'`, field labels in order `['Kind','Purpose','Invoked by','Behaviour']`, and the Behaviour `md` keeps its nested and numbered lists; `scripts/lib/b.js` group `'B'`; `hookTable[1]` is `{event:'PostToolUse', matcher:'*', script:'scripts/workflow-gate.js', args:['--post'], timeout:8, …}`, `hookTable[2].timeout === null`, `hookTable[3].matcher === 'Edit|Write'`. `parseReference('# nothing')` throws `/per-file section not found/`. `kindToRoles('CLI (through wiz-run) and Library')` = {cli, library}; `'Library (used by x). Its standalone main is not registered.'` = {library}; `'Hook (PreCompact, no matcher, timeout 10 s) and a library'` = {registered-hook, library}; `'Sub-hook of UserPromptSubmit. … spawns it'` = {child-hook}; `'Placeholder script with no registration.'` = {unreferenced}.
- [ ] **Step 3: Run them and see them fail** — `node --test test/markdown.test.js test/reference.test.js`
- [ ] **Step 4: Implement `mdToHtml`, `parseReference` and `kindToRoles`** — `mdToHtml` escapes `& < > "` before any inline rule; line-based block parser (blank-line paragraphs, list nesting by indent of 2+ spaces, tables by leading `|`); anything else stays escaped text. `parseReference`: groups are the `## ` headings from the one holding the first `### \`scripts/` heading up to `## Appendix` (exclusive), lettered A, B, … in order; a card's fields are its top-level `- **Label:** …` bullets, each running until the next top-level bullet or heading; cards kept only for `scripts/…` and `bin/wiz-run`. `kindToRoles` keyword rules: `Sub-hook`/`spawns`/`child` → child-hook; `Hook (` or `Hook,` with an event name → registered-hook; `skill` with `hook` → skill-hook; `Library`, `library`, `used by`, `standalone main is not registered` → library; `CLI`, `wiz-run` → cli; `Placeholder`, `no registration`, `no caller`, `Unreferenced` → unreferenced.
- [ ] **Step 5: Run them and see them pass** — `node --test test/*.test.js`

**Validation:** `node --test test/*.test.js`

## Phase 3: Cross-check

### 3.1: Mismatches between code and reference

**Files:**
- Create: `wiz-agents/scripts-map/lib/crosscheck.js`
- Create: `wiz-agents/scripts-map/test/crosscheck.test.js`
- Create: `wiz-agents/scripts-map/accepted-mismatches.json`

**Depends on:** 1.2, 2.1

**Interfaces:**
- Consumes: `Facts` (1.2), `Reference` and `kindToRoles` (2.1).
- Produces: `crossCheck(facts: Facts, ref: Reference, accepted: {file, rule, match?, reason}[]): Mismatch[]`, sorted by file then rule. `accepted-mismatches.json` starts as `[]`.

- [ ] **Step 1: Write failing tests** — Build `facts` and `ref` objects inline in the test. (1) registration: a code registration with no hook-table row → `{rule:'registration', file:'scripts/x.js', code:'PreToolUse * timeout 8', reference:'(none)'}`, and a table row with no code registration the other way; equal rows → nothing; skill registrations are not compared to the table. (2) roles: code roles {cli, library} vs Kind 'CLI and Library' → nothing; code {loaded-by-hook} vs Kind 'Library (used by y)' → nothing; code {registered-hook} vs Kind 'Library' → one `roles` mismatch; Kind claims a hook but the file has no registration → one `roles` mismatch. (3) invoked-by: edge `scripts/p.js` runs `scripts/c.js` and c's card text under any label starting `Invoked by` (incl. `Invoked by (required by)`) or `Kind` contains `p.js` → nothing; does not contain it → one `invoked-by` mismatch naming `scripts/p.js`; a name in the card that the code lacks → nothing; for a registered hook the source checked is `plugin.json`. (4) coverage: a file with no card → `{rule:'coverage', reference:'no card'}`; a card with no file → `{rule:'coverage', code:'no file'}`. (5) an accepted entry `{file, rule}` (with `match` a substring of code or reference, when given) turns the matching mismatch into `accepted:true, reason` and leaves others open.
- [ ] **Step 2: Run them and see them fail** — `node --test test/crosscheck.test.js`
- [ ] **Step 3: Implement `crossCheck`** — Registration rows compare on `event`, `matcher`, `script`, `args.join(' ')`, `timeout`. Roles: `library` and `loaded-by-hook` count as one; a code role `unreferenced` matches only Kind `unreferenced`. Name matching is by basename, so `p.js` in prose matches `scripts/p.js`.
- [ ] **Step 4: Run them and see them pass** — `node --test test/*.test.js`

**Validation:** `node --test test/*.test.js`

## Phase 4: Outputs

### 4.1: Lifecycle model and Mermaid file

**Files:**
- Create: `wiz-agents/scripts-map/lib/lifecycle.js`
- Create: `wiz-agents/scripts-map/lib/mermaid.js`
- Create: `wiz-agents/scripts-map/test/lifecycle.test.js`
- Create: `wiz-agents/scripts-map/test/mermaid.test.js`

**Depends on:** 1.2

**Interfaces:**
- Consumes: `Facts` (1.2).
- Produces: `EVENT_ORDER: string[]`; `buildLifecycle(facts: Facts): Lifecycle`; `mermaidId(s: string): string`; `renderMermaid(lc: Lifecycle, meta: {wizVersion, generatedAt}): string`.

- [ ] **Step 1: Write failing tests** — On `extractFacts(wiz-mini)`: lanes appear in `EVENT_ORDER` order and only for events with registrations; the UserPromptSubmit entry's tree is `prompt-hook.js` → (runs) `child-a.js`, and `lib/kc.js` is not in the tree (lib files stay out of lifecycle trees; builder's call, they appear in the dependency view); Stop's tree is `stop-hook.js` → (loads) `behave.js` and stops there although `behave.js` loads `stop-hook.js` back (cycle guard); `gate.js` nodes have `daemon:true`; the skill registration sits in the PreToolUse lane; `clis` is `[{path:'scripts/cli.js', count:3, callers:[…]}]`. Mermaid: `mermaidId('scripts/user-prompt-submit-hook.js') === 'scripts_user_prompt_submit_hook_js'`; the output holds a fenced ```` ```mermaid ```` block containing `flowchart LR`; one `subgraph` per lane; a node label for the PostToolUse registration contains `gate.js` and `Edit|Write` and `--post` inside double quotes; a label containing `"` is written as `#quot;`; the two `gate.js` registrations get two distinct node ids; runs edges use `-->|runs|`, loads edges `-.->|loads|`; daemon nodes get `:::daemon` and a `classDef daemon` line exists; the skill node's label contains `skill git`; `cli.js` does not appear; the header mentions `index.html`.
- [ ] **Step 2: Run them and see them fail** — `node --test test/lifecycle.test.js test/mermaid.test.js`
- [ ] **Step 3: Implement `buildLifecycle` and `renderMermaid`** — Trees follow `runs` and `loads` edges to files not under `scripts/lib/`, depth-first, stopping at a path already on the current branch. Mermaid node ids are `${event}_${index}_${mermaidId(path)}` so one script in two places is two nodes.
- [ ] **Step 4: Run them and see them pass** — `node --test test/*.test.js`

**Validation:** `node --test test/*.test.js`

### 4.2: HTML page and build command

**Files:**
- Create: `wiz-agents/scripts-map/lib/html.js`
- Create: `wiz-agents/scripts-map/page/app.js`
- Create: `wiz-agents/scripts-map/page/style.css`
- Create: `wiz-agents/scripts-map/build.js`
- Create: `wiz-agents/scripts-map/test/html.test.js`

**Depends on:** 2.1, 3.1, 4.1

**Interfaces:**
- Consumes: Everything above.
- Produces: `renderHtml({facts, ref, mismatches, lifecycle, meta}): string`; `parseRoute(hash: string): {view: 'lifecycle'|'deps'|'mismatches'|'card', path?: string}` exported from `page/app.js` when `module` exists; `build.js` CLI `node build.js [--wiz DIR] [--reference FILE] [--out DIR]`.

- [ ] **Step 1: Write failing tests** — `parseRoute('')` and `parseRoute('#lifecycle')` → `{view:'lifecycle'}`; `parseRoute('#deps')` → `{view:'deps'}`; `parseRoute('#card/scripts%2Flib%2Fwiz-jira%2Fauth.js')` and `parseRoute('#card/scripts/lib/wiz-jira/auth.js')` → `{view:'card', path:'scripts/lib/wiz-jira/auth.js'}`; an unknown hash → lifecycle. `renderHtml` on a small model: output starts `<!DOCTYPE html>`; contains `<script type="application/json" id="data">`; a card whose text contains `</script>` does not end that block early (the JSON has `\u003c`, and `JSON.parse` of the block's text round-trips the card); has no `src="http` and no `<link` with an http `href`; contains the inlined CSS and `parseRoute`. `build.js` run on wiz-mini plus `reference-mini.md` into a temp dir (via `child_process.execFileSync(process.execPath, …)`) exits 0, writes `facts.json`, `index.html`, `lifecycle.md`, and prints a line matching `/registrations: 5 .*cards: \d+ .*mismatches: open \d+, accepted \d+/`; with a missing reference file it exits 1 and names the file on stderr.
- [ ] **Step 2: Run them and see them fail** — `node --test test/html.test.js`
- [ ] **Step 3: Implement `page/style.css`, `page/app.js`, `renderHtml` and `build.js`** — `app.js` reads the JSON data block and renders on `hashchange`: lifecycle view (lanes as columns of boxes, trees indented with a `runs`/`loads` tag, a daemon marker, skill hooks tagged with their skill, a last lane of `wiz-run` CLIs with counts); card view (header: path, role chips, lines, mismatch badge; **From the code** block with every related path as a `#card/` link; **From the reference** block with the pre-rendered field HTML, `.bug` items highlighted; a card with no reference shows the code block only); dependency view (three columns per the design; clicking a node toggles highlight of what it uses and what uses it with counts, and draws SVG lines only for the selected node; a link opens its card); mismatches view (open first, then accepted with reasons). A top bar holds the view links, the filter box (narrows every view by path substring) and a header line with wiz version, the reference's date (its file mtime, `YYYY-MM-DD`) and generation time. DOM code runs only when `document` exists. `renderHtml` reads both page files with `fs.readFileSync` relative to `__dirname` and inlines them. `build.js` parses flags with `node:util` `parseArgs`, reads `accepted-mismatches.json` next to itself (missing → `[]`), writes the three files, prints the counts, and on any thrown error prints `build: <message>` to stderr and exits 1.
- [ ] **Step 4: Run them and see them pass** — `node --test test/*.test.js`

**Validation:** `node --test test/*.test.js`

## Phase 5: The real folder

### 5.1: End-to-end check, accepted mismatches and a look at the page

**Files:**
- Create: `wiz-agents/scripts-map/test/e2e.test.js`
- Modify: `wiz-agents/scripts-map/accepted-mismatches.json`

**Depends on:** 4.2

- [ ] **Step 1: Write the end-to-end test** — Skips when `../wiz/.claude-plugin/plugin.json` is absent. Runs the pipeline on `../wiz` and `../wiz-scripts-reference.md` and asserts: 23 registrations with source `plugin.json` plus `{source:'skill:git-workflow', script:'scripts/commit-lint.js', event:'PreToolUse', matcher:'Bash'}`; every path from `listScriptFiles` has a card or a `coverage` mismatch; edges exist for `user-prompt-submit-hook.js` runs `session-title-hook.js`, `story-verification-hook.js`, `correction-detection-hook.js`; `stop-hook.js` loads `behavior-correction-stop-hook.js` and `behavior-priors-stop-hook.js`; `post-edit-hook.js` loads `secret-scanner.js`; `workflow-gate.js` loads `dangerous-command-blocker.js`; `files['scripts/workflow-gate.js'].daemon === true`; `workflow-gate.js` appears in both the PreToolUse and PostToolUse lanes; the rendered page has no `src="http`; and `lifecycle.md` has a node for every registration. When `npx` is on PATH, `npx -y @mermaid-js/mermaid-cli -i lifecycle.md -o <tmp>/out.svg` exits 0; otherwise that assertion is skipped with a message.
- [ ] **Step 2: Run it** — `node --test test/e2e.test.js`
- [ ] **Step 3: Build and read the mismatch list** — Run the build; for each open mismatch, decide: an extractor or parser bug (fix it, add a unit test for that case, rebuild) or a true difference / prose the rules can't read (add to `accepted-mismatches.json` with a one-line reason; the FileChanged matcher written in prose as `dependency manifests and lockfiles` is the expected first entry). Stop when what is left open are real disagreements worth Robbie's attention. — `node build.js`
- [ ] **Step 4: Look at the page** — Open `index.html` over `file://` in a browser (Playwright is available): screenshot the lifecycle, a card (`#card/scripts/workflow-gate.js`), the dependency view with `lib/daemon-ipc.js` selected and the mismatches view; check the console has no errors; click from a lifecycle entry to its card and press back.
- [ ] **Step 5: Run the whole suite** — `node --test test/*.test.js`

**Validation:** `node build.js && node --test test/*.test.js`

## Acceptance Criteria

- [ ] `node build.js` in `wiz-agents/scripts-map` exits 0 and writes `index.html`, `lifecycle.md` and `facts.json`
- [ ] `node --test test/*.test.js` passes
- [ ] The lifecycle view shows all 23 `plugin.json` registrations and the `commit-lint.js` skill hook in event order, with the scripts they run or load beneath them, each linking to its card
- [ ] Every non-test file under `wiz/scripts` (and `bin/wiz-run`) has a card with its code facts, and the reference's fields where an entry exists
- [ ] The dependency view highlights what a selected node uses and what uses it
- [ ] The Mismatches view lists open and accepted disagreements; every accepted one has a reason
- [ ] `index.html` opens from disk with no network access and no console errors
- [ ] `lifecycle.md` renders as a Mermaid diagram in VS Code's Markdown preview
- [ ] Nothing under `wiz-agents/wiz/` changed

## Self-Review

| Requirement | Delivered by |
|---|---|
| Structure from code: registrations incl. skill hooks | 1.1 |
| runs/loads edges, wiz-run callers, signals, daemon, programs, hosts, roles as sets | 1.2 |
| Card wording from the reference; appendix excluded; Bug notes highlighted; markdown subset | 2.1 |
| Cross-check rules 1–5 and accepted-mismatches.json | 3.1 |
| Mermaid lifecycle map | 4.1 |
| Three views, mismatch panel, filter, hash routing, header line, self-contained page | 4.2 |
| End-to-end assertions from the design's Testing section; Robbie's visual check | 5.1 |

**Placeholder scan:** No TBDs. Two builder's calls are marked: the `launcher` role for `bin/wiz-run`, and keeping `scripts/lib/` files out of lifecycle trees (they appear in the dependency view).
**Residual risk:** Regex extraction can miss dynamic requires and spawns; they surface in `unresolved` and on the cards rather than silently. The Kind-to-roles keywords may need tuning against the real reference; step 5.1 handles that loop.

## Next Steps

1. Robbie looks at the page and decides whether to commit `scripts-map/` to the wiz-agents repo or publish it
