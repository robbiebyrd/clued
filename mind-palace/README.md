# mind-palace — backend plan and story manager

`mind-palace` is a backend-only service for saving, retrieving and monitoring
two kinds of document:

- **Plans** — design and implementation plans (`docs/plans`).
- **Stories** — the issue tracker: bugs, features, improvements, chores and
  tasks (`docs/stories`).

It does not write documents itself: agents, skills and other tools use it to
create them from structured input, read them back, move them through a status
workflow, link them to each other and track progress. Both kinds share one
code base; every operation takes the kind as part of the call (the CLI group,
the HTTP path, the WebSocket `kind` field, the MCP tool prefix), and a store
plugin holds both kinds or neither. More kinds can be added in `kind/`.

Documents are Markdown files with YAML front matter, named
`AAAA-BBB-CCCC-description.md` (sequence, random id, type, slug). The file
format is the canonical representation in every store.

| | Plans | Stories |
|---|---|---|
| Types (default) | `drft`, `dsgn`, `impl` | `bugs` (bug, fix), `feat` (feature), `impr` (improvement, refactor), `chor` (chore), `task` |
| Extra front matter | | `purpose`, `assignee`, managed `started` |
| `links.plans` | `[planId, relation]`; parent, included, depends, blocks | `[planId, relation, [sections]?]`; included, depends, blocks; sections must exist in the plan's `progress` |
| `links.stories` | included, depends, blocks (target need not exist) | parent, included, depends, blocks (target must exist) |
| `links.repo` | `remote`, `local` | plus `pull_request`, `files` |
| `progress` keys | phase/section (`2`, `1.1`), may list `stories` | step at any depth (`2.1.3`) |
| Content the service edits | H1 | H1, `## Acceptance Criteria`, `## Work Log` |
| Completion rules | `complete` sets `completed` | `in_progress` sets `started`; `complete` requires every acceptance criterion checked (`force` does not override); finishing the last step while `in_progress` with all criteria checked auto-completes |
| `update` | lenient | rejects `progress` keys that no longer match a step heading (`UnknownStep`) |
| Default template | overridable, deletable (restores the built-in) | overridable, cannot be deleted |

Both kinds share: `id`, `title`, `type`, `status`, `priority`, optional
`effort`, managed `created`/`updated`/`completed`, the planning fields
below, `links` (`repo`, `specs`, `web`, `stories`, `plans`), `progress` and
the managed `sessions`: the Claude Code sessions that wrote the document,
appended once per session from `CLAUDE_CODE_SESSION_ID` by the CLI and the
MCP server when the `sessionIds` setting allows it (see PROTOCOL.md).
Plan files written with the earlier top-level `plans` key still parse and
are rewritten under `links.plans`.

The planning fields are always written, with an empty value when unset:

```yaml
tags: ["feature", "security"]   # free-form labels, no whitespace, de-duplicated
milestone: milestone_beta       # the milestone the document ships in
due_date: ""                    # calendar dates, YYYY-MM-DD (a timestamp keeps its UTC day)
planned_start: ""
planned_end: ""                 # never before planned_start
order: 0                        # sort position, lower first
assignee: github:robbiebyrd     # stories only, provider:handle; omitted when unset
```

Files written before these fields existed still validate; they gain the keys
on their next write.

## Build

```bash
cd mind-palace
go build -o mind-palace ./cmd/mind-palace
go build -o plan ./cmd/plan && go build -o story ./cmd/story   # optional kind-only binaries
go test -race ./...                                          # in-memory stores only
MIND_PALACE_TEST_MONGODB_URI=mongodb://127.0.0.1:27017 go test -race ./...   # plus the MongoDB suites
```

Requires Go 1.26 (the toolchain is downloaded automatically by `go`). The
`plugin` package tests execute the Claude Code plugin's bash hooks and shim
from the repository root, so they need `bash`, `jq` and `curl`. Release
binaries for darwin, linux and windows are built by the `binaries` matrix and
published by the `release` job of the `Mind palace` workflow on every push to
main that touches the paths it watches (Markdown-only pushes release
nothing): CI bumps the patch version in the manifests itself, a minor or major
bumped by hand in `.claude-plugin/plugin.json` is released as it is, and no
tag is pushed by hand.

## Quick start

```bash
# learn the content layouts and the creation schemas
mind-palace plan template get
mind-palace story template get
mind-palace story schema
mind-palace config                       # both kinds' types, statuses, synonyms, workflow, priorities, efforts

# create documents from JSON matching the schemas (file, - for stdin, or inline JSON)
mind-palace plan create --input plan.json
mind-palace story create --input story.json

mind-palace story list --type bugs --status in_progress
mind-palace story get 0002-a3f           # path, front matter and content
mind-palace story get 0002-a3f --content # raw Markdown

mind-palace story set-status 0002-a3f approved   # synonyms map to primary names (approved → ready)
mind-palace story set-assignee 0002-a3f github:robbiebyrd
mind-palace story set-tags 0002-a3f feature,security
mind-palace story set-milestone 0002-a3f milestone_beta
mind-palace story set-planned 0002-a3f --start 2026-02-01 --end 2026-02-28
mind-palace story list --milestone milestone_beta --tag security --assignee github:robbiebyrd
mind-palace story link-plan 0002-a3f 0023-de3 included --sections 1.1,1.2
mind-palace story set-progress 0002-a3f 1.1 done
mind-palace story criteria 0002-a3f
mind-palace story check 0002-a3f 2                # mark criterion 2 done ([x]); "not_applicable" writes [~]
mind-palace story log 0002-a3f "Fixed the guard; 12/12 tests pass"
mind-palace story validate 0002-a3f
```

The `plan` and `story` binaries run the matching group directly
(`story get 0002-a3f` ≡ `mind-palace story get 0002-a3f`); top-level commands
(`serve`, `mcp`, `sync`, `config`, `stores`, `ops`, `schema`, `call`) pass
through.

Every command prints `{"ok": true, "result": …}` to stdout. Errors go to
stderr as `{"ok": false, "error": {"kind", "message", "problems"}}` with an
exit code per kind:

| Code | Kind | Raised when |
|---|---|---|
| 2 | BadRequest | Bad arguments, unknown operation or kind |
| 3 | ValidationError | The result of a write fails the JSON Schema, or a plan lacks a part its new type requires (problems listed) |
| 4 | NotFound | No document matches the identifier, or a linked plan/story doesn't exist |
| 5 | InvalidTransition | The workflow doesn't allow the status change |
| 6 | ImmutableField | A write tries to change `id`, `created`, `updated`, `started` or `completed` |
| 7 | UnknownSection | A plan progress operation names a section with no numbered heading, or a story's plan link names a section missing from the plan's `progress` |
| 8 | LinkedPlan | `delete` on a plan that other plans or stories link to, without `--force` |
| 9 | Conflict | Duplicate id/template, protected default template, or a sync conflict |
| 10 | StorageError | A store failed |
| 11 | IncompleteCriteria | A story is moved to `complete` while an acceptance criterion is open |
| 12 | UnknownStep | A story progress operation (or `update`) names a step with no numbered heading |
| 13 | UnknownCriterion | A criteria operation names a position that doesn't exist |
| 14 | LinkedStory | `delete` on a story that other stories or plans link to, without `--force` |
| 15 | BlockedByDependency | starting a document while something it `depends` on is unfinished, or completing it while something that `blocks` it is, without `--force` |
| 16 | UnknownCheckbox | `set-checkbox` names an index the content has no checkbox at |

`--format yaml` and `--compact` change the output shape; `--format text`
prints string results (content, templates) raw.

## Operations

Every entrypoint exposes the same operations with the same parameters for
both kinds; the document identifier parameter is named after the kind
(`plan` or `story`; `document` is always accepted) and story progress
operations take `step` where plans take `section`. `mind-palace ops` prints
every operation of every kind with its JSON Schema; `mind-palace call <op>
--kind story --params '{…}'` invokes any of them directly.

| Group | Operations |
|---|---|
| Documents | `create`, `get`, `getFrontMatter`, `getContent`, `list`, `update`, `delete`, `validate` |
| Templates | `getTemplate`, `listTemplates`, `createTemplate`, `updateTemplate`, `deleteTemplate` |
| Fields | `setTitle`, `setType`, `setStatus`, `getTransitions`, `ready`, `setPriority`, `setEffort`, `clearEffort`, `setTags`, `addTag`, `removeTag`, `setMilestone`, `setDueDate`, `setPlannedDates`, `setOrder`, `patchFrontMatter`; stories: `setPurpose`, `setAssignee`, `claim` |
| Links | `addPlanLink`, `removePlanLink`, `addStoryLink`, `removeStoryLink`, `dependencies`, `addSpec`, `removeSpec`, `setWebLink`, `removeWebLink`, `setRepo`, `clearRepo`; stories: `setPlanSections`, `addFile`, `removeFile` |
| Progress | `getProgress`, `setProgress`, `removeProgress`; plans: `addProgressStory`, `removeProgressStory` |
| Criteria and work log (stories) | `getCriteria`, `setCriterion`, `addCriterion`, `removeCriterion`, `appendWorkLog` |
| Checkboxes | `setCheckbox`: any `[ ]`/`[x]`/`[~]` item of the content by its 1-based index, guarded by its text and the checkbox count (`Conflict` when either changed) |
| Storage | `sync`, `getConfig`, `getSchema` |

An identifier is a document id (`0002-a3f`) or the path to its file. Plans and
stories have separate id sequences.

Rules that apply to every write:

- The result is validated against the kind's JSON Schema before saving; a write that fails is not saved.
- `updated` is stamped on every write; `id` and `created` are set once by `create`; `updated`, `started` and `completed` have no setters.
- Content (below the front matter) changes only through `update`, `setCheckbox` and, for stories, the acceptance-criteria and work-log operations; front matter only through the setters.
- `update` with `expectedUpdated` (`--expected-updated`), the `updated` the caller read, is a `Conflict` that writes nothing when the document changed since; without it the content is replaced whatever happened in between.
- The content's H1 always matches `title`.
- Synonyms and labels are accepted for type, status, priority and effort and stored as their primary value (`refactor` → `impr`, `approved` → `ready`, `P1` → `1`, `Medium` → `M`).
- `tags` are trimmed and de-duplicated and may not contain whitespace; `due_date`, `planned_start` and `planned_end` accept any timestamp form and are stored as `YYYY-MM-DD`; `planned_end` may not be before `planned_start`; `order` is an integer; `assignee` is `provider:handle` without whitespace and only stories have it. `list` filters on `tag`, `milestone` and (stories) `assignee`.
- `create` seeds `progress` with `pending` for every numbered heading the body declares (unless `progress` is given).
- Reaching `complete` sets `completed` (and overwrites it on a later return); reaching `in_progress` sets `started` on stories. Neither is cleared by moving away, and both are omitted from the front matter until first set. Moving to `archived` moves the file into `archive/`; leaving it moves the file back.
- Timestamps are RFC 3339 UTC with millisecond precision (`2026-09-09T14:07:05.352Z`). RFC 3339 in any zone or precision, `YYYY-MM-DD HH:MM:SS UTC` and `YYYY-MM-DD` are accepted on input and normalised.
- Ids are always the full `AAAA-BBB` form; a short sequence part (`001-abc`) is zero-padded.
- `delete` refuses while any plan or story links to the document (unless forced); prefer `setStatus archived`.
- Dependencies are enforced: a document cannot move to `in_progress` while a plan or story it `depends` on is unfinished (not complete, rejected or archived), nor to `complete` while that holds or a document whose `blocks` link names it is unfinished (`BlockedByDependency`, exit 15, listing them; `force` overrides). A story whose last step completes stays in progress while one is open. `ready` lists the documents that can start now, by priority, order and id; `dependencies` lists what holds one up.
- `claim` (stories) sets the assignee and starts the story in one write, so parallel agents never take the same work: another assignee's story is a `Conflict` (unless forced) and the holder's own claim changes nothing. Claims are serialised in the process and, on the file store, across processes by a lock file under the system temp directory.

## Entrypoints

```bash
mind-palace serve --addr 127.0.0.1:8087   # HTTP/REST + WebSocket + MCP (Streamable HTTP)
mind-palace mcp                           # MCP over stdio
```

### HTTP/REST (`/api/v1`)

- `POST /api/v1/{plans|stories}/ops/{op}` with the operation's JSON parameters as the body (any operation); `GET` works for read-only ones with query parameters. `GET /api/v1/{plans|stories}/ops` lists the kind's operations; `GET /api/v1/ops` lists both.
- Resource routes per kind: `GET|POST /plans`, `GET /plans/{id}`, `GET /plans/{id}/front-matter|content|transitions|progress|validate` (stories also `/criteria`), `PUT /plans/{id}/content`, `PUT /plans/{id}/status`, `PATCH /plans/{id}`, `DELETE /plans/{id}?force=1`, `GET /plans/templates`, `GET|PUT|DELETE /plans/templates/{id}`, `GET /plans/schema`; the same under `/stories`.
- `GET /config`; `/ops/{op}`, `/templates…` and `/schema` without a kind are shortcuts for plans.
- `GET /api/v1/events?kind=story&ids=0002-a3f` streams events as Server-Sent Events (`?plans=…` / `?stories=…` are shortcuts; no filter streams every kind).
- `GET /health`.

Responses use the same `{"ok": …}` envelope as the CLI; error kinds map to 400/404/409/500.

### WebSocket (`/ws`)

```jsonc
→ {"id": 1, "kind": "story", "op": "get", "params": {"story": "0002-a3f"}}    // kind defaults to plan
← {"id": 1, "kind": "story", "ok": true, "result": {…}}
→ {"id": 2, "op": "subscribe", "params": {"stories": ["0002-a3f"]}}         // or {"kind": "story", "ids": [...]}; omit both for every document
← {"id": 2, "ok": true, "result": {"subscribed": true, "kind": "story", "all": false, "ids": ["0002-a3f"]}}
← {"event": "story.updated", "kind": "story", "documentId": "0002-a3f", "operation": "setStatus", "document": {…}, "at": "…"}
→ {"op": "unsubscribe"}                                                      // or {"params": {"ids": [...]}}
```

A connection subscribes to one kind at a time (or to every kind without ids).

### MCP (`/mcp`, or stdio)

- One tool per operation and kind: `plan_create`, `story_setStatus`, … (`sync` and `getConfig` are shared; `--mcp-tool-prefix` adds a prefix to everything).
- Resources `plan://<id>`, `story://<id>` (Markdown) and `…/json`; subscribe to them for `resources/updated` notifications.
- `watch` tool: blocks until one of the given documents changes (`kind` + `ids`, or `plans` / `stories`) or a timeout passes, and returns the events.

Claude Code registration example (`.mcp.json`):

```json
{ "mind-palace": { "command": "mind-palace", "args": ["mcp"] } }
```

`mcp` and `serve` also expose the session tools; pass `--no-session-tools` when
another server (for example `session mcp`) already provides them.

`mcp --tools core` (or `MIND_PALACE_MCP_TOOLS=core`) serves only the core
operations (reading and writing documents, the workflow, criteria, progress,
links, the ready queue) and leaves the inlined creation schema out of
`<kind>_create`: 54 tools and about 31 KB of `tools/list`, against 106 tools
and about 83 KB for `full`, the default. The plugin serves the core tier;
every operation stays available through the CLI, HTTP and `--tools full`.

### Review and hooks

```bash
mind-palace review                          # plans whose stories are all complete, stories whose steps and criteria are all done, still open
mind-palace hook run --agent claude-code    # every synchronous hook: reads the hook JSON on stdin, runs the listeners of the event (write guard, peer guard, stop guard, status review, the settings of Clued Cloud, prime), prints the agent's reply
```

`review` reports documents whose work is finished while their status is still
open (`Palace.Review`): a plan is listed when it has at least one story (in
`links.stories`, on its progress entries or linking back to it through
`links.plans`) and every one of them is `complete`; a story when every step is
complete and no acceptance criterion is open. Complete, archived and rejected
documents are skipped. The `hook` commands print the JSON Claude Code expects
rather than the usual envelope; the `stop-guard` rules are in `hookguard`.

## Configuration

`mind-palace` looks for `--config`, then `$MIND_PALACE_CONFIG` (or the older
`$PLAN_CONFIG`), then `mind-palace.config.yaml` (`.yml`, `.json`,
`.mind-palace.yaml`, `.mind-palace.json`, or the older `plan.config.*` /
`.plan.*` names) in the working directory, then in each parent directory up
to your home directory (outside your home directory only the working
directory is searched); the nearest readable file wins. Relative `dir` values
and file-store directories are anchored to the config file's directory. Every
list replaces the default when given; see `mind-palace.config.example.yaml`.
Three more top-level keys belong to remote mode: `remote.project` (the
project slug on the clued server, instead of the one derived from the git
origin), `codeSync` (`false` opts the repository out of code sync whatever
the machine's `config.json` says; it never turns it on) and `github`
(`branches`: `active`, `default` or `all`; `activeDays`; `maxBranches`, the
GitHub App sync's branch policy). `sessionIds` (`auto`, `always` or `never`)
says when a write records its session's id in the document;
[Session ids in documents](../docs/plans-and-stories.md#session-ids-in-documents)
explains it.

```yaml
plans:
  dir: docs/plans             # archived plans go to docs/plans/archive
  types:                      # default: drft, dsgn, impl
    - {name: rfc, label: RFC}
  statuses:                   # primary name, label and synonyms (pending is required)
    - {name: pending, label: Pending, synonyms: [new, draft, todo]}
  workflow:                   # allowed transitions
    pending: [validated, blocked, rejected]
  priorities:
    - {value: "1", labels: [P1, Critical]}
  efforts:
    - {name: M, labels: [Medium], points: 5}
stories:
  dir: docs/stories
  types:                      # default: bugs, feat, impr, chor, task (with synonyms)
    - {name: bugs, label: Bug, synonyms: [bug, fix, defect]}
storage:
  - {name: file, kind: file}
  - {name: db, kind: postgres, options: {dsn: "postgres://…"}}
server:
  addr: 127.0.0.1:8087
```

The pre-mind-palace top-level keys (`plansDir`, `types`, `statuses`,
`workflow`, `priorities`, `efforts`) still apply to plans. The JSON Schemas'
enumerations are rewritten from the configuration, so `mind-palace schema
--kind story` always reflects the configured types, statuses, priorities and
efforts.

## Storage

Writes fan out to every enabled store; reads come from the first one (the
primary). File storage is the only plugin enabled by default and can never be
disabled: a `storage` list that omits the file entry or sets it `enabled:
false` is rejected at load time. Every plugin stores both kinds: documents
are keyed by kind and id, templates by kind and template id. If a secondary
copy fails, the primary write stands, the command succeeds with a `warning`,
and `mind-palace sync` reconciles.

| Kind | Options | Notes |
|---|---|---|
| `file` | `plansDir`, `storiesDir` (`dir` is an alias of `plansDir`) | Markdown files; `archive/` and `templates/` subfolders under each root |
| `sqlite` (`sqlite3`) | `dsn` (default `docs/mind-palace.sqlite`, next to the plans dir), `tablePrefix` (default `mp_`) | tables `mp_plans`, `mp_stories`, `mp_templates`; pure Go driver |
| `postgres` (`postgresql`, `pgx`) | `dsn`, `tablePrefix` | |
| `mysql` (`mariadb`) | `dsn`, `tablePrefix` | |
| `clickhouse` | `dsn`, `tablePrefix` | ReplacingMergeTree tables |
| `mongodb` (`mongo`) | `uri`, `database` (default `mind-palace`), `collection` prefix (default `mp_`) | |
| `firestore` | `project`, `database`, `collection` prefix (default `mp_`) | Application Default Credentials; honours `FIRESTORE_EMULATOR_HOST` |
| `webdav` (`dav`) | `url` (required), `plansPath` (default `plans`), `storiesPath` (default `stories`), `username`, `password` or `token`, `timeout` (default `30s`) | Markdown files in a WebDAV folder (Nextcloud, ownCloud, mod_dav, a NAS) with the file store's layout under each path; credentials may also come from the URL's userinfo or `MIND_PALACE_WEBDAV_USERNAME` / `_PASSWORD` / `_TOKEN`; missing folders are created on first use |
| `clued` | `url`, `token`, `project` (all required), `caFile`, `insecure` | plans and stories on a clued server (`store/remotestore` over `server/storeapi`); `clientcfg` adds it as the `clued-server` store from the plugin's `config.json`, so it is not written by hand |
| `memory` | | in-process, for tests |

Databases created by the earlier `plan` tool (tables `plan_plans`,
`plan_templates`) are not migrated: point `tablePrefix` / `collection` at a
fresh prefix and `sync` from the file store.

```bash
mind-palace sync --from db --to file --on-conflict error|skip|overwrite
```

`sync` copies plans, stories and templates. `error` stops at the first
document that differs, `skip` reports the conflicts and copies the rest,
`overwrite` makes the target match the source.

New plugins implement `store.Store` and register a factory with
`store.Register(driver, factory)`; `store/storetest` is the conformance suite
they must pass (it exercises every kind).

## Templates

Content is rendered from a Go `text/template` over the structured `body`
(`mind-palace plan template get` prints the plan default — Summary / Part 1 —
Design / Part 2 — Implementation; `mind-palace story template get` prints
the story default — Problem Statement / Steps / Acceptance Criteria / Files /
Proof / QA / Work Log). Templates are kept per kind:
`mind-palace story template create <id> --content t.md` adds alternatives,
selected with `create --template <id>`. Updating `default` overrides the
built-in; for plans, deleting the override restores it, while the story
default cannot be deleted (a story template must keep the Problem Statement,
Steps, Acceptance Criteria and Work Log sections the service reads).

## Sessions

Native memory lives in `session/summary` (the note of each session, made
by an engine from its activity timeline) and `session/memory` (the day,
recent and monthly archive roll-ups, notes, handoffs and the pinned note,
the budgeted bundle the prime report injects, Markdown editing, JSONL
export and import). Every record is a `MemorySaved` hook event keyed by
`memory.id` and filed under `memory.project`; `mind-palace session memory
…`, the `remember`, `forget_memory` and `search_memory` tools and
[docs/memory.md](../docs/memory.md) describe it.

`mind-palace` also holds the clued session capture: the Claude Code plugin's
hook events and transcripts are mirrored into MongoDB and queried through the
`session` group, with no Node runtime involved. `go test ./...` runs the
session tests against an in-memory store; the MongoDB-backed ones run only
when `MIND_PALACE_TEST_MONGODB_URI` points at a MongoDB.

**Config.** `~/.claude/plugins/data/clued/config.json` (override with
`session --config`). Keys: `mongoUrl` (default `mongodb://localhost:27018`),
`dbName` (`claude_sessions`), `port` (`8085`), `projectsDir`
(`~/.claude/projects`), `fileHistoryDir` (`~/.claude/file-history`),
`disabledEnrichers`, `enabledEnrichers` (switches on enrichers that ship
disabled, such as `privacy-redact`), `claudeAppConfigPath` (the Claude app
config the account id is read from) and `devRepoPath` (read by the
plugin's `scripts/clued` shim, not by the binary). `walPath` is the write-ahead
log (default `events.wal` next to the config file; in a folder that you can
write to, for the files beside it; an absolute path or
`~/…`, a relative one is ignored). Environment variables override the file:
`CLUED_MONGO_URL`, `CLUED_DB_NAME`, `CLUED_PORT`, `CLUED_PROJECTS_DIR`,
`CLUED_FILE_HISTORY_DIR`, `CLUED_CLAUDE_APP_CONFIG_PATH`, `CLUED_WAL_PATH`.
The other keys (`socketPath`, `otlpPort`, `statusLine`, `codexCapture`,
`codexSessionsDir`, the `server*` keys below, `primeOnStart`,
`primeTemplate`, `peerGuard`, `cloudContext`, `modelPrices`, `redactAtCapture`,
`redactPatterns`, `excludePaths`, `captureContent`, `captureLinks`, `ticketProjects`, `codeSync`,
`codeSyncMaxFileBytes`, `codeSyncExclude`, `retentionDays`, `otelEndpoint`,
`otelHeaders`, `memory`, `planReview`), each with its `CLUED_*` override, are listed in
PROTOCOL.md.

**Commands.**

```bash
mind-palace session find [--project-path re] [--git-origin re] [--query re] [--limit n]
mind-palace session links [session] [--add ref [--kind k] [--title t]] [--remove ref]
mind-palace session search-commands <pattern> [--session id] [--git-origin re] [--limit n]
mind-palace session search <words…> [--session id] [--git-origin re] [--project re] [--limit n]
mind-palace session usage [--by session|model|day] [--session id] [--git-origin re] [--project re] [--since day] [--until day] [--limit n]
mind-palace session context <session>
mind-palace session full <session>
mind-palace session transcript <session> [--offset n] [--limit n]
mind-palace session restore <session> [--project-path p] [--projects-dir d] [--codex-sessions-dir d]
mind-palace session backfill                    # Claude Code's transcripts under projectsDir
mind-palace session backfill --codex            # Codex's rollout files under codexSessionsDir instead
mind-palace session daemon [--addr host:port]   # capture (POST /event, /publish) on <config dir>/daemon.sock; live events on 127.0.0.1:8085; Claude Code's OTLP export over TLS on 127.0.0.1:8087
mind-palace session status                      # what the daemon says of its Codex capture: sessions without hooks, files not stored further
mind-palace session mcp                         # session tools only, over stdio
mind-palace session whoami                      # remote mode: the token's name, account and projects, and this folder's project
mind-palace hook run --agent claude-code --background   # run by the async hooks: capture one event (local: the daemon; remote: the server, the transcript delta, the code sync) and warm the context cache
mind-palace session code-sync [--full] [--dry-run] [--path DIR]   # remote mode: sync a worktree's code now, no budget
mind-palace session code-sync status [--path DIR]                 # the local code sync state per worktree
mind-palace server run [--addr] [--tls-cert --tls-key | --behind-proxy] [--code-store mongo|memory|off] [--graph redis://…|memory]   # the clued server
mind-palace server graph rebuild|status <project>… [--check [--repair]]  # the code graphs of a running server's projects
mind-palace server token create|list|revoke|grant                        # its bearer tokens
mind-palace server init [--runtime] [--host] [--force] [--new-ca] [--falkordb-image]   # the container stack under ~/.clued-server
mind-palace server trust [--remove] [--dry-run]                          # trust the stack's CA on this machine
```

**Remote mode.** With `serverUrl` and `serverToken` set (env
`CLUED_SERVER_URL`, `CLUED_SERVER_TOKEN`; optional `serverCaFile`,
`serverInsecure`), the client keeps no MongoDB and runs no daemon: the
session store is `session/remotesession` over a clued server, each hook runs
`hook run --background` (`session/ingest` plus `session/catchup`, state under
`<config dir>/catchup/`, failures in `hook.log`) and, with `codeSync` on,
`session/codesync` (state under `<config dir>/codesync/`), and the plan and story
services opened through `clientcfg` add the server as the `clued-server`
store (secondary, or primary for a project a clued cloud workspace shares,
listed by `GET /api/v1/me/workspaces`: reads, `If-Match` writes and claim
leases then go to the server, and a hand edit of a file is pushed to the
server before the next operation on that document reads it, see
PROTOCOL.md 7.4). `server run` serves `server/sessionapi`, `server/storeapi`,
`server/codeapi` (with a code store, `--code-store`; its graph read routes
and the `codeindex` indexer with `--graph`) and `/api/v1/whoami` behind
`server/auth`. The repository README's "Remote mode"
section and `docs/server.md` describe setting it up.

The daemon stores each `POST /event` (store writes happen off the request
path), and on the first event of a session starts tailing its transcript and
watching its subagent files, tool-result blobs and file-history backups. It
only tails transcripts under `projectsDir`, requires session ids to be a
single path element, rejects browser-originated requests and caps bodies at
16 MiB. Events the plugin's hook could not deliver are appended to the
write-ahead log and replayed at start and every 60 seconds. Every document
is stamped with the Claude account id (from `claudeAppConfigPath`, or
`unknown`) and the host (hostname, user, platform, release, architecture,
primary IP and MAC); queries and restores are scoped to the account.

The enrichment loop runs every 5 seconds over the enrichers in
`session/enrichers` (eight on `hook_events`, eighteen on `transcript_lines`,
plus `embedding` when an embedder is configured; `privacy-redact` and
`privacy-redact-memory` are off unless listed in `enabledEnrichers`) and stores results under
`enrichments.<name>`. Documents an enricher does not apply to are marked
skipped so they leave its queue; transient write failures are retried; a
panicking enricher is recorded, not fatal. Restore writes only under the
projects and file-history directories and produces equivalent JSON whose key
order may differ from the original file.

**MCP tools.** `find_sessions`, `get_session_context`, `get_full_session`, `session_links`,
`search_commands`, `search_memory`, `file_history`, `find_errors`, `get_limits`,
`get_activities`, `get_digest`, `search_transcripts`, `usage`, `read_transcript`, `get_lines`, `restore_session`, `export_session`, `forget_session`, `remember`, `forget_memory`, `prime_context`
(the context collector's report for a `cwd`; see `mind-palace context --help`),
`render_context` (a context template filled for a `cwd`) and
`list_context_templates` (the templates in effect; see
`docs/context-templates.md`),
plus `search_semantic` when the tools are given an embedder
(`sessionmcp.Tools.Embedder`, `server.CluedOptions.Semantic`): the port is
`session.Embedder`, `session/embed/voyage` the Voyage AI adapter and
`enrichers.Embedding` the enricher that stores the vectors. In remote mode,
when the server indexes the project, `code_search`, `code_symbol`,
`code_neighbors`, `code_outline`, `code_context` and `code_impact` are
listed too
(`session/sessionmcp/code_tools.go` over `code/remotecode`; see
`docs/code-graph.md`).
`session mcp` serves just these; `mind-palace mcp` and `mind-palace serve`
expose them next to the plan and story tools.

**Store layout.** The `session` package defines the store interface;
`session/mongosession` is the MongoDB implementation (collections `sessions`,
`hook_events`, `transcript_lines`, `subagent_lines`, `blobs` and the
`session_full` view, as the TypeScript plugin created them) and
`session/memsession` the in-memory one used by tests. Besides the queries
the tools use, the port has hourly aggregates for analytics
(`ActivityCounts`, `ErrorCounts`, `LimitBuckets` over a `CountQuery`) and
`SearchVectors` for semantic search; the remote adapter answers
`ErrUnsupported` for those. `daemon`, `tail`,
`backfill`, `enrich`/`enrichers`, `query`, `restore`, `wal`, `gitinfo`,
`hostinfo` and `sessionmcp` sit on top of it.

## Layout

| Package | Responsibility |
|---|---|
| `kind` | The document kinds (plan, story) and the behaviour flags that differ between them (`Reviewable`, set for plans: other AI models can review the document) |
| `model` | Document, front matter, links, progress types; YAML/JSON tuple forms; normalisation |
| `config` | Per-kind defaults, config file loading, synonym/label normalisation, workflow |
| `schema` | Embedded JSON Schemas (`plan.schema.json`, `story.schema.json`), configuration patching, validation |
| `markdown` | Front matter split/render, numbered headings, H1 sync, acceptance criteria and work log sections |
| `render` | Content templates and the body types of each kind |
| `service` | `Palace` (one `Service` per kind over a shared store), every operation and its rules; typed errors |
| `ops` | Per-kind operation registries shared by all entrypoints |
| `store` | The storage plugin interface (every kind or none, the kind a parameter of each call), the plugin registry, the fan-out `MultiStore` that keeps every enabled copy up to date, and sync |
| `store/storetest` | The conformance suite every storage plugin passes |
| `store/filestore` | Storage plugin `file`, the default and only one enabled by default: Markdown files under `docs/plans` and `docs/stories`, archived documents under `archive/` |
| `store/memstore` | Storage plugin `memory`: the reference implementation of `store.Store` and the service's test double |
| `store/mongostore` | Storage plugin `mongodb` (`mongo`): one collection per kind plus templates, under a collection prefix |
| `store/sqlstore` | Storage plugins `sqlite`, `postgres`, `mysql` and `clickhouse` (aliases `sqlite3`, `postgresql`, `pgx`, `mariadb`) through `database/sql`: one table per kind, the indexed scalars beside the canonical Markdown, which is parsed on read |
| `store/firestorestore` | Storage plugin `firestore`: Google Cloud Firestore, one collection per kind plus templates |
| `store/webdavstore` | Storage plugin `webdav` (`dav`): the file store's layout in a WebDAV folder (Nextcloud, ownCloud, Apache `mod_dav`, a NAS share) |
| `store/remotestore` | The `clued` storage plugin: plans and stories on a clued server, one project per store instance, over `remote` against `server/storeapi` |
| `events` | In-process event bus (filter by kind and id), and the open event protocol: the CloudEvents `CloudEvent` envelope (`cloud.clued.` types, `cluedseq`, `cluedepoch`, `cluedtopic`, `cluedpayload` full/preview/notice, 16 KiB `MaxFullBytes`), the type catalogue (`catalog*.go`; `Types`, `Lookup`; the types of PROTOCOL.md section 7.15), the embedded JSON Schemas under `schemas/v1/` (one per type plus `envelope.json`, `$id` = `dataschema`; `Schema`, `ValidateEvent`), goldens under `testdata/golden/`, the hub with its ring (10 000 events and 32 MiB), per-stream queue (256), viewers, routes and resume (`Hub`, `HubOptions`, `Stats`; `SingleTenant` only for `serve`), `Bridge` from the legacy bus and `HTTPPublisher` for local writers; a new type is a catalogue row, schema, golden, AsyncAPI message and PROTOCOL.md row in one commit |
| `events/eventstest` | The event protocol's conformance suite: `Check` against any server URL and token (REST writes, WebSocket and SSE, tickets, schemas, seq, resume, account isolation), `Run` for Go tests; `mind-palace events conformance` |
| `code` | Collected code: the model (`Blob`, `Entry`, `Worktree`, `Change`, `SessionSeen`), the `code.Store` port (writes, plus the reads only tests and the indexer use), the validators (`ValidPath`, `ValidSHA256`, `ValidGitOID`, `ValidWorktreeID`, `ValidRef`) and the `Canonical*` copies stores put into query filters |
| `code/codetest` | The conformance suite every `code.Store` passes (`codetest.Run`) |
| `code/memcode`, `code/mongocode` | The in-memory and MongoDB code stores (`<prefix>code_blobs`, `code_trees`, `code_worktrees`, `code_changes`, `code_events`, `code_counters`; transactional commits on a replica set, idempotent ordered writes otherwise) |
| `code/remotecode` | `code.Store` over a clued server's `server/codeapi` routes for the collector, with typed refusals (`ErrUnsupported`, `ErrForbidden`, `ErrConflict`, `ErrTooLarge`, `ErrQuota`) and `Capabilities`; the client of the graph read routes (`Search`, `Symbol`, `Neighbors`, `Outline`, `Context`; `ErrUnavailable`, `ErrUnknownSession`) |
| `codefilter` | What of a repository may leave for the code store, file by file (`Decide`: skip, metadata only, content): `codeSyncExclude`, `excludePaths`, the built-in deny list of secret files (`Denied`), the size cap and binary detection; shared by the client collector and the server-side GitHub sync |
| `codeparse` | One file version to its facts (`Facts`: symbols, imports, unresolved references, chunks): `Detect` (extension, filename, `.h` by content and neighbours), the tree-sitter `Engine` on gotreesitter (pure Go, no cgo) with one `queries/<lang>/profile.yaml` and `tags.scm` per language and its grammars registered in `grammars/` (`queries/README.md` lists the captures and the files a language adds), structural chunks (≤ 1,500 tokens, signature repeated), `MarkdownFacts` and `TextFacts` (60-line windows), the 2 s parse timeout, the `Cache` port keyed by SHA-256 and facts version (`Cached`, `NewMemoryCache`); a language is its profile, `tags.scm`, grammar file and goldens in `testdata/<lang>/` |
| `codeparse/grammars` | The registry of the tree-sitter grammars `codeparse` parses with, one file per language registering its grammar in an `init` function |
| `codeparse/mongocache` | The MongoDB parse cache (`code_parses`, facts stored as their JSON, lazy invalidation by version, optional TTL) |
| `codegraph` | The code graph port: `Opener`, `Graph` (`ApplyFile`, `RemoveFile`, `SetHidden`, `PutEdges`, `DropLayer`, `Drop`, and the reads `FindSymbols`, `Symbol`, `Neighbors`, `Outline`, `SearchText` over a `View`), the schema (labels, edge types, confidences, indexes), layer ids and `hiddenBy` visibility (`base`, `branch:<ref>@<commit>`, `wt:<worktree>:<ref>`) |
| `codegraph/memgraph`, `codegraph/falkor` | The in-memory graph and FalkorDB over the Redis protocol (own client, standard library, constant Cypher with parameters, one graph per namespaced key); both pass `codegraph/codegraphtest` (FalkorDB with `MIND_PALACE_TEST_FALKORDB_URL`) |
| `codeindex` | The indexer `Service`: replays each project's `code.Store` change log in batches under a lease and cursor (`MemCursors`, `MongoCursors`: `code_index_cursors`), selects the base, branch layers and session overlays (`Select`, `Diff`), writes files through an `Applier` (`FileApplier`, `NewResolver`), drops idle overlays, `Rebuild`, `Purge`, `Status`, `Check`/`RunChecks`; run by `server run --graph` and `server graph rebuild\|status`; the resolver engine is `resolve.go`, one rule set per language family in `resolvers/` |
| `codeindex/resolvers` | One rule set per language family (`Resolver`: package keys, import scopes, visibility), registered from `<family>.go`; the engine in `codeindex/resolve.go` walks the scopes and writes edges with a confidence |
| `eval/codesearch` | The evaluation of the code graph tools: tasks and ground truth (`tasks.yaml`), the pinned corpus (`corpus.yaml`), the three arms, the runner reading tokens, turns and tool calls from clued's capture, scoring and the report; `scripts/eval-codesearch.sh` runs it (`CLUED_EVAL=1`); the loader and scorer run on every `go test`, only the paid run needs the switch |
| `ghapp` | GitHub App plumbing on the standard library: `App` (RS256 JWT, `InstallationToken` cached until five minutes before expiry, `InstallationClient`, `AppClient`), `Verify`/`Sign` for `X-Hub-Signature-256` (HMAC-SHA256, `hmac.Equal`, `MaxWebhookBody` 25 MiB), a read-only REST `Client` (installations, repositories, branches, open pulls, compare, trees, blobs, contents) with retries, `APIError` (`RateLimited`, `RetryAfter`) and `RateLimit`, and typed webhook events (`ParseEvent`); never logs a key, token or payload |
| `ghapp/ghapptest` | An in-process fake GitHub over `httptest` with real git object ids: installations and tokens, repositories, branches, truncated trees, blobs, compare, contents, open pulls, injected failures and signed webhook deliveries |
| `ghsync` | The GitHub App sync: `Service` (`Handle`, `Work`, `RunOne`, `Reconcile`, `EnqueueImport`, `SyncDocs`) over the `Claims`, `Jobs` (`NewMemJobs`) and `StateStore` (`NewMemState`) ports; pushes, full imports, branch deletes and the nightly reconcile into the GitHub-backed worktree `gh_<repository id>` (clean, pushed entries with GitHub's blob ids, `codefilter` and redaction on the server), the branch policy (`BranchPolicy`, `EffectivePolicy`, `ParseRepoConfig` for `github.*`), plans and stories from the default branch (`store.ConflictNewer`, archive on delete) and the activity log (`ActivityEvents`, `AppendActivity`); see `docs/github-app.md`; the host (Clued Cloud) owns the webhook, claims and namespaces |
| `server` | Puts the network entrypoints (HTTP/REST, WebSocket, MCP Streamable HTTP) on one `http.Handler`, and the clued server (`server/clued.go`, `mind-palace server run`) |
| `server/httpapi` | The plan and story services over HTTP/REST: every operation as `POST /api/v1/{plans\|stories}/ops/{op}`, resource-style routes for the common reads and writes, the `{"ok": …}` envelope |
| `server/ws` | The plan and story services over WebSockets: JSON requests and responses with an `id`, and a stream of document events once subscribed |
| `server/mcpserver` | The plan and story services as an MCP server (Streamable HTTP and stdio): one `<kind>_<op>` tool per operation, `sync` and `getConfig` once, documents as subscribable `plan://` and `story://` resources, and the `watch` tool |
| `server/device` | The device-code login: `Start` and `Poll` for a client without a token, `Approve` and `Deny` by a holder of a token, which mints the client's token under the approver's account; pending requests live in memory and expire; `session login` on a new machine, `server device approve` on a linked one; the routes are in `server/device_routes.go` |
| `server/auth` | Bearer tokens for the clued server: hashed token file managed by `server token`, constant-time compare, mtime reload, 401/403 in the httpapi envelope; `server token create\|list\|revoke\|grant` manage the file, the principal rides on the request context |
| `session/sessionevents` | The `session.Store` decorator that publishes the session-derived events (`session`, `hook`, `transcript`, `memory`, `limits`, `usage`, `context`) after each successful write, inside redaction; the daemon, `server run` and local commands (through `POST /publish`) pass it a hub |
| `code/codeevents` | The `code.Store` decorator that publishes `code` and `github` events after each successful write; client-worktree events are the owner's, GitHub-backed ones shared |
| `server/tickets` | Short-lived, reusable event tickets (`POST /api/v1/events/ticket`) for browsers' WebSocket and EventSource that cannot send `Authorization` (5 min, in memory) |
| `server/eventstream`, `server/eventstream/ssetest` | The topic-mode subscription and SSE transport shared by `/ws`, `GET /api/v1/events` and the MCP `watch` tool; `ssetest` reads an SSE response the way EventSource does, for tests; `Subscribe` takes at most 32 projects |
| `server/sessionapi` | The `session.Store` port over HTTP (`/api/v1/session/…`), every route scoped to the token's account |
| `server/storeapi` | The `store.Store` port over HTTP (`/api/v1/projects/{project}/store/…`); the raw document transport behind `store/remotestore`, with `ETag`/`If-Match` preconditions (412), an optional `BeforePut` hook and the 30 s document lease (`…/{id}/lock`, `…/unlock`) |
| `server/codeapi` | The write-only code transport under `/api/v1/projects/{project}/code/` (`manifest`, `blobs/{sha256}`, `worktrees/{id}`, `…/changes`, `…/sessions/{session_id}`, `capabilities`): hash verification, inline validation, owner and session stamped from the token, another account's worktree answered as unknown (404), and the composer's `BeforeWrite` refusals (403 `forbidden`, 413 `quota`); and the graph read routes under `…/code/graph/` (`MountGraph`: `search`, `symbol`, `neighbors`, `outline`, `context`), resolving the caller's own view, token-capped, `ready`/`indexing`/`empty`, 503 `unavailable`; served with `server run --code-store` (`CLUED_SERVER_CODE_STORE`, `mongo` by default and in the `server init` stack) and `--graph` (`CLUED_SERVER_GRAPH`); the agent tools over the graph routes are `session/sessionmcp/code_tools.go` |
| `server/projects` | Project slugs derived from a git origin and one `store.Store` per project built from the server's storage definitions (`github.com__owner__repo`) |
| `server/stack` | The container stack `mind-palace server init` generates (nginx front-end, clued server, MongoDB, FalkorDB with its generated password in 0600 `falkordb.password`, `falkordb.env` and `graph.env`) as a Docker Compose file or, for Apple Containers, as start and stop scripts with a launchd agent; its nginx and storage configs, a private name-constrained CA with a server certificate, the first token, and the trust-store plan behind `server trust`; under `~/.clued-server`: `mongo:8`, `--runtime` (`auto` picks compose when docker is installed), `stack.json` |
| `remote` | The HTTP client the remote adapters share: base URL, bearer token, CA file, the plain-`http://`-off-loopback refusal, envelope decoding into typed errors |
| `clientcfg` | Opens the plan and story services as the client does: the repository's config plus, in remote mode, the `clued-server` store as a secondary store, or as the primary for a shared project (`Remote.Shared`, from `GET /api/v1/me/workspaces`); resolves the project slug (`remote.project`, git origin, directory name) |
| `internal/realpath` | A folder of this machine without its symlinks, for the rule of `excludePaths`: each answer is kept for a second, and a file system that does not answer holds nobody up for more than half a second |
| `timescale` | The factor on the time budgets of a hook run: 1 in every build, 20 in the binary the `plugin` tests build with the tag `clued_test_timescale`, so that a slow machine fails none of them |
| `repovis` | Learns whether the repository a folder is in is private, public or unknown from its git remotes (`gh repo view`, 2 s at most) and keeps the answer under `<config dir>/repo-visibility/`; `clientcfg` gives it to `service.WithSession` for `sessionIds: auto` |
| `session` | The domain of the session capture: the documents stored for Claude Code sessions (hook events, transcript lines, blobs), the `Store` port, the enricher registry and the capture configuration (local and remote mode), with the `planReview` settings and their stored API keys (`plan_review.go`); standard library only |
| `session/sessiontest` | The conformance suite every `session.Store` passes; `RunOnly` with `OwnershipCases` runs the cases about one account's writes meeting another's documents over a host's own wrapped store, `RunRestamp` those of a one-person store. `remotetest` puts a store behind the HTTP session API, slow or as an earlier release when a test wants it |
| `session/mongosession` | The MongoDB `session.Store`: collections, indexes and the `session_full` view. An upsert never changes another account's document; `WithRestamp`, for a store with one person's documents (the local daemon and commands), stamps them with the writer's account instead. `CleanOrigins` takes the logins out of the repository addresses of earlier versions; the daemon and `server run` call it when they start |
| `session/memsession` | The in-memory `session.Store`, mirroring the MongoDB adapter's semantics (unique keys, projections, orderings, the `session_full` join); backs the use-case tests |
| `session/daemon` | The long-running local ingest process the hooks post to: stores hook events, tails transcripts and artifacts, stores Codex's rollout files (`codex.go`), drops the hook events of excluded Codex sessions (`codexgate.go`), looks through a Claude Code session's transcript for an excluded folder before it stores the first thing of it (`transcriptgate.go`), keeps on disk which sessions a hook event put into one (`session/exclusion`) and removes what is of no use any more (`markers.go`), replays the WAL, runs the enrichment loop |
| `session/daemonsock` | How local clients reach the daemon: the Unix socket `<config dir>/daemon.sock` (`socketPath`, `CLUED_SOCKET_PATH`; absolute or `~/…`) everywhere but Windows, the dialer that checks the socket file (a socket of the user's, never a symlink) before each dial, the health probe with the TCP port's state (`X-Clued-Tcp`) and the OTLP receiver's (`X-Clued-Otlp`); capture data (`/event`, `/publish`) and `events tail --daemon` never go to the TCP port there, which the daemon answers `403` for the capture routes. The daemon side is `session/daemon/socket.go` (folder rules: only the default config folder is ever tightened; the `daemon.lock` flocks next to the socket and the WAL (folders resolved, so one folder is locked once; an absolute WAL in a folder not writable by everyone), each with a `daemon.pid` (pid and socket) that the hooks stop the daemon by, never by name, waited for while an old daemon stops; umask-077 bind before any goroutine starts; TCP optional when a socket is used, retried every 30 s); `socktest` serves a handler on a socket in tests |
| `session/daemonstart` | Starts the daemon from a hook when none answers (the `daemon-start` listener of a Codex session start; `ForCodex` says when): the binary through the launcher `bin/clued-hook --locate`, `daemon.binary`, the stop of a daemon started from another binary or before the binary was last built, by its pid rules (`daemon.pid`, else the `lsof` listener holding no `daemon.lock`, checked with `ps -ww` to be the user's `mind-palace session daemon`), the detached `session daemon` with its output added to `daemon.log`, and `daemon.start.lock` so starts that run at once launch one |
| `session/tail` | Polling line tailer, directory change watcher and the session artifact watchers built on them (polling only: fsnotify misses new files on macOS) |
| `session/wal` | The write-ahead log that holds session documents until a store accepts them, shared by several processes: file locks, one replay at a time, event files for writers without a lock (PROTOCOL.md §4.2.1) |
| `session/backfill` | Loads existing transcripts from Claude Code's projects directory, or Codex's rollout files (`codex.go`), into a session store |
| `session/enrich` | The enrichment loop: runs the registered enrichers over stored documents |
| `session/enrichers` | The enrichers themselves (tool, line and intent classifiers, error flag, Bash outcome, edit diff stats, usage, thinking and message stats, skill detection, hook linking, search text, embedding, privacy redaction, …) |
| `session/sidecar` | Reads the records Claude Code writes beside a transcript's messages (titles, slug, permission mode, pull request link, worktree state) and the per-line fields (entrypoint, Claude Code version) into session fields |
| `session/modeltrack` | Keeps a session's model current from assistant lines and status-line samples; a change records a `ModelChanged` event |
| `session/livestate` | Derives a session's live state (working, waiting, ended) from its hook events and records `SessionStateChanged`; hotness is computed from `last_seen` when asked |
| `session/limits` | Turns the status-line JSON into `LimitsSampled` events (context fill, five-hour and seven-day windows, model, cost) and decides which samples are worth storing; behind `mind-palace hook status`, installed as the status line by `register-hooks` when the config sets `statusLine: true` |
| `session/agents/codex` | What the OpenAI Codex CLI records about a session: `Decode`, the `agentline` adapter for a rollout's lines, and `LimitsInput`, which turns a rollout's `token_count` record into the input `session/limits` samples; `rollout.go` stores rollout files for the daemon, the remote relay and the backfill (`Root`, `Capture.Pull`: which session, subagent and `seq` a file's lines go to, and when a file was rewritten); `restore.go` reads what `session/restore` needs of a stored line; `testdata/` holds recordings of codex-cli 0.179.0 and what they show, invented lines for what no recording shows, and the golden records of both |
| `session/structpatch` | Reduces the `structuredPatch` of an Edit, Write, MultiEdit or NotebookEdit result to the line span touched, lines added and removed, and the unified diff |
| `session/gitinfo` | Git facts about a working directory (origin, the URLs of all remotes, branch and, for code sync, worktree root, HEAD, status, files, upstream, unpushed paths, default branch), each a bounded `git -C` call with argv, never a shell |
| `session/hostinfo` | Describes the machine the process runs on |
| `session/query` | The read use cases behind the MCP tools and the CLI: finding sessions, searching commands and transcripts, context, full record, transcript lines, activities, files, usage, telemetry, forgetting |
| `session/restore` | Rebuilds a captured session's transcript, subagent transcripts and blobs in the layout Claude Code reads them from, or a Codex session's rollout files as Codex wrote them (`codex.go`, `files.go`) |
| `session/sessionmcp` | The `clued` MCP tools (session queries, restore, memory, code graph, the prime report), as a standalone server and as a tool provider on the shared mind-palace server |
| `session/digest` | The story of a day or a range: renders the activity timelines as a report and has a model write a short retro, kept as a memory record of kind `digest` |
| `session/summary` | The memory note of one session (`session-summary/<session_id>`, the API Clued Cloud's hosted runner reuses): `Pending`, `Summarize`, `Cached`, `Checkpoint`, the free deterministic `ExtractEngine`, private spans dropped and secrets masked before any engine |
| `session/memory` | Native memory: `Run` (notes, then day, recent and archive roll-ups, idempotent, locked, capped per day with the extract engine as the fallback), `Bundle`, `Remember`, `Forget`, `EditMarkdown`/`ApplyMarkdown`, `Export`/`Import`, `Status`, `ProjectKey`, `StripPrivate`, and the `hosted` engine's client interface; the `extract` (default), `claude` and `hosted` engines; behind `session memory …` and the `search_memory` tool; see `docs/memory.md` |
| `session/otel` | A session as an OpenTelemetry trace (GenAI conventions) sent as OTLP/HTTP JSON to `otelEndpoint` when it ends; each span at most once; run by the daemon, the relay and `session otel-export`; state under `<config dir>/otel/` |
| `session/otlp` | Claude Code's own OpenTelemetry logs received at `/v1/logs` (server and daemon; `/v1/metrics` accepted, not stored): the `api_request`, `api_error` and `tool_result` events of known sessions, with an allow-list of attributes, as `session.OtelEvent`, summed by `get_session_context` |
| `session/otlptls` | The certificate of the daemon's OTLP receiver (local mode): Claude Code's export cannot use the socket, so the daemon serves `/v1/logs` over TLS 1.3 on `127.0.0.1:<otlpPort>` (8087) and its plain port refuses OTLP (`403`), so a process squatting the port while the daemon is down fails Claude Code's handshake; a per-user CA name-constrained to loopback plus a server certificate under `<config dir>/otlp-tls` (0700, keys 0600, symlinks and foreign files refused, renewed 30 days before expiry, flock-serialized), the env Claude Code needs (endpoint and `OTEL_EXPORTER_OTLP_CERTIFICATE`), and `VerifySystem`; Claude Code's exporter trusts the CA only from the system's trust store (or a `NODE_EXTRA_CA_CERTS` it starts with; never from `settings.json`), which `session otlp-trust` fills through `server/stack`'s trust plan; `session otlp-env` prints the env, `hooks/otlp-settings` writes, migrates and removes it in `settings.json` and runs `otlp-trust`, and `check-setup` runs `otlp-trust --check` |
| `session/render` | A session as Markdown or a self-contained HTML page (header, turns, tool calls summarised, results folded, errors marked) |
| `session/export` | `session export` / `export_session` (Markdown, HTML, JSONL, zip; redacted by default) and `session import`; `--raw` skips the redaction; a Codex line keeps its exact text in the JSONL and the zip. An import judges a session as a whole for `excludePaths` before it stores anything of it (`judge.go`) |
| `session/transcriptgolden` | Tests only: the output of every reader of transcript lines over one synthetic session, as golden files (`go test ./session/transcriptgolden/ -update` rewrites them); its `readerTable` names each reader and its goldens |
| `session/agentline` | A transcript line as a neutral record, whatever agent wrote it: `Decode(agent, seq, line)` picks the agent's adapter and never fails. The types are in `agentline/record` (a header and the line's events in the names of ATIF v2.0, clued's own facts in the extension `com.robbiebyrd.clued`), with the reading rules (`ShownRole`, `Text`, `OutputText`) and the part kept beside a line (`Stored`); `agentline/value` reads a line's values for the adapters, whatever types a decoder gave them; `agentline/agentlinetest` (tests only) validates records against ATIF's JSON Schemas and damages lines. What clued shows, searches or counts of a stored line is read through it (`OfDoc`, `LineText`): the enrichers with a consumer, the queries, pages and event excerpts. The enrichers without one still read Claude Code's line and skip any other |
| `session/agentline/linestore` | The `session.Store` decorator that stores each line's record beside it as `agent_line`, made from the masked line (inside `redact`, around `sessionevents`); it counts the lines an adapter could not fully read and logs each type once. A line too large to store with its record and original text is stored without them, and one still too large is named to the caller |
| `session/linebatch` | Cuts lines into the batches a server takes (500 lines, 4 MiB) and leaves the original text out of a line whose request would be too long |
| `session/agents/claudecode` | The `agentline` adapter for Claude Code's lines |
| `session/redact` | Capture-time redaction (`redactAtCapture`, `redactPatterns`), exclusion (`excludePaths`) and metadata-only capture (`captureContent: false`, `session.WithoutContent`) as a `session.Store` decorator every client store is wrapped in, so no write path stores a secret. `LocalFolders` has the exclusion follow symlinks, for the user's machine only (`local.go`); `ByName` and `NetworkByName` keep the file system out of it for folders that an imported file names (`byname.go`) |
| `session/ingest` | Hook-event bookkeeping shared by the daemon and `hook run --background`: session tracking (a session of another agent than Claude Code is stored with its `agent`, from `clued_agent`, and the `project_path` its cwd gives), stamping, store write, WAL fallback; `Relabel`, behind `session migrate session-agents`, gives the sessions stored before that their agent |
| `session/links` | The tickets, pull requests, documents, designs, stories and plans a session is linked to: their form in the session fields `links` and `user_links`, reading one from an address or key, and the scanner that finds them in hook events |
| `session/codesync` | Code sync, run by `hook run --background` and `session code-sync`: resolves the worktree (id, ref, HEAD, upstream, default branch, project), enumerates with git, filters through `codefilter`, redacts and hashes changed files, uploads missing blobs and commits the change through `code/remotecode` within a budget, with state and lock files per worktree under `<config dir>/codesync/` and 24-hour back-offs on refusals; remote mode only, opt-in with `codeSync`; the hook runs it last on file-changing events, `session code-sync` runs it unbudgeted |
| `session/catchup` | One-shot replacement for the tailers: pushes a session's transcript delta and changed artifact files, with state and lock files per session under `<config dir>/catchup/`; what `hook run --background` runs in remote mode instead of a resident tailer. `Codex` does the same for Codex's rollout files, in batches, with an offset per file (`codex.go`, `codexstate.go`), and gives a line that needs longer than a hook has a try of up to 60 seconds (`codexlong.go`). `Exclusion` tells each hook whether a Claude Code session was in an excluded folder, and keeps on disk what it found (`exclusion.go`) |
| `session/exclusion` | Looks through a Claude Code session's transcript and those of its subagents for an excluded folder, by the rule of `session/redact`: for the daemon after a start (`transcriptgate.go`) and for each hook in remote mode (`session/catchup`). Holds the marker file of an excluded session that both write (`marker.go`), and what the daemon and `session backfill` ask of it and of the waiting events (`events.go`), removes the markers of sessions that cannot come back (`clean.go`), and has the one rule by which `session backfill` and `session import` judge a whole session before they store it (`judge.go`) |
| `session/statefile` | Writes the small private files beside the config file whole or not at all, and the file locks under which hooks and the daemon write them |
| `session/reposettings` | What Clued Cloud sets for a repository, one definition for the client and Clued Cloud: the answer of its route `GET /api/v1/projects/{project}/client-settings` (`Answer`, `Path`), the allow-list of configuration keys (`Keys`), the strict check of one workspace's or project's input (`Check`, `CheckText`) and what a client takes of an answer (`Accept`). The client's side: the copy of a repository's answer on disk, fetched again and kept for one server and login (`Store`, `Copy`, `Renew`), what becomes of each key that an answer sets (`Effective`, `Standing`), the yes or no to the settings of a project in a checkout whose slug is not from its origin (`Decide`, `Decided`), and what a logout removes (`Logout`) |
| `session/repocall` | How one process (a hook call, a command, an MCP server) goes by those settings, as a `Process`: which repository a folder is in (`place.go`), what applies there and what a hook does before its listeners (`state.go`, `call.go`), when the server is asked (`renew.go`), the store for the data of each folder (`stores.go`, `load.go`), and for a command the settings of its folder as they change while it runs (`command.go`), what it refuses and whose settings a text made from sessions has (`settle.go`, `texts.go`), what `session repo-settings` prints and decides (`report.go`), what a session start, a prompt or that command tells the agent and the user of those settings, and records of it (`tell.go`), and what a context report shows of them, with what becomes of the capture (`shown.go`). What waits and what goes out under the strictest settings is decided here. `cli` hands over what it reads, opens and writes with (`Host`); the package imports no entrypoint |
| `session/embed/voyage` | The Voyage AI `session.Embedder` (int8 output at the configured dimension, plain `net/http`; no error carries the key) for the `embedding` enricher and `search_semantic` |
| `session/remotesession` | `session.Store` over a clued server (HTTP calls to `server/sessionapi`, one per port method; a whole session is read in parts); the query service, restore, backfill and the MCP tools run unchanged on it |
| `collect` | The context collector's domain: the command-runner port, the sentinel vocabulary every probe answers with (one plain-text answer, never an error), the composite report, shared path and limit helpers |
| `collect/envprobe` | Development environment probes: languages, coverage artifacts, frontend markers, the build tool, a listening local port, a command on PATH |
| `collect/fsprobe` | File system probes under a root: existence, globs, a file's first lines, line counts, find, content search |
| `collect/gitprobe` | Git probes: cleanliness, commits since the latest tag, default branch, bounded log, diff stat, status, and read-only git commands through an allowlist |
| `collect/ghprobe` | GitHub probes through the `gh` CLI: a branch's open pull request, a repository's visibility and other read-only commands, gated by `Allowed` so a probe can never merge, create, delete or log in |
| `collect/jsonprobe` | JSON file probes: the value at a dot path, container sizes, key and value counts, and whether an MCP server appears in any place Claude Code reads MCP configuration from |
| `collect/prime` | Composes the probes, the session store and the plan and story services into the report that primes a session: behind `context prime`, `context render`, the `prime` listener of `hook run` and the `prime_context` and `render_context` MCP tools |
| `collect/ctxdata` | The typed values of collected context: what each probe and source returns and what the report templates render, each with a `Meta` saying whether it is fresh |
| `collect/ctxsource` | The registry of context sources: for each kind of context (environment, git state, pull request, plans, …) how to collect it and the freshness rule for reusing a cached collection |
| `collect/ctxcache` | The collector's per-project cache file (0600 in a 0700 directory, replaced atomically): what each source last collected and the fingerprint it was valid for; a missing, damaged or other-version file reads as empty; under `<config dir>/context/` |
| `collect/fingerprint` | Cheap fingerprints of what context was gathered from, read from files without starting a process; answers `ok == false` when unsure, so the caller collects again |
| `collect/ctxtmpl` | Loads the context templates: the built-ins embedded in the binary, the user's and the repository's, looked up in that order so a repository can add a template but never replace one; the renderer, its functions and the limits on repository templates; built-ins in `builtin/`; see `docs/context-templates.md` |
| `collect/sources/docsource` | `prime.DocSource` over the plan and story services, opened for one project root as the CLI opens them |
| `collect/sources/sessionsource` | `prime.SessionSource` and `prime.MemorySource` over the session store: a directory's latest session, its recent distinct Bash commands, and the project's memory bundle |
| `collect/snapshot` | Stores a collected report as a synthetic `ContextCollected` hook event beside its session (posted to the daemon in local mode, inserted through the store in remote mode) |
| `agenthook` | The agent-neutral hook library behind `mind-palace hook run --agent <claude-code\|codex>`: neutral events and responses, the listener registry and dispatcher (priorities, timeouts, a 10 000-character context budget, contained failures, detached background run), the `claudecode` and `codex` adapters, `adapters` (lookup by name), `agentstore` (the `session.Store` decorator that projects hook events into `agent_event`), `register` (the generated `hooks/hooks.json`, Codex install, check and uninstall with its trust table) and `agenthooktest` (the adapter conformance suite). Core copied from speakeasy-api/agenthooks v0.7.7 (MIT; `LICENSE.agenthooks`, `UPSTREAM.md`). The merge lets the strictest decision win; Codex's adapter carries the patch parser, the argv rule, the 10 s entry timeout and the definition hash. `agentstore` projects at insert (`ProjectDoc`; version 1: tool kinds, file operations, no command under `captureContent: false`), decodes a stored event back to the neutral `Event` (`Decode`) and back-fills older events with the `Filler` (started by the daemon, `server run` and Clued Cloud; `session migrate agent-events [--requeue-skipped]` runs one pass by hand), so `FileEvents`, `BashEvents` and the `file-tracker-v2` and `edit-diff-stats-v2` enrichers read the projection, never an agent's raw `tool_input` |
| `agentguide` | The block `/clued-setup` offers to put into the user's `AGENTS.md` or `CLAUDE.md` (which clued tools to use, a link to `docs/agents/using-clued.md`): add, replace in place, remove, and the record of the changed files; behind `mind-palace agent-guide add\|remove` |
| `hookguard` | Rules behind the hooks the binary serves (listeners of `hook run`): the Stop guard (blocks stopping when the last message dodges a failure, defers work or asks whether to continue) the write guard (denies writes to plans and stories behind mind-palace's back, naming the tool to use instead) and the peer guard (warns before an edit to a file another live agent of the repository edited in the last 30 minutes, from a 20-second snapshot of the session store's peers under `<config dir>/peers/`, within 400 ms (800 ms in remote mode) or from a snapshot at most 2 minutes old, once per 10 minutes per agent and file, peer-recorded fields escaped by `ctxsource.SafeField`); `peerGuard` / `CLUED_PEER_GUARD` switch the peer guard off. The status review (the `status-review` listener, `review`) lives in `service/review.go`; the remote-mode capture (`hook run --background`) in `cli/hook_relay.go` over `session/ingest`, `session/catchup` and `session/codesync` |
| `planreview` | The review of a design by other AI models, behind `plan review` and `plan reviewers`: the prompt (`prompt.md`) and the answer's schema (`findings.schema.json`), the masking of what is sent and answered (`mask.go`), `DryRun` and the digest that binds a send to the plan, the text, the reviewers, their models, who gets the text and the access it showed (`binding.go`, `destination.go`), `Run`, which asks the reviewers at the same time and sends nothing without that digest, the file that keeps the reviews of a run that is cut short (`runfile.go`, read by `plan review --results`), and one adapter per reviewer behind `Reviewer`, listed in `All`: the CLIs `codex`, `claude` and `antigravity` (over `process.go`; what they really do is recorded in `testdata/README.md`) and the APIs `openai`, `gemini` and `anthropic` (over `api.go`). The settings and keys are in `session/plan_review.go`, the commands in `cli/plan_review.go`; how to add a reviewer is in `docs/agents/working-on-clued.md` |
| `mcprepo` | The repository of each `tools/call` of the stdio MCP servers (story 0263-xg5): `Capabilities` (the experimental capability `codex/sandbox-state` plus logging), `Resolver.Resolve` (Codex's `_meta` `sandboxCwd`, else the single `x-codex-turn-metadata` workspace, else the server's working directory; a `*RefusedError` inside a Codex plugin cache), `Resolver.Middleware`/`Install` (a receiving middleware that puts the `Result` in the call's context) and `Dir(ctx)`, which the repository tools read instead of `os.Getwd` (PROTOCOL.md 6.4); `mind-palace mcp` opens a palace per resolved directory (`cli/mcp_palaces.go`, `mcpserver.Options.PalaceFor`); tested against the recorded call in `session/agents/codex/testdata/environment/mcp-tools-call.json` |
| `pathmatch` | Whether two recorded paths name the same file in one repository (equal, or a path-segment suffix, without case): the matcher the `peers` context source and the peer guard share |
| `porttest` | Tests only: a loopback port that stays the test's own (`Addr`, `Port`), for a daemon or server under test to listen on or for a refusal, and an `httptest` server on one (`Serve`), which refuses once closed; `Kept` says whether the system can hold a port so (Linux only) |
| `plugin` | Tests for the Claude Code plugin glue (`scripts/clued`, the bash hooks, `hooks/hooks.json`, `scripts/verify-prime.sh`, `scripts/verify-codex.sh`) in local and remote mode; the remote tests start a clued server in the test. `plugin/verifycodex` is the program behind `scripts/verify-codex.sh` |
| `cli` | The command line: every command prints JSON (`{"ok": true, "result": …}`) and errors to stderr with an exit code per error kind; also `serve`, `mcp`, `server …`, `session …`, `agent-guide …`, the `hook …` subcommands and, for a `Reviewable` kind, `review`, `reviewers` and `review-key` (`plan_review.go`) |
| `cmd/mind-palace` | The `mind-palace` binary (`main` over `cli`); also the clued server |
| `cmd/plan`, `cmd/story` | Thin wrappers around the same CLI: `plan <command>` runs `mind-palace plan <command>` (and `story` likewise), top-level commands pass through |
