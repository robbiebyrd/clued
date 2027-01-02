---
id: 0072-bp4
title: Build the settings and context that Clued Cloud gives a repository
type: impl
status: in_progress
priority: "3"
effort: XL
created: "2027-01-01T03:51:52.893Z"
updated: "2027-01-02T15:36:32.365Z"
tags:
  - config
  - cloud
  - context
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  plans:
    - ["0071-ae5", "parent"]
progress:
  "1":
    status: complete
  "1.1":
    status: complete
  "1.2":
    status: complete
  "2":
    status: complete
  "2.1":
    status: complete
  "2.2":
    status: complete
  "2.3":
    status: complete
  "3":
    status: complete
  "3.1":
    status: complete
  "3.2":
    status: complete
  "3.3":
    status: complete
  "3.4":
    status: complete
  "3.5":
    status: complete
  "4":
    status: complete
  "4.0":
    status: complete
  "4.1":
    status: complete
  "4.2":
    status: complete
  "4.3":
    status: complete
  "4.4":
    status: complete
  "5":
    status: complete
  "5.1":
    status: complete
  "5.2":
    status: complete
  "5.3":
    status: complete
  "6":
    status: in_progress
  "6.1":
    status: complete
  "6.2":
    status: complete
  "6.3":
    status: pending
---

# Build the settings and context that Clued Cloud gives a repository

## Summary

**Goal:** A clued client in a repository of a Clued Cloud workspace or project applies the settings, shows the notes and adds the guidance entered there, as design 0071-ae5 describes.

**Problem:** The design is complete, and nothing of it exists: clued has no copy of a repository's settings, no overlay and no session-start message, and Clued Cloud has no records, no route and no pages for them.

**Approach:** Build what both sides share and the whole client in clued first, tested against a fake server, and release it. Then pin it in Clued Cloud and build the records, the resolution, the route and the pages there; a test that runs the real server against the module's client closes the work.

---

# Part 2 — Implementation

**Architecture:** A new package `mind-palace/session/reposettings` holds what both repositories share (the route's path and answer, the allow-list, the check of a value) and the client's rules (the copy with its lock, fetching, the overlay, the texts). The command line only wires it: `hook run` gets one step before its listeners that finds the repository, renews the copy at a session start and builds the configuration; a new listener gives the notice, the question and the guidance; `session repo-settings` shows and decides. Clued Cloud keeps one record for each scope in `account/`, resolves an answer in `account.Service`, serves it from `api/` and edits it on three pages of `web/`.

**Review focus.** Five inputs the design implies and no test of it names; each has its test in the section given:

- A note or guidance with Windows line ends, tabs, or a line that starts with `===` or with the guidance block's first words: it is shown set in and never reads as a heading (4.1).
- A slug that is no safe file name (`..`, a slash, 300 characters): no file is written outside `repositories/` and nothing applies (2.1).
- A config folder that can not be written (read-only, full disk): the hook still answers, the machine's own configuration applies, and hook.log gets one line (3.2).
- An answer that is no JSON envelope (a proxy's page with status 200) or is larger than 1 MiB: it counts as a failed fetch and the copy stays (2.3).
- A clock that was set back, so that the copy's last answer lies in the future: the copy counts as expired and is renewed, it is never fresh for ever (3.1).

**Tech Stack:** Go 1.26 and its standard library (`net/http`, `encoding/json`, `html/template`, `regexp`), cobra for the command line, the module's `remote.Client` and `session/statefile` locks, Clued Cloud's in-memory and MongoDB account stores. No new dependency.

## Constraints

- **For agentic workers:** use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans and work section by section; the steps are checkboxes.
- **Design:** plan 0071-ae5 (`docs/plans/0071-ae5-dsgn-settings-and-context-from-clued-cloud-per-repository.md`). Read it first. Where this plan and the design differ, the design holds and the difference is reported, not built.
- A path that starts with `../clued-cloud/` is in the clued-cloud checkout beside this one; every other path is in this repository. Phases 1 to 4 are clued, phases 5 and 6 are Clued Cloud.
- Work in a worktree made from `origin/main` of each repository, never in the main checkout.
- One pull request for each phase. Each phase is safe to release alone: until phase 4 no value that loosens can ever apply, and until phase 6 the server answers 404.
- clued, from `mind-palace/`, before every push: `test -z "$(gofmt -l .)" && go vet ./... && go build ./... && GOOS=windows go vet ./... && go test -race ./...`, then the MongoDB suites with `MIND_PALACE_TEST_MONGODB_URI=mongodb://127.0.0.1:27031`.
- Clued Cloud, from its root, before every push: the three commands of its `CLAUDE.md`, the last with `CLUED_CLOUD_TEST_MONGODB_URI` and `MIND_PALACE_TEST_MONGODB_URI` set.
- Every commit is signed off (`git commit -s`). Never bump a version or push a tag. After a merge to clued's main, confirm that the release run made a new version and rerun a failed job.
- PROTOCOL.md changes in the same commit as each entrypoint: the config key (1.2), the route (2.3), the step before the listeners (3.2), the command's first form (3.3), the listener (4.2), the command and the files (4.4).
- New hook logic is a listener in `cli/hook_listeners.go`. `hooks/hooks.json` gets no new registration: both events the listener selects are registered already. Its time limits are generated from the sum of an event's synchronous work, so the session start's limit moves from 29 to 30 when the `cloud-settings` listener adds its 0.5 s (4.2 writes the file again with `mind-palace hook generate --agent claude-code`).
- The synchronous work of one Codex event stays within 10 s. A session start becomes: renewal 2 s, `status-review` 3 s, `cloud-settings` 0.5 s, `prime` 4 s, 9.5 s in all.
- No MCP tool is added: `TestCodexPluginToolBudget` must pass unchanged.
- Nothing logs or prints the server token. A copy holds a SHA-256 fingerprint of the credential and never the credential.
- The design's numbers, unchanged: renew after 10 minutes; lifetime 24 hours; 2 seconds for the fetch at a session start; 1 hour after a 404; notes 2,000 characters and guidance 1,500; at most 20 patterns of at most 200 characters and 50 paths; files of mode 0600 in a folder of mode 0700.
- Rules live in `session/reposettings` and in `account/`; `cli/`, `api/`, `web/` and `cloud/` only translate.
- Plans and stories change only through the `plan_*` and `story_*` tools. A check that only a person can do goes to story 0285-bbw.

## Files

| File | Change | Responsibility |
|---|---|---|
| `mind-palace/session/reposettings/answer.go` | create | The route's path, the answer's type, the sources and the revision |
| `mind-palace/session/reposettings/keys.go` | create | The allow-list with each key's direction and variable; the check of a value and of a text |
| `mind-palace/session/reposettings/copy.go` | create | The copy file, the identity, the lock, the fetch numbers, the marks, logout |
| `mind-palace/session/reposettings/allowed.go` | create | The yes or no for a checkout whose slug is not from its origin; the repository's top folder |
| `mind-palace/session/reposettings/fetch.go` | create | The conditional request, its outcomes, renewing, staleness |
| `mind-palace/session/reposettings/apply.go` | create | The overlay: what loosens, what is held back, what stops after 24 hours |
| `mind-palace/session/reposettings/text.go` | create | The notice line, the question, the guidance block, set-in notes, the settings line |
| `mind-palace/session/config.go` | modify | `LoadConfigWith` and the `cloudContext` key |
| `mind-palace/agenthook/dispatch.go` | modify | `Dispatcher.Before` |
| `mind-palace/cli/hook_repo.go` | create | The step before the listeners and the repository's state of one process |
| `mind-palace/cli/hook_cloud.go` | create | The `cloud-settings` listener |
| `mind-palace/cli/hook_listeners.go` | modify | Registers the listener; the new time limits |
| `mind-palace/cli/hook_prime.go` | modify | No wait for a token of its own; gives the report the cloud source |
| `mind-palace/cli/session.go` | modify | `sessionConfig` of the repository, `ownSessionConfig`, the detached refresh |
| `mind-palace/cli/session_repo.go` | create | `session repo-settings` |
| `mind-palace/cli/session_login.go` | modify | Logout removes the copies and the decisions |
| `mind-palace/session/sessionmcp/sessionmcp.go` | modify | The tools read the current configuration and the cloud source |
| `mind-palace/collect/ctxdata/ctxdata.go` | modify | The `Cloud` value of the context templates |
| `mind-palace/collect/ctxtmpl/builtin/prime/107-cloud-notes.tmpl` | create | The section `CLOUD NOTES` |
| `mind-palace/collect/ctxtmpl/builtin/prime/020-clued.tmpl` | modify | The `cloud settings:` line |
| `PROTOCOL.md` | modify | The route, the step and the listener, the command, the files, the config key |
| `docs/session-capture.md` | modify | What the cloud can set for a repository, the notice, `excludePaths` joined |
| `docs/context-templates.md` | modify | The `.Cloud` source and the new section |
| `../clued-cloud/account/reposettings.go` | create | The record of a scope, the rights, validation, masking, audit and mail, the resolution |
| `../clued-cloud/account/account.go` | modify | The store's methods for the record |
| `../clued-cloud/account/memaccount/memaccount.go` | modify | The record in memory |
| `../clued-cloud/account/mongoaccount/mongoaccount.go` | modify | The record in MongoDB |
| `../clued-cloud/account/accounttest/accounttest.go` | modify | The store cases both stores pass |
| `../clued-cloud/api/reposettings.go` | create | The route's handler |
| `../clued-cloud/cloud/cloud.go` | modify | Mounts the route before the transport |
| `../clued-cloud/web/reposettings.go` | create | The three pages and their forms |
| `../clued-cloud/web/templates/repo_settings.html` | create | The form for a workspace, a workspace's project and a personal project |

## Phase 1: What both sides share (clued)

### 1.1: The answer, the allow-list and the check of a value

**Files:**
- Create: `mind-palace/session/reposettings/answer.go`
- Create: `mind-palace/session/reposettings/keys.go`
- Test: `mind-palace/session/reposettings/answer_test.go`
- Test: `mind-palace/session/reposettings/keys_test.go`

**Depends on:** none

**Interfaces:**
- Produces: Package `reposettings`; these two files import nothing of the module but `session`. Constants `FromProject`, `FromWorkspace`, `FromPolicy` (the texts `project`, `workspace`, `policy`); `MaxNotes = 2000`, `MaxGuidance = 1500`, `MaxPatterns = 20`, `MaxPatternChars = 200`, `MaxPaths = 50`. `func Path(project string) string`. `type Answer struct { Project, Workspace, WorkspaceID, Revision string; Settings map[string]Setting; Notes, Guidance []Text }` with the JSON names `project`, `workspace`, `workspace_id`, `revision`, `settings`, `notes`, `guidance` (the two workspace names left out when empty). `type Setting struct { Value json.RawMessage; From string; Entries []Entry }` (`value`, `from`, `entries`, each left out when empty). `type Entry struct { Value, From string }`. `type Text struct { From, Name, Text string; UpdatedAt time.Time; UpdatedBy string }` (`updated_at`, `updated_by`). `func (a Answer) Authority() string`. `func (a Answer) WithRevision() Answer`. `type Direction int` with `NoDirection`, `LooserTrue`, `LooserFalse`, `LooserLarger`. `type Key struct { Name string; Joined bool; Looser Direction; Env string }`. `var Keys []Key`. `func Lookup(name string) (Key, bool)`. `func Plain(name, from string, v any) (Setting, error)` makes a setting from a Go value (bool, whole number, string, []string; a joined key gets entries). `func Check(name string, s Setting) error`, the check of one scope's input. `func Accept(name string, s Setting) (Setting, bool)`, what a client takes of one setting of an answer: a joined key keeps each entry that is valid alone, without a limit of count or length, and ignores a `value`; every other key is `Check`. `Setting` decodes tolerantly: a setting that does not decode becomes empty and an entry that does not decode is dropped; a note or a guidance text that does not decode is dropped too. `WithRevision` returns the answer in its normal form (nil lists and maps as empty ones, times in UTC cut to the millisecond) and hashes that. `func CheckText(field, text string) error` for the fields `notes` and `guidance`.

- [ ] **Step 1: Write the failing tests** — `TestKeysAreTheThirteenOfTheDesign`: the names in the order of the design's table; joined are exactly `redactPatterns`, `excludePaths`, `codeSyncExclude`; looser is false for `redactAtCapture`, true for `captureContent`, `captureLinks` and `codeSync`, larger for `codeSyncMaxFileBytes`, none for the other eight; `Env` is the `CLUED_*` variable `LoadConfig` reads for the key, empty for the three joined lists. `TestCheckRefuses`, one case each: the key `serverUrl`; `redactAtCapture` with the text `yes`; `codeSyncMaxFileBytes` with 0, -1 and 1.5; `primeTemplate` with `../x` and with 65 characters; `redactPatterns` with the pattern `(`, with 21 entries, with an entry of 201 characters; `excludePaths` with 51 entries; a joined key with a `value`; `codeSync` with `entries`; an entry from `machine`. `TestCheckAccepts`: one good value for each of the thirteen. `TestCheckTextCountsCharacters`: 2,000 times `é` passes as `notes` and 2,001 fails; 1,500 and 1,501 for `guidance`. `TestRevisionFollowsEveryFieldButItself`: another setting, another note text or another `updated_by` gives another revision; a `Revision` set beforehand changes nothing. `TestPath`: `github.com__acme__shop` gives `/api/v1/projects/github.com__acme__shop/client-settings`, and a slash in a slug is escaped. `TestAuthority`: `workspace:w1a2b3` with a workspace id, `personal` without. `TestAcceptKeepsWhatIsValidAlone`: 25 patterns from three sources all stay; of `a+`, `(` and a blank one only `a+` stays; a `value` beside the entries is ignored; a list of only bad entries is false; a relative `excludePaths` entry from `workspace` with `..` is dropped while an absolute one from `policy` stays.
- [ ] **Step 2: See them fail** — The package does not exist yet. — `cd mind-palace && go test ./session/reposettings/`
- [ ] **Step 3: Implement the two files** — `WithRevision` sets `Revision` to the first 16 hex characters of the SHA-256 of the answer's JSON with `Revision` empty. `Check` refuses: a name that `Lookup` does not know; a joined key without `entries` or with a `value`; any other key with `entries`; a `from` that is none of the three sources; a boolean key whose value is not `true` or `false`; `codeSyncMaxFileBytes` or `memory.budgetTokens` that is not a whole number above 0; `primeTemplate` that is empty, longer than 64 characters or holds a path separator or `..`; `ticketProjects` that is not a list of at most `MaxPaths` texts; `redactPatterns` with more than `MaxPatterns` entries, an entry over `MaxPatternChars` or one that `regexp.Compile` refuses; `excludePaths` or `codeSyncExclude` with more than `MaxPaths` entries. For the three joined keys it also refuses a blank entry and one longer than `MaxPatternChars`; an `excludePaths` entry of a workspace or a project that is not a path relative to the repository's top folder written with slashes (a leading `/` or `~`, a drive letter, a `..` element, `**` or a backslash) and any entry the matchers refuse; a `codeSyncExclude` entry that `path.Match` refuses, that holds `**`, a backslash, a drive letter, a leading `~` or a `..` element, or that is empty or `.` once trimmed and cleaned. An `excludePaths` entry from `policy` only has to compile. A `redactPatterns` entry that can match without taking a character (`a*`, `\b\d*\b`) is refused by `Check`, decided on the parsed pattern (`regexp/syntax`), and kept by `Accept`; the redactor itself is unchanged. `primeTemplate` follows the template name rule `^[a-z0-9][a-z0-9_-]*$`, `codeSyncMaxFileBytes` is at most `1 << 30`, `memory.budgetTokens` at most 1,000,000, and a `ticketProjects` entry is not blank and at most 64 characters. `TestWhatCheckPassesItsConsumerReads` runs what `Check` passes through `redact.NewPaths` and `codefilter.NewExcludes`.
- [ ] **Step 4: See them pass** — `cd mind-palace && go test -race ./session/reposettings/`
- [ ] **Step 5: Commit** — `git add mind-palace/session/reposettings && git commit -s -m 'The answer of the repository settings route, its allow-list and the check of a value (0071)'`

**Validation:** `cd mind-palace && go test -race ./session/reposettings/`

### 1.2: A layer between the file and the environment, and the switch

**Files:**
- Modify: `mind-palace/session/config.go`
- Modify: `PROTOCOL.md`
- Modify: `docs/session-capture.md`
- Test: `mind-palace/session/config_test.go`

**Depends on:** none

**Interfaces:**
- Produces: `func LoadConfigWith(path string, layer func(*Config)) Config`: the defaults, the file, then `layer` (nil for none), then the environment variables and everything `LoadConfig` does after them today. `LoadConfig(path)` is `LoadConfigWith(path, nil)`. `Config.CloudContext *bool` (JSON `cloudContext`, left out when unset), the variable `CLUED_CLOUD_CONTEXT` read with `parseSwitch` (a boolean or `on`, `off`, `yes`, `no`), and `func (c Config) CloudContextEnabled() bool`, true when unset.

- [ ] **Step 1: Write the failing tests** — `TestLoadConfigWithPutsTheLayerBetweenFileAndEnvironment`: with `codeSync: false` in the file, a layer that sets `CodeSync` to true gives `CodeSyncEnabled() == true`; with `CLUED_CODE_SYNC=false` set as well it gives false; a layer that sets `TicketProjects` gets the same normalizing as the same list in the file. `TestLoadConfigIsLoadConfigWithNoLayer`: both give equal values for one file. `TestCloudContextIsOnUnlessSwitchedOff`: unset is on; `cloudContext: false` in the file is off; `CLUED_CLOUD_CONTEXT=true` over that is on.
- [ ] **Step 2: See them fail** — `cd mind-palace && go test ./session/ -run 'TestLoadConfigWith|TestLoadConfigIs|TestCloudContext'`
- [ ] **Step 3: Implement** — Split `LoadConfig` at the point after the file is read and the two enricher lists are made non-nil; nothing else moves. Add the key to PROTOCOL.md section 11.1 and one paragraph to `docs/session-capture.md` that says what the switch removes (the guidance and the notes from Clued Cloud), that it is on by default and that no version reads the key yet; what it leaves (the settings and the notice) is said in 4.4, when it is true.
- [ ] **Step 4: See them pass** — `cd mind-palace && go test -race ./session/`
- [ ] **Step 5: Commit** — `git add mind-palace/session PROTOCOL.md docs/session-capture.md && git commit -s -m 'A layer between the config file and the environment, and the cloudContext switch (0071)'`

**Validation:** `cd mind-palace && go test -race ./session/`

## Phase 2: The client's copy (clued)

### 2.1: The copy, its lock and the fetch numbers

**Files:**
- Create: `mind-palace/session/reposettings/copy.go`
- Test: `mind-palace/session/reposettings/copy_test.go`

**Depends on:** 1.1

**Interfaces:**
- Consumes: `Answer` and `Setting` (1.1); `statefile.WaitLock` and `statefile.WriteFile`; `session.SafeID`.
- Produces: `const NotFoundWait = time.Hour`. `type Identity struct { Server, Credential string }`. `func IdentityOf(cfg session.Config) (Identity, bool)`: false without a server or with an address that does not parse; `Server` is the address without a login, a query or a trailing slash, its scheme and host in lower case; `Credential` is the first 32 hex characters of the SHA-256 of the text `clued-repo-settings`, a line feed and the token when one is set, else the server key (as `remote.New` chooses), followed by a line feed and the login of the address when it has one. `type Mark struct { Key string; Value json.RawMessage; From, Session string }`. `type Copy struct { Answer Answer; Client string; Identity Identity; Fetch uint64; LastAnswered, Checked, NotFoundUntil time.Time; Announced []Mark; GuidanceShown, AskedSession string }` (JSON in snake case; `Client` is the version of the client that stored the answer; `Fetch` is the number of the last fetch whose outcome was the server's own, so a failed one leaves it and does not shut out the answer of a fetch that began before it). A stored copy of another identity counts as none for every outcome. Marks and the guidance mark stay through a new answer only with the same identity and the same `Answer.Authority()`. `func (a Answer) GuidanceRevision() string` is a hash of the guidance alone, which `Announce` takes. `type OutcomeKind int` with `Fresh`, `Same`, `Gone`, `NotFound`, `NoRoute` (a 404 that is not the server's own: over an answer of the same identity as `Failed`, else as `NotFound`) and `Failed`. `type Outcome struct { Kind OutcomeKind; Answer Answer; Revision string }`. `type Store struct { Dir string; Now func() time.Time; LockWait time.Duration; Client string }` (`Dir` is the folder of `config.json` and must be absolute, or nothing is read or written; nil `Now` is `time.Now`; zero `LockWait` is 500 ms; an empty `Client` is `remote.Version`). `var ErrLocked`: the lock was not taken in time. A lost number file continues after the highest `Fetch` of the copies, and one that is behind a copy is raised at the first refusal. `func (s Store) Path(slug string) string`. `func (s Store) Read(slug string) (Copy, bool)`. `func (s Store) Begin(ctx context.Context) (uint64, error)`. `func (s Store) Commit(ctx context.Context, slug string, n uint64, started Identity, current func() (Identity, bool), o Outcome) (Copy, bool, error)`. `func (s Store) Announce(ctx context.Context, slug string, id Identity, shown []Mark, guidance, asked string) error`. `func (s Store) Logout(ctx context.Context) error`.

- [ ] **Step 1: Write the failing tests** — `TestCommitRefusesAnEarlierFetch`: after fetch 5 wrote, a `Fresh`, a `Same` and a `Gone` of fetch 4 each change nothing and report false. `TestA304ForAnotherRevisionRenewsNothing`: `Same` with a revision the copy does not hold leaves `LastAnswered` and sets only `Checked`. `TestCommitAfterLogoutWritesNothing` and `TestCommitAfterAnotherLoginWritesNothing`: `current` says false, or another identity, and no file appears. `TestMarksFollowTheAnswer`: a mark stays through a `Fresh` that still holds its key, value and source; it goes when the value or the source differs, on `Gone`, on `NotFound`, and when the identity differs. `TestAnnounceRecordsOnlyWhatTheCopyStillHolds`. `TestNotFoundWaitsAnHour`: `NotFoundUntil` is one hour after now, answer and marks are empty. `TestAFailedFetchKeepsTheCopy`: only `Checked` and `Fetch` change; without a copy it writes one that holds the identity and `Checked`. `TestLogoutRemovesCopiesAndDecisionsAndKeepsTheLock`. `TestAnUnsafeSlugWritesNoFile` for `..`, `a/b` and 300 characters: `Read` finds nothing, `Commit` reports false, and the folder above `repositories/` holds no new file. `TestAnUnreadableCopyCountsAsMissing`. `TestTheCopyIs0600InA0700Folder` (skipped on Windows). `TestALockThatIsHeldWritesNothing`: with the lock taken by the test, `Commit` returns false after `LockWait`.
- [ ] **Step 2: See them fail** — `cd mind-palace && go test ./session/reposettings/ -run 'Commit|Marks|Announce|NotFound|Failed|Logout|Unsafe|Unreadable|0600|Lock'`
- [ ] **Step 3: Implement `copy.go`** — Under `Store.Dir`: `repositories/<slug>.json`, `repositories.lock`, `repositories.seq` (the last fetch number as text) and, in 2.2, `repositories-allowed.json`. `Begin` takes the lock and returns the next number. `Commit` takes the lock and writes only when `session.SafeID(slug)` holds, the stored `Fetch` is below n and `current()` equals `started`. `Fresh`: the answer replaces the old one, `LastAnswered` and `Checked` are now; marks and `GuidanceShown` stay only with the same identity, and of the marks only those whose key, value and source the new answer holds. `Same`: `LastAnswered` moves only when the stored revision equals `o.Revision` and the identity is the same. `Gone` and `NotFound`: a copy with the identity, `Fetch` and `Checked` and nothing else, `NotFound` also with `NotFoundUntil`. `Failed`: `Checked` and `Fetch` only. `Announce` takes the lock, reads the copy again and adds the marks the answer still holds. `Logout` takes the lock and removes `repositories/` and `repositories-allowed.json`; the lock and the number stay.
- [ ] **Step 4: See them pass** — `cd mind-palace && go test -race ./session/reposettings/`
- [ ] **Step 5: Commit** — `git add mind-palace/session/reposettings && git commit -s -m 'The copy of a repository settings answer, its lock and its fetch numbers (0071)'`

**Validation:** `cd mind-palace && go test -race ./session/reposettings/`

### 2.2: The yes for a checkout

**Files:**
- Create: `mind-palace/session/reposettings/allowed.go`
- Test: `mind-palace/session/reposettings/allowed_test.go`

**Depends on:** 2.1

**Interfaces:**
- Consumes: `Store` and `Identity` (2.1); `gitinfo.Root`.
- Produces: `func Root(ctx context.Context, dir string) string`: the repository's top folder (`gitinfo.Root`, else `dir`), absolute, with symlinks resolved. `type Decision struct { Identity Identity; Root, Slug, Authority string; Allowed bool; At time.Time }`. `func (s Store) Decided(id Identity, root, slug, authority string) (allowed, decided bool)`. `func (s Store) Decide(ctx context.Context, d Decision, current func() (Identity, bool)) error`: it writes only while `current()` is `d.Identity`, else `ErrNotLinked`. A question or an entry with an empty part is undecided, any no among several entries wins, and a damaged entry does not cost the others.

- [ ] **Step 1: Write the failing tests** — `TestADecisionHoldsForItsFiveParts`: after a yes, another server, another credential, another root, another slug and another authority each give `decided == false`. `TestDenyIsRemembered`. `TestDecideReplacesTheEarlierAnswer`. `TestRootIsTheSameFromASubfolderAndThroughASymlink` in a repository made with `git init` in a temporary folder.
- [ ] **Step 2: See them fail** — `cd mind-palace && go test ./session/reposettings/ -run 'Decision|Deny|Decide|Root'`
- [ ] **Step 3: Implement `allowed.go`** — `repositories-allowed.json` is a list of decisions, mode 0600, written under the store's lock with `statefile.WriteFile`; `Decide` replaces the entry with the same five parts.
- [ ] **Step 4: See them pass** — `cd mind-palace && go test -race ./session/reposettings/`
- [ ] **Step 5: Commit** — `git add mind-palace/session/reposettings && git commit -s -m 'The yes or no of a checkout whose project slug is not from its origin (0071)'`

**Validation:** `cd mind-palace && go test -race ./session/reposettings/`

### 2.3: Fetching

**Files:**
- Create: `mind-palace/session/reposettings/fetch.go`
- Modify: `PROTOCOL.md`
- Test: `mind-palace/session/reposettings/fetch_test.go`

**Depends on:** 2.1

**Interfaces:**
- Consumes: `remote.Client.Send` and `remote.Response`; `Store.Begin`, `Store.Commit` and `NotFoundWait` (2.1); `Accept` and `Path` (1.1).
- Produces: `const RenewEvery = 10 * time.Minute`, `Lifetime = 24 * time.Hour`, `MaxAnswerBytes = 1 << 20`. `type Sender interface { Send(ctx context.Context, method, path string, header http.Header, contentType string, body []byte) (*remote.Response, error) }`. `func Fetch(ctx context.Context, c Sender, slug, revision string) Outcome`. `func (s Store) Renew(ctx context.Context, c Sender, slug string, started Identity, current func() (Identity, bool)) (Copy, bool, error)`: it sends a revision only when the same login and the same version of the client stored the answer, and gives an error for a held lock or a failed write. `func (c Copy) Stale(now time.Time, current Identity) bool`: a copy of another identity is always stale. Only an answer in the server's own envelope (an error with a `kind`) clears a copy: a 401 or 403 without it is `Failed`, a 404 without it `NoRoute`, and a refused key exchange that `remote.ErrForeign` marks as not the server's is `Failed`. A revision is 1 to 128 visible ASCII characters without a double quote, else the answer is `Failed`.

- [ ] **Step 1: Write the failing tests** — Against an `httptest` server and `remote.New`. `TestFetchMapsEveryAnswer`: 200 with an envelope gives `Fresh`; 304 gives `Same` with the revision that was sent, and the request carried `If-None-Match` with that revision in double quotes; 401 and 403 give `Gone`; 404 gives `NotFound`; 500, a request that times out, a 200 whose body is an HTML page and a 200 whose result is 2 MiB give `Failed`. `TestFetchDropsWhatTheClientDoesNotAccept`: the keys `serverUrl` and `codeSync` with a text are gone from the answer, `peerGuard` beside them stays, and of a `redactPatterns` list with one pattern that does not compile the other entries stay. `TestRenewWritesThroughCommit`: the copy on disk holds the answer and the number `Begin` gave. `TestStale`: checked 9 minutes ago is not stale, 11 minutes ago is, a `Checked` after now is, and a copy before its `NotFoundUntil` is not.
- [ ] **Step 2: See them fail** — `cd mind-palace && go test ./session/reposettings/ -run 'Fetch|Renew|Stale'`
- [ ] **Step 3: Implement `fetch.go` and describe the route** — `Fetch` sends `GET Path(slug)` with `If-None-Match` when it has a revision. An answer without a revision, or one that does not decode, is `Failed`. In PROTOCOL.md add section 7.16 for `GET /api/v1/projects/{project}/client-settings` (the JSON of the design, the sources, `If-None-Match` and 304, 404 on a plain clued server) and say there that no version of clued asks yet and that no released Clued Cloud serves the route; section 8 gets its text in 3.2, with the first caller.
- [ ] **Step 4: See them pass** — `cd mind-palace && go test -race ./session/reposettings/ ./remote/`
- [ ] **Step 5: Commit** — `git add mind-palace/session/reposettings PROTOCOL.md && git commit -s -m 'The client asks for the settings of a repository and keeps the answer (0071)'`

**Validation:** `cd mind-palace && go test -race ./session/reposettings/`

## Phase 3: Applying the settings (clued)

### 3.1: The overlay

**Files:**
- Create: `mind-palace/session/reposettings/apply.go`
- Test: `mind-palace/session/reposettings/apply_test.go`

**Depends on:** 1.2, 2.1

**Interfaces:**
- Consumes: `session.LoadConfig` and `session.LoadConfigWith` (1.2); `Keys`, `Accept` (1.1); `Copy`, `Mark`, `Identity`, `Lifetime` (2.1, 2.3).
- Produces: `type Change struct { Key string; Value, Own any; From []string; Skipped []string; Loosens, Held bool }` (the values as Go values: bool, int64, string, []string; `From` of a joined list has one source for each entry the answer added; `Skipped` holds the `excludePaths` entries that the matcher drops or puts outside the root, which are not laid on). A copy without an answer is state `none`, and state `other` shows nothing of the answer. Whether `captureLinks` and `codeSync` differ is read with `captureContent` set aside, since both depend on it. `type Use struct { Allowed bool; Root, Session string; SessionStart bool; Now time.Time }` (`Root` is the repository's top folder). `type Applied struct { Config, Own session.Config; Changes []Change; Notes, Guidance []Text; Answer Answer; State string }` with the states `none`, `other`, `undecided`, `fresh`, `expired`. `func Effective(configPath string, c Copy, has bool, id Identity, use Use) Applied`. `func (a Applied) Loosening() []Change`. `func (a Applied) Unannounced() []Mark`.

- [ ] **Step 1: Write the failing tests** — Each with a config file in a temporary folder. `TestTheCloudWinsOverTheFileAndTheEnvironmentOverTheCloud` for `peerGuard`. `TestAKeyTheEnvironmentSetsIsNoChange`. `TestJoinedListsKeepTheMachinesEntries` for the three lists, with each entry's source in `Change.From`. `TestACloudPathIsResolvedAgainstTheRepository`: the `excludePaths` entry `fixtures/customers` of the project excludes `<root>/fixtures/customers/x` through `redact.NewPaths`, also when the root's own name holds `[`; an entry from `policy` is applied as written; a `codeSyncExclude` entry matches through `codefilter.NewExcludes`. `TestALooseningValueWaitsForItsMark`, for `redactAtCapture` false, `captureContent`, `captureLinks` and `codeSync` true and a larger `codeSyncMaxFileBytes`: without a mark `Config` keeps the machine's value and the change has `Loosens` and `Held`; with a mark of the same key, value and source it applies; a mark with another value or source does not count. `TestAValueAnnouncedInThisSessionStartWaitsForTheNextCall`: a mark whose `Session` is `use.Session` is held while `use.SessionStart` is true and applies when it is false. `TestATighteningValueAppliesAtOnce`. `TestAPolicyValueThatWouldLoosenIsDropped`. `TestAfter24HoursOnlyTighteningValuesAndTheListsStay`: `peerGuard`, `primeOnStart`, `primeTemplate`, `ticketProjects`, `memory.budgetTokens` and an announced `codeSync` true stop; `redactAtCapture` true and the entries of `excludePaths` stay; `Notes` and `Guidance` are empty; the state is `expired`. `TestAClockSetBackExpiresTheCopy`: `LastAnswered` one hour after now is `expired`. `TestAnotherIdentityAppliesNothing` (state `other`), `TestACheckoutWithoutAYesAppliesNothing` (state `undecided`, `Answer` still filled), `TestNoCopyIsTheMachinesOwn` (state `none`).
- [ ] **Step 2: See them fail** — `cd mind-palace && go test ./session/reposettings/ -run 'Cloud|Environment|Joined|Loosening|Announced|Tightening|Policy|24Hours|ClockSetBack|Identity|Yes|NoCopy'`
- [ ] **Step 3: Implement `apply.go`** — `own` is `LoadConfig(configPath)`. `full` is `LoadConfigWith` with every setting that `Accept` takes laid on, the joined lists added to the machine's; an `excludePaths` entry of a workspace or a project is trimmed and joined to `use.Root`, with the glob signs of the root's own name escaped, and an entry from `policy` is added as written. A resolved entry that the matcher's own reading (`redact.NewPaths`) puts outside `use.Root` is dropped. Whether a value is looser is compared with the accessors (`CodeSyncEnabled()` and the like), since the layer sees nil and 0 before the defaults. A key is a change when its value in `full` differs from `own`, so a key the environment sets is none. It loosens by its `Direction`, comparing `full` with `own`. It is held when it loosens and no mark names its key, value and source, or the mark is of this session's own start. A value from `policy` that loosens is dropped. When `use.Now` is more than `Lifetime` after `LastAnswered`, or before it, every change that is not joined and does not tighten is dropped and the texts are empty. `Config` is `LoadConfigWith` with what is left.
- [ ] **Step 4: See them pass** — `cd mind-palace && go test -race ./session/reposettings/`
- [ ] **Step 5: Commit** — `git add mind-palace/session/reposettings && git commit -s -m 'The settings of a repository laid over the machine configuration, loosening ones only once announced (0071)'`

**Validation:** `cd mind-palace && go test -race ./session/reposettings/`

### 3.2: One step before the listeners

**Files:**
- Create: `mind-palace/cli/hook_repo.go`
- Modify: `mind-palace/agenthook/dispatch.go`
- Modify: `mind-palace/cli/hook_run.go`
- Modify: `mind-palace/cli/session.go`
- Modify: `mind-palace/cli/hook_prime.go`
- Modify: `mind-palace/cli/hook_listeners.go`
- Modify: `PROTOCOL.md`
- Test: `mind-palace/agenthook/dispatch_test.go`
- Test: `mind-palace/cli/hook_repo_test.go`
- Test: `mind-palace/cli/hook_run_test.go`

**Depends on:** 2.2, 2.3, 3.1

**Interfaces:**
- Consumes: `Effective`, `Use`, `Applied` (3.1); `Store.Read`, `Store.Renew`, `Copy.Stale`, `IdentityOf` (2.1, 2.3); `Root`, `Store.Decided` (2.2); `clientcfg.ResolveProject`; `a.loadConfigIn`; `remote.FromConfig` and `Client.Authenticate`.
- Produces: `agenthook.Dispatcher.Before func(ctx context.Context, ev *Event, background bool)`. In `cli`: `const repoRenewTimeout = 2 * time.Second` (times `timescale.Factor`). `type repoState struct { dir, root string; project clientcfg.Project; id reposettings.Identity; copy reposettings.Copy; has bool; applied reposettings.Applied }`, kept as `a.sess.repo`. `func (a *App) repoStore() reposettings.Store`. `func (a *App) repoFor(ctx context.Context, dir string, use reposettings.Use) *repoState` (nil in local mode). `func (a *App) renewRepo(ctx context.Context, dir string, wait time.Duration) bool`. `func (a *App) beforeListeners(ctx context.Context, ev *agenthook.Event, background bool)`. `func (a *App) ownSessionConfig() session.Config`.

- [ ] **Step 1: Write the failing tests** — `TestBeforeRunsOnceAfterDecodingAndBeforeTheFirstListener` and `TestAPanicInBeforeStillAnswers` in `agenthook`. In `cli`, with a fake server: `TestASessionStartWithoutACopyUsesTheFreshAnswerInTheSameCall`: the server sets `primeOnStart` false and the reply of that very call holds no prime report. `TestAToolCallDoesNotAskTheServer`: a `tool.pre` event sends no request and applies the copy on disk. `TestTheBackgroundRunRenewsOnlyAMissingOrStaleCopy`. `TestAMemoryEnginesRunDoesNotRenew` with `CLUED_NO_CAPTURE=1`. `TestEachEventGetsTheSettingsOfItsOwnFolder`: two events with two working directories in one test get two configurations. `TestAConfigFolderThatCanNotBeWrittenLeavesTheMachinesConfiguration`: folder of mode 0500 (skipped on Windows and as root); the hook answers and hook.log has one line without the answer's content. `TestLocalModeSendsNothingAndReadsNoCopy`. Change `worstSyncDeadline` so that an event of kind `session.start` adds `repoRenewTimeout`; `TestCodexSyncDeadlinesFitTheEntryTimeout` must then pass.
- [ ] **Step 2: See them fail** — `cd mind-palace && go test ./agenthook/ ./cli/ -run 'Before|SessionStartWithoutACopy|ToolCallDoesNotAsk|BackgroundRunRenews|MemoryEngines|EachEventGets|CanNotBeWritten|LocalModeSends|CodexSyncDeadlines'`
- [ ] **Step 3: Implement the step** — `Dispatcher.Run` calls `Before` once, after decoding and before `runSync` or `runBackground`, inside a `recover` of its own. `hook run` first sets the configuration to `ownSessionConfig()` and gives the dispatcher `a.beforeListeners`. That function takes the folder from `ev.Session.CWD`, else the process's. It renews first, within `repoRenewTimeout` and after `client.Authenticate` in the same time, when the run is synchronous, the event is `session.start` and `session.NoCapture()` is false, or when the run is the background one and the copy is missing or `Stale`. Then it sets `a.sess.repo` and the configuration from `repoFor`, whose `use.Root` is `Root(dir)` and whose `use.Allowed` is true where the slug's source is the origin or `Decided` says yes for `Root(dir)` and the copy's `Authority()`. Any failure leaves the machine's own configuration and writes one line without content to hook.log. No request is sent for a folder that the machine's own `excludePaths` covers (the event's working directory or the repository's top folder, by the configuration before any overlay): the guide promises that nothing of such a session is sent. The copy on disk still applies. `TestAnExcludedFolderAsksNothing`.
- [ ] **Step 4: Move the wait for a token and fit Codex's time** — `preparePrime` no longer waits for a token of its own (`primeTokenWait` goes): the renewal has authenticated before it. `primeTimeout` becomes 4 s, with the comment that it is `primeBudget` and a second to render. Update the comment of `TestCodexSyncDeadlinesFitTheEntryTimeout`: a session start is 9.5 s of 10 s once 4.2 adds its listener.
- [ ] **Step 5: Measure what a hook call costs now** — Save one `PreToolUse` payload of Claude Code (an `Edit` of a file in a git checkout that has an origin) to a scratch file and name it in `PAYLOAD`. Time 20 runs of it through `hook run` in remote mode, before and after this section, against a local stub server and a temporary config folder (never the configured server: a hook relays its event), and put both medians in the pull request. More than 20 ms of difference is reported, not fixed here. — `cd mind-palace && go build -o "$TMPDIR/mp" ./cmd/mind-palace && for i in $(seq 20); do /usr/bin/time -f %e "$TMPDIR/mp" hook run --agent claude-code < "$PAYLOAD"; done`
- [ ] **Step 6: Describe it and see everything pass** — PROTOCOL.md section 2.6: the order of a hook call (repository, renewal at a session start, configuration, listeners) and the new time limits. Section 8 says when the client asks, and section 7.16 loses the sentence that no version of clued asks yet. The `ctx` given to `Renew` carries the 2 seconds, since `Begin` and `Commit` can each wait for the lock; `Renew` also returns an error, and a caller reads the copy and goes through `Effective`. Existing hook tests whose fake server counts requests answer the new route with 404. — `cd mind-palace && go test -race ./agenthook/ ./cli/ ./plugin/`
- [ ] **Step 7: Commit** — `git add mind-palace PROTOCOL.md && git commit -s -m 'A hook call builds its configuration for the repository of its event, renewed at a session start (0071)'`

**Validation:** `cd mind-palace && go test -race ./agenthook/ ./cli/ ./plugin/`

### 3.3: Commands and MCP servers

**Files:**
- Create: `mind-palace/cli/session_repo.go`
- Modify: `mind-palace/cli/session.go`
- Modify: `mind-palace/session/sessionmcp/sessionmcp.go`
- Modify: `PROTOCOL.md`
- Test: `mind-palace/cli/session_repo_config_test.go`
- Test: `mind-palace/session/sessionmcp/sessionmcp_test.go`

**Depends on:** 3.2

**Interfaces:**
- Consumes: `repoFor`, `ownSessionConfig` (3.2); `detachSelf`.
- Produces: `func (a *App) sessionConfig() session.Config` is the configuration of the repository: the one `beforeListeners` set in a hook, and that of `workingDir()` in every other process. `var startRepoRefresh = func(args []string) error`. `a.sess.noRefresh bool`. `sessionmcp.Tools.Current func() session.Config` (nil means the configuration `New` got). `func (a *App) sessionRepoSettingsCmd() *cobra.Command`, here with `--cwd` and `--refresh` only; 4.4 completes it.

- [ ] **Step 1: Write the failing tests** — `TestACommandAppliesTheCopyOfItsWorkingDirectory`. `TestAStaleCopyStartsOneRefresh`: with `startRepoRefresh` replaced by a recorder, two calls of `sessionConfig` record one start whose arguments are `session repo-settings --refresh --cwd <dir> --config <path>`. `TestTheRefreshChildAndAHookStartNone`. `TestLocalModeStartsNone`. `TestAChangedCopyIsReadAgain`: after the copy's file changed, the next `sessionConfig` holds the new value. In `sessionmcp`: `TestTheToolsReadTheCurrentConfiguration` for the redaction patterns and the memory budget. `TestARelativeConfigStillReadsTheFolders`. `TestACommandThatStoresRefusesWhenTheFoldersAreNotKnown` (a damaged `repositories-folders.json` on a linked machine: `session backfill` stores nothing and names the file; `session repo-settings` still answers).
- [ ] **Step 2: See them fail** — `cd mind-palace && go test ./cli/ ./session/sessionmcp/ -run 'CommandAppliesTheCopy|StartsOneRefresh|StartNone|StartsNone|ChangedCopyIsReadAgain|CurrentConfiguration'`
- [ ] **Step 3: Implement** — Outside a hook the first `sessionConfig` resolves `workingDir()` with `repoFor`, giving git one second; later calls compare the copy file's modification time and size and build again when either changed. When the copy is missing or `Stale` it calls `startRepoRefresh` at most once in `RenewEvery` for a process, never in `hook run`, never with `a.sess.noRefresh`, never in local mode and never for a folder that the machine's own `excludePaths` covers (`session repo-settings --refresh` there asks nothing and says why). `TestMain` in `cli/main_test.go` replaces `startRepoRefresh` with a function that starts nothing, so that no test starts the test binary; a test that looks at the starts installs a recorder, as `hook_run_test.go` does for `startMemoryRun`. `sessionTools` sets `Tools.Current` to `a.sessionConfig`; the two reads of `RedactPatterns` and the one of `Memory.BudgetTokens` in `sessionmcp` go through it. Add the command `session repo-settings` with `--cwd` and `--refresh`: it sets `a.sess.noRefresh`, renews with 10 s and prints `project`, `state` and `last_answered`. The detached child runs it and this phase is released alone, so it can not wait for 4.4; PROTOCOL.md section 9 gets this form in the same commit. A command makes a relative `--config` absolute against its working directory once, at its start, so that it reads the copies and the folders of 3.4 (a hook keeps refusing a relative folder). `sessionConfig` outside a hook joins the folders of 3.4 in every path; as in a hook, only the machine's own list stops a request, so a folder that only Clued Cloud excludes is still asked for. With `ErrFoldersUnknown` on a linked machine, a command or MCP server that would store or send session data (an import, a backfill, a catch-up, the code sync, a snapshot) refuses and names the file; those that only read go on.
- [ ] **Step 4: See them pass** — `cd mind-palace && go test -race ./cli/ ./session/sessionmcp/`
- [ ] **Step 5: Commit** — `git add mind-palace PROTOCOL.md && git commit -s -m 'Commands and MCP servers apply the settings of their repository and renew a stale copy (0071)'`

**Validation:** `cd mind-palace && go test -race ./...`

**As built:** The steps above hold (`commandConfig` in `cli/session_repo.go`; the configuration is also read again when the excluded folders or the decisions about checkouts change on disk, and rebuilt after ten minutes). The task grew by the rule of 3.5, that data goes out only under the settings of its own repository. A command or a tool that stores or sends what sessions hold settles for its folder first, through the hook's own functions (`settle`): a repository without an answer is asked for in the foreground, 1.8 s at most, and where a hook would make the data wait the command stores and sends nothing and says why (exit 10); a command that only reads never waits for the network. `session import` and both backfills route each session by its folder (`storesByFolder`), and data that nothing tells the repository of goes through a store that takes the strictest settings again at each write (`strictestStore`). A checkout without its yes fetches and applies nothing. `session daemon` refuses on a linked machine, where nothing starts it. A relative `--config` is made absolute at the command's start. A command that the documents say contacts nobody starts no refresh (`a.sess.noRefresh`: `plan reviewers`, `plan review --dry-run` and `--results`, `session code-sync status` and `--dry-run`, `session status`, `session otlp-trust`), and with `CLUED_NO_CAPTURE=1` nothing is asked. Commands that make a text from sessions or store one (`memory run` with its roll-ups, `digest`, `memory edit`, `memory import`) have a rule of their own (`settleTexts` in `cli/session_texts.go`): they look at the folders their data names, mask by the patterns of every repository the machine has settings for, and decide whether a text keeps its text for the project the text is of, by a folder of this machine whose memory key is that project's. Where that can not be told, or two projects of one run differ, the command refuses before an engine or an editor runs. A memory run passes its engine's agent the settings it settled for (`CLUED_RUN_SETTINGS`): they count only for what that agent remembers, and add patterns without taking one away. The hook's memory run names the folder of its event. `sessionmcp.Tools` got `Storing` beside `Current`: a call that stores settles for its own folder with an `App` of its own. The task had one review and three fix rounds; two rules of the controller were replaced on the way (that a run over several repositories goes by the strictest settings, which emptied the memory text of other repositories beside one without content; and that one folder of a session's record speaks for a text, though it is the folder of the session's last event). Left for the phase's review: every note and digest is masked by all repositories' patterns; on a machine with a repository or an own setting without content, `memory import`, a digest over stored days and a command for a project without a checkout there refuse; a hook's memory run that refuses leaves no line in hook.log and its note is not made up later; and one unreadable copy of any repository stops the memory commands until it is repaired.

### 3.4: Folders that Clued Cloud excludes hold for the whole machine

**Files:**
- Create: `mind-palace/session/reposettings/folders.go`
- Modify: `mind-palace/session/reposettings/copy.go`
- Modify: `mind-palace/session/reposettings/apply.go`
- Modify: `mind-palace/session/reposettings/allowed.go`
- Modify: `mind-palace/cli/hook_repo.go`
- Modify: `mind-palace/cli/hook_run.go`
- Modify: `mind-palace/cli/session.go`
- Modify: `PROTOCOL.md`
- Test: `mind-palace/session/reposettings/folders_test.go`
- Test: `mind-palace/cli/hook_repo_test.go`

**Depends on:** 3.2

**Why:** The capture keeps what it knows of an excluded session by the hash of `excludePaths` (`catchup.Exclusion`, Codex's state, the markers), and a session that was in an excluded folder stores nothing. With a list that differs from one repository to the next, that state is judged anew whenever the hooks of two repositories alternate, and a session that was in a folder Clued Cloud excludes in one repository and then changes into another is judged by the other's list alone: its whole transcript is sent. So a folder that Clued Cloud excludes is excluded in every process of the machine, as an entry of the machine's own `excludePaths` is.

**Rule:** A folder that Clued Cloud excluded on this machine becomes free only by something the user does or is told: a logout, another login, or the notice at a session start (4.2). It never becomes free because a checkout is gone, a file could not be read, another project of the same checkout answered, or an answer dropped it. A session that was in the folder would otherwise be sent with the lines written there, and nobody would have been told.

**Interfaces:**
- Consumes: `Store`, `Identity`, the lock, `ErrNotLinked`, `Logout` (2.1, 2.2); `Applied`, `Change` (3.1); `repoFor`, `beforeListeners`, `ownSessionConfig`, `ownExcludes` (3.2).
- Produces: `func (a Applied) Excluded() []string`: every folder that the copy excludes in this checkout, as `Effective` resolved them (absolute), also one that the machine's own list holds; nil when it excludes none. `func JoinFolders(own, folders []string) []string`: the one list of every process: the machine's own entries in their order, then the folders, sorted, each once. The file `repositories-folders.json` beside the copies, mode 0600, holds one entry for each login, checkout and project: the folders that are excluded there, and those that were (retired, each with the time). `func (s Store) Folders(id Identity) ([]string, error)`: every folder of this login, active and retired, sorted, each once; nil without the file and for a file of another login; an error that `errors.Is` finds as `ErrFoldersUnknown` for a file that is there and can not be read or is damaged. `func (s Store) KeepFolders(ctx context.Context, id Identity, root, slug string, folders []string, current func() (Identity, bool)) error`: sets the folders of one checkout and project under the lock; a folder that the entry held and the list lacks is retired, not removed, and one that comes back is active again; it writes nothing when nothing changes, drops the entries of another login, never writes over a file it could not read, and returns `ErrNotLinked` when `current` differs from `id`. `type RetiredFolder struct { Root, Slug, Folder string; Since time.Time }`, `func (s Store) Retired(id Identity) ([]RetiredFolder, error)` and `func (s Store) FreeFolders(ctx context.Context, id Identity, shown []RetiredFolder, current func() (Identity, bool)) error`, which removes exactly the retired folders it is given (one that became active again, or was retired again since it was shown, stays): nothing calls these two before 4.2. `func (c Copy) Told(id Identity) bool`: the server has said something about this copy for this login. `func (s Store) Allowed(id Identity, root, slug, authority string) (bool, error)`: `Decided`, with an error for a decision that can not be read. `Logout` removes the file.

- [ ] **Step 1: Write the failing tests** — In `reposettings`: `TestFoldersOfEveryCheckout` (two checkouts, one folder in both lists: sorted, once). `TestKeepFoldersWritesOnlyAChange` (the file's modification time stays for the same list). `TestFoldersOfAnotherLoginCountForNothing`, `TestAnotherLoginKeepsAndFreesNothing`. `TestACheckoutThatIsGoneKeepsItsFolders`. `TestEachProjectOfACheckoutHasItsOwnFolders`. `TestAFolderThatLeavesTheAnswerIsRetiredUntilItIsFreed` (it still is in `Folders` and in `Retired`; it comes back and is retired no more; `FreeFolders` removes it and only it). `TestAFileOfFoldersThatCannotBeReadIsAnError`, `TestADamagedFileOfFoldersIsAnError` (nothing writes over either). `TestKeepFoldersRefusesAnotherLogin`. `TestLogoutRemovesTheFolders`. `TestExcludedIsWhatTheCopyExcludes` (a copy with two entries, one of which the machine's list already holds: `Excluded` has both; a copy that is not allowed in this checkout: none). In `cli`: `TestAFolderExcludedInOneRepositoryIsExcludedInAHookOfAnother`: the copy of repository B adds `secrets`, a hook ran in B, then a hook in A has `<B>/secrets` in `sessionConfig().ExcludePaths`, and `exclusion.RulesHash` of that list is the same in both hooks. `TestASessionThatLeftAFolderCluedCloudExcludesStaysExcluded`: a session of Claude Code whose transcript shows it in `<B>/secrets`, with its present event in A, sends nothing of itself to the stub server. `TestTheFoldersHoldWhenTheRepositoryCannotBeTold` (git does not answer, and the step is abandoned: the listeners' configuration is the machine's own with the folders). `TestAnAnswerWithoutTheFolderKeepsItUntilItIsFreed` (after B's copy lost the entry, or was cleared, and a hook ran in B, a hook in A still holds it; after `FreeFolders` it does not). `TestACheckoutThatIsNotAllowedRetiresItsFolders`. `TestAnotherProjectOfACheckoutFreesNoFolder` (a checkout without an origin with a hook in a subfolder; a nested `mind-palace.config.yaml` with another `remote.project`). `TestAFolderOfBothListsOutlivesTheMachinesEntry`. `TestOnlyTheServersWordTellsTheFoldersOfACopy` (a copy that could not be read, and one that an older process holds, retire nothing). `TestFoldersThatCannotBeReadAreToldOnce` (one line in hook.log for a process, with the file's base name and no path). `TestLocalModeReadsNoFolders`. `TestACloudExcludedFolderIsStillAskedFor`: a session start in `<B>/secrets` still sends the request for B's settings (only the machine's own list stops a request).
- [ ] **Step 2: See them fail** — `cd mind-palace && go test ./session/reposettings/ ./cli/ -run 'Folders|Excluded|CheckoutThatIsGone|StaysExcluded|IsFreed|Retire|StillAskedFor'`
- [ ] **Step 3: Implement** — `repoFor` keeps `r.applied.Excluded()` for its checkout and project with `KeepFolders`, but only for a copy about which the server has said something for this login (`Told`) and that is not older than the one on disk (the fetch number, compared under the lock): a copy that could not be read, and one that an older process holds, retire nothing. A cleared copy and a checkout that is no longer allowed keep an empty list, which retires what the entry held. `KeepFolders` reads first and takes the lock only for a change; a lock that is not free in time is a line in hook.log and leaves the file. The configuration of every process of a linked machine is `JoinFolders` of the machine's own entries with the folders of `Folders(id)` and of this checkout: in `repoFor`'s result, in the hook's own configuration before the step and after an abandoned one, and in the configuration that `sessionConfig` falls back to when no repository was told (a problem, a command outside a repository). When `Folders` returns `ErrFoldersUnknown` the process goes on with the machine's own list and its own checkout's folders, writes one line to hook.log that names the file by its base name, and keeps the error in `a.sess.foldersErr` for 3.5. `Applied.Changes` and the notice keep the repository's own view. `ownExcludes`, the rule by which nothing is asked for a folder, keeps reading the machine's own list only. Local mode and a machine that is not linked read, write and log nothing of this.
- [ ] **Step 4: Describe it** — PROTOCOL.md, where the client's copies are described: the file, what an entry is keyed by and holds (folders of this machine, no text of an answer), retired folders and that no command or notice frees one in this release, what a file that can not be read means, when the file is written and that every process joins it.
- [ ] **Step 5: See them pass** — `cd mind-palace && go test -race ./session/reposettings/ ./cli/ ./plugin/`
- [ ] **Step 6: Commit** — `git add mind-palace PROTOCOL.md && git commit -s -m 'A folder that Clued Cloud excludes in a repository is excluded in every process of the machine (0071)'`

**Validation:** `cd mind-palace && go test -race ./...`

### 3.5: Data goes out only under the settings of its own repository

**Files:**
- Modify: `mind-palace/session/ingest/ingest.go`
- Modify: `mind-palace/session/ingest/replay.go`
- Modify: `mind-palace/session/catchup/codex.go`
- Modify: `mind-palace/cli/hook_relay.go`
- Modify: `mind-palace/cli/hook_repo.go`
- Modify: `mind-palace/cli/hook_listeners.go`
- Modify: `mind-palace/cli/session.go`
- Modify: `PROTOCOL.md`
- Test: `mind-palace/session/ingest/replay_test.go`
- Test: `mind-palace/session/catchup/codex_test.go`
- Test: `mind-palace/cli/hook_repo_test.go`

**Depends on:** 3.4

**Why:** A hook sends more than its own event: it replays every event that waits in the write-ahead log and sends what is new in Codex's other rollout files. Redaction, its patterns and metadata-only capture are applied by the store that the hook built from the configuration of its own repository, and the log holds the event as it came. So data of repository B that a hook in A sends would miss B's `redactAtCapture`, `redactPatterns` and `captureContent`, and would get A's values once a value that loosens applies (phase 4). And a call that can not tell its repository at all (git did not answer, the step was abandoned, the repository's configuration does not load) would send its own event under the machine's configuration alone. Both are closed the same way: data goes out under the settings of its own repository, or it waits.

**Interfaces:**
- Consumes: `repoFor`, `ownSessionConfig`, the outcome of the step (3.2); `Folders` (3.4); `capturing`, `openSessionStore`; `ingest.Service.AppendWAL`.
- Produces: `ingest.Service.StoreFor func(ctx context.Context, cwd string) (session.Store, error)` (nil means `Store`): `FlushWAL` stores a waiting event, and what it writes of that event's session, through the store of the event's folder; an event that names no folder goes by the folder of its session's record, and by `""` when there is none; an event for which `StoreFor` returns an error is kept as it is, and the replay goes on with the next. `catchup.Codex.StoreFor` of the same type, for a rollout file's lines and what is written of its session, by the folder the file names; a file for which it returns an error is left for the next run. `var errRepoUntold` and `func (a *App) storeFor(ctx context.Context, cwd string) (session.Store, error)` in `cli`: the hook's own store for a folder inside the top folder of the event's repository; for another folder the capturing store over the configuration that `repoFor` gives it, built once for a repository in a process, over the one store that is open; the machine's own configuration with the folders of 3.4 for `""`; `errRepoUntold` for a repository that can not be told and once the time for asking git is used up. `a.sess.untold bool`: the step could not tell the repository of this call's event on a linked machine.

- [ ] **Step 1: Write the failing tests** — In `ingest`: `TestAReplayedEventGoesThroughTheStoreOfItsFolder` (with a recorder as `StoreFor`: an event of `/b` and its session's record reach the store of `/b`, an event without a folder goes by its session's record, and without `StoreFor` everything reaches `Store`). `TestAnEventWhoseStoreIsNotToldIsKept` (it stays in the log as it was, the events after it are stored, and the next flush that can tell stores it). In `catchup`: `TestARolloutFileGoesThroughTheStoreOfItsFolder`, `TestARolloutFileWhoseStoreIsNotToldWaits`. In `cli`: `TestAWaitingEventOfAnotherRepositoryKeepsItsSettings`: B's copy sets `captureContent` to false and a pattern; an event of B that holds the pattern and a prompt waits in the log; a hook in A, which has no copy, flushes it: the stub server gets B's event masked and without content, and A's own event as it is. `TestAWaitingEventOfAnExcludedSessionIsNotSent`: one waiting event of a session names a folder that B's copy excludes, another of the same session names A: nothing of the session is stored. `TestACallThatCannotTellItsRepositoryHoldsItsCaptureBack`: on a linked machine with a `git` that does not answer, the background run sends nothing to the stub server, the event is in the write-ahead log, hook.log has one line, and the next call, with git answering, sends the event under its repository's settings and the transcript's lines after it. `TestTheSynchronousListenersStillRun` (the same call: the write guard answers, with the machine's own configuration and the folders). `TestLocalModeHoldsNothingBack` (no server and a `git` that does not answer: the capture is as before). `TestTheStoreOfARepositoryIsBuiltOnce`. `TestFoldersThatAreNotKnownHoldTheCaptureBack` (a damaged `repositories-folders.json`: the event is in the write-ahead log, the stub server saw no session data, the guards ran, and a later call with a readable file sends what waited).
- [ ] **Step 2: See them fail** — `cd mind-palace && go test ./session/ingest/ ./session/catchup/ ./cli/ -run 'StoreOfItsFolder|NotTold|KeepsItsSettings|ExcludedSessionIsNotSent|HoldsItsCaptureBack|SynchronousListenersStillRun|HoldsNothingBack|BuiltOnce'`
- [ ] **Step 3: Implement the stores** — The replay and the catch-up ask `StoreFor` for each event and each file. In a call git gets 500 ms for one folder and one second in all for the folders of other repositories; past that `storeFor` returns `errRepoUntold` and the data waits. A folder that is gone, or that is in no repository, is told: it has no copy, and the machine's own configuration with the folders applies.
- [ ] **Step 4: Hold the capture back** — When the step could not tell the repository of the call's event on a linked machine (`a.sess.untold`), the listeners that send or store what the session holds treat the call as one in which the server is away: the capture appends the event to the write-ahead log and sends nothing else (no catch-up of the transcript or of Codex's files, no replay, no trace), and the code sync and the start of a memory run are left out. The synchronous listeners (the guards, the status review, the prime report) run as before with the machine's own configuration and the folders. One line in hook.log says that the capture waits and why, without content. The next call that can tell its repository sends what waited. Nothing of this applies in local mode. The same holds for a call in which the excluded folders of other repositories are not known (`a.sess.foldersErr`, 3.4): a session of that call may have been in one of them, so its capture waits until the file is repaired or removed, and the replay and Codex's other rollout files wait whole. While the list is not whole, nothing moves the state that the capture keeps of excluded sessions.
- [ ] **Step 5: Describe it** — PROTOCOL.md section 2.6 and the section on the write-ahead log: whose settings a replayed event and a rollout file get, and what a call does that can not tell its repository. The sentence of 3.2 that a problem leaves the machine's own configuration now names the synchronous listeners.
- [ ] **Step 6: See them pass** — `cd mind-palace && go test -race ./session/ingest/ ./session/catchup/ ./cli/ ./plugin/`
- [ ] **Step 7: Commit** — `git add mind-palace PROTOCOL.md && git commit -s -m 'Data goes out under the settings of its own repository, or waits until they can be told (0071)'`

**Validation:** `cd mind-palace && go test -race ./...`

**As built:** The rule covers more than the replay and Codex's files, since a hook also sends the lines and files of a session that may have been in another repository. A transcript line goes by the folder it was written in (`value.LineFolder`: its `cwd`, or the `relocatedCwd` of a `relocated` line; `tail.Router`), the first lines by the first line that names a folder. A file of a session goes by the line that refers to it and waits for that line (`session/tail/blobfolder.go`): ten minutes at most for the result of a call, 30 seconds for a file that no line names. A waiting event keeps the folder of its call in its line of `events.wal` (`clued_folder`, never stored with the event). Data whose folder can never be told goes out under the strictest of what the machine's copies ask (`reposettings.Store.Strictest`). A session that left its repository once counts as moved (`moved` in the catch-up's state), also when the move could not be told. Before a hook sends something of another repository without an answered copy it asks the server once, 1.8 s at most (`askForRepo`); the hook's own repository is asked again while its copy has no answer. A request ends in one of four outcomes (`askNothing`, `askLater`, `askedNotKept`, `asked`), and `waitsFor` alone decides from it whether data waits: it waits when the server could not be asked now or its own word could not be kept, and it goes out under the machine's own configuration when the server gave no answer in time. Data also waits when git does not answer or fails beside a `.git`, when the decisions about checkouts or a damaged copy without an answer can not be read, and when it can not be told whether the machine excludes the folder. With a git that fails, a checkout is known only when the repository's own configuration names the project and a decision for it is recorded at that folder. A login that changes during a call ends the call (`App.nothingMore`): no waiting event, line, file, trace or code sync goes out after it. Local mode, a machine that is not linked and a folder with no `.git` from it up are untouched. The task was reviewed in two parts, with one fix round of nine items. Left for the phase's review: a machine whose hooks can not run git stops capturing with a word only in hook.log; a file written just before a session's last hook is sent only when the session is resumed; and a failure of the question for the origin other than a timeout still counts as no origin.

**The review of the whole phase, as built:** One review of phase 3 as a release of its own, against the released version on a server without the route, found that a linked machine whose hooks can not run git, or whose config folder can not be written, stopped capturing or lost events, with nothing set anywhere. The owner decided the rule (the design's edge cases on a call that can never tell its repository, and on memory that has text), and one fix wave built it with the rest of the review's list. What changed against the sections above: only git's own word that there is no such remote is "no origin" (`gitinfo.LookupOrigin`, `LookupRoot`; every other failure waits or lasts); a reason that no later call ends is a `reposettings.Lasting` (`lasting.go`: git not found or not allowed to run, git's own exit code, and for a file of the store no permission, a read-only file system, a name that is no folder or too long), and its data goes out under `Store.Strictest`, which now also has `codeSync`, `codeSyncExclude` and the smallest `codeSyncMaxFileBytes` of all copies; an answer that `Commit` can not write is used by the call that fetched it (`Store.Unkept`, in the memory of one process); an event with no place to wait goes out under the strictest settings; a file that can not be read is named with what ends the wait (`reposettings.Unreadable`); a lasting problem is one line of `hook.log` for a session (`hookLog.writeOnce`), and no line holds a path of the config folder; after a request without an answer nobody asks for that repository for a minute (`RetryAfter`, `Store.FailedLately`, a record beside a copy that can not be read); at a session's end the files that waited for a line go out (`catchup.Paths.Last`, `tail.Folders.Last`); the look for the line of a file goes on where the last one ended (`session/tail/names.go`: offsets and a hash in the session's state, never text; with a transcript of 1.5 GB a run with one new file takes 10 to 23 ms where it took over 500 ms); a text goes by the folders of its project in every run, by one look at each (`cli/session_texts.go`); a memory record or a digest that has text is not replaced by one without (`session/memory/keep.go`, `session/digest`), and `memory edit` does not forget a record for having none; a hook's memory run that refuses writes one line to `hook.log`, and nothing makes the note up in this phase; a login that had no answer of its own learns nothing from another login's copy (`Copy.OthersFetch`), a folder that is no valid text comes back as it is, and `Change.Brings` names what a loosening `captureContent` starts. A repository's own `mind-palace.config.yaml` that does not load still makes the data wait. The rules of this phase stay in `cli/` for this release (`hook_repo.go`, `session_repo.go`, `session_strictest.go`, `session_texts.go`) and move in task 4.0. The review of the wave found every point addressed but in one state, a `repositories` folder that this user can not list: against v1.2.121 the capture stopped there, and the line named a copy's file that nobody had seen. It was fixed before the merge as one finding (`Store.There`, and an `Unreadable` for the folder): the data waits, as for a copy that can not be read, and `hook.log`, a refusing command and `session repo-settings` name the folder and the two files beside it (`repositories.lock`, `repositories.seq`) with a remedy that is true for them. The review of that fix found that `Strictest` then left out a copy whose first read failed and whose second did not; a second round put the waiting back. Whether data in this state should go out under what is known instead is left to the owner.

## Phase 4: What the user and the agent see (clued)

### 4.0: The rules for a repository's settings move out of `cli/`

**Files:**
- Create: `mind-palace/session/repocall/` (one file for each responsibility: the repository of a folder, what a call may send and when it waits, a command's settling, the stores by folder, the rule for commands that make a text)
- Modify: `mind-palace/cli/hook_repo.go`
- Modify: `mind-palace/cli/session_repo.go`
- Modify: `mind-palace/cli/session_strictest.go`
- Modify: `mind-palace/cli/session_texts.go`
- Modify: `mind-palace/README.md`
- Modify: `docs/agents/working-on-clued.md`
- Test: `mind-palace/session/repocall/` (new), `mind-palace/cli/` (as it is)

**Depends on:** 3.5

**Interfaces:**
- Consumes: `reposettings.Store`, `Effective`, `Strictest`, `Lasts`, `Unreadable` (2.1, 3.1, 3.5); `gitinfo.LookupOrigin`, `gitinfo.LookupRoot`; `clientcfg.ResolveProject`.
- Produces: a package that `cli/` and `sessionmcp` call and that imports neither of them nor cobra. It holds: the repository of a folder (project, top folder, where the slug comes from); the state of a call for a folder (the configuration that applies, or why the data waits, or the strictest settings for a reason that lasts); what a command does before it stores or sends; the store for the data of a folder and the one that takes the strictest settings at each write; the rule for commands that make a text from sessions. The names are this task's to choose and are listed in its report. What 4.2 and 4.4 add to these rules goes into this package.

- [ ] **Step 1: Pin the behaviour** — Before the first move, run `cd mind-palace && go test -race -count=1 ./cli/ ./session/... ./plugin/` and keep the output. Build the binary and record, against a local stub server with a temporary config folder, the requests and the `hook.log` lines of a session in each of these states: no settings anywhere, a copy that masks, git missing, a config folder that can not be written, local mode.
- [ ] **Step 2: Move the rules** — Function by function, each with its comment. `cli/` keeps the flags, the wiring (the config path, the clock, the sender, the log) and the output. No rule changes in this task: where one looks wrong, it stays and the report names it.
- [ ] **Step 3: Tests** — No assertion of a test in `cli/` changes; a test may move with the function it tests. Add tests in the package for the decisions that only a whole hook run covers today: what waits, what lasts, what a command refuses.
- [ ] **Step 4: See the same behaviour** — The commands of step 1 pass, and the recorded requests and lines are the same.
- [ ] **Step 5: The documents** — `docs/agents/working-on-clued.md` loses the sentence that names these rules as being in `cli/` for now, and the package is in the map of `mind-palace/README.md`. PROTOCOL.md does not change, since no entrypoint does.
- [ ] **Step 6: Commit** — `git add mind-palace docs && git commit -s -m 'The rules for a repository's settings live in session/repocall, and cli only translates (0071)'`

**Validation:** `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && GOOS=windows go vet ./... && go test -race ./...`

**As built:** One commit, and nothing that a user can see changed: PROTOCOL.md, `hooks/` and `go.mod` are untouched. The package has one file for each responsibility: `call.go` (the step before the listeners: what waits and what goes on), `place.go` (the repository of a folder), `renew.go` (asking the server, and what a call does with the outcome), `state.go` (the state of a repository for a call, and the strictest settings), `stores.go` (the store for the data of a folder, and the one that takes the strictest settings at each write), `settle.go` and `command.go` (what a command does before it stores or sends, and the configuration of a process that is no hook), `texts.go` (commands that make a text from sessions), `load.go`, `report.go` and `repocall.go`. A process holds one `repocall.Process`; `cli/` hands it the clock, the log, the sender, the environment and the configuration through `repocall.Host`, and keeps the flags, the wiring, the printing and the exit codes. The package imports neither `cli`, `server`, `sessionmcp` nor cobra, and a test guards that; it does import `agenthook`, for the event. Step 1 recorded 23 states, not five, each twice with the old binary to learn what differs between two runs of one binary; after the move the recordings match, apart from the order of requests within one step. 69 of the 77 test files of `cli/` are unchanged byte for byte, and the other eight follow the new names. Many names are exported only because tests of `cli/` call them (`Cfg`, `Repo`, `Untold`, `ConfigFor`, `AskFor`, `StateFor`, `RenewFor` and more); since the first commit of 4.2 each says who may set it, and only `NoRefresh` is the entrypoint's. `CallFolder` (which folder an event counts for) and `Process.SendByFolder` (that nothing goes by folder on a machine that is not linked) moved out of `cli/hook_relay.go` in that commit too.

### 4.1: The notice, the question, the guidance block and set-in notes

**Files:**
- Create: `mind-palace/session/reposettings/text.go`
- Test: `mind-palace/session/reposettings/text_test.go`

**Depends on:** 3.1

**Interfaces:**
- Consumes: `Change`, `Applied`, `Answer`, `Text`, `Lookup` (1.1, 3.1).
- Produces: `func Show(v any) string` (`on` and `off` for a boolean, the number, the name, `N entries` for a list). `func Notice(a Applied) string`, empty without a loosening change. `func Question(a Applied, project string) string`. `func GuidanceBlock(a Applied, changed bool) string`, empty without guidance. `func SetIn(text string) string`. `func SettingsLine(a Applied) string`, empty without a change. `func Author(a Answer) string` (the first line of the notes section).

- [ ] **Step 1: Write the failing tests** — `TestTheNoticeIsTheDesignsLine`: for `codeSync` on from the project `github.com/acme/shop` and `redactAtCapture` off from the workspace `Acme`, the text is exactly the line in the design's section on the session-start message, ending with `CLUED_CODE_SYNC and CLUED_REDACT_AT_CAPTURE override it.` `TestTheNoticeNamesHeldAndAppliedValues`. `TestTheGuidanceBlockIsTheDesignsText` for a workspace with a project, as golden text. `TestGuidanceOfAPersonalProjectNamesTheUsersOwnAccount`. `TestGuidanceSaysWhenItChanged`: with `changed` the first line ends with `It changed since the last session here.` `TestTheQuestionNamesProjectWorkspaceAndBothCommands` (`session repo-settings --allow` and `--deny`). `TestTheSettingsLine`: `cloud settings: peerGuard off (project); redactAtCapture on (policy)`. `TestSetInKeepsATextFromPosingAsAHeading`: a text with the line `=== MEMORY ===`, a line that starts with `Guidance for this repository from clued cloud`, Windows line ends and a tab comes back with every line starting with two spaces, a bar and a space, and with no carriage return.
- [ ] **Step 2: See them fail** — `cd mind-palace && go test ./session/reposettings/ -run 'Notice|Guidance|Question|SettingsLine|SetIn'`
- [ ] **Step 3: Implement `text.go`** — The wording is the design's, word for word. A project's name is shown as its origin (`github.com/acme/shop`), a personal project's first line says `written in your own account`. Dates are `2006-01-02` in UTC.
- [ ] **Step 4: See them pass** — `cd mind-palace && go test -race ./session/reposettings/`
- [ ] **Step 5: Commit** — `git add mind-palace/session/reposettings && git commit -s -m 'The notice of a loosened setting, the question for a checkout, the guidance block and set-in notes (0071)'`

**Validation:** `cd mind-palace && go test -race ./session/reposettings/`

**As built:** The steps above hold, with `clean.go` beside `text.go`. Every string of an answer is data in these texts: `CleanText` and `CleanName` are the design's cleaning rule as two exported functions, and each text function cleans what it sets in, whatever server sent it. A workspace's and an author's name stand in double quotes, with every quotation mark in them turned into an apostrophe; a project is shown only when it is a slug (`projects.ValidSlug`), then whole, and else as `this project`. Each part of the guidance is set in with the mark of a note, which the design had shown raw: a guidance text could pose as the other part, as a section of the report or as the notice. The notice names what a loosening value starts besides itself (`Change.Brings`), and it and the settings line go by the key's name; a held value reads `codeSync on (project, held back)`. `Effective` fills `Applied.Notes` and `Applied.Guidance` with at most one text for each of the workspace and the project, cleaned, and cut at `MaxNotes` or `MaxGuidance` with a last line that says so; the stored answer and its revision stay as the server gave them. `GuidanceRevision` is of the scope and the text only, so that a changed label of the author alone is no changed guidance. `FreedNotice(retired, excludes) (text, free)` is the line for folders that Clued Cloud no longer excludes. It names a folder only when nothing excludes it any more (`Store.StillExcludes(ctx, id, own)`: the machine's own list and the folders of the copies that are not retired, by the rule that capture uses, and for a link also where it leads), returns one that is still excluded without naming it, names ten at most, and shows each with `strconv.Quote`. The listener of 4.2 hands `free` to `FreeFolders` after its reply was written, also when the text is empty, together with the event that told (`Told`): the entry of a freed folder stays in `repositories-folders.json` with that mark, so that the event that named the folder still finds it excluded, and goes with the next write after the hold of ten minutes. `StillExcludes` gets 150 ms of its own for all folders together, since a file system that hangs costs up to 500 ms for each folder. `Question` is never empty: its caller asks only for a checkout that is undecided.

### 4.2: The listener

**Files:**
- Create: `mind-palace/cli/hook_cloud.go`
- Modify: `mind-palace/cli/hook_listeners.go`
- Modify: `PROTOCOL.md`
- Modify: `docs/session-capture.md`
- Test: `mind-palace/cli/hook_cloud_test.go`
- Test: `mind-palace/cli/hook_run_test.go`

**Depends on:** 3.2, 4.1

**Interfaces:**
- Consumes: `a.sess.repo` (3.2); `Notice`, `Question`, `GuidanceBlock` (4.1); `Store.Announce` (2.1); `adapters.Default()` for an agent's capabilities.
- Produces: `const cloudSettingsTimeout = 500 * time.Millisecond`. The listener `cloud-settings`: synchronous, priority 15, `SkipNoCapture`, kinds `session.start` and `prompt.submitted`, handled by `func (a *App) listenCloudSettings(ctx context.Context, ev *agenthook.Event) (agenthook.Response, error)`.

- [ ] **Step 1: Write the failing tests** — `TestASessionStartGivesNoticeQuestionAndGuidance`, golden for Claude Code: the context holds the notice and then the guidance block, before the prime report; the message to the user holds the notice. `TestTheNoticeStaysWithPrimeOffAnotherTemplateAndCloudContextOff`. `TestCloudContextOffRemovesTheGuidance`. `TestTheUserIsToldOnlyWhenTheSetChanged`: a second session start with the same values has the notice in the context and no message. `TestAnAnnouncedValueAppliesFromTheNextCall`: the configuration of the session start keeps the machine's value, that of the next `tool.pre` has the cloud's. `TestCodexGetsTheMessageWithItsFirstPrompt`: the reply to Codex's session start has the notice in the context, no message, and records nothing; the reply to the first `prompt.submitted` carries the message and records the marks; the second prompt adds nothing. `TestTheQuestionForAnAliasIsAskedOnceASessionOnCodex`. `TestGuidanceSharesTheBudgetWithThePrimeReport`: with a budget of 2,000 characters the block is whole and the report has what is left. `TestTheGuidanceSaysWhenItChangedAndIsThenRecorded`. `TestAMemoryEnginesRunGetsNothing`. `TestHooksJSONIsGenerated` passes as it is: the registrations do not change.
- [ ] **Step 2: See them fail** — `cd mind-palace && go test ./cli/ -run 'NoticeQuestionAndGuidance|NoticeStays|CloudContextOff|ToldOnlyWhen|AppliesFromTheNextCall|FirstPrompt|AskedOnceASession|SharesTheBudget|SaysWhenItChanged|GetsNothing'`
- [ ] **Step 3: Implement the listener** — At `session.start`: the context is the notice (when a change loosens) and the guidance block (when `CloudContextEnabled()`); `GuidanceShown` is recorded whenever the block is added. When the agent honours a message at a session start, the message is the notice if `Unannounced()` is not empty, and the question if the checkout needs a yes and has neither yes nor no; giving the notice as a message records its marks with `Announce` and the event's session id. At `prompt.submitted` the listener answers only for an agent that honours no message at a session start: the notice as message and context when `Unannounced()` is not empty, recorded the same way; the question when `AskedSession` is not this session, recorded too. Add the listener to `hookRegistry` and its time limit to the constants.
- [ ] **Step 4: Describe it and see everything pass** — PROTOCOL.md section 2.6 gets the listener with its events, its priority and what it answers; `docs/session-capture.md` gets the notice, when it is shown for each agent, and which variables override a loosened key. — `cd mind-palace && go test -race ./cli/ ./plugin/ ./agenthook/...`
- [ ] **Step 5: Commit** — `git add mind-palace PROTOCOL.md docs/session-capture.md && git commit -s -m 'A session start tells of loosened settings, asks about an aliased checkout and adds the guidance of Clued Cloud (0071)'`

**Validation:** `cd mind-palace && go test -race ./cli/ ./plugin/`

**As built:** What the listener tells is a rule, so it is in `session/repocall/tell.go`: `Process.Tell` decides what an event tells whom, `Process.Keep` writes what was told, and `cli/hook_cloud.go` turns the `Telling` into the reply. Four things differ from the steps above. (1) The order: nothing that says the user was told is written before the reply was written. The listener hands its writes to the dispatcher in `Response.AfterReply`, and the dispatcher, which prints the reply, runs them after it, within what is left of the listener's 0.5 s; a reply that could not be written, a cancelled run or no time left record nothing, and the notice comes again. (2) What an event tells applies from the next call on, also to the event's own background run. Each mark and each freed folder's entry holds the telling (`reposettings.Told`: a hash of the event, and the time), `Use` carries the call (`reposettings.Call`: when it began, and whose background run it is) in place of the session and `SessionStart` that 3.1 shows, and a call goes without what was told when it began before the telling or is the background run of that event, for ten minutes at most (`HoldFor`). The task review found by whole hook runs that, without this, Codex's first prompt was stored under the value that its own reply announced, a waiting event of a second clone went out by the value in the start that announced it, and a freed folder's older lines left with the event that named it. (3) The line for folders that are captured again (`FreedNotice`) is part of what the listener tells, after the notice and before the guidance: a folder that something still excludes is freed without a word, a named one with the reply that names it, which for Codex is that of its first prompt; `StillExcludes` has 150 ms for all folders together. (4) The question is asked only where the answer sets something (a setting, a note or a guidance), and not while the file of the decisions can not be read; for Codex `asked_session` is also set by a prompt that named folders. Where the step before the listeners left no state for the repository, or went on under the strictest settings, the listener adds, says and records nothing. The listener never returns an error, since the dispatcher would drop the message; a problem is a line in `hook.log`. `hooks/hooks.json` did change, against step 1: the listener's 0.5 s make the synchronous time of a session start 9.5 s and of a prompt 5.5 s (entry timeouts of 30 s and 24 s), inside Codex's 10 s. Open, and on the list for the review of the phase: `session backfill`, which `hooks/session-start` also starts, does not know the event and is held only when it began before the record; a command that already ran for more than ten minutes when the user is told is not held; two Codex sessions side by side are asked again at each prompt; an agent that ends the hook between the record and the end of the process can discard a reply it already has.

### 4.3: Notes and the settings line in the prime report

**Files:**
- Create: `mind-palace/collect/ctxtmpl/builtin/prime/107-cloud-notes.tmpl`
- Modify: `mind-palace/collect/ctxdata/ctxdata.go`
- Modify: `mind-palace/collect/prime/prime.go`
- Modify: `mind-palace/collect/ctxtmpl/builtin/prime/020-clued.tmpl`
- Modify: `mind-palace/collect/ctxtmpl/builtin/prime/main.tmpl`
- Modify: `mind-palace/cli/context.go`
- Modify: `mind-palace/session/sessionmcp/sessionmcp.go`
- Modify: `docs/context-templates.md`
- Test: `mind-palace/cli/hook_prime_golden_test.go`
- Test: `mind-palace/collect/prime/prime_test.go`

**Depends on:** 3.2, 4.1

**Interfaces:**
- Consumes: `Applied`, `SetIn`, `SettingsLine`, `Author` (3.1, 4.1); the way the `Links` source was added (`ctxdata.Links`, `prime.Collector.Links`, `105-links.tmpl`).
- Produces: `type ctxdata.CloudNote struct { From, Name, Text string }`. `type ctxdata.CloudChange struct { Key, Value, From, Own string }`. `type ctxdata.Cloud struct { Meta; Notes []CloudNote; Changed []CloudChange; Author, Workspace, Line string; FetchedAt time.Time; Unreached bool }` with `Info() *Meta`. `prime.Collector.Cloud func() *ctxdata.Cloud` (nil leaves the section out). `sessionmcp.Tools.Cloud func(root string) *ctxdata.Cloud`.

- [ ] **Step 1: Write the failing tests** — `TestThePrimeReportHoldsTheCloudNotes`, golden: the section `CLOUD NOTES` stands before `MEMORY`, its first line is `written in clued cloud by members of workspace Acme`, the workspace's note comes before the project's, each under its name and every line set in. `TestANoteWithAForgedHeadingStaysInsideItsSection`: the report has exactly one line `=== MEMORY ===`. `TestCloudContextOffRemovesTheSection`. `TestNoNotesNoSection`. `TestTheSectionIsCutWhenTheBudgetIsShort`. `TestTheCluedSectionNamesTheSettingsTheCloudChanged`: the line `cloud settings: peerGuard off (project)`, and `as of <time>, server not reached` after it when the last fetch failed. `TestTheCloudSourceInEachState` for a custom template that prints `.Cloud.State`.
- [ ] **Step 2: See them fail** — `cd mind-palace && go test ./cli/ ./collect/... -run 'CloudNotes|ForgedHeading|RemovesTheSection|NoNotesNoSection|SectionIsCut|SettingsTheCloudChanged|CloudSourceInEachState'`
- [ ] **Step 3: Implement the source and the section** — Add `Cloud` as the `Links` source was added. `primeCollector` fills it from `a.sess.repo` in a hook and from `repoFor(root)` elsewhere; the session tools get it through `Tools.Cloud`. `Notes` is empty when `CloudContextEnabled()` is false or the copy is `expired`; `Changed` holds each change with its values as `Show` gives them, and `Line` is `SettingsLine`. Name the new section in `main.tmpl`'s description and in `docs/context-templates.md`, which also gets the `.Cloud` source with its fields.
- [ ] **Step 4: See them pass** — `cd mind-palace && go test -race ./cli/ ./collect/... ./session/sessionmcp/`
- [ ] **Step 5: Commit** — `git add mind-palace docs/context-templates.md && git commit -s -m 'The prime report holds the notes of Clued Cloud and names the settings it changed (0071)'`

**Validation:** `cd mind-palace && go test -race ./cli/ ./collect/...`

**As built:** The section is `CLOUD NOTES` (`107-cloud-notes.tmpl`), the line `cloud settings:` stands in the `CLUED` section, and the source is `.Cloud` (`ctxdata.Cloud` with `CloudNote` and `CloudChange`; a change that waits for its notice has `Held` and is shown as `held back`). What a report says of a repository is a rule, so it is in `session/repocall/shown.go` (`Process.Shown` in a hook, `Process.ShownFor(ctx, dir)` outside one), and `collect/ctxsource/cloud.go` only carries it. Beyond the steps above the report has a line about the capture, since phase 3 made data wait: `capture: waiting, <reason>`, `capture: under the strictest settings this machine has, <reason>`, and since the wave of the phase `capture: under the machine's own settings, <reason>`, each with the reason that `hook.log` gives. Outside a hook the line says only what is true whatever the server answers: `waiting` where a hook waits in any case (`repositories-folders.json` cannot be read; git is missing and the strictest settings cannot be read; the repository's configuration does not load), and otherwise that it depends on the server's answer or on the next hook. Where nothing is captured (a folder that the call's configuration excludes, `CLUED_NO_CAPTURE=1`) there is no such line. Every line of a note is set in, so a note that holds a forged heading, a control character or the text of clued's own notice reaches no heading of the report. The stored report (`ContextCollected`) keeps the notes, masked like everything else. A memory run that a hook refused is not made up and not named in the report.

### 4.4: `session repo-settings`, logout and the guides

**Files:**
- Modify: `mind-palace/cli/session_repo.go`
- Modify: `mind-palace/cli/session.go`
- Modify: `mind-palace/cli/session_login.go`
- Modify: `PROTOCOL.md`
- Modify: `docs/session-capture.md`
- Modify: `docs/server.md`
- Modify: `docs/other-agents.md`
- Test: `mind-palace/cli/session_repo_test.go`
- Test: `mind-palace/cli/session_login_test.go`

**Depends on:** 3.3, 4.1

**Interfaces:**
- Consumes: `repoFor`, `renewRepo`, `repoStore` (3.2); `Store.Decide`, `Store.Announce`, `Store.Logout` (2.1, 2.2); `Applied` (3.1).
- Produces: `func (a *App) sessionRepoSettingsCmd() *cobra.Command`: `session repo-settings [--cwd dir] [--refresh] [--allow | --deny] [--accept]`. Its result: `project`, `source` (`origin`, `config`, `directory`), `root`, `workspace`, `authority`, `allowed` (`origin`, `yes`, `no`, `undecided`), `state` (`local`, `none`, `other`, `undecided`, `fresh`, `expired`), `last_answered`, `settings` (a list of `key`, `value`, `from`, `own`, `applies`, `held`, `why`), `notes`, `guidance`, `cloud_context`.

- [ ] **Step 1: Write the failing tests** — `TestRepoSettingsChangesNothingWithoutAFlag`: every file under the config folder has the same bytes afterwards and the fake server saw no request. `TestRefreshRenewsAndPrints`. `TestAllowAndDenyFromASubfolderAndThroughASymlink`: the decision holds for a hook event anywhere in the checkout. `TestAllowIsRefusedWhereTheSlugIsFromTheOrigin` and `TestAllowWithDenyIsABadRequest`. `TestAcceptRecordsWhatItPrints`: the held `codeSync` is applied by the next `sessionConfig`. `TestAcceptIsRefusedInACheckoutWithoutAYes`. `TestLocalModeSaysSo`: state `local`, exit code 0. `TestLogoutRemovesTheCopiesAndTheDecisions`, also with `--keep-config`. `TestAFetchThatEndsAfterLogoutWritesNothing`: a server that answers after the logout ran.
- [ ] **Step 2: See them fail** — `cd mind-palace && go test ./cli/ -run 'RepoSettings|RefreshRenews|AllowAnd|AllowIs|AllowWith|AcceptRecords|AcceptIsRefused|LocalModeSaysSo|LogoutRemoves|AfterLogout'`
- [ ] **Step 3: Implement the command and the logout** — Without a flag the command reads and prints. `--refresh` is 3.3's and now prints the whole result. PROTOCOL.md section 11.1 and `docs/session-capture.md` lose the sentence that no version reads `cloudContext` yet, and say what the switch leaves: the settings, and the notice of a loosened one. `--allow` and `--deny` renew first when no copy names an authority, then call `Decide` with `Root(dir)`. `--accept` announces `Unannounced()` with an empty session. `session logout` calls `Store.Logout` after it revoked the token, with and without `--keep-config`.
- [ ] **Step 4: Write the guides** — PROTOCOL.md: the command in section 9 with its result and exit codes, and a new section 11.3 for the four files under the config folder. `docs/session-capture.md`: what a workspace and a project can set, the order (workspace, project, machine), that the three lists are joined and `excludePaths` still never stores a folder the user excluded, the 24 hours, the yes for a checkout. `docs/server.md`: the Clued Cloud part. `docs/other-agents.md`: an agent without hooks gets the settings and the notes, and a loosening value waits for `--accept`.
- [ ] **Step 5: See everything pass** — `cd mind-palace && test -z $(gofmt -l .) && go vet ./... && GOOS=windows go vet ./... && go test -race ./...`
- [ ] **Step 6: Commit** — `git add mind-palace PROTOCOL.md docs && git commit -s -m 'session repo-settings shows and decides what Clued Cloud sets for a repository, and logout removes it (0071)'`

**Validation:** `cd mind-palace && go test -race ./...`

**As built:** The rules are in `session/repocall/report.go` (`Process.Report(ctx, dir, Ask)`) and `session/reposettings/standing.go`; `cli/session_repo.go` keeps the flags, the printing and the exit codes (0 whatever the state, 2 for a flag that makes no sense here, 10 when something could not be recorded or printed). The result has, beside the fields above, `folders` (what Clued Cloud excludes here, and the folders of any checkout that it no longer excludes and that wait to be named) and `capture` with `capture_reason` (the report's line, from the same function). `Effective` fills each key's standing (`applies`, `why`) in its one loop, so what the command shows cannot differ from what applies. Without a flag the command writes nothing: until this task the look itself wrote `repositories-folders.json`. `--allow` and `--deny` ask the server first when no copy names an authority, and record nothing without one, for an excluded folder, or where the origin names the project. `--accept` prints first and records then, through the listener's own functions; what could not be printed is not recorded (exit 10), and a yes of `--allow --accept` stands. Other than the steps above say, `--accept` is not refused in a checkout without a yes: it names and frees the folders that Clued Cloud no longer excludes in every state of the checkout, as the listener does, accepts no value and no guidance there, and says why in `accepted.not_accepted` with a command that ends it. `session logout` removes every file of the store, with and without `--keep-config`: the copies, the failure records, the decisions, the folders file, `repositories.seq` and the temporary files of a write that was cut off; `repositories.lock` alone stays, since it is held during the removal. A fetch that ends after a logout writes nothing; with the same login the hook that made it goes by the answer for that call, as for any answer that could not be kept. PROTOCOL.md section 11.3 lists six kinds of files, not four. The first commit puts a rule of phase 3 right: a waiting event of a subfolder of a repository without an origin goes by the project of that folder, whichever hook sends it.

**The review of the phase and its wave:** Against a server without the route the released v1.2.122 and this phase send the same requests, write the same `hook.log` and print the same at a session start. Eight commits followed the review: the six changes below, one test made independent of a port that the system gives out again, and three sentences of the documents made exact after the second review. (1) What an event tells applies from the next turn of its session on: every hook call of the session and turn of the telling event goes without what it told, so that the text of Codex's first prompt is stored by the machine's own value also as a line of its rollout. Three cases are left and named in PROTOCOL.md and `docs/session-capture.md`: the agent ends the turn without another hook call, the next hook of the turn comes more than ten minutes later, or a hook of another Codex session sends the line first. (2) A load (`session import`, a backfill) counts what was stored; what the settings left out is in `content_left_out` and named on stderr. (3) An answer whose `workspace_id` is longer than `MaxWorkspaceID` (128 bytes) or is not printable ASCII without a space is no answer, and an entry of a folder list longer than `MaxPathBytes` (4,096) is unusable. (4) By the owner's decision of 2027-01-02, a repository that this machine never had an answer for, when the server gives none, still goes out under the machine's own settings, and says so: one line for a session in `hook.log`, and `capture: under the machine's own settings, <reason>` in the report and in `session repo-settings`. (5) By the owner's decision of the same day, `session repo-settings` prints the values, the notes, the guidance and the folders; the sentence of v1.2.122 that its output holds no text of the answer and no path of a folder is gone. What stays: neither it nor `hook.log` ever holds the token, and `hook.log` holds no text of the answer and no path. (6) The documents say that the files of the store are shared with v1.2.122 and what an older process does with them, that a session nobody watches counts as told, and that an agent that runs `--accept` has accepted for its user.

**Released:** as v1.2.123 (pull request #254, 2027-01-02). The release run failed once and passed when its failed job was run again. The test that failed, `TestPrimeWaitsForTheTokenExchange`, holds the token exchange for 1.6 s. Since phase 3 the step that asks for a repository's settings authenticates first, under its own 2 s, and an exchange that outlasts what the step has left is cancelled with it; the report then begins a second one and its lookups run out of time. On a loaded runner 0.4 s was not enough. The same can happen to a session in a fresh cloud container whose exchange is slow: story 0408-a0j lets an exchange outlive the caller that began it.

## Phase 5: Records and resolution (Clued Cloud)

### 5.1: Pin the module and add the records to both stores

**Files:**
- Create: `../clued-cloud/account/reposettings.go`
- Modify: `../clued-cloud/go.mod`
- Modify: `../clued-cloud/go.sum`
- Modify: `../clued-cloud/account/account.go`
- Modify: `../clued-cloud/account/memaccount/memaccount.go`
- Modify: `../clued-cloud/account/mongoaccount/mongoaccount.go`
- Modify: `../clued-cloud/account/accounttest/accounttest.go`
- Modify: `../clued-cloud/account/workspace.go`

**Depends on:** 3.1

**Interfaces:**
- Consumes: `reposettings` from clued's main (phase 1 merged at least; 6.3 pins again after phase 4).
- Produces: `const ScopeWorkspace, ScopeWorkspaceProject, ScopePersonalProject` (the texts `workspace`, `workspace_project`, `personal_project`). `type RepoSettings struct { ID, Scope, WorkspaceID, UserID, Slug string; Settings map[string]any; Notes, Guidance string; SettingsBy, NotesBy, GuidanceBy string; SettingsAt, NotesAt, GuidanceAt time.Time }`. `func RepoSettingsID(scope, owner, slug string) string` gives `w/<workspace>`, `w/<workspace>/<slug>` or `u/<user>/<slug>`. In `account.Store`: `PutRepoSettings(ctx context.Context, r RepoSettings) error`, `RepoSettings(ctx context.Context, id string) (RepoSettings, error)` (`ErrNotFound` when absent), `DeleteRepoSettingsOfWorkspace(ctx context.Context, workspaceID string) error`, `DeleteRepoSettingsOfUser(ctx context.Context, userID string) error`.

- [ ] **Step 1: Pin the module** — Take the newest commit of clued's main, which holds phase 1 at least, as the earlier pins were made. — `cd ../clued-cloud && go get github.com/robbiebyrd/clued/mind-palace@main && go mod tidy && go build ./...`
- [ ] **Step 2: Write the failing store cases** — In `accounttest.Run`: a record comes back as it was put, with a boolean, a whole number (as `int64`) and a list in its order; an absent id is `ErrNotFound`; putting again replaces; deleting by workspace removes the workspace's record and its projects' and leaves another workspace's and a user's; deleting by user removes only that user's.
- [ ] **Step 3: See them fail** — `cd ../clued-cloud && go test ./account/memaccount/`
- [ ] **Step 4: Implement the record in both stores** — The MongoDB collection is `repo_settings` with indexes on `workspace_id` and `user_id`, made where the store makes its others. `deleteWorkspace` calls `DeleteRepoSettingsOfWorkspace`, and deleting an account calls `DeleteRepoSettingsOfUser`.
- [ ] **Step 5: See them pass in both stores** — `cd ../clued-cloud && CLUED_CLOUD_TEST_MONGODB_URI=mongodb://127.0.0.1:27031 go test -race ./account/...`
- [ ] **Step 6: Commit** — `cd ../clued-cloud && git add -A && git commit -s -m 'The settings, notes and guidance of a workspace and a project as a record in both stores'`

**Validation:** `cd ../clued-cloud && go test -race ./account/...`

**As built:** The account export holds the records of the account's own projects (`repository_settings` in `account.json`), so that it stays everything the cloud holds for an account. A record also keeps the author's name with its guidance (`GuidanceByName`, see 5.3). `PutRepoSettings` replaces a whole record and is for tests and imports; changes by people go through `PutRepoSettingsPart`. A store also clears the stored name of an author whose account is deleted.

### 5.2: Rights, validation, masking, audit and mail

**Files:**
- Modify: `../clued-cloud/account/reposettings.go`
- Modify: `../clued-cloud/account/audit.go`
- Test: `../clued-cloud/account/reposettings_test.go`

**Depends on:** 5.1

**Interfaces:**
- Consumes: `reposettings.Plain`, `Check`, `CheckText` (1.1); `redact.New`; `requireWorkspaceRole`, `workspaceRole`, `auditWorkspace`, `audit`, `notify`, `memberIDs`.
- Produces: `type RepoScope struct { WorkspaceID, Slug string }`: an empty `WorkspaceID` is the actor's personal project, an empty `Slug` the workspace itself. `func (s *Service) RepoSettingsOf(ctx context.Context, viewerID string, sc RepoScope) (RepoSettings, error)`. `func (s *Service) SetRepoSettings(ctx context.Context, actorID string, sc RepoScope, values map[string]any) error`. `func (s *Service) SetRepoGuidance(ctx context.Context, actorID string, sc RepoScope, text string) error`. `func (s *Service) SetRepoNotes(ctx context.Context, actorID string, sc RepoScope, text string) error`. `var ErrBadRepoSettings` and `type RepoSettingsError struct { Field, Problem string }` that is it. Audit kinds `AuditRepoSettings`, `AuditRepoGuidance`, `AuditRepoNotes` (`ws_repo_settings_changed`, `ws_repo_guidance_changed`, `ws_repo_notes_changed`).

- [ ] **Step 1: Write the failing tests** — `TestWhoMayChangeWhat`, a table over owner, admin, member and outsider, over settings, guidance and notes, over the three scopes: owner and admin may change all three in a workspace and its projects; a member only a project's notes; an outsider gets `ErrNotWorkspaceMember`; a personal project only its user. `TestAScopeMustExist`: a slug that is not bound to the workspace, and a personal slug the user has no project for, are `ErrNotFound`. `TestBadInputIsRefusedAndNamed`: the key `serverUrl`, `codeSync` as a text, the pattern `(`, the pattern `a*`, 21 patterns, 51 paths, the `excludePaths` entries `/abs` and `**/x`, notes of 2,001 characters, guidance of 1,501; each error names the key or the field, and nothing is stored. `TestTextsAreMaskedBeforeTheyAreStored`: a GitHub token in the guidance is not in the stored text. `TestSettingsAndGuidanceAreAuditedAndMailed` and `TestNotesAreAuditedOnly`, counting the memory mail sender's messages; the audit detail holds the keys or the length, never a text. `TestAPersonalProjectMailsNobody`. `TestAnUnboundProjectKeepsItsRecord`.
- [ ] **Step 2: See them fail** — `cd ../clued-cloud && go test ./account/ -run 'WhoMayChange|ScopeMustExist|BadInput|Masked|AuditedAndMailed|AuditedOnly|MailsNobody|UnboundProject'`
- [ ] **Step 3: Implement the four methods** — `SetRepoSettings` replaces the scope's settings as a whole; a key with a nil value, and a joined key with an empty list, is not set. Each value goes through `reposettings.Plain` and `Check`. A text is trimmed, checked with `CheckText`, then masked with the built-in rules (`redact.New(nil)`) and stored. The mail for settings and guidance goes to every member, under the subject `Your clued cloud workspace's repository settings changed`; it names the workspace, the project if any, and the keys or `the guidance`, and says that a value that loosens reaches a machine at its next session start after a notice there.
- [ ] **Step 4: See them pass** — `cd ../clued-cloud && go test -race ./account/...`
- [ ] **Step 5: Commit** — `cd ../clued-cloud && git add -A && git commit -s -m 'Who may change the settings, notes and guidance of a workspace and a project, checked, masked, audited and mailed'`

**Validation:** `cd ../clued-cloud && go test -race ./account/...`

**As built:** Notes and guidance are cleaned before they are counted and masked (`account/agenttext.go`): line breaks become LF, and control characters, format characters, variation selectors and other default-ignorable code points are dropped, except a single U+200C or U+200D between two visible characters and a single U+FE0E or U+FE0F after one. `RepoSettingsError` is the error of a form: a page shows the field's name, a colon and the problem, and nothing logs it. After a write the service reads the scope's owner again and removes the records of an owner that is gone, and a deletion removes the records after the owner's own record, so no change leaves a record behind. The mail for changed guidance says that the agents of every member's client read the text, and holds none of it. A workspace policy's paths and patterns get the limits of `reposettings` at save.

### 5.3: The resolution

**Files:**
- Modify: `../clued-cloud/account/reposettings.go`
- Test: `../clued-cloud/account/reposettings_test.go`

**Depends on:** 5.2

**Interfaces:**
- Consumes: `ProjectRoute`, `WorkspaceEntitlements`, `EffectiveClientConfig`, `actorName`; `reposettings.Answer`, `Plain`, `WithRevision` (1.1).
- Produces: `func (s *Service) ClientSettings(ctx context.Context, userID, slug string) (reposettings.Answer, error)`.

- [ ] **Step 1: Write the failing tests** — `TestTheWorkspaceWinsOverTheProjectKeyByKey`: both set `peerGuard`, only the project sets `primeTemplate`; the answer has the workspace's `peerGuard` from `workspace` and the project's `primeTemplate` from `project`. `TestJoinedListsHoldBothLevelsWithTheirSources`. `TestPolicyValuesComeLast`: the user is also a member of a second workspace whose policy turns redaction on and has a pattern; the project sets `redactAtCapture` false; the answer has true from `policy` and the pattern as an entry from `policy`. `TestAManagedUserGetsCaptureContentOffFromPolicy`. `TestCaptureLinksHasNoFloor`. `TestALapsedEntitlementGivesNoWorkspaceValues`: settings, notes and guidance of that workspace are gone, another workspace's policy still applies. `TestWithoutAWorkspaceTheUsersOwnRecordAnswers`, also for a user who is no member. `TestNothingSetAnswersEmpty`: no error, empty settings and lists, a revision. `TestTheRevisionChangesOnlyWithTheAnswer`. `TestNotesAndGuidanceCarryNameTimeAndAuthor`: the workspace's entry first.
- [ ] **Step 2: See them fail** — `cd ../clued-cloud && go test ./account/ -run 'WorkspaceWins|JoinedLists|PolicyValues|ManagedUser|CaptureLinks|LapsedEntitlement|UsersOwnRecord|NothingSet|RevisionChanges|NameTimeAndAuthor'`
- [ ] **Step 3: Implement `ClientSettings`** — The five steps of the design's section on the resolution, in its order. A project's name is its slug shown as the pages show it; `updated_by` is `actorName`. `Settings`, `Notes` and `Guidance` are never nil in the result, so that one answer has one revision. The result goes through `WithRevision`, and the route sends what it returned: its normal form, with `settings` always an object and `notes` and `guidance` lists.
- [ ] **Step 4: See them pass** — `cd ../clued-cloud && go test -race ./account/...`
- [ ] **Step 5: Commit** — `cd ../clued-cloud && git add -A && git commit -s -m 'The settings, notes and guidance one account gets for one project, with the enforced policy on top'`

**Validation:** `cd ../clued-cloud && go test -race ./account/...`

**As built:** No answer carries an e-mail address. `updated_by` of a guidance is the author's name as it was stored at the save, cleaned to one line of at most 80 characters, and shown only while that person is an owner or admin of the workspace today (for an account's own project: the stored name); otherwise `an admin`, `a member`, `a former member` or `deleted user`. A name that holds an `@` counts as none. Notes carry no author. A project's name in the answer is the repository as people write it (`github.com/acme/shop`), and a workspace's name is cleaned like a person's. A slug for which the account has no project and no route is answered like a project with nothing set, with the policy on top; `ErrNotFound` is only an account that is gone, and a routed workspace whose record is missing is another error. Each source's settings go through `reposettings.Accept` before the levels are laid over each other. The method takes any text as a slug; its form is the route's to check (6.1).

## Phase 6: The route and the pages (Clued Cloud)

### 6.1: The route

**Files:**
- Create: `../clued-cloud/api/reposettings.go`
- Modify: `../clued-cloud/cloud/cloud.go`
- Modify: `../clued-cloud/README.md`
- Test: `../clued-cloud/api/api_test.go`
- Test: `../clued-cloud/cloud/reposettings_test.go`

**Depends on:** 5.3

**Interfaces:**
- Consumes: `Service.ClientSettings` (5.3); `reposettings.Path`; `auth.Middleware`; `httpapi.WriteResult`.
- Produces: `func ClientSettingsHandler(o Options) http.Handler` for `GET /api/v1/projects/{project}/client-settings`, mounted in `cloud.go` behind `auth.Middleware` before the transport's `/api/`.

- [ ] **Step 1: Write the failing tests** — `TestClientSettingsAnswer`: the body decodes into `reposettings.Answer` and equals the service's. `TestClientSettingsNotModified`: the `ETag` is the revision in double quotes, and a request with it in `If-None-Match` gets 304 without a body. `TestClientSettingsNeedsAToken`: 401 in the envelope with a `kind`, as every refusal of this route is: a client clears its copy only on such an answer. `TestAProjectWithNothingSetAnswersASettingsObject`: the body holds `"settings":{`. `TestAnOutsiderGetsTheirOwnEmptyAnswer`. In `cloud`: `TestTheRouteIsServedBeforeTheTransport`: the path answers with the settings while `/api/v1/projects/{project}/store` still reaches the transport.
- [ ] **Step 2: See them fail** — `cd ../clued-cloud && go test ./api/ ./cloud/ -run 'ClientSettings|OutsiderGets|BeforeTheTransport'`
- [ ] **Step 3: Implement and mount the handler** — The slug is normalized as the transport normalizes it; one that is empty afterwards is 404. Add the route to the README's list.
- [ ] **Step 4: See them pass** — `cd ../clued-cloud && go test -race ./api/ ./cloud/`
- [ ] **Step 5: Commit** — `cd ../clued-cloud && git add -A && git commit -s -m 'GET /api/v1/projects/{project}/client-settings answers with what a repository gets'`

**Validation:** `cd ../clued-cloud && go test -race ./api/ ./cloud/`

**As built:** A client clears its copy on a 401, 403 or 404 in the error envelope and keeps it on anything else, so the route gives those three only where clearing is right. 401: the store was read and the token is not usable (`account.Service.UsableToken`, which `Lookup` wraps; the route has its own refusal, `api.ClientSettingsDenied`, because the shared middleware answers 401 also when the store does not answer). 403: the token may not have the project, asked as the store route asks. 404: a text that is no slug (`projects.ValidSlug`; the transport does not normalize a slug, and neither does the route), and an account that is gone. A slug that no project has is answered 200 like a project with nothing set, with the policy on top. Every other failure is a 5xx: a store that does not answer, a routed workspace whose record is missing, and an answer larger than `reposettings.MaxAnswerBytes`. Every answer has `Cache-Control: no-store`; `If-None-Match` is compared as RFC 9110 has it (weak, a list, `*`); another method gets 405. A log line holds the account's id, the status and the cause of a 5xx, and no part of an answer. A test runs the released client's `reposettings.Fetch` against the route. Before the route, three changes in `account` closed what phase 5's last review left: after an ASCII character a variation selector stays only before U+20E3, and no joiner stays beside an ASCII character, so that a credential split on purpose is masked; the mail for a removed guidance says that it was removed; and a workspace's records are deleted also when a later step of the store's deletion failed.

### 6.2: The pages

**Files:**
- Create: `../clued-cloud/web/reposettings.go`
- Create: `../clued-cloud/web/templates/repo_settings.html`
- Modify: `../clued-cloud/web/web.go`
- Modify: `../clued-cloud/web/templates/workspace.html`
- Modify: `../clued-cloud/web/templates/workspace_policy.html`
- Modify: `../clued-cloud/web/templates/project.html`
- Modify: `../clued-cloud/README.md`
- Test: `../clued-cloud/web/reposettings_test.go`

**Depends on:** 5.2

**Interfaces:**
- Consumes: `RepoSettingsOf`, `SetRepoSettings`, `SetRepoGuidance`, `SetRepoNotes` (5.2); `reposettings.Keys`; the policy page's handlers and template as the pattern (`policyAdmin`, `renderPolicy`, `redirectNotice`).
- Produces: Routes, each `GET` and `POST` behind `h.protect`: `/workspaces/{ws}/repository-settings`, `/workspaces/{ws}/projects/{slug}/settings`, `/projects/{slug}/settings`. A `POST` names what it saves in the field `part`: `settings`, `notes` or `guidance`.

- [ ] **Step 1: Write the failing tests** — `TestTheThreePagesRenderForTheirEditors`: one control for each of the thirteen keys, with `not set` chosen where nothing is stored, and the two texts. `TestAMemberSeesAProjectReadOnlyAndCanSaveItsNotes`: the settings and the guidance have no save button, a `POST` with `part=notes` saves, one with `part=settings` is answered as the policy page answers a member. `TestAMemberCanNotOpenTheWorkspacesPage`. `TestAnOutsiderGets404`. `TestSavingNeedsTheCSRFToken`. `TestBadInputComesBackWithItsKeyNamed`: status 400, the key or the field in the message, the typed values still in the form, nothing stored. `TestAProjectShowsTheWorkspacesValueBesideItsOwn`. `TestThePageSaysWhoChangedEachPartAndWhen`. `TestThePageWarnsWithoutTheEntitlement`.
- [ ] **Step 2: See them fail** — `cd ../clued-cloud && go test ./web/ -run 'ThreePages|ReadOnly|CanNotOpen|OutsiderGets404|CSRF|BadInputComesBack|WorkspacesValueBeside|WhoChanged|WithoutTheEntitlement'`
- [ ] **Step 3: Implement the pages** — One template serves the three scopes, with three forms. A boolean key is a choice of `not set`, `on` and `off`; a number and a name are inputs that are not set when empty; a list is a text area with one entry a line. The workspace's page says that its values apply in the workspace's bound projects only and win over a project's, and that Policy applies to every repository of a member. Beside each of the five keys that can loosen, the form says that such a value reaches a machine at its next session start, after a notice there. Beside `excludePaths` the form says that an entry is a folder of the repository, relative to its top folder and written with slashes, and that a match covers everything below it. Link the pages from the workspace page, the policy page and the project pages; add the routes to the README.
- [ ] **Step 4: See them pass** — `cd ../clued-cloud && go test -race ./web/`
- [ ] **Step 5: Commit** — `cd ../clued-cloud && git add -A && git commit -s -m 'Pages to set what a workspace and a project give their repositories'`

**Validation:** `cd ../clued-cloud && go test -race ./web/`

**As built:** Every right is the service's: the pages read through `RepoSettingsOf` and save through the three setters, and `account` exports the rule that names an author (`RepoSettingsAuthor`), the check whether a user may change a part (`MayChangeRepoSettings`) and a project's name as people write it, so that `web` holds no rule. A member sees the workspace's page read-only, and a `POST` there gets 404: the service lets every member read the workspace's record, which reaches their machines in the client's answer anyway. `TestAMemberSeesTheWorkspacesPageReadOnly` replaces `TestAMemberCanNotOpenTheWorkspacesPage`. Who changed a part is shown by the rule of the client's answer, never with an e-mail address. A refused input is shown as the field's name, a colon and the problem, and is not logged. The page of an account's own project says when the project belongs to a workspace, whose records its clients then get in place of what is entered there. An empty list means "not set" on the page, also for `ticketProjects`.

### 6.3: End to end and the manual checks

**Files:**
- Modify: `../clued-cloud/go.mod`
- Modify: `../clued-cloud/go.sum`
- Test: `../clued-cloud/cloud/reposettings_test.go`

**Depends on:** 4.4, 6.1

**Interfaces:**
- Consumes: `newEnv` of the cloud tests; `remote.New`; `reposettings.Store`, `Renew`, `Effective`, `Announce`.

- [ ] **Step 1: Pin clued's main again** — So that the test runs against the client that was released with phase 4. — `cd ../clued-cloud && go get github.com/robbiebyrd/clued/mind-palace@main && go mod tidy`
- [ ] **Step 2: Write the end-to-end test** — `TestRepositorySettingsReachAClient`: a workspace with the entitlement, a bound project, a member with a client token. The service sets `peerGuard` off for the workspace and `codeSync` on for the project. A `reposettings.Store` in a temporary folder renews through `remote.New` against the test server. `Effective` then has `peerGuard` off, and `codeSync` held with the machine's value in `Config`. After `Announce`, `Effective` has `codeSync` on. A second `Renew` is answered 304 and moves `LastAnswered`. After the member is removed, `Renew` clears the copy and `Effective` gives the machine's own configuration.
- [ ] **Step 3: See it pass with everything else** — `cd ../clued-cloud && test -z $(gofmt -l .) && go vet ./... && go build ./... && CLUED_CLOUD_TEST_MONGODB_URI=mongodb://127.0.0.1:27031 MIND_PALACE_TEST_MONGODB_URI=mongodb://127.0.0.1:27031 go test -race ./...`
- [ ] **Step 4: Put the manual checks on story 0285-bbw** — With `story_addCriterion` in clued: a real Claude Code session shows the notice as a message at its start and holds the guidance block before the prime report; a real Codex session holds both in its context at its start and shows the notice with the first prompt; a value set on a page of the deployed Clued Cloud reaches `session repo-settings` within 10 minutes.
- [ ] **Step 5: Commit** — `cd ../clued-cloud && git add -A && git commit -s -m 'A test that sets a repository value in the cloud and reads it with the client'`

**Validation:** `cd ../clued-cloud && go test -race ./...`

## Acceptance Criteria

- [ ] `go test -race ./...` passes in `mind-palace/` and in Clued Cloud, each also with its MongoDB suites; `gofmt` and `go vet` are clean, in clued also with `GOOS=windows`.
- [ ] In a checkout whose slug comes from its git origin and is bound to an entitled workspace, a tightening value set for the workspace or the project is in the configuration of the next hook call, and the workspace's value wins over the project's (`TestRepositorySettingsReachAClient`, `TestTheWorkspaceWinsOverTheProjectKeyByKey`).
- [ ] A value that loosens never applies before this machine announced it: at a session start in Claude Code, with the first prompt in Codex, with `session repo-settings --accept` in a client without hooks (`TestALooseningValueWaitsForItsMark`, `TestCodexGetsTheMessageWithItsFirstPrompt`, `TestAcceptRecordsWhatItPrints`).
- [ ] The notice can not be removed by `primeOnStart`, `primeTemplate` or `cloudContext`; `cloudContext: false` removes the guidance block and the section `CLOUD NOTES`; a note can not pose as a heading.
- [ ] 24 hours after the server's last answer only tightening values and the entries of the three joined lists still apply; a 401, a 403 or a 404 clears the copy and its marks.
- [ ] A checkout whose slug comes from `remote.project` or from the directory's name applies nothing before `session repo-settings --allow`, and is asked again when the server, the credential, the folder, the slug or the authority changes.
- [ ] An outcome of an earlier fetch, a fetch that ends after a logout and a fetch of another login write nothing; logout removes the copies and the decisions.
- [ ] The enforced policy of a member's workspaces is in the answer with the source `policy` and can not be loosened by a repository's settings.
- [ ] Owners and admins change settings and guidance, a member changes only a project's notes, an outsider sees nothing, in both stores; settings and guidance changes are audited and mailed, notes changes audited only.
- [ ] A Codex session start's synchronous work is 9.5 s at most (`TestCodexSyncDeadlinesFitTheEntryTimeout`), `hooks/hooks.json` has no new registration (only the generated time limit of a session start moves) and `TestCodexPluginToolBudget` passes unchanged.
- [ ] PROTOCOL.md describes the route, the step before the listeners, the listener, the command, the four files and `cloudContext`; `docs/session-capture.md`, `docs/context-templates.md`, `docs/server.md` and `docs/other-agents.md` are updated.
- [ ] The three manual checks are criteria of story 0285-bbw.

## Self-Review

| Requirement | Delivered by |
|---|---|
| What a scope holds: three scopes, three fields, who changed each and when, the rights table | 5.1 and 5.2 |
| Input checks, masking of both texts, audit and mail | 1.1 Step 3 and 5.2 Step 3 |
| The resolution: project, then workspace, then the policy; sources for values and entries | 5.3 |
| The route with its revision and 304 | 1.1, 2.3 and 6.1 |
| The client's copy: file, identity, lock, fetch numbers, marks, logout | 2.1 and 4.4 Step 3 |
| Which checkouts: origin by itself, an alias after a yes kept by five parts | 2.2, 3.2 Step 3 and 4.4 |
| Fetching at a session start and by any process every 10 minutes; a first event that waits | 2.3, 3.2 and 3.3 |
| Lifetime of 24 hours | 3.1 |
| The overlay order: defaults, file, project and workspace, policy, environment | 1.2 and 3.1 |
| The allow-list of thirteen keys and what loosens | 1.1 and 3.1 |
| One order for every hook call | 3.2 |
| The session-start message: notice, question, guidance block; Codex with the first prompt | 4.1 and 4.2 |
| Notes, the settings line and the `.Cloud` source | 4.3 |
| `session repo-settings` and `cloudContext` | 1.2 and 4.4 |
| The app's three pages | 6.2 |
| Error handling and edge cases of the design | 2.1 Step 1, 2.3 Step 1, 3.1 Step 1 and 3.2 Step 1 |
| The committed `codeSync: false` of a repository still opts out | Unchanged code in `session/codesync`, which reads the repository's file after the configuration; 3.1 does not touch it |
| End to end and the manual checks | 6.3 |

**Placeholder scan:** No step leaves a rule to be found. Where a step says to follow something that exists, it names it: the `Links` source for the context source, the policy page for the forms, `startMemoryRun` for a detached child, the earlier pins for the module. The wording of the notice and the guidance block is in the design and is not repeated here.
**Residual risk:** In remote mode every synchronous hook call now looks up the git origin once; 3.2 measures it and reports, and a cache is not part of this plan. A Codex session start has 0.5 s left of Codex's 10 s, where it had 1 s. At a session start the synchronous and the background run may both ask the server. An MCP server that runs for days reads a changed copy for the redaction patterns of its answers and for the memory budget, but the masking of its store stays as it was when the store was opened. An MCP server that Codex starts inside its plugin cache has the plugin's copy as its working directory and so gets no repository settings. The committed `codeSync: false` is covered by existing code and gets no new test.

## Next Steps

1. Read the plan and say whether it captures the design; then choose how it is carried out.
2. Before starting, create one story for each phase with `story_create` and link it with `story_addPlanLink`; set statuses and the work log as the work goes.
3. Phases 1 to 4 in clued, one pull request each, each followed by its release; then phases 5 and 6 in Clued Cloud.
4. After phase 6 is deployed, do the three manual checks of story 0285-bbw.
