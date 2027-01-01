---
id: 0072-bp4
title: Build the settings and context that Clued Cloud gives a repository
type: impl
status: in_progress
priority: "3"
effort: XL
created: "2027-01-01T03:51:52.893Z"
updated: "2027-01-01T19:31:30.131Z"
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
    status: in_progress
  "3.1":
    status: complete
  "3.2":
    status: in_progress
  "3.3":
    status: pending
  "4":
    status: pending
  "4.1":
    status: pending
  "4.2":
    status: pending
  "4.3":
    status: pending
  "4.4":
    status: pending
  "5":
    status: in_progress
  "5.1":
    status: in_progress
  "5.2":
    status: pending
  "5.3":
    status: pending
  "6":
    status: pending
  "6.1":
    status: pending
  "6.2":
    status: pending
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
- New hook logic is a listener in `cli/hook_listeners.go`. `hooks/hooks.json` must not change: both events the listener selects are registered already, and the test of the generated file says so.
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

- [ ] **Step 1: Write the failing tests** — `TestACommandAppliesTheCopyOfItsWorkingDirectory`. `TestAStaleCopyStartsOneRefresh`: with `startRepoRefresh` replaced by a recorder, two calls of `sessionConfig` record one start whose arguments are `session repo-settings --refresh --cwd <dir> --config <path>`. `TestTheRefreshChildAndAHookStartNone`. `TestLocalModeStartsNone`. `TestAChangedCopyIsReadAgain`: after the copy's file changed, the next `sessionConfig` holds the new value. In `sessionmcp`: `TestTheToolsReadTheCurrentConfiguration` for the redaction patterns and the memory budget.
- [ ] **Step 2: See them fail** — `cd mind-palace && go test ./cli/ ./session/sessionmcp/ -run 'CommandAppliesTheCopy|StartsOneRefresh|StartNone|StartsNone|ChangedCopyIsReadAgain|CurrentConfiguration'`
- [ ] **Step 3: Implement** — Outside a hook the first `sessionConfig` resolves `workingDir()` with `repoFor`, giving git one second; later calls compare the copy file's modification time and size and build again when either changed. When the copy is missing or `Stale` it calls `startRepoRefresh` at most once in `RenewEvery` for a process, never in `hook run`, never with `a.sess.noRefresh`, never in local mode and never for a folder that the machine's own `excludePaths` covers (`session repo-settings --refresh` there asks nothing and says why). `TestMain` in `cli/main_test.go` replaces `startRepoRefresh` with a function that starts nothing, so that no test starts the test binary; a test that looks at the starts installs a recorder, as `hook_run_test.go` does for `startMemoryRun`. `sessionTools` sets `Tools.Current` to `a.sessionConfig`; the two reads of `RedactPatterns` and the one of `Memory.BudgetTokens` in `sessionmcp` go through it. Add the command `session repo-settings` with `--cwd` and `--refresh`: it sets `a.sess.noRefresh`, renews with 10 s and prints `project`, `state` and `last_answered`. The detached child runs it and this phase is released alone, so it can not wait for 4.4; PROTOCOL.md section 9 gets this form in the same commit.
- [ ] **Step 4: See them pass** — `cd mind-palace && go test -race ./cli/ ./session/sessionmcp/`
- [ ] **Step 5: Commit** — `git add mind-palace PROTOCOL.md && git commit -s -m 'Commands and MCP servers apply the settings of their repository and renew a stale copy (0071)'`

**Validation:** `cd mind-palace && go test -race ./...`

## Phase 4: What the user and the agent see (clued)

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
- [ ] A Codex session start's synchronous work is 9.5 s at most (`TestCodexSyncDeadlinesFitTheEntryTimeout`), `hooks/hooks.json` is unchanged and `TestCodexPluginToolBudget` passes unchanged.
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
