---
id: 0016-1wn
title: Implement the VSCode side panel for plans and stories
type: impl
status: complete
priority: "3"
effort: M
created: "2026-12-15T21:25:55.423Z"
updated: "2026-12-16T15:44:33.674Z"
completed: "2026-12-16T15:44:33.674Z"
tags:
  - vscode
  - extension
  - stories
  - plans
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued.git
  specs:
    - ./docs/plans/0015-x6g-dsgn-vscode-side-panel-for-plans-and-stories.md
  stories:
    - ["0147-qm2", "included"]
    - ["0148-b0c", "included"]
    - ["0149-web", "included"]
    - ["0150-ax0", "included"]
    - ["0151-sb1", "included"]
    - ["0152-jnx", "included"]
    - ["0153-iv5", "included"]
    - ["0154-opo", "included"]
  plans:
    - ["0015-x6g", "parent"]
progress:
  "1":
    status: pending
  "1.1":
    status: pending
    stories:
      - 0147-qm2
  "1.2":
    status: pending
    stories:
      - 0148-b0c
  "1.3":
    status: pending
    stories:
      - 0149-web
  "2":
    status: pending
  "2.1":
    status: pending
    stories:
      - 0150-ax0
  "3":
    status: pending
  "3.1":
    status: pending
    stories:
      - 0151-sb1
  "3.2":
    status: pending
    stories:
      - 0152-jnx
  "4":
    status: pending
  "4.1":
    status: pending
    stories:
      - 0153-iv5
  "4.2":
    status: pending
    stories:
      - 0154-opo
---

# Implement the VSCode side panel for plans and stories

## Summary

**Goal:** Build the extension design 0015-x6g describes: Plans and Stories tree views that group, sort, show archived documents apart and advance a document's status through the mind-palace CLI.

**Problem:** A plan's or story's status is only visible by opening its file.

**Approach:** A pure model (parse, sort, group, rows) tested with vitest, a CLI data source behind an interface, and a thin VSCode layer for the views and commands.

---

# Part 2 — Implementation

**Architecture:** `src/model` turns CLI JSON into documents and groups; `src/cli` finds and runs the binary; `src/view` holds view state, refresh scheduling and the tree provider; `src/commands/advanceStatus.ts` is the one write. Only the provider and extension.ts touch the VSCode API, so the rules the user asked for are all unit tested.

**Tech Stack:** TypeScript, Node 20, esbuild, vitest, @types/vscode ^1.90.0, @vscode/vsce for packaging; the `mind-palace` CLI (`plan|story list|transitions|set-status`, `config`).

## Constraints

- All new code lives in `vscode-extension/`; outside it only README.md, .claude/CLAUDE.md and .gitignore change (4.1). No Go change.
- Node 20 (this machine has v20.11.1), TypeScript `strict`, `engines.vscode` `^1.90.0`, one CommonJS bundle by esbuild with `vscode` external.
- Only `src/view/provider.ts` and `src/extension.ts` import `vscode`; everything else is plain TypeScript tested with vitest.
- The CLI is spawned with `execFile` and an argument array, never a shell; `--force` is never passed.
- Statuses, types, priorities, efforts, their order and labels come from `mind-palace config`; the only hard-coded status names are the icon table's keys, which has a fallback.
- The extension writes nothing but status changes, through `set-status`.
- The extension is not added to CI (design 0015-x6g); each section's validation command is the check.
- Every commit is signed off (`git commit -s`) with the Co-Authored-By trailer.
- Review focus 1, a story under two plans: VSCode rejects duplicate tree item ids, so row ids carry the group key (1.3 test `row ids are unique across groups`).
- Review focus 2, a refused or unknown id exits non-zero with an ok:false envelope: the user must see the service's message, not an exit code (2.1 test).
- Review focus 3, Claude writing several files at once: watcher bursts must give one refresh and never overlapping CLI runs (3.1 refresher tests).
- Review focus 4, archived documents live under `<dir>/archive/`: clicking one must open the right file (3.1 `resolveFile` test).
- Review focus 5, the first run of the shim downloads the release and stderr carries noise: a 120 s timeout, and stderr never breaks parsing (2.1 tests).

## Files

| File | Change | Responsibility |
|---|---|---|
| `vscode-extension/package.json` | create | Manifest: views, commands, menus, settings, scripts |
| `vscode-extension/src/model/types.ts` | create | Doc, Config, ViewState and field types |
| `vscode-extension/src/model/parse.ts` | create | CLI envelope, documents and config parsing; CliError |
| `vscode-extension/src/model/sort.ts` | create | sortDocs |
| `vscode-extension/src/model/group.ts` | create | buildGroups, including plan, Unplanned and Archived groups |
| `vscode-extension/src/model/rows.ts` | create | Row label, description, tooltip, icon and id |
| `vscode-extension/src/cli/locate.ts` | create | Find the mind-palace binary |
| `vscode-extension/src/cli/run.ts` | create | Spawn without a shell, with a timeout |
| `vscode-extension/src/cli/dataSource.ts` | create | DataSource over list, config, transitions and set-status |
| `vscode-extension/src/view/state.ts` | create | Per-view group, sort, direction and archived toggle |
| `vscode-extension/src/view/refresher.ts` | create | Debounced, non-overlapping refresh |
| `vscode-extension/src/view/files.ts` | create | Path of a document's file |
| `vscode-extension/src/view/provider.ts` | create | TreeDataProvider for one kind |
| `vscode-extension/src/commands/advanceStatus.ts` | create | The Advance Status flow |
| `vscode-extension/src/extension.ts` | create | Activation, commands, watchers |
| `vscode-extension/README.md` | create | Install and use |
| `README.md` | modify | Point at the extension |
| `.claude/CLAUDE.md` | modify | Layout row and the extension's check |
| `.gitignore` | modify | Ignore *.vsix |

## Phase 1: Model (no VSCode imports)

### 1.1: Scaffold, types and CLI output parsing

**Files:**
- Create: `vscode-extension/package.json`
- Create: `vscode-extension/tsconfig.json`
- Create: `vscode-extension/.vscodeignore`
- Create: `vscode-extension/src/model/types.ts`
- Create: `vscode-extension/src/model/parse.ts`
- Create: `vscode-extension/test/fixtures/plan-list.json`
- Create: `vscode-extension/test/fixtures/story-list.json`
- Create: `vscode-extension/test/fixtures/config.json`
- Test: `vscode-extension/test/parse.test.ts`

**Depends on:** none

**Interfaces:**
- Produces: `types.ts`: `type Kind = 'plan' | 'story'`; `interface Doc { kind: Kind; id: string; title: string; path: string; type: string; status: string; priority: string; effort: string; created: string; updated: string; tags: string[]; milestone: string; due_date: string; order: number; plans: string[] }` (`path` relative to the kind's dir; `plans` = ids of `included` plan links, stories only); `interface Vocab { name: string; label: string }`; `interface KindConfig { dir: string; types: Vocab[]; statuses: Vocab[]; priorities: Vocab[]; efforts: Vocab[] }`; `interface Config { plan: KindConfig; story: KindConfig }`; `type SortField = 'type'|'status'|'priority'|'effort'|'created'|'updated'|'tags'|'milestone'|'due_date'|'order'`; `type GroupField = 'none'|'type'|'status'|'priority'|'effort'|'plan'`; `type Direction = 'asc'|'desc'`; `interface ViewState { group: GroupField; sort: SortField; direction: Direction; showArchived: boolean }`. `parse.ts`: `class CliError extends Error { kind: string; stderr: string; exitCode: number | null }`; `parseEnvelope(stdout: string): unknown` (the `result`); `toDocs(result: unknown, kind: Kind): Doc[]`; `parseConfig(result: unknown): Config`.

- [ ] **Step 1: Scaffold the package** — package.json: name `clued-vscode`, displayName `Clued: Plans and Stories`, publisher `robbiebyrd`, license `Apache-2.0`, `engines.vscode` `^1.90.0`, `main` `./dist/extension.js`; devDependencies typescript, esbuild, vitest, @types/vscode (^1.90.0), @types/node (^20), @vscode/vsce; scripts `build` (`esbuild src/extension.ts --bundle --platform=node --format=cjs --external:vscode --outfile=dist/extension.js`), `typecheck` (`tsc --noEmit`), `test` (`vitest run`), `package` (`vsce package --no-dependencies`). tsconfig strict, target ES2022, module commonjs. Leave `contributes` empty until 3.1. — `cd vscode-extension && npm install`
- [ ] **Step 2: Capture the fixtures** — From this repository: `scripts/clued plan list --compact`, `scripts/clued story list --compact`, `scripts/clued config --compact`, trimmed to about six documents per kind. Keep 0130-9ob (two included plan links) and add by hand one story with no `links`, no `effort`, no `tags`, no `order`, one story whose `links.plans` holds a `depends` link, and one archived plan and story.
- [ ] **Step 3: Write the failing tests** — `parseEnvelope returns result on ok:true`; `parseEnvelope throws CliError kind 'NotFound' with the envelope message on ok:false`; `parseEnvelope throws CliError kind 'BadOutput' on non-JSON`; `toDocs fills defaults` (no effort/tags/links/order gives '', [], [], 0); `toDocs keeps only included plan links` ([["0014-tqk","included",["1.1"]],["0013-r1f","included"],["0002-abc","depends"]] gives ['0014-tqk','0013-r1f']); `parseConfig reads order and labels` (story.statuses[3] is {name:'in_progress',label:'In Progress'}; plan.priorities[2] is {name:'2',label:'P2'}; story.types[0] is {name:'bugs',label:'Bug'}; efforts[0] is {name:'XS',label:'XS'}; plan.dir is 'docs/plans', story.dir 'docs/stories').
- [ ] **Step 4: Run them and see them fail** — `cd vscode-extension && npx vitest run test/parse.test.ts`
- [ ] **Step 5: Implement types.ts and parse.ts** — Priority label is `labels[0]` (P0..P5), effort label is its name, type and status labels are `label`. `config` output is `result.config.plans` and `result.config.stories`.
- [ ] **Step 6: Run them and see them pass** — `cd vscode-extension && npm run typecheck && npm test`
- [ ] **Step 7: Commit** — `git commit -s -m "vscode-extension: scaffold, document model and CLI output parsing"`

**Validation:** `cd vscode-extension && npm run typecheck && npm test`

### 1.2: Sorting

**Files:**
- Create: `vscode-extension/src/model/sort.ts`
- Test: `vscode-extension/test/sort.test.ts`

**Depends on:** 1.1

**Interfaces:**
- Consumes: `Doc`, `KindConfig`, `SortField`, `Direction` from 1.1
- Produces: `sortDocs(docs: Doc[], field: SortField, direction: Direction, cfg: KindConfig): Doc[]` (returns a new array).

- [ ] **Step 1: Write the failing tests** — `status follows the configured order` (asc: pending, validated, ready, in_progress, complete, blocked, rejected, archived); `priority asc and desc` ('0' first asc, '5' first desc); `effort XS<S<M<L<XL`; `empty values sort last in both directions` (effort '', milestone '', due_date '', tags []); `unknown values follow the known ones alphabetically` (statuses 'zeta' and 'alpha' after 'archived', 'alpha' first); `tags compare by first tag then the joined list` (['a'] < ['a','b'] < ['b']); `created and updated compare as ISO strings`; `order is numeric` (2 before 10); `ties break by id ascending in both directions`.
- [ ] **Step 2: Run them and see them fail** — `cd vscode-extension && npx vitest run test/sort.test.ts`
- [ ] **Step 3: Implement sortDocs** — Vocabulary fields (type, status, priority, effort) rank by index in `cfg`; unknown values rank after all known ones, alphabetically. Direction flips the comparison of non-empty values only; empties always go last; the id tie-break never flips.
- [ ] **Step 4: Run them and see them pass** — `cd vscode-extension && npm run typecheck && npm test`
- [ ] **Step 5: Commit** — `git commit -s -m "vscode-extension: sort documents by any front matter field"`

**Validation:** `cd vscode-extension && npm run typecheck && npm test`

### 1.3: Grouping and row presentation

**Files:**
- Create: `vscode-extension/src/model/group.ts`
- Create: `vscode-extension/src/model/rows.ts`
- Test: `vscode-extension/test/group.test.ts`
- Test: `vscode-extension/test/rows.test.ts`

**Depends on:** 1.2

**Interfaces:**
- Consumes: `sortDocs` from 1.2; types from 1.1
- Produces: `interface Group { key: string; label: string; docs: Doc[] }`; `buildGroups(docs: Doc[], state: ViewState, cfg: KindConfig, planTitles: Map<string, string>): Group[]`; special keys `'__all'`, `'__unplanned'`, `'__none'`, `'__archived'`. `rows.ts`: `interface RowSpec { id: string; label: string; description: string; tooltip: string; icon: string; color: string }`; `docRow(doc: Doc, groupKey: string, cfg: KindConfig): RowSpec`; `groupRow(g: Group): RowSpec`; `statusIcon(status: string): { icon: string; color: string }`.

- [ ] **Step 1: Write the failing group tests** — `groups follow the configured order and omit empty ones` (status grouping, counts); `group none gives one '__all' group`; `a story with two included plans appears in both plan groups`; `stories with no plan go to 'Unplanned' after the plan groups`; `plan groups order by id and are labelled 'id · title', or the id when the title is unknown`; `archived documents are in no normal group`; `showArchived adds a last 'Archived' group sorted by the view's sort`; `no Archived group when it would be empty or showArchived is off`; `an empty value groups under 'No <field>' after known and unknown values` (effort '' gives 'No effort'); `rows inside each group follow the view's sort`.
- [ ] **Step 2: Write the failing row tests** — `row ids are unique across groups` (0130-9ob under '0014-tqk' and '0013-r1f' gives two different ids: `${groupKey}/${kind}/${id}`); `description is id, priority label and effort joined by ' · ', skipping empties` ('0130-9ob · P3 · S', and '0130-9ob · P3' without effort); `tooltip lists title, status, type, priority, effort, tags, milestone, due date, created, updated and, for stories, plans, skipping empty fields`; `statusIcon maps the defaults and falls back for unknown values`; `groupRow shows the count as description`.
- [ ] **Step 3: Run them and see them fail** — `cd vscode-extension && npx vitest run test/group.test.ts test/rows.test.ts`
- [ ] **Step 4: Implement group.ts and rows.ts** — Icon table (codicon, theme colour): pending circle-outline/disabledForeground; validated pass/charts.blue; ready circle-filled/charts.blue; in_progress sync/charts.yellow; complete pass-filled/charts.green; blocked error/charts.red; rejected circle-slash/charts.red; archived archive/disabledForeground; anything else question/foreground. The only hard-coded status names in the extension are these keys.
- [ ] **Step 5: Run them and see them pass** — `cd vscode-extension && npm run typecheck && npm test`
- [ ] **Step 6: Commit** — `git commit -s -m "vscode-extension: group documents and describe tree rows"`

**Validation:** `cd vscode-extension && npm run typecheck && npm test`

## Phase 2: The CLI data source

### 2.1: Locate the binary, run it and wrap its commands

**Files:**
- Create: `vscode-extension/src/cli/locate.ts`
- Create: `vscode-extension/src/cli/run.ts`
- Create: `vscode-extension/src/cli/dataSource.ts`
- Test: `vscode-extension/test/locate.test.ts`
- Test: `vscode-extension/test/run.test.ts`
- Test: `vscode-extension/test/dataSource.test.ts`

**Depends on:** 1.1

**Interfaces:**
- Consumes: `CliError`, `parseEnvelope`, `toDocs`, `parseConfig`, `Doc`, `Config`, `Kind` from 1.1
- Produces: `locateBinary(o: { setting: string; root: string; trusted: boolean; env: Record<string, string | undefined>; home: string; exists: (p: string) => boolean }): { path: string; source: 'setting' | 'workspace' | 'path' | 'pluginData' } | undefined`. `type Runner = (bin: string, args: string[], o: { cwd: string; timeoutMs: number }) => Promise<{ stdout: string; stderr: string; code: number | null }>`; `run: Runner` (rejects with `CliError` kind 'Timeout' or 'Spawn'). `interface DataSource { list(kind: Kind, o: { archived: boolean }): Promise<Doc[]>; config(): Promise<Config>; transitions(kind: Kind, id: string): Promise<string[]>; setStatus(kind: Kind, id: string, status: string): Promise<void> }`; `class CliDataSource implements DataSource { constructor(bin: string, cwd: string, runner?: Runner, timeoutMs?: number) }`, default timeout 120000 ms because the shim downloads the release on first use.

- [ ] **Step 1: Write the failing locate tests** — `the setting wins when the file exists`; `the workspace's scripts/clued is used only when trusted`; `untrusted skips scripts/clued and uses PATH`; `PATH lookup splits on the platform delimiter`; `then $CLAUDE_PLUGIN_DATA/bin/mind-palace, else ~/.claude/plugins/data/clued/bin/mind-palace`; `nothing found gives undefined`.
- [ ] **Step 2: Write the failing run tests** — With a temporary executable bash script: `arguments reach the binary verbatim` (an argument containing a space and ';' is echoed back as one argument, so no shell is involved); `a binary that outlives timeoutMs rejects with kind 'Timeout'` (timeoutMs 200, script sleeps 5); `a missing binary rejects with kind 'Spawn'`.
- [ ] **Step 3: Write the failing data source tests** — With a fake Runner that records calls: `list passes [kind, 'list', '--compact'] in the root and adds '--archived' when asked`; `config passes ['config', '--compact']`; `transitions returns result.transitions`; `setStatus passes ['plan', 'set-status', '0015-x6g', 'ready', '--compact'] and never '--force'`; `exit 4 with an ok:false envelope raises the envelope's kind and message` (NotFound, not 'exited with code 4'); `exit 1 with empty stdout raises kind 'Exit' with the trimmed stderr, or 'exited with code 1' when stderr is empty`; `stderr noise with exit 0 and an ok:true envelope still parses`.
- [ ] **Step 4: Run them and see them fail** — `cd vscode-extension && npx vitest run test/locate.test.ts test/run.test.ts test/dataSource.test.ts`
- [ ] **Step 5: Implement locate.ts, run.ts and dataSource.ts** — `run` uses `child_process.execFile` with `maxBuffer` 64 MiB and the timeout option; it resolves with the exit code instead of rejecting on non-zero exit, so the data source can read an ok:false envelope.
- [ ] **Step 6: Run them and see them pass** — `cd vscode-extension && npm run typecheck && npm test`
- [ ] **Step 7: Commit** — `git commit -s -m "vscode-extension: run the mind-palace CLI for lists, config and status moves"`

**Validation:** `cd vscode-extension && npm run typecheck && npm test`

## Phase 3: The extension

### 3.1: Tree views, view state and refresh

**Files:**
- Create: `vscode-extension/src/view/state.ts`
- Create: `vscode-extension/src/view/refresher.ts`
- Create: `vscode-extension/src/view/files.ts`
- Create: `vscode-extension/src/view/provider.ts`
- Create: `vscode-extension/src/extension.ts`
- Create: `vscode-extension/media/clued.svg`
- Modify: `vscode-extension/package.json`
- Test: `vscode-extension/test/state.test.ts`
- Test: `vscode-extension/test/refresher.test.ts`
- Test: `vscode-extension/test/files.test.ts`

**Depends on:** 1.3, 2.1

**Interfaces:**
- Consumes: `buildGroups`, `docRow`, `groupRow`, `statusIcon` from 1.3; `locateBinary`, `CliDataSource`, `DataSource`, `CliError` from 2.1
- Produces: `interface Store { get<T>(key: string): T | undefined; update(key: string, value: unknown): PromiseLike<void> }`; `loadState(store: Store, kind: Kind, showArchivedDefault: boolean): ViewState`; `saveState(store: Store, kind: Kind, s: ViewState): PromiseLike<void>` (key `clued.view.plans` / `clued.view.stories`); `groupFields(kind: Kind): GroupField[]`. `class Refresher { constructor(task: () => Promise<void>, debounceMs?: number); request(): void; idle(): Promise<void>; dispose(): void }`. `resolveFile(root: string, dir: string, doc: Doc, exists: (p: string) => boolean): string`. `class DocTreeProvider implements vscode.TreeDataProvider<Node>` with `type Node = { type: 'group'; group: Group } | { type: 'doc'; doc: Doc; groupKey: string } | { type: 'error'; message: string }`, and `setData(docs: Doc[], cfg: KindConfig, planTitles: Map<string,string>)`, `setError(message: string)`, `state: ViewState`. Command ids: `clued.plans.groupBy|sortBy|reverseSort|toggleArchived|refresh`, the same under `clued.stories.`, and `clued.open` (argument: a doc Node).

- [ ] **Step 1: Write the failing tests** — state: `defaults are group status, sort order, asc, showArchived from the setting`; `stored values round-trip per view`; `an invalid stored value falls back to its default` (group 'plan' in the plans view). refresher (vitest fake timers): `five requests within the debounce run the task once`; `a request while the task runs gives exactly one more run after it`; `two runs never overlap`; `a failing task does not stop later requests`. files: `resolveFile joins root, dir and path`; `an archived document not found there is looked up under <dir>/archive/<basename>`.
- [ ] **Step 2: Run them and see them fail** — `cd vscode-extension && npx vitest run test/state.test.ts test/refresher.test.ts test/files.test.ts`
- [ ] **Step 3: Implement state.ts, refresher.ts and files.ts** — Debounce 300 ms.
- [ ] **Step 4: Contribute the views and commands in package.json** — `viewsContainers.activitybar` id `clued`, title `Clued`, icon `media/clued.svg` (a simple monochrome 24x24 SVG); views `clued.plans` (Plans) and `clued.stories` (Stories); `viewsWelcome` for both: `No plans or stories in this workspace.`; per-view `view/title` buttons: Group By ($(list-tree)), Sort By ($(list-ordered)), Reverse Sort ($(arrow-swap)), Show/Hide Archived ($(archive)), Refresh ($(refresh)); configuration `clued.binaryPath` (string, '') and `clued.showArchived` (boolean, false; the default for a view's state); `capabilities.untrustedWorkspaces` `{ supported: 'limited', restrictedConfigurations: ['clued.binaryPath'] }`.
- [ ] **Step 5: Implement provider.ts and extension.ts** — Root: the first workspace folder holding mind-palace.config.yaml, mind-palace.config.json, docs/plans or docs/stories; none leaves the views empty for the welcome text; with several folders the view's `description` is the folder name. No binary: `view.message` `mind-palace was not found. Set clued.binaryPath.` A refresh runs `config()` then both `list()` calls in parallel (the plans list also gives the plan titles for story grouping); a failure becomes one error row `Could not load: <message>` whose click runs the view's refresh, and the stderr goes to an output channel `Clued`. Group nodes start expanded except Archived (collapsed). Doc rows open `resolveFile(...)` with `vscode.open`. Group By and Sort By are quick picks of the allowed fields with `$(check)` on the current one; every state change saves and re-renders without calling the CLI. Watchers on `<root>/<dir>/**/*.md` for both kinds and on the config files call `request()`; so do workspace folder changes.
- [ ] **Step 6: Run the checks and build** — `cd vscode-extension && npm run typecheck && npm test && npm run build`
- [ ] **Step 7: Commit** — `git commit -s -m "vscode-extension: Plans and Stories tree views with grouping, sorting and refresh"`

**Validation:** `cd vscode-extension && npm run typecheck && npm test && npm run build`

### 3.2: Advance Status

**Files:**
- Create: `vscode-extension/src/commands/advanceStatus.ts`
- Modify: `vscode-extension/src/extension.ts`
- Modify: `vscode-extension/package.json`
- Test: `vscode-extension/test/advanceStatus.test.ts`

**Depends on:** 3.1

**Interfaces:**
- Consumes: `DataSource`, `CliError` from 2.1; `KindConfig`, `Doc` from 1.1; the views and `Refresher` from 3.1
- Produces: `interface Ui { pick(items: { label: string; description: string; value: string }[], placeholder: string): Promise<string | undefined>; info(message: string): void; error(message: string): void }`; `advanceStatus(doc: Doc, ds: DataSource, cfg: KindConfig, ui: Ui, inFlight: Set<string>, refresh: () => Promise<void>): Promise<'moved' | 'cancelled' | 'none' | 'busy' | 'failed'>`; command `clued.advanceStatus` (argument: a doc Node).

- [ ] **Step 1: Write the failing tests** — With a fake DataSource and Ui: `the pick lists exactly the returned transitions, in order, labelled from the config with the name as description` (complete gives ['Archived','In Progress']); `a choice calls setStatus(kind, id, choice), then refresh, and returns 'moved'`; `a dismissed pick writes nothing, does not refresh and returns 'cancelled'`; `no transitions shows info '<id> has no next status from <status label>.' and no pick`; `a refused move shows error 'Could not move <id> to <label>: <message>', refreshes once and returns 'failed'`; `a failed transitions call shows error 'Could not read the next statuses of <id>: <message>' and returns 'failed'`; `a second call for the same document while one runs returns 'busy' without calling transitions`; `the in-flight key is released after success and failure`.
- [ ] **Step 2: Run them and see them fail** — `cd vscode-extension && npx vitest run test/advanceStatus.test.ts`
- [ ] **Step 3: Implement advanceStatus.ts** — In-flight key `${kind}:${id}`, released in finally.
- [ ] **Step 4: Wire the command** — package.json: command `clued.advanceStatus` titled `Advance Status`, icon `$(arrow-right)`, in `view/item/context` group `inline` with `when` `(view == clued.plans || view == clued.stories) && viewItem == doc && isWorkspaceTrusted`; hide it from the command palette. extension.ts: the Ui over `window.showQuickPick`, `showInformationMessage`, `showErrorMessage`, wrapped in `window.withProgress({ location: { viewId } })`; `refresh` awaits the Refresher's `idle()` after `request()`. Doc tree items get `contextValue` `doc`.
- [ ] **Step 5: Run the checks and build** — `cd vscode-extension && npm run typecheck && npm test && npm run build`
- [ ] **Step 6: Commit** — `git commit -s -m "vscode-extension: advance a plan's or story's status from the tree"`

**Validation:** `cd vscode-extension && npm run typecheck && npm test && npm run build`

## Phase 4: Documentation and a real check

### 4.1: Documentation and packaging

**Files:**
- Create: `vscode-extension/README.md`
- Modify: `README.md`
- Modify: `.claude/CLAUDE.md`
- Modify: `.gitignore`

**Depends on:** 3.2

**Interfaces:**
- Produces: A `.vsix` from `npm run package`.

- [ ] **Step 1: Write vscode-extension/README.md** — What the views show; install (`cd vscode-extension && npm ci && npm run package && code --install-extension clued-vscode-*.vsix`); the settings; how the binary is found; that the Advance Status button offers only the workflow's next statuses and that the service may still refuse (open criteria); that in remote mode other people's changes appear after Refresh; untrusted workspaces show the views but cannot change status or run scripts/clued.
- [ ] **Step 2: Update the repository docs** — README.md: a short section pointing at vscode-extension/. .claude/CLAUDE.md: replace 'There is no Node code left' with a sentence naming vscode-extension/ as the only Node code, add a Layout row, and add its check (`cd vscode-extension && npm ci && npm run typecheck && npm test`) under Build and test. .gitignore: `*.vsix`.
- [ ] **Step 3: Package** — `cd vscode-extension && npm run package`
- [ ] **Step 4: Commit** — `git commit -s -m "vscode-extension: README, repository docs and packaging"`

**Validation:** `cd vscode-extension && npm run package && ls clued-vscode-*.vsix`

### 4.2: Check it in a real editor

**Depends on:** 4.1

- [ ] **Step 1: Views against this repository** — Run the Extension Development Host on this repository (read-only checks): both views load; grouping by status, type, priority, effort and, for stories, plan works; 0130-9ob shows under 0014-tqk and 0013-r1f; sorting by each field in both directions; the stories view stays responsive with all stories.
- [ ] **Step 2: Writes in a scratch repository** — Status moves write to every configured store, and this repository's moves would reach clued.cloud. Make a scratch git repository with no remote and a mind-palace.config.yaml using file storage; confirm `mind-palace stores` lists only the file store before any write. Create two stories with the CLI. Then: Advance Status moves one pending to validated; completing a story with an open criterion shows the service's message; archive one and toggle Archived to see it in the Archived group and open it; edit a title with the CLI and see the tree update within a second.
- [ ] **Step 3: Record the results** — Append what was checked, and anything that failed, to this story's work log.

## Acceptance Criteria

- [ ] Plans and Stories views appear in their own activity-bar container and load this repository's documents
- [ ] Each view groups by type, status, priority, effort or nothing, and stories also by plan, with Unplanned for stories with no included plan
- [ ] Each view sorts by type, status, priority, effort, created, updated, tags, milestone, due_date and order in both directions, in configured value order, with empty values last
- [ ] Archived documents are hidden until the view's toggle is on, then shown only in a last group named Archived
- [ ] Advance Status offers exactly the workflow's next statuses and applies the choice through set-status; refusals show the service's message
- [ ] Group, sort, direction and the archived toggle survive a reload per workspace
- [ ] VERIFY: cd vscode-extension && npm run typecheck && npm test && npm run build

## Self-Review

| Requirement | Delivered by |
|---|---|
| Two panel sections, Plans and Stories | 3.1 |
| Grouping incl. by plan for stories | 1.3, 3.1 |
| Sorting by the ten fields | 1.2, 3.1 |
| Advance status from eligible next statuses | 2.1, 3.2 |
| Archived toggle and Archived heading | 1.3, 3.1 |
| Data from the mind-palace CLI; config-driven order and labels | 1.1, 2.1 |
| Error, empty and untrusted states | 3.1, 3.2 |
| Docs and a real-editor check | 4.1, 4.2 |

**Placeholder scan:** Design 0015-x6g's open question is settled: `mind-palace config --compact` returns the ordered statuses, types, priorities and efforts with labels for both kinds, so no CLI change is needed.
**Residual risk:** The VSCode layer (provider, extension.ts, menus) has no automated test; 4.2 is its check. Context7 was unavailable while planning, so VSCode API names follow the 1.90 API from memory and the builder should check them against @types/vscode.
