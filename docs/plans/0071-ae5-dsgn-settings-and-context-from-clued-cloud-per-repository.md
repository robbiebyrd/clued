---
id: 0071-ae5
title: Settings and context from Clued Cloud for the repositories of a workspace and a project
type: dsgn
status: ready
priority: "3"
created: "2027-01-01T00:17:49.813Z"
updated: "2027-01-01T19:31:34.933Z"
tags:
  - config
  - cloud
  - context
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
---

# Settings and context from Clued Cloud for the repositories of a workspace and a project

## Summary

**Goal:** A repository whose project is in Clued Cloud gets settings and context text from there: what is entered for the workspace or for the project in the app reaches every clued client that opens the repository, and the workspace's value wins over the project's.

**Problem:** Clued Cloud pushes settings per account only: a member gets the policy of their workspaces on the whole machine, in every repository, bound to the workspace or not. A project has no settings of its own, and no text entered in the web app reaches a session's context. A team that wants the clients of one repository to behave alike, or every session in it to start with the same notes, has to commit files or ask each member to configure their machine.

**Approach:** Clued Cloud keeps settings, notes and guidance for a workspace and for a project, resolves them for the account and the project a client asks about, and answers on one new route. The client keeps the answer in a file per repository, lays the settings over `config.json` on every call in that repository, shows the notes in the prime report and adds the guidance as a block of its own at session start.

---

# Part 1 — Design

## Current State

Read from `origin/main` of clued and clued-cloud on 2026-12-31.

- **Push-down per account:** in remote mode `hooks/session-start` runs `session config-pull --quiet` in the background. It reads `GET /api/v1/me/config` and writes 11 keys into the machine's `config.json` (`enabledEnrichers`, `disabledEnrichers`, `projectsDir`, `fileHistoryDir`, `redactAtCapture`, `redactPatterns`, `excludePaths`, `captureContent`, `codeSync`, `codeSyncMaxFileBytes`, `codeSyncExclude`), keeping every other key (`mind-palace/cli/session_login.go`, PROTOCOL.md section 7.9). A key the server lists as `managed` replaces a local value that differs, with a note on stderr. A plain clued server has no such route, and the command does nothing.
- **How Clued Cloud builds that answer:** `EffectiveClientConfig` (`account/policy.go`) merges the user's own settings (the Settings page, `account.ClientConfig`) with the `WorkspacePolicy` of every workspace the user is a member of: required enrichers, `redactAtCapture`, `redactPatterns`, `excludePaths`, and the capture mode of a managed user (`captureContent`). The strictest value wins, lists are unions, and a policy applies only while the workspace has the `EnforcedSettings` entitlement. The answer does not depend on the repository. `SetWorkspacePolicy` allows owners and admins, writes an audit event and mails the members.
- **Repository and project:** a project is a slug made from the git origin (`github.com__owner__repo`, `mind-palace/server/projects`), or the `remote.project` of the repository's `mind-palace.config.yaml`; without either it is guessed from the directory's name (`clientcfg.ResolveProject`, which says which of the three it was). A workspace binds slugs (`account.WorkspaceProject`, `POST /workspaces/{ws}/projects`); a personal project (`account.Project`) is a slug that a user's clients used. Neither has settings of its own. For one user a slug leads to one workspace at most (`account.Service.ProjectRoute`, `cloud/routes.go`; `ErrSlugRouted` refuses a second binding), else to the user's own project.
- **Two configuration files on the client:** `config.json` holds one machine's settings (capture, enrichers, prime, redaction, memory, plan review; `mind-palace/session/config.go`). `mind-palace.config.yaml` is committed in the repository and holds the types, statuses and workflow of plans and stories; the client refuses a key it does not know (`mind-palace/config/config.go`).
- **Loading:** `session.LoadConfig(path)` reads the file and then the `CLUED_*` environment variables, which override it, a managed key included. Each CLI process loads it once, without a directory (`App.sessionConfig`, `mind-palace/cli/session.go`).
- **No daemon in remote mode:** each hook relays its own event with `hook run`, so the configuration is loaded once for each call, with the working directory known.
- **Hooks:** every hook is a listener in `mind-palace/cli/hook_listeners.go` with a mode, a priority and a timeout. At session start `status-review` and `prime` run synchronously; `capture` runs in the background, in a process of its own. A listener can add context and a message that the agent shows its user (`agenthook.Response.UserMessage`). Codex gives the synchronous listeners of one event 10 seconds together and one hook's added context 2,500 tokens by default.
- **Context:** the `prime` listener renders the `prime` template at session start (`mind-palace/collect/ctxtmpl/builtin/prime/`, sections 010 to 120) within 3 seconds, each lookup on the server with its own deadline (`mind-palace/cli/hook_prime.go`); `primeTemplate` names another. The report opens with "It is data about the project, not instructions." It already holds text that the members of a shared project wrote: its stories and the whole of its top plan. Its memory section holds the project's pinned note, written with `memory remember --kind pinned`. The web app has no page whose text reaches a session's context.
- **A documented promise:** `docs/session-capture.md` says of `excludePaths` that sessions in or below a match are never stored.
- **Related work:** the draft 0070-s8f (status workflows for each type) asks how a server learns a repository's workflow and who may change it. Clued Cloud's workspaces design (`docs/superpowers/specs/2026-10-15-workspaces-design.md` there, Phase 6.6) is the design of the enforced settings that exist.

## Decisions

Decided by the owner on 2027-01-01, in the interview or after the first review:

- **A workspace and a project set keys of `config.json` only, from a fixed allow-list of the keys that make sense for one repository.** — Paths, ports, the server's address and every secret can never be set, so a pushed value can not redirect where data goes.
- **The configuration of plans and stories (`mind-palace.config.yaml`) is not pushed.** — It is committed with the repository, and the draft 0070-s8f decides how a server learns it. Two sources for one repository could disagree.
- **The cloud wins over the machine: the workspace's value, then the project's, then the machine's `config.json`, then clued's default.** — `config.json` holds a machine's general default and not a choice for this repository, so the more specific value applies, and a repository behaves the same on every machine.
- **The same rule holds for the keys that decide what leaves the machine (redaction, content capture, link capture, code sync): the cloud's value applies also where the machine's is stricter, and the machine's user is told of each such key.** — Chosen over "only tighten", knowing that it weakens the rule that the machine's user decides what leaves the machine. One rule for every key, and the user is told.
- **`excludePaths` is the exception: a workspace and a project may add globs for their repository, which are joined with the machine's list; nothing removes a glob of the machine.** — The promise of `docs/session-capture.md` holds as written: a folder that a user excluded is never stored, whatever an admin changes.
- **Each level has two text fields: notes, which agents read as facts inside the prime report, and guidance, which is added as a block of its own that names its source, outside the report's "not instructions" frame.** — A team needs both: facts about the project, and rules that an agent follows like a `CLAUDE.md`.
- **Owners and admins of a workspace edit its settings, notes and guidance and those of its projects; any member may also edit a project's notes. A personal project is edited by its user.** — Settings win over every member's machine and guidance directs every member's agent, so both stay with the roles that set the policy today. The owner kept member notes after the first review: members already reach teammates' prime reports through the plans and stories of a shared project, so notes add no new kind of risk.
- **One new route answers for one project, already resolved; the client keeps the answer in a file per repository beside `config.json` and never rewrites `config.json` for it.** — The user's own file stays the user's, a change arrives within minutes, and the last answer applies for a while when the server can not be reached.
- **The cloud's values apply by themselves only where the slug comes from the checkout's own git origin. Where it comes from `remote.project`, or is guessed from the directory's name, they apply after the machine's user allowed that folder once.** — Decided after the first review: a committed file could else opt a checkout into the authority of a workspace over the machine, loosened capture included. The yes is kept in the machine's own file.

Filled in from the code, read back to the owner on 2027-01-01 and accepted:

- **The allow-list is the thirteen keys of "The allow-list" below; the enricher lists are not in it.** — These are the keys that a hook reads for one working directory. Enrichers run on the server for an account, so a list for one repository would be a change of the server's enrichment and not of a client setting.
- **`redactPatterns` and `codeSyncExclude` are joined with the machine's lists, as `excludePaths` is.** — All three lists only protect, and no admin has a reason to remove a member's own pattern. It departs from "one rule for every key" in the protecting direction only.
- **An environment variable still overrides the value, as it overrides the file today, an enforced key included.** — `LoadConfig` applies the variables last, and a member keeps one way to opt out on their own machine. The server applies its policy to what it stores either way.
- **The enforced policy of a member's workspaces (today's `managed` keys) stays a floor that a repository's settings can not loosen.** — Else a project of one workspace could switch off the redaction that another workspace enforces on the same member.
- **Both levels' texts are shown, the workspace's first; the guidance block says that the workspace's part holds where the two disagree.** — A text has no keys to override one by one, and dropping the project's text whenever the workspace has one would make the project's field useless in most workspaces.
- **Notes are at most 2,000 characters for each level and guidance at most 1,500.** — Both levels' guidance together is about 750 tokens, which leaves most of Codex's 2,500 tokens for the prime report.
- **A change to settings or guidance is written to the workspace's audit log and mailed to its members, as a policy change is; a change to notes is written to the audit log only.** — Members learn of what changes their machines and their agents without reading the app, and notes change too often for mail.
- **A workspace's values need its `EnforcedSettings` entitlement, which the policy needs today; a personal project's values are in every plan.** — The feature extends the enforced settings, and a user's own values on their own machines cost the cloud nothing more.
- **A personal project has settings, notes and guidance too.** — The idea named a repository "in a workspace or project", and the same records, route and client code serve both.
- **The client asks at session start, and again when its copy is older than 10 minutes; notes and guidance enter a session only at its start and after a compaction.** — Context is added only at those moments, and ten minutes keeps a hook from asking the server on every tool call.

Changed after the two reviews of 2027-01-01 (Codex, then Antigravity), each told to the owner:

- **The answer carries the enforced policy's values itself, with the source `policy`, laid over the workspace's and the project's.** — Leaving those keys out relied on `config-pull` having run; a new machine, a failed pull or a policy that changed since had no floor (Codex).
- **The notice of a loosened key is a message of its own at session start, which no setting of the cloud can remove. A value that loosens is held back until the machine showed that notice, and applies from the session's next hook call.** — As a line of the prime report it could be switched off by the same cloud that loosens (`primeOnStart`, `primeTemplate`), and a renewal in the background could loosen a running session unseen (Codex).
- **After 24 hours without an answer of the server only the values that tighten and the joined lists still apply; every other value, the guidance and the notes stop.** — A copy that applied "however old" kept a workspace's authority on a machine after the member left, for as long as the machine was offline (Codex). The keys that neither loosen nor tighten stop too (Antigravity).
- **Every clued process renews a copy older than 10 minutes, not only the hooks; a 404 clears a copy as a 401 does.** — A client that only runs commands or MCP servers never renewed, and a route that went away left the old values (Codex).
- **Writes to a copy are serialized by a lock. Each fetch takes a number when it starts, and its outcome is written only when no later fetch has written and the machine is still linked to the same server and account.** — Several fetches end in any order; an older answer could else replace a newer one or bring back a copy that a 401 or a logout removed (Codex). The server's time can not order a 401, a 404 or a 304 (Antigravity).
- **At a session start the copy is renewed before the configuration is built.** — A fetch inside a listener came too late for the listeners of the same call, which would have run on the old values (Antigravity).
- **The marks a machine keeps (what it announced, which guidance it showed) belong to one server and account, name key, value and source, and go when the copy is cleared.** — Marks that were only ever merged would have let a value apply unannounced after a member rejoined or the account changed (Antigravity).
- **The yes for a checkout belongs to one server, account, repository folder, slug and authority (a workspace, or the user's own project); when one of them changes, the client asks again.** — A yes given to the user's own project would else pass to a workspace that binds the slug later (Antigravity).
- **`session repo-settings` only reads; `--accept` is what records loosening values as announced on a client without hooks.** — A command that a script or an agent runs to look must not switch a loosened value on (Antigravity).
- **An entry of a joined list carries its own source.** — One source for the whole list could not say which scope added a pattern (Antigravity).
- **One switch, `cloudContext: false` or `CLUED_CLOUD_CONTEXT=false`, keeps the guidance and the notes out of a member's own sessions, and notes are rendered so that they can not pose as a section of the report or as the guidance block.** — A switch for the guidance alone left the notes as a second way in, and a note could forge a heading (Codex).

### Rejected alternatives

- **Pushing the configuration of plans and stories too** — The committed file and the cloud could disagree about one repository, and the design would have to be made together with 0070-s8f.
- **Only the keys of today's policy** — Cheapest, but every further key would be a change of its own in both repositories.
- **The workspace enforces and the project suggests (workspace, machine, project)** — A project's value would silently do nothing on a machine that sets the key itself, and nothing could be enforced for one repository alone.
- **The machine wins** — Nothing would be enforced, against the enforced policy that exists.
- **Privacy keys may only tighten** — The owner chose one rule for every key with a notice; only `excludePaths`, which has a documented promise, and the two lists like it are kept from loosening.
- **The cloud replaces `excludePaths`** — The promise would have to be rewritten, and a folder a user excluded could be stored after an admin's change.
- **`excludePaths` can not be set at all** — The owner wanted a team to be able to exclude a folder of its repository from the app.
- **The text as facts only, or as guidance only** — Facts alone are not followed as rules; guidance alone would give every note the weight of an instruction.
- **Only owners and admins edit anything, or a member's notes reach an agent only on request (raised again by Codex)** — A member who knows the project would have to ask for every note, or the notes would rarely be read. Members write text into teammates' prime reports today, through plans and stories.
- **Any member edits the project level** — Any member could steer teammates' agents and change what leaves their machines.
- **Every slug a checkout resolves to gets the values, `remote.project` included** — A committed file would grant a workspace authority over the machine in a checkout that is not its repository (Codex).
- **A slug from `remote.project` gets the tightening values and the notes only** — More rules to explain, and a fork would never get the guidance.
- **Ordering answers by a time of the server** — A 401 and a 404 have no such time, a 304 has no body, and the client's clock is another one (Antigravity).
- **Carrying every project's values in `GET /api/v1/me/config`** — The answer would grow with every project and carry the guidance of all workspaces to every machine, a change would arrive only at the next session start, and `config.json` would mix the user's values with the cloud's.
- **Asking the server on every hook call** — A request in front of every hook, inside Codex's 10 seconds, and nothing would apply offline.
- **A file inside the repository** — It could be committed by accident, and every worktree would need its own copy.

## Design

### What a scope holds (Clued Cloud, `account/`)

There are three kinds of scope: a workspace, a project bound to a workspace (workspace id and slug) and a personal project (user id and slug). Each has one record with three fields:

- `settings`: allow-listed keys and their values. A key that is not set is absent.
- `notes`: text of at most 2,000 characters.
- `guidance`: text of at most 1,500 characters.

Each field keeps who changed it last and when. The rules live in `account/`, beside `SetWorkspacePolicy`:

| Field | Workspace | Project of a workspace | Personal project |
|---|---|---|---|
| `settings` | owner, admin | owner, admin | its user |
| `guidance` | owner, admin | owner, admin | its user |
| `notes` | owner, admin | owner, admin, member | its user |

On input a key outside the allow-list is refused, as are a value of the wrong type, a pattern that does not compile as RE2, more than 20 patterns or 50 paths, and a text past its limit. An entry of `excludePaths` is a folder of the repository: a path relative to its top folder, written with slashes, where a match covers everything below it; an absolute path, `~`, `..`, `**` and a backslash are refused, as are a blank entry and a pattern that can match without taking a character (`a*`). The limits hold for one scope's input. Both texts are masked with the built-in credential rules before they are stored, so a pasted token never reaches the members' machines. A change to `settings` or `guidance` is an audit event of the workspace and is mailed to its members; a change to `notes` is an audit event. The records of a project stay when it is unbound and apply again when it is bound again; deleting the workspace removes them.

### The resolution (Clued Cloud, `account/`)

One function answers for a user and a slug:

1. `ProjectRoute` says which workspace the slug leads to for this user, or none. The same route already decides where the user's plans and stories go.
2. With a workspace that has the `EnforcedSettings` entitlement: the project's `settings`, then the workspace's laid over them key by key. The three joined lists (`excludePaths`, `redactPatterns`, `codeSyncExclude`) hold both levels' entries. Without the entitlement this step gives nothing.
3. Without a workspace: the user's own record for the slug.
4. The user's enforced policy (`EffectiveClientConfig`) is laid over the result last, with the source `policy`: `redactAtCapture: true` and `captureContent: false` where a policy enforces them, and its patterns and paths joined into the lists. A machine that never ran `config-pull` gets the floor from this answer. Only the keys that a policy enforces today have a floor; `captureLinks` is not one of them.
5. Every value carries its source: `workspace`, `project` or `policy`; an entry of a joined list carries its own. `notes` and `guidance` are lists with the workspace's entry first, each with the scope's name, when it changed and, for guidance, who changed it.

### The route (protocol; served by Clued Cloud's `api/`)

`GET /api/v1/projects/{project}/client-settings`, with the client's bearer token:

```json
{
  "project": "github.com__acme__shop",
  "workspace": "Acme",
  "workspace_id": "w1a2b3",
  "revision": "9f2c…",
  "settings": {
    "redactAtCapture": {"value": true, "from": "policy"},
    "codeSync": {"value": true, "from": "project"},
    "excludePaths": {"entries": [{"value": "fixtures/customers", "from": "workspace"}]}
  },
  "notes": [
    {"from": "workspace", "name": "Acme", "text": "…", "updated_at": "…"},
    {"from": "project", "name": "github.com/acme/shop", "text": "…", "updated_at": "…"}
  ],
  "guidance": [
    {"from": "workspace", "name": "Acme", "text": "…", "updated_at": "…", "updated_by": "Dana"}
  ]
}
```

`workspace` and `workspace_id` are absent for a personal project. `revision` is a hash of everything else in the answer; a request with `If-None-Match` gets 304 while nothing changed. A project with nothing set answers 200 with empty fields, so a client can keep "nothing" too. The path, the answer's type, the allow-list and the check of a value live in the clued module (`mind-palace/session/`), so the client and Clued Cloud use one definition. The plain clued server does not serve the route. PROTOCOL.md gets the route, the command, the files and the config key in the same commit.

### The client's copy (clued, `mind-palace/session/`)

`<config dir>/repositories/<slug>.json`, mode 0600. It holds the answer, when the server last answered (200 or 304), which server and account it came from, the number of the fetch that wrote it, and two marks of this machine: the loosening values it has announced and the revision of the guidance it showed last.

- **The repository** is the one that holds the event's working directory (a hook) or the process's (a command, an MCP server), and its slug is `clientcfg.ResolveProject`'s. Worktrees and clones share the slug and the copy.
- **Which checkouts:** where the slug comes from the git origin, the copy applies. Where it comes from `remote.project` or from the directory's name, it applies only after `session repo-settings --allow` in that checkout; `--deny` records a no. Both are kept in `<config dir>/repositories-allowed.json`, by server, account, the repository's top folder with symlinks resolved, slug and the authority the answer named (the workspace's id, or the user's own project). When one of the five differs, the client asks again. Before a yes the client still fetches and keeps the copy, so the question can name the workspace and the command can show what waits; nothing of it applies. Plans, stories and capture are routed as before.
- **Fetching:** at session start, before the configuration is built, with 2 seconds at most; and by any clued process that finds the copy older than 10 minutes: a hook through the background `capture` listener, a command or an MCP server in the background of its own run. A long-lived MCP server reads the copy again when the file changed. When a repository has no copy yet, the `capture` listener fetches before it relays the event. Every request sends `If-None-Match`.
- **Writing:** under one lock, `<config dir>/repositories.lock` (`session/statefile` has the locks), to a temporary file that is renamed. A fetch takes the next number under the lock when it starts. Its outcome, a 200, a 304 or the clearing that a 401, 403 or 404 of the server asks for, is written only when no fetch with a higher number has written, and only when the machine is still linked to the server and account the fetch started with. A fetch that brought nothing of the server's (no answer, or a page of something in between) leaves the number as it is, so it does not shut out the answer of a fetch that began before it. A 304 renews "last answered" only when the stored revision is the one the request sent. `session logout` takes the same lock and removes the folder and `repositories-allowed.json`; the lock file stays.
- **The marks** belong to the copy's server and account. An announced entry names key, value and source. At a write, an entry whose value the new answer no longer holds is dropped and the others are kept; clearing the copy clears the marks. A mark is recorded only when the stored copy still holds what was shown.
- **Lifetime:** 24 hours after the server last answered, only the values that tighten and the entries of the joined lists still apply. Every other value, the guidance and the notes stop until the server answers again. A loosening value that is the same then, from the same source, keeps its mark.
- **Not applied at all:** in local mode, and when the copy came from another server or account. The client knows its account only by its credential, so it recognizes the account by a fingerprint of the token, or of the environment key where one is used: a new login counts as another account, and the fingerprint is never the credential itself.

### Applying the settings (clued, `mind-palace/session/`)

Every hook call works in one order: it finds the repository from its event; at a session start it renews the copy (not in a memory engine's own run); it builds the configuration; it runs the listeners. No listener reads the configuration before that. The configuration, later over earlier: clued's defaults, `config.json`, the answer's values of the project and the workspace, the answer's `policy` values, the environment variables.

- From the answer only allow-listed keys with a value of the right type are taken; anything else is ignored, so a newer Clued Cloud can not break an older client.
- The joined lists get the machine's entries and the answer's, each entry that is valid alone. An `excludePaths` entry of a workspace or a project is resolved against the repository's top folder; one from `policy` is applied as written, as today.
- A value **loosens** when it is looser than the machine's own, in the direction the allow-list gives for the key. It is held back, and the machine's own value applies, until this machine has announced it (see "The session-start message"). A value announced at a session start applies from the session's next hook call; the session-start event itself is captured with the machine's own value. A `policy` value never loosens.
- A repository's committed `codeSync: false` still opts it out of code sync, whatever the answer says.

The result records each key whose value differs from the machine's own, with its source and the machine's value; the message, the prime report and the command read that.

### The allow-list

| Key | Value | Combined with the machine's | Looser is |
|---|---|---|---|
| `redactAtCapture` | boolean | replaced | `false` |
| `redactPatterns` | list of RE2 patterns | joined | never |
| `excludePaths` | list of folders of the repository (globs, relative to its top folder) | joined | never |
| `captureContent` | boolean | replaced | `true` |
| `captureLinks` | boolean | replaced | `true` |
| `codeSync` | boolean | replaced | `true` |
| `codeSyncMaxFileBytes` | positive whole number | replaced | larger |
| `codeSyncExclude` | list of globs | joined | never |
| `ticketProjects` | list of project keys | replaced | does not apply |
| `primeOnStart` | boolean | replaced | does not apply |
| `primeTemplate` | name | replaced | does not apply |
| `peerGuard` | boolean | replaced | does not apply |
| `memory.budgetTokens` | positive whole number | replaced | does not apply |

The five keys of the last rows apply without a notice and stop with the copy's 24 hours. `primeTemplate` can only name a built-in template or one the machine's user has; another name gives the built-in report and its note, as today. Never in the list: the server's address, token and key, every path and port, `mongoUrl`, `otelEndpoint` and `otelHeaders`, `planReview`, `codexCapture`, `statusLine`, `modelPrices`, the memory engine and its model and run limit, and the enricher lists.

### The session-start message (clued, `mind-palace/cli/hook_listeners.go`)

A new synchronous listener on session start, for Claude Code and for Codex, that runs before `prime` and is skipped in a memory engine's own run. It reads the copy that the call renewed. The renewal's 2 seconds count against the time Codex gives a session start: `prime`'s time is cut by as much, and `TestCodexSyncDeadlinesFitTheEntryTimeout` covers the sum. The listener gives up to three things.

**The notice.** When the cloud loosens a key in this repository, one line names every such key, its source and the machine's own value, and the variable that overrides it:

```
clued cloud changed what leaves this machine in this repository: codeSync on (project github.com/acme/shop, machine: off); redactAtCapture off (workspace Acme, machine: on). CLUED_CODE_SYNC and CLUED_REDACT_AT_CAPTURE override it.
```

It is added to the context at every session start, and shown to the user (`UserMessage`) when a key is new in it or its value or source changed. Showing it records the values as announced. `primeOnStart`, `primeTemplate` and `cloudContext` do not remove it. Codex shows no message of a hook at a session start (its adapter honours added context there and nothing else), so for Codex the message to the user, and with it the record, comes with the session's first prompt; the question for an alias does the same.

**The question for an alias.** In a checkout whose slug does not come from its origin and that has no yes or no for the authority the copy names, a message to the user names the project, the workspace and the two commands.

**The guidance block:**

```
Guidance for this repository from clued cloud, written by the admins of workspace Acme (changed 2027-01-01 by Dana). Where the two parts disagree, the workspace's holds.

Workspace Acme:
…

Project github.com/acme/shop:
…
```

For a personal project the first line names the user's own account. When the guidance's revision differs from the one this machine showed last for the repository, the first line also says that it changed since the last session here. The block counts against the agent's context budget before the prime report, which gets what is left. `primeOnStart: false` does not remove it; `cloudContext: false` or `CLUED_CLOUD_CONTEXT=false` does.

### Notes and the settings line (clued, `mind-palace/collect/`)

Context templates get a source `.Cloud` with `Notes` (source, name, text), `Changed` (the keys the cloud changed, with source and the machine's value), `Workspace`, `FetchedAt` and the usual `State`. The built-in prime report gets:

- a section `CLOUD NOTES` before `MEMORY`. Its first line says who may have written the text ("written in clued cloud by members of workspace Acme"). The workspace's notes come first and then the project's, each under its name, and every line of a note is set in with a mark, so a note can not pose as a section of the report or as the guidance block. The section is cut like every other when the budget is short, and `cloudContext: false` removes it;
- in the `CLUED` section one line for all settings the cloud changed, for example `cloud settings: peerGuard off (project); redactAtCapture on (policy)`, and `as of <time>, server not reached` when the copy could not be renewed.

`session repo-settings [--cwd dir] [--refresh] [--allow | --deny] [--accept]` prints what applies in a repository as JSON: every key with its value, its source and the machine's own value, what is held back and why, the notes and the guidance. Without a flag it changes nothing. `--allow` and `--deny` record the answer for a checkout whose slug is not from its origin. `--accept` records the loosening values it prints as announced, for a client without hooks; it is refused in such a checkout without a yes. No MCP tool is added, so Codex's tool text budget is untouched.

### The app (Clued Cloud, `web/`)

- **Workspace:** a page "Repository settings" beside Policy, with one control for each allow-listed key ("not set" or a value), the notes and the guidance. It says that the values apply in the workspace's bound projects only and win over a project's, and that Policy applies to every repository of a member.
- **Project of a workspace:** the same form. A member sees it read-only and can edit the notes. A key that the workspace sets shows the workspace's value beside the project's.
- **Personal project:** the same form on the project's page.

Each field shows who changed it last and when. Beside a value that loosens, the form says that it reaches a machine at its next session start, after a notice there.

### Error Handling

- **The server does not answer in time, or answers 5xx:** the copy applies in full for 24 hours after the server's last answer, and after that only its tightening values and joined lists; the `CLUED` section says since when. Without a copy only the machine's own configuration applies.
- **401, 403 or 404 in the server's own envelope** (a removed member, a project that is gone): the copy and its marks are cleared and nothing of it applies. After a 404 the client asks again after an hour.
- **The same status without the envelope** (a proxy's block page, an ingress's default page, a plain clued server, a Clued Cloud from before the route): nothing that the same login holds is cleared. A 401 or 403 counts as no answer, and so does a 404 over a copy that holds an answer; without one the client asks again after an hour.
- **A key or value the client does not accept:** that key is ignored and the rest applies.
- **A copy that can not be read:** it counts as missing and is written again at the next fetch.
- **The lock can not be taken in time:** the process works with the copy it read and does not write.
- **In the app:** a refused input names the key or the field and the reason, and nothing is stored.

### Edge Cases

- **A repository in a folder that the machine's own `excludePaths` covers:** the client asks the server nothing for it, in a hook, a command or an MCP server, since nothing of a session there is sent; a copy that is on disk still applies. A folder that only Clued Cloud's own entries cover is asked for as usual, since that workspace or project set the entry.
- **A fork, or a checkout without a git origin:** its slug comes from `remote.project` or from the directory's name, so the cloud's values wait for the user's yes in that checkout.
- **A yes given while the slug was the user's own project, and a workspace binds the slug later:** the authority changed, so the client asks again.
- **A session that changes into another repository:** each hook event gets the settings of the repository its working directory is in.
- **A project that is unbound, a member who leaves, an entitlement that lapses:** the next answer no longer holds the workspace's values. Online they stop applying within 10 minutes, and the guidance is gone at the next session start. Offline, all but the tightening values stop after 24 hours.
- **A value that loosens arrives in a running session:** it is held back until the next session start announces it. A value that tightens applies at once.
- **Back online after more than 24 hours, with the same loosening value from the same source:** its mark still holds, so it applies again; the context line names it at the next session start.
- **A logout while a fetch runs:** the fetch finds the machine no longer linked to its server and account and writes nothing.
- **Another account on the same machine without a logout:** the copy and its marks are of the other account and are not applied; the first answer for the new account replaces them.
- **A user who is not a member** but has the repository: the answer is their own personal project's.
- **A project that turns content capture on for a user whose workspace stores metadata only:** the answer's `policy` value keeps it off, and the server drops content as before.
- **A Claude Code cloud container:** it has no copy from an earlier session, so every session start fetches; a fetch that fails leaves the machine's configuration.
- **An agent without hooks** (Cursor, Gemini CLI, Copilot): the settings apply to clued's commands and MCP servers and the notes are in the prime report its tools return. The guidance block is not added, and a value that loosens waits for `session repo-settings --accept`.

## Considerations

- **Security:** The guidance block is the first text clued adds that is meant to direct an agent. Only owners and admins write it, every change is audited and mailed, the block names its source and who changed it, its length is limited, credentials in it are masked, and a member can read it with a command and switch it off. An admin account that is taken over can direct every member's agent until someone notices: that risk remains, as with a `CLAUDE.md` pushed without review. A member's notes can hold text that reads like an instruction; they are framed and set in as data, and the risk is the one that a shared project's plans and stories carry today. Settings can not redirect data, since no address, path or secret is in the allow-list. The cloud can loosen a machine's redaction, content capture, link capture and code sync for one repository (a decision of the owner): never before the machine showed its notice, never through a committed file without the user's yes, never for longer than 24 hours without the server, and never below an enforced policy or against an environment variable. The three protecting lists only grow. The answer is built for the token's account, so someone outside a workspace gets nothing of it. The copy holds the texts in a 0600 file under the config folder, and nothing logs the token.
- **Performance:** One request at session start, usually answered 304, and one conditional request every 10 minutes at most for a repository. Every other call reads one small local file.
- **Reviewed by:** codex (OpenAI, gpt-6.3-astra), 2027-01-01, with the clued repository at v1.2.96 to read. Six findings, all taken in: four as changes of the design and two as decisions of the owner.
- **Reviewed by:** antigravity (Google, gemini-helium-high), 2027-01-01, the text alone. Eight findings, all taken in as changes of the design; none changed a decision of the owner.
- **Checked against the code while planning, 2027-01-01:** Codex's adapter shows no hook message at a session start, so the notice to the user comes with the first prompt there; the client has no account id of its own, so the credential's fingerprint stands for the account; Clued Cloud has no test that drives the command line, so the end-to-end test uses the module's client.
- **Changed while building, 2027-01-01:** an `excludePaths` entry of a workspace or a project is a path relative to the repository's top folder. The client's matcher takes absolute paths and knows no `**`, so an entry such as `**/fixtures/customers/**` would have excluded nothing while the app showed it as set. The limits of 20 patterns and 50 paths are for one scope's input, and a client keeps each entry of an answer that is valid alone, so that one bad entry never drops a protecting list. A blank pattern, and one that can match without taking a character (`a*`, `\b\d*\b`), is refused when a scope saves it, since it would put the mask between the characters of everything captured; a client keeps every pattern that compiles, and the redactor is unchanged.
- **Changed while building, 2027-01-01 (the client's copy):** only an answer in the server's own envelope clears a copy, since a proxy's block page or an ingress's default page with the same status would else take away the lists that protect; a refused key exchange is told apart the same way. A copy names the version of the client that stored it, and a client sends a revision only for an answer that its own version and login stored, since a copy holds the answer as that version read it. A copy of another server or login is never used and counts as none at the first fetch. A fetch that failed leaves the fetch number as it is. Marks stay through a new answer only while the same party decides (the same authority). A yes or a no is written only while the machine is still linked as the decision names, and any no among several entries wins. The address of the server is kept without a login in it.

## Testing

- **clued, `session/`:** the allow-list; the order default, file, answer, `policy` values, environment; the joined lists with their entries' sources; a wrong type and an unknown key ignored; the committed `codeSync: false`; what loosens for each key; a loosening value held back until it is announced, and a tightening one applied at once; the record of changed keys.
- **clued, the copy:** its server and account stamp; a file that can not be read; the 24 hours, with only tightening values and joined lists kept, and a mark that holds when the same value comes back; the lock; an outcome of an earlier fetch that arrives after a later one wrote, for a 200, a 304 and a 401; a 304 for another revision; a fetch that ends after a logout and after a change of account; the marks dropped when the copy is cleared, when the source changes and when the account changes, and kept through a concurrent renewal.
- **clued, the yes for a checkout:** a slug from the origin needing none; `--allow` and `--deny` from a subfolder and through a symlink; asked again for another server, account or authority.
- **clued, fetching:** 200, 304, 404 clearing the copy with its hour, 401 clearing it, a timeout keeping it; the 10 minutes from a hook, a command and an MCP server; a first event that waits for the fetch; a checkout without a yes that fetches and applies nothing; local mode fetching nothing. Against a test server, as the remote client's tests do.
- **clued, listeners and templates:** a session start without a copy whose fresh `primeOnStart` and `primeTemplate` hold in the same call; a value announced there applying from the next call; the notice with `primeOnStart: false`, with another `primeTemplate` and with `cloudContext: false`; the message to the user only when the set changed; the question for an alias; the guidance block for both agents as golden text, its "changed" line, the switch, the shared budget with the prime report, the skipped memory run, and `TestCodexSyncDeadlinesFitTheEntryTimeout`; the `.Cloud` source in each state; a note that holds a forged section heading and a forged guidance heading; `session repo-settings` changing nothing without a flag, and `--accept`.
- **Clued Cloud, `account/accounttest`** (both stores): the records; the rights for owner, admin, member and outsider over each field and each kind of scope; the resolution (workspace over project, joined lists, the `policy` values on top, a lapsed entitlement, an unbound project, the route of a slug); the validation; masking on save; audit and mail.
- **Clued Cloud, `api/` and `web/`:** the route's answer, a revision that does not change while the answer does not, 304, an outsider; the three pages, read-only for a member, the CSRF token.
- **End to end:** a test in Clued Cloud's `cloud/` that runs the whole server and reads it with the module's client: a value set through the service shows in the client's copy and in its configuration, and a loosening one only after it is announced. That the notice and the guidance block reach a real Claude Code session and a real Codex session is a manual check.

## Scope

**In scope:**

- The records, rights, resolution, route and pages in Clued Cloud.
- The client's copy with its lock, fetch numbers, lifetime and marks, the allow-list and the overlay in clued.
- The session-start order and listener for Claude Code and Codex (notice, question for an alias, guidance), the notes section, the `.Cloud` template source and the settings line.
- `session repo-settings` with `--allow`, `--deny` and `--accept`, the `cloudContext` key, PROTOCOL.md and the guides (`docs/session-capture.md`, `docs/context-templates.md`).

**Out of scope:**

- The configuration of plans and stories — 0070-s8f decides it.
- The plain clued server — it has no workspaces and no app to enter text in; its clients get 404 and apply nothing.
- Enricher lists for one repository — enrichment runs on the server for an account.
- The VS Code extension showing or editing the values.
- Today's pull per account and the workspace policy — unchanged, also that an environment variable overrides an enforced key on the client and that no policy enforces `captureLinks`.
- Earlier versions of a text, or an approval before guidance goes live — the audit log is what exists.
- Pushing a template's text — `primeTemplate` names one the machine has.
- Settings for a team inside a workspace.
- The guidance block for agents without hooks.
