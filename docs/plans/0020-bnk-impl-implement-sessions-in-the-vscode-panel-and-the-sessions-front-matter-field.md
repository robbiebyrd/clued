---
id: 0020-bnk
title: Implement sessions in the VSCode panel and the sessions front matter field
type: impl
status: complete
priority: "3"
effort: L
created: "2026-12-16T18:09:37.690Z"
updated: "2026-12-18T17:45:21.200Z"
completed: "2026-12-18T17:45:21.200Z"
tags:
  - vscode
  - extension
  - sessions
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued.git
  specs:
    - ./docs/plans/0019-5fs-dsgn-sessions-in-the-vscode-panel-with-the-plans-and-stories-each-one-changed.md
  stories:
    - ["0161-8et", "included"]
    - ["0162-209", "included"]
    - ["0163-0ii", "included"]
    - ["0164-lun", "included"]
    - ["0165-qug", "included"]
  plans:
    - ["0019-5fs", "parent"]
    - ["0018-kzy", "depends"]
progress:
  "1":
    status: pending
  "1.1":
    status: complete
    stories:
      - 0161-8et
  "1.2":
    status: complete
    stories:
      - 0162-209
  "2":
    status: pending
  "2.1":
    status: complete
    stories:
      - 0163-0ii
  "2.2":
    status: complete
    stories:
      - 0164-lun
  "3":
    status: pending
  "3.1":
    status: in_progress
    stories:
      - 0165-qug
---

# Implement sessions in the VSCode panel and the sessions front matter field

## Summary

**Goal:** Build design 0019-5fs: writes record their session in a `sessions` front matter field, and a Sessions view in the panel filters Plans and Stories by it.

**Problem:** Nothing links a session to the plans and stories it wrote.

**Approach:** Stamp the session id in `Service.save` from CLAUDE_CODE_SESSION_ID (CLI and MCP only), then list sessions with `session find` in a third tree view and filter the two document trees by the field.

---

# Part 2 — Implementation

**Architecture:** Go: a palace option carries the session id; `save` appends it to `FrontMatter.Sessions`; `clientcfg.Open` passes it from the CLI's env. Extension: `src/model/sessions.ts` parses and formats sessions, `DataSource` gains `sessions` and `origin`, `src/view/sessions.ts` is the third tree, and the Controller applies the selected session as a filter on both `DocTreeProvider`s.

**Tech Stack:** Go 1.26; TypeScript, VSCode tree view API (1.90), vitest with the existing vscode stub.

## Constraints

- Go changes keep `gofmt` clean and `go vet` silent; the module's full check is the 1.x validation.
- Only the CLI and the mind-palace MCP server stamp; `server/`, `ghsync`, `collect/sources/docsource` and the HTTP/WebSocket server pass no session.
- `sessions` is service-managed: create ignores it, patch rejects it (ImmutableField), update keeps the stored list.
- Session id pattern `^[A-Za-z0-9-]{8,64}$`; an id that does not match is not stamped and does not fail the write.
- Extension: only src/extension.ts, src/view/provider.ts, src/view/sessions.ts and src/preview/panel.ts import `vscode`.
- The extension never passes CLAUDE_CODE_SESSION_ID to a child process.
- Signed-off commits (`git commit -s`) with the Co-Authored-By trailer; each section's validation command is its check.
- Review focus 1, a session id in the environment that is not a UUID (empty, spaces): no stamp, the write succeeds (1.1 test).
- Review focus 2, two sessions writing one document: both ids kept in first-write order, no duplicate (1.1 test).
- Review focus 3, an older mind-palace without the field: every session filters to empty trees, nothing breaks (2.1 parse test).
- Review focus 4, the selected session disappears from the list: back to All sessions without an error (2.2 test).
- Review focus 5, session find fails (no session store, server down): Plans and Stories still load unfiltered (2.2 test).

## Phase 1: mind-palace records the writing session

### 1.1: The sessions field, service-managed and stamped on save

**Files:**
- Modify: `mind-palace/model/model.go`
- Modify: `mind-palace/schema/plan.schema.json`
- Modify: `mind-palace/schema/story.schema.json`
- Modify: `mind-palace/kind/kind.go`
- Modify: `mind-palace/service/service.go`
- Modify: `mind-palace/service/documents.go`
- Modify: `mind-palace/store/storetest/storetest.go`
- Modify: `mind-palace/ops/documents.go`
- Test: `mind-palace/service/sessions_test.go`
- Test: `mind-palace/schema/schema_test.go`

**Depends on:** none

**Interfaces:**
- Consumes: `service.NewPalace`, `Service.save`, `kind.Kind.Immutable`, `model.FrontMatter`
- Produces: `model.FrontMatter.Sessions []string` (`yaml:"sessions,omitempty" json:"sessions,omitempty"`), deep-copied by `Clone`. `type PalaceOption func(*Palace)`; `func WithSession(id string) PalaceOption` (an id not matching `^[A-Za-z0-9-]{8,64}$` is ignored); `func NewPalace(cfg *config.Config, st store.Store, bus *events.Bus, opts ...PalaceOption) (*Palace, error)`; `func (p *Palace) Session() string`. `sessions` joins both kinds' `Immutable`.

- [ ] **Step 1: Write the failing tests** — service/sessions_test.go over memstore with a fixed clock: `TestCreateStampsSession` (WithSession('352f2a42-91c8-4af2-a448-4a4af0bcfac6'): created doc has Sessions == [that id]); `TestEveryWriteStampsOnce` (two setters and an Update by the same palace leave exactly one entry); `TestSecondSessionAppends` (a second palace over the same store with id 'bbbbbbbb-0000' appends: [first, second] in that order); `TestReadsNeverStamp` (Get, List, Validate on a doc written without a session leave Sessions nil and `updated` unchanged); `TestNoSessionNoStamp` (no option, or WithSession('') or WithSession('bad id!'), gives nil Sessions); `TestCreateInputCannotSetSessions` (input frontMatter.sessions ['cccccccc-1'] with no session: stored nil; with a session: only the session); `TestPatchCannotChangeSessions` (PatchFrontMatter {sessions: []} gives KindImmutableField); `TestUpdateKeepsSessions` (Update with a whole document whose front matter has other sessions keeps the stored list). schema_test: `TestSessionsField` (both kinds accept ['352f2a42-91c8-4af2-a448-4a4af0bcfac6'], reject a duplicate, an empty string and 'a b').
- [ ] **Step 2: Run them and see them fail** — `cd mind-palace && go test ./service/ ./schema/ -run 'Session|Stamp|Sessions'`
- [ ] **Step 3: Implement** — Schema property in both files after `order`: `"sessions": { "type": "array", "uniqueItems": true, "items": { "type": "string", "pattern": "^[A-Za-z0-9-]{8,64}$" }, "description": "Ids of the Claude Code sessions that wrote this document, in the order they first wrote it. Managed by the service; omitted when empty." }`. `save` appends `p.session` before `check` when non-empty and absent. `Create` sets `fm.Sessions = nil` before saving. `storetest` fixture gains `Sessions: []string{"352f2a42-91c8-4af2-a448-4a4af0bcfac6"}` and its round-trip assertion checks it. `ops/documents.go` patch description lists `sessions` among the managed fields.
- [ ] **Step 4: Run the module's checks** — `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`
- [ ] **Step 5: Commit** — `git commit -s -m "mind-palace: a sessions front matter field, stamped by the writing session"`

**Validation:** `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`

### 1.2: The CLI and the MCP server stamp CLAUDE_CODE_SESSION_ID

**Files:**
- Modify: `mind-palace/clientcfg/clientcfg.go`
- Modify: `mind-palace/cli/palace.go`
- Modify: `PROTOCOL.md`
- Modify: `mind-palace/README.md`
- Test: `mind-palace/cli/sessions_test.go`

**Depends on:** 1.1

**Interfaces:**
- Consumes: `service.WithSession` from 1.1
- Produces: `clientcfg.Options.Session string` passed to `service.NewPalace` as `WithSession`. `cli.(*App).openPalace` sets it from `os.Getenv("CLAUDE_CODE_SESSION_ID")`, which covers every CLI command and `mind-palace mcp` (both open through `App.init`). `collect/sources/docsource` and `server` leave it empty.

- [ ] **Step 1: Write the failing tests** — cli/sessions_test.go: `TestCLIStampsSessionFromEnv` (t.Setenv CLAUDE_CODE_SESSION_ID to a UUID, no remote config; `plan create` then `plan set-status` give a file whose front matter lists the id once); `TestCLIWithoutSessionEnv` (the variable unset: no `sessions:` line); `TestMCPStampsSessionFromEnv` (the stdio `mcp` command started with the variable set; `story_create` through the client stores the id). Reuse the helpers of cli_test.go (`exec`, `startStdioCommand`).
- [ ] **Step 2: Run them and see them fail** — `cd mind-palace && go test ./cli/ -run 'Session'`
- [ ] **Step 3: Implement** — Options field and the env read; nothing else reads the variable.
- [ ] **Step 4: Document** — PROTOCOL.md: the `sessions` field in the front matter reference (managed, stamped from CLAUDE_CODE_SESSION_ID by the CLI and the MCP server, never by the HTTP server or the GitHub sync, rejected by patch). mind-palace/README.md: one row or sentence where the managed fields are listed.
- [ ] **Step 5: Run the module's checks** — `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`
- [ ] **Step 6: Commit** — `git commit -s -m "mind-palace: the CLI and the MCP server credit writes to CLAUDE_CODE_SESSION_ID"`

**Validation:** `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`

## Phase 2: The Sessions view in the extension

### 2.1: Session data, the origin lookup and the env strip

**Files:**
- Create: `vscode-extension/src/model/sessions.ts`
- Create: `vscode-extension/test/sessions.test.ts`
- Create: `vscode-extension/test/fixtures/session-find.json`
- Modify: `vscode-extension/src/model/types.ts`
- Modify: `vscode-extension/src/model/parse.ts`
- Modify: `vscode-extension/src/cli/dataSource.ts`
- Modify: `vscode-extension/src/cli/run.ts`
- Test: `vscode-extension/test/parse.test.ts`
- Test: `vscode-extension/test/dataSource.test.ts`
- Test: `vscode-extension/test/run.test.ts`

**Depends on:** 1.1

**Interfaces:**
- Consumes: `Doc`, `parseEnvelope`, `CliDataSource`, `Runner` from plan 0016-1wn; the `sessions` field from 1.1
- Produces: `Doc.sessions: string[]` (missing or not a list gives []). `sessions.ts`: `interface Session { id: string; title: string; liveState: 'working' | 'waiting' | 'ended' | string; lastSeen: string; startedAt: string; cwd: string; model: string; prLink: string; eventCount: number }`; `parseSessions(result: unknown): Session[]` (drops entries without an id and those with no events and no title; sorted by lastSeen, newest first); `originPattern(origin: string): string` (anchored, regex-escaped, a trailing .git optional); `ago(iso: string, now: Date): string` ('now' under a minute, then '8m', '3h', '2d'); `sessionRow(s: Session, o: { now: Date; root: string; docs: number; selected: boolean }): { id: string; label: string; description: string; tooltip: string; icon: string }`. `DataSource.sessions(q: { gitOrigin?: string; projectPath?: string }): Promise<Session[]>` runs `['session', 'find', '--git-origin' | '--project-path', <pattern>, '--limit', '100', '--compact']`. `DataSource.origin(): Promise<{ gitOrigin?: string; projectPath?: string }>` runs `git -C <root> remote get-url origin`, else `git -C <root> rev-parse --path-format=absolute --git-common-dir` and takes its parent, else the root. `childEnv(env: NodeJS.ProcessEnv): NodeJS.ProcessEnv` drops CLAUDE_CODE_SESSION_ID; `run` spawns with it.

- [ ] **Step 1: Write the failing tests** — parse: `toDocs reads sessions, missing gives []`. sessions.test.ts (fixture: three entries from a real `session find`, one with event_count 0 and no title): `parseSessions keeps titled or active sessions, newest first`; `originPattern anchors and escapes` (originPattern('https://github.com/robbiebyrd/clued') is `^https://github\.com/robbiebyrd/clued(\.git)?$` and matches the URL with and without .git, not '…/clued2'); `ago` cases (30 s 'now', 8 min '8m', 3 h '3h', 2 d '2d'); `sessionRow label falls back to the id prefix` ('352f2a42'); `sessionRow description` ('working · now · 3 docs'; '· 1 doc' singular; no count at 0; 'in .worktrees/x' when cwd is another folder of the repository, the path relative to the common parent); `sessionRow icon by live state` (working 'pulse', waiting 'bell', ended 'circle-outline'; the selected row 'check'). dataSource: `sessions passes the git-origin pattern and limit`, `sessions falls back to project-path`, `origin uses git remote, then the common dir, then the root` (fake runner). run: `the child does not see CLAUDE_CODE_SESSION_ID` (spawn `node -e` printing the variable with it set in process.env: prints 'undefined'); `childEnv keeps everything else`.
- [ ] **Step 2: Run them and see them fail** — `cd vscode-extension && npx vitest run test/sessions.test.ts test/parse.test.ts test/dataSource.test.ts test/run.test.ts`
- [ ] **Step 3: Implement** — Session fields come from snake_case keys (`session_id`, `live_state`, `last_seen`, `started_at`, `pr_link`, `event_count`). The origin lookup uses the same Runner with bin 'git' and a 10 s timeout; a non-zero exit or empty output moves to the next fallback.
- [ ] **Step 4: Run them and see them pass** — `cd vscode-extension && npm run typecheck && npm test`
- [ ] **Step 5: Commit** — `git commit -s -m "vscode-extension: session data, origin lookup, and no session id in child processes"`

**Validation:** `cd vscode-extension && npm run typecheck && npm test`

### 2.2: The Sessions view and the filter on Plans and Stories

**Files:**
- Create: `vscode-extension/src/view/sessions.ts`
- Modify: `vscode-extension/src/view/provider.ts`
- Modify: `vscode-extension/src/view/state.ts`
- Modify: `vscode-extension/src/extension.ts`
- Modify: `vscode-extension/package.json`
- Modify: `vscode-extension/test/vscode-stub.ts`
- Test: `vscode-extension/test/extension.test.ts`
- Test: `vscode-extension/test/state.test.ts`

**Depends on:** 2.1

**Interfaces:**
- Consumes: `Session`, `parseSessions`, `sessionRow`, `DataSource.sessions`, `DataSource.origin` from 2.1
- Produces: `class SessionTreeProvider implements vscode.TreeDataProvider<SessionNode>` with `type SessionNode = { type: 'all' } | { type: 'session'; session: Session } | { type: 'error'; message: string }`, `setData(sessions, counts: Map<string, number>, selected?: string)`, `setError(message)`. `DocTreeProvider.setFilter(sessionId: string | undefined)` keeps only documents whose `sessions` include it, in every group including Archived (plan titles for story groups still come from all plans). `loadSession(store): string | undefined` / `saveSession(store, id | undefined)` under key `clued.view.session`. View `clued.sessions` (name 'Sessions', after Stories); commands `clued.sessions.refresh` ($(refresh), view title) and `clued.sessions.select` (row click, hidden from the palette).

- [ ] **Step 1: Write the failing tests** — state: `the selected session round-trips and undefined clears it`. extension (the fake binary answers `session find` from the fixture and the stub's TreeView gains `visible` and `onDidChangeVisibility`): `the Sessions view lists All sessions first, then sessions newest first`; `selecting a session filters both trees to its documents, Archived included` (fixture documents gain `sessions`); `the trees' description is the session title, after the folder name in a multi-root workspace`; `an empty filtered tree says 'No plans changed in this session.'` (and stories); `All sessions clears the filter and the description`; `the selection survives a reload and resets to All sessions when the session is no longer listed`; `a failing session find shows its message in Sessions only and leaves the trees unfiltered`; `sessions refresh every 60 s while the view is visible and not while hidden` (fake timers); `rows count the loaded documents each session changed`.
- [ ] **Step 2: Run them and see them fail** — `cd vscode-extension && npx vitest run test/extension.test.ts test/state.test.ts`
- [ ] **Step 3: Implement** — The Controller looks up the origin once per reset, fetches sessions alongside config and lists (a sessions failure is caught on its own and only sets the Sessions error row), then applies the filter: the stored id when it is listed, otherwise none (and the stored choice is cleared only after a successful list that lacks it). The 60 s timer runs while `views.sessions.visible` and refreshes sessions only, then re-applies counts and descriptions. View messages: the filter's empty message is set only after a successful load; loading and error messages keep precedence.
- [ ] **Step 4: Wire package.json** — views.clued gains `{ id: 'clued.sessions', name: 'Sessions' }` last; viewsWelcome for it: 'No sessions captured for this repository.'; `clued.sessions.refresh` in view/title navigation when `view == clued.sessions`; `clued.sessions.select` hidden from the palette.
- [ ] **Step 5: Run the checks and build** — `cd vscode-extension && npm run typecheck && npm test && npm run build`
- [ ] **Step 6: Commit** — `git commit -s -m "vscode-extension: a Sessions view that filters plans and stories"`

**Validation:** `cd vscode-extension && npm run typecheck && npm test && npm run build`

## Phase 3: Docs and the package

### 3.1: Documentation and the vsix

**Files:**
- Modify: `vscode-extension/README.md`
- Modify: `README.md`
- Modify: `.claude/CLAUDE.md`

**Depends on:** 1.2, 2.2

**Interfaces:**
- Produces: A `.vsix` with the Sessions view.

- [ ] **Step 1: Document** — vscode-extension/README.md: the Sessions view (what is listed, selecting, All sessions, refresh, errors, that only writes from this release on are credited, that VSCode's own status moves are not credited) and `session find` in how it gets its data. Root README: one sentence. .claude/CLAUDE.md vscode-extension row: `session find` among the CLI calls.
- [ ] **Step 2: Package** — `cd vscode-extension && npm run package`
- [ ] **Step 3: Commit** — `git commit -s -m "vscode-extension: document the Sessions view"`

**Validation:** `cd vscode-extension && npm run package`

## Acceptance Criteria

- [ ] A write made by a Claude Code session (CLI in Bash or the MCP tools) lists that session's id once in the document's `sessions`
- [ ] Reads, the HTTP server, the GitHub sync and the VSCode extension's own writes never stamp
- [ ] The Sessions view lists the repository's sessions; selecting one filters both trees, All sessions clears it
- [ ] VERIFY: cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...
- [ ] VERIFY: cd vscode-extension && npm run typecheck && npm test && npm run build

## Self-Review

| Requirement | Delivered by |
|---|---|
| The sessions field, managed, deduplicated | 1.1 |
| Stamping from CLAUDE_CODE_SESSION_ID in CLI and MCP only | 1.1, 1.2 |
| Extension strips the variable | 2.1 |
| Sessions view rows, order, icons, counts, worktrees | 2.1, 2.2 |
| Selection, persistence, reset, filter incl. Archived, descriptions, empty messages | 2.2 |
| Refresh on load, button and every 60 s while visible; errors only in Sessions | 2.2 |
| Docs: PROTOCOL.md, READMEs | 1.2, 3.1 |

**Placeholder scan:** None left.
**Residual risk:** The /clear limit (MCP keeps the earlier id) is accepted; the view is only checked by hand in a real window.
