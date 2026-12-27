---
id: 0053-r6p
title: 'The clued open event protocol: design'
type: dsgn
status: complete
priority: "3"
created: "2026-12-27T19:51:41.038Z"
updated: "2026-12-27T19:53:06.074Z"
completed: "2026-12-27T19:53:06.074Z"
tags:
  - historical
  - design
  - events
  - protocol
  - websocket
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
sessions:
  - 35de523a-31a2-4123-bef7-537c750f28a6
---

# The clued open event protocol: design

## Summary

**Goal:** clued has an **open, documented protocol for live events**: clients written in any tool can follow what clued stores and changes as it happens, and a third party with a token, the spec and a JSON Schema validator can write a working client without reading mind-palace's Go code.

**Problem:** Today `/ws` (and the SSE stream and MCP `watch` beside it) carries only plan, story and template changes, in a clued-specific frame. Plans and stories changed on GitHub, and raw `storeapi` writes from remote clients, fire no event at all; sessions, context, memory, limits, usage, code, the code graph and the GitHub sync have no live feed.

**Approach:** **A standard envelope and a standard spec** (approach B, which the user chose). CloudEvents 1.0
events over WebSocket, SSE and MCP, described by an AsyncAPI 3 document,
with a conformance suite. Today's frames stay as they are.
- For: client authors in any language get SDKs for parsing, validation and
  code generation, and the protocol reads as open rather than as "clued's
  internal feed".
- Against: slightly larger frames, and two envelopes on the wire until
  clients move to the topic form.

This work extends the same endpoints to every source in mind-palace that takes in or changes data, under a standard envelope. On where events are produced, one way fits:
- publishing decorators on the ports every write already passes through
  (`session.Store`, `code.Store`, the palace event bus);
- explicit domain events where a meaning goes beyond a single write (code
  indexing, GitHub sync runs, context diffs).

---

# Part 1 — Design

## Current State

Converted on 2026-12-27 from the design document docs/superpowers/specs/2026-12-17-open-event-protocol-design.md (written 2026-12-17, approved 2026-12-17). It describes the intent at the time; plan 0023-cnz implements it, and the current behaviour is documented in README.md, mind-palace/README.md and PROTOCOL.md.

**Intent**

clued should have an **open, documented protocol for live events**. With it,
clients written in any tool can follow what clued stores and changes as it
happens. The first clients in mind are the VSCode extension, T3 Code, Codex,
a web browser (the clued-cloud board or anyone's page) and agents or scripts.
clued's own clients are its first users, not its only ones. The protocol is
the product: a third party with a token, the spec and a JSON Schema
validator should be able to write a working client without reading
mind-palace's Go code.

Today `/ws` (and the SSE stream and MCP `watch` beside it) carries only plan,
story and template changes, in a clued-specific frame. This work extends the
same endpoints to every source in mind-palace that takes in or changes data,
under a standard envelope.

**Constraints found in the code**

- Plans and stories are scoped per **project**: one palace, with its own
  `events.Bus`, per project namespace (`server/clued.go`, `NewPalaces`).
  Sessions, memory, limits and context snapshots are scoped per
  **account**, and each session stores its `project_slug`
  (`session.ProjectSlugOf`).
- In remote mode, every session write reaches the server through
  `server/sessionapi` onto a `session.Store`, already wrapped by the
  redaction decorator (`session/redact.Wrap`). In local mode the daemon
  writes to MongoDB directly, and no server sees those writes.
- Many domain changes are already stored as synthetic hook events through
  `session.Store.InsertHookEvent`, distinguished by `hook_event_name`:
  - `SessionStateChanged` (`livestate.Observe`, only on a real change)
  - `ModelChanged`
  - `LimitsSampled` (only samples worth keeping)
  - `MemorySaved` (notes, session summaries, roll-ups, checkpoints and
    digests, told apart by `memory.kind`)
  - `ContextCollected` (the prime report, with its `sections` map)

  One decorator on `session.Store` therefore sees most of the session domain
  without touching the producers.
- Every code write goes through `code.Store`:
  - `Commit`, `PutWorktree`, `RemoveWorktree` and `RemoveRef`
  - `AppendEvents`, the GitHub activity log
- The GitHub docs sync writes plans and stories with
  `store.Sync(mem, palace.Store(), ConflictNewer)` (`ghsync/docs.go:213`),
  bypassing `Service.save`. So today a plan or story changed on GitHub
  fires **no** event at all. Fixing that is in scope.
- There is a larger gap of the same kind. In remote mode, clients run
  their own service (`clientcfg`), with the server appended as a secondary
  store. So an agent's `story_setStatus` reaches the server as a raw
  `storeapi` PUT, which never touches the server palace's bus. Most plan
  and story changes on a real server publish nothing today. Fixing that is
  in scope too (§4).
- The redaction decorator sits **outside** the base session store and
  rewrites the arguments on their way in. A publishing decorator placed
  outside it would publish the caller's unredacted values. The session
  decorator therefore goes **inside** it: `redact(sessionevents(base))`,
  wired where `cli` applies redaction, not in `NewClued`.
- Producers that live in clued-cloud (its `githubCode` opener behind
  `ghsync`, the graph indexer, the retention job that calls
  `DeleteSessions` on the base store) are not reachable from
  `server/clued.go`. mind-palace exposes the decorators and options; a
  separate clued-cloud plan wires them.
- Local-mode writers other than the daemon go straight to MongoDB: the
  stdio MCP tools `remember`, `forget_memory` and `forget_session`, and the
  CLI's `session memory …` and `session digest`.
- There is no config write path. A palace's config is fixed when it is
  built, so `config.updated` has no producer and is dropped from v1.
- The daemon answers 403 to any request with an `Origin` header; that is
  what protects its unauthenticated `/event`.
- A browser's `WebSocket` and `EventSource` cannot set an `Authorization`
  header, and the clued server requires a bearer token on `/ws` and
  `/api/v1/events`. Today's `/ws` origin check also accepts browsers only
  from the same host.
- The clued server runs as a single replica (`infra/apps/clued-cloud`), so
  an in-process hub reaches every client today.
- CloudEvents has released protocol bindings for HTTP, AMQP, Kafka, MQTT
  and NATS (v1.0.2). Its WebSocket binding is an unreleased draft. This
  design uses **structured-mode JSON** (`application/cloudevents+json`), one
  event per text frame, which is what the draft binding and
  every SDK can read. AsyncAPI 3 has a WebSocket binding (0.1.0) in which
  the channel is the connection.

## Decisions

- **Clients: VSCode, T3 Code, Codex, browsers (clued-cloud board and others), agents and automation, third-party clients** — Decided with the user.
- **Who sees what: Token holders, their own account's data plus the shared plans and stories of projects the token may open (today's model)** — Decided with the user.
- **Session topics: All of them: lifecycle, hook events and tool calls, transcript lines, derived records (memory, limits, usage, digests and roll-ups)** — Decided with the user.
- **Context: The sections that changed since the last snapshot** — Decided with the user.
- **GitHub: Sync effects, activity-log entries, and installation changes as far as `ghsync` sees them; nothing that only the host sees** — Decided with the user.
- **Other sources: Code store commits, code graph indexing, templates and config, digests and roll-ups** — Decided with the user.
- **GitHub plan/story gap: Fixed in this work** — Decided with the user.
- **Payloads: Chosen per type: small records inline, large ones as a notice with a preview and the IDs to fetch them** — Decided with the user.
- **Scope: Both: project-scoped by default on a project socket, account-wide on request, per subscription** — Decided with the user.
- **Local mode: The daemon serves the same protocol on loopback, with a local token** — Decided with the user.
- **Delivery: Resumable: sequence numbers, an in-memory replay window, an explicit gap signal** — Decided with the user.
- **Replicas: The hub behind a port; ship the in-process implementation only** — Decided with the user.
- **Protocol shape: Extend `/ws` with topics; today's frames unchanged** — Decided with the user.
- **Transports: WebSocket, SSE and MCP all carry every topic** — Decided with the user.
- **Filters: Topic, event type, entity ID, and project (on account-wide subscriptions)** — Decided with the user.
- **Contract: Versioned, a JSON Schema per event type, documented in PROTOCOL.md (plus AsyncAPI)** — Decided with the user.
- **Daemon socket auth: Loopback only, plus a token file with mode 0600** — Decided with the user.
- **clued-cloud wiring: A separate clued-cloud plan, after a mind-palace release carries the hub, decorators and options** — Decided with the user.
- **Local writers outside the daemon: They forward a publish notice to the daemon after writing, so memory, digests and deletions show up locally** — Decided with the user.
- **Browser auth: A reusable ticket: valid 5 minutes for one principal and project, it may open several streams, so `EventSource` reconnects resume natively** — Decided with the user.
- **Account scope: Your own account's events everywhere, plus shared events only for projects named in `projects`; each is resolved at subscribe time and rechecked every 60 s; a revoked one ends with `stream.revoked`** — Decided with the user.
- **storeapi writes publish. `storeapi` gains an after-write hook, and the server publishes the document event on that project's palace bus. `remotestore` sends the service operation in an `X-Clued-Operation` header (as it already sends `X-Clued-Force`); without it the operation is `"store"`.** — A write made by the server palace's own service doesn't pass through `storeapi`, so nothing is published twice. Legacy clients start seeing these changes, which is the fix. (A call the author made while planning; each can be overturned.)
- **`config.updated` is dropped.** — No producer exists. (A call the author made while planning; each can be overturned.)
- **`session.started` is the first `SessionStateChanged` of a session (the one whose `from` is empty).** — Which the store already records once. (A call the author made while planning; each can be overturned.)
- **Code events in client worktrees are private to the worktree's owner. Code events in GitHub-backed worktrees (`gh_…`) are shared with the project.** — Matching how the code graph shows each caller only their own view. (A call the author made while planning; each can be overturned.)
- **Envelope identity. `source` is a relative URI reference (`/projects/<slug>`, `/accounts/self`), and `id` is `<epoch>-<seq>`.** — Together they are unique without a host name or a new dependency. (A call the author made while planning; each can be overturned.)
- **The daemon's origin rule. `/ws` and `/api/v1/events` on the daemon accept an `Origin` only with a ticket.** — So VSCode webviews and local pages can connect. `/event` keeps refusing every `Origin`. (A call the author made while planning; each can be overturned.)
- **Events are produced by publishing decorators on the ports every write already passes through (`session.Store`, `code.Store`, the palace event bus), and by explicit domain events where a meaning goes beyond a single write (code indexing, GitHub sync runs, context diffs).** — On where events are produced, one way fits.
- **Publishing never adds latency or a failure to capture, hook relay, ingest or any write. `Publish` cannot block and returns no error to the writer.** — Treated as non-negotiable: the author's call; the user did not pick it but did not reject it.
- **No event reaches a token outside its account or project. Only data that has already been through capture-time redaction goes on the wire.** — Treated as non-negotiable: the author's call; the user did not pick it but did not reject it.
- **Existing `/ws`, SSE and MCP `watch` clients see exactly the frames and behaviour they see today.** — Treated as non-negotiable: the author's call; the user did not pick it but did not reject it.

### Rejected alternatives

- **A. Extend clued's own envelope in place. New topics get a clued-specific frame with JSON Schemas and PROTOCOL.md as the spec.** — For: least work. Against: every client author learns a one-off format and writes all the parsing and validation themselves.
- **C. MCP only.** — Browsers don't speak MCP; an MCP resource update carries only a URI, with no sequence or resume; it leaves out the UI clients the user named.
- **Mongo change streams as the event source.** — They need a replica set, don't work with the in-memory stores the tests and `--store memory` use, and the daemon already sees every write it makes.

## Design

### 1. The envelope

Every event on the new topics is a CloudEvents 1.0 event in structured JSON
mode:

```json
{
  "specversion": "1.0",
  "id": "7f3c9a1e-48213",
  "source": "/projects/github.com__robbiebyrd__clued",
  "type": "cloud.clued.session.state_changed",
  "subject": "d5a3e1c6-c003-4f41-88d1-16a26f25255c",
  "time": "2026-12-17T15:43:04.120Z",
  "datacontenttype": "application/json",
  "dataschema": "https://clued.cloud/schemas/events/v1/session.state_changed.json",
  "cluedseq": 48213,
  "cluedepoch": "7f3c9a1e",
  "cluedtopic": "session",
  "cluedproject": "github.com__robbiebyrd__clued",
  "cluedsession": "d5a3e1c6-c003-4f41-88d1-16a26f25255c",
  "cluedpayload": "full",
  "data": { "from": "working", "to": "waiting", "reason": "Stop" }
}
```

**Standard attributes:**
- `id`: `<epoch>-<seq>`, unique per event.
- `source`: a relative URI reference: `/projects/<slug>` for project
  events and `/accounts/self` for account events. The account ID is not put
  on the wire; the token already implies it.
- `type`: `cloud.clued.<topic>.<action>`.
- `subject`: the entity the event is about (a session ID, document ID,
  worktree, layer, and so on).
- `time`: when the change happened.
- `dataschema`: the type's schema.

**Extension attributes** (lowercase letters and digits, as CloudEvents
requires):
- `cluedseq` and `cluedepoch`: the resume position.
- `cluedtopic`
- `cluedproject` (absent on events with no project)
- `cluedsession` (on every session-derived event)
- `cluedpayload`: `full`, `preview` or `notice`.

The protocol is **v1**. Within v1, changes are additive only: new types,
new optional fields. Removing or renaming anything means `v2` schemas and a
new subprotocol name.

### 2. Topics and event types

The table below is the catalogue to build. A name may change while it is
being built, but once it ships it may not.

| Topic | Types (`cloud.clued.` omitted) | Produced at | Payload |
|---|---|---|---|
| `plan`, `story` | `plan.created`, `plan.updated`, `plan.deleted` (same for story), with `data.operation` | the palace `events.Bus`, bridged to the hub | full document (as today); `notice` on delete |
| `template` | `template.updated`, `template.deleted` | the palace bus | `notice` + template ID |
| `session` | `session.started`, `session.updated` (metadata, title, git), `session.model_changed`, `session.state_changed`, `session.deleted` | the `session.Store` decorator: `UpsertSession` on insert, `SetSessionMeta`, `SetGitInfoIfMissing`, the `ModelChanged` and `SessionStateChanged` hook events, `DeleteSessions` | full (small records) |
| `hook` (high volume) | `hook.<snake_case hook name>`, for example `hook.pre_tool_use` and `hook.user_prompt_submit` | the decorator: `InsertHookEvent` for Claude Code's own hook events (synthetic names go to their own topics) | full up to the size cap, otherwise `preview` |
| `transcript` (high volume) | `transcript.lines_appended`, `transcript.subagent_lines_appended`, `transcript.blob_stored` | the decorator: lines coalesced per session (250 ms or 50 lines; the daemon's tailer writes one line per call), one event per `UpsertSubagentLine` or `UpsertBlob` call | `preview`: session, seq range, count, the first ~512 characters of each line's text up to a total cap, and fetch hints |
| `context` | `context.changed` | the decorator: `ContextCollected` hook events, diffed against the last snapshot for the same session, or the same cwd when there is no session | the changed sections' names and new bodies, capped per section; `initial: true` when there is no previous snapshot to compare against |
| `memory` | `memory.saved` (`data.kind`: note, handoff, pinned, session-summary, day, recent, monthly, checkpoint, digest, …), `memory.forgotten` | the decorator: `MemorySaved` hook events and `DeleteMemory` | `preview` for text, `full` for small notes; `forgotten` carries the count |
| `limits` | `limits.sampled` | the decorator: `LimitsSampled` hook events (already only the samples worth storing) | full |
| `usage` | `usage.recorded` | the decorator: one notice per session per OTLP insert batch that stored anything (the store does not report which events were new, so no sums) | notice + fetch hint |
| `code` | `code.committed`, `code.worktree_updated`, `code.worktree_removed`, `code.ref_removed` | the `code.Store` decorator | `committed`: worktree, ref, seq, upsert and delete counts, up to 100 paths (`truncated: true` beyond) |
| `graph` | `graph.index_started`, `graph.index_progress`, `graph.index_completed`, `graph.index_failed`, `graph.rebuilt`, `graph.checked` | explicit calls in `codeindex.Service` (consumer runs, `Rebuild`, `Check`) | full; `index_progress` throttled to at most one per second per project and layer |
| `github` | `github.activity` (one per activity-log entry, `data.kind` = the entry's kind); `github.sync_started`, `github.sync_completed`, `github.sync_failed` (code and docs runs, with their report); `github.import_queued`, `github.import_completed`; `github.installation_changed` (installation and repository events `ghsync.Handle` receives) | the `code.Store` decorator (`AppendEvents`) and explicit calls in `ghsync.Service` | full (reports are small); activity entries are already an allow-listed subset |
| `stream` | `stream.gap`, `stream.resumed`, `stream.revoked` (control events, see §5) | the hub and the transports | full |

Plan and story changes from the GitHub docs sync, and raw `storeapi`
writes from remote clients, publish through the normal path. `ghsync` (or a `service` helper it calls) publishes one
`plan.*` or `story.*` event per document that the `SyncReport` lists as
created, updated or deleted, with `operation: "github-sync"`. Legacy
`/ws`, SSE and MCP clients see these too, which is the intended fix.

### 3. Payload tiers

- `full`: the whole record, already redacted.
- `preview`: the IDs, a bounded excerpt, and a `data.fetch` block naming how
  to get the rest:

  ```json
  "fetch": {
    "rest": "POST /api/v1/session/transcript-lines/query",
    "mcp": {"tool": "get_lines", "args": {"session": "…", "from": 120, "to": 131}}
  }
  ```

- `notice`: the IDs and the fetch block only.

A `full` event whose `data` would exceed **16 KiB** after encoding is sent
as `preview` instead. The tier is always stated in `cluedpayload`, so a
client never has to guess whether `data` is complete.

### 4. Producers

All producers call one port, `events.Hub.Publish(ctx, Event)`. `Publish`
stamps the sequence, appends to the replay ring, fans out without blocking,
and returns nothing a writer could fail on.

- **`session.Store` decorator** (new package `session/sessionevents`).
  - It wraps the base store **inside** the redaction decorator
    (`redact(sessionevents(base))`), so it publishes the redacted values.
  - It publishes only after the inner write succeeds.
  - It classifies `InsertHookEvent` by `hook_event_name` (table above).
  - It takes the project from the write's own data where the record carries
    it. Otherwise it resolves `session_id` → `project_slug` through a
    bounded LRU, filled by at most one `GetSession` per session per process
    lifetime.
  - It keeps a bounded LRU of the last context snapshot's section hashes to
    compute `context.changed`.
- **`code.Store` decorator** (new, in `code/codeevents`). It wraps
  `Commit`, `PutWorktree`, `RemoveWorktree`, `RemoveRef` and
  `AppendEvents`.
- **Palace bridge.** When the server builds a palace, it subscribes once to
  that palace's `events.Bus` and republishes each event to the hub as a
  CloudEvent. `service` keeps publishing to its own bus, unchanged.
- **`ghsync`**: explicit publishes around runs and imports, the docs-sync
  fix above, and `github.installation_changed`.
- **`codeindex`**: explicit publishes in the consumer loop, `Rebuild` and
  `Check`.

- **`storeapi` after-write hook.** It publishes `plan.*` and `story.*`
  on the project's palace bus, with the operation from `X-Clued-Operation`.
- **Local forwarding.** After a successful write, the stdio MCP tools and
  CLI commands that write to MongoDB directly post a publish notice to the
  daemon's loopback `/publish` (the same trust rule as `/event`: loopback,
  no `Origin`). The daemon publishes it without storing anything. When no
  daemon is running, nothing happens.

Where they are wired:
- The hub is part of `CluedOptions`, so clued-cloud (which embeds the
  transport) can share it.
- `server/clued.go` bridges each palace, publishes from `storeapi`, and
  wraps the transport's code stores (`CluedOptions.Code`).
- `cli` wraps the session store inside redaction, for `server run` and the
  daemon alike.
- `ghsync` and `codeindex` take a publisher and a route function as
  options. clued-cloud passes them in its own plan.

### 5. The hub, sequence numbers and resume

- `events.Hub` is a new port next to today's `events.Bus`. The in-process
  implementation holds:
  - one sequence counter for the whole process, with an `epoch` (a random
    ID chosen at start);
  - one ring buffer of recent events with a count cap and a byte cap
    (defaults 10 000 events and 32 MiB, set by server flags);
  - the live subscribers. Each has a bounded queue (256 events).
- Every event carries a **route** at publish time: `account` (empty for
  shared events), `namespace` (the store key, which in clued-cloud is the
  workspace namespace), `project` (the slug) and `session`.
- **Who sees what.** Fan-out and replay check both the account and the
  project:
  - **Account:** an event with an account goes only to that account.
  - **Project scope:** an event with a namespace must match the socket's
    namespace; an event without one must match the socket's project slug.
  - **Account scope:**
    - account-routed events from every project the account has, narrowed
      by `projects` when given;
    - shared (namespaced) events only for projects named in `projects`.
      Each named project is resolved to its namespace once, at subscribe
      time, through the same `Namespace`/`NamespaceCtx` and `AllowProject`
      checks as a request. It is rechecked every 60 seconds; a project that
      no longer resolves to the same namespace is dropped and
      `stream.revoked` names it.
- **Resume.** A subscription may carry `since: {"epoch": "…", "seq": N}`.
  - If the epoch matches and N is still in the ring, the server replays the
    matching events after N, then switches to live, with no duplicates and
    no gap between them, and sends `stream.resumed`.
  - Otherwise it sends `stream.gap` with `{reason: "restart" | "too_old",
    epoch, oldest_seq}`, then live events. The client re-fetches state over
    REST or MCP.
- **Slow subscribers.** When a subscriber's queue fills, the hub drops that
  subscriber's further events until it drains. It then sends one
  `stream.gap` (`reason: "overflow"`, the first and last seq it missed) so
  the client can resume from its last seq or re-fetch. Replies to requests
  go through a separate path and are never dropped.
- A Redis or FalkorDB pub/sub implementation can replace the in-process one
  later. The sequence then comes from the broker. Nothing outside `events`
  depends on how the in-process hub works.

### 6. Transports

**WebSocket `/ws`**

- **Legacy behaviour is unchanged.** `subscribe` with no `topics` (bare, or
  with `kind`, `ids`, `plans` or `stories`) behaves exactly as today and
  sends today's frames.
- **Topic subscriptions:**

  ```json
  → {"id": "1", "op": "subscribe", "params": {
       "topics": ["session", "context", "story"],
       "types": ["cloud.clued.session.*"],
       "subjects": ["d5a3e1c6-…"],
       "scope": "project",
       "projects": ["github.com__robbiebyrd__clued"],
       "since": {"epoch": "7f3c9a1e", "seq": 48000}}}
  ← {"id": "1", "op": "subscribe", "ok": true,
     "result": {"subscription": "s1", "epoch": "7f3c9a1e", "seq": 48213, "topics": [...], "scope": "project"}}
  ```

  - `scope`: `project` (the default; the socket's project) or `account`
    (every project the token may see, narrowed by `projects`).
  - `types` accepts a trailing `*`.
  - `topics: ["*"]` means every topic **except** the high-volume ones
    (`hook`, `transcript`). Those come only when named.
  - Several topic subscriptions may coexist on one connection. An event
    matching more than one is sent once.
  - `unsubscribe` takes `{"subscription": "s1"}`.
  - A legacy subscription and topic subscriptions may coexist. The legacy
    one keeps sending legacy frames.
- **Frames.** Topic events are sent as bare CloudEvents JSON objects. A
  client tells them apart from replies by `specversion` (replies have
  `ok`).
- **Subprotocol.** A client may offer `Sec-WebSocket-Protocol:
  clued.events.v1`, and the server echoes it. Clients that offer nothing
  get today's behaviour plus topics.
- **Browsers.**
  - `POST /api/v1/events/ticket` (bearer-authenticated, project from the
    usual header or query) returns a ticket valid for 5 minutes, bound to
    the principal and project. It may open several streams within that
    window, so an `EventSource` reconnect (which repeats the URL) resumes
    with `Last-Event-ID`. After expiry the client mints a new ticket and
    resumes with `?since=`.
  - `GET /ws?ticket=…` and `GET /api/v1/events?ticket=…` accept it in place
    of the header.
  - A connection authenticated by a ticket is accepted from **any origin**.
    The ticket is not ambient credentials, so cross-site misuse isn't
    possible. Connections without a ticket keep today's same-host origin
    rule.

**SSE `/api/v1/events`**

- The legacy query (`kind`, `ids`, `plans`, `stories`) is unchanged.
- The new query parameters `topics`, `types`, `subjects`, `scope` and
  `projects` select topic mode.
- Each event is sent as `event: <type>`, `id: <epoch>:<seq>` and
  `data: <CloudEvent JSON>`.
- Resume uses the standard `Last-Event-ID` header that `EventSource` sends
  on reconnect, or `?since=<epoch>:<seq>`.

**MCP `watch`**

- New optional arguments: `topics`, `types`, `subjects`, `scope`,
  `projects` and `since`.
- With `topics`, it returns `{"events": [CloudEvent…], "next": {"epoch",
  "seq"}, "timedOut"}`, so an agent can loop with `since: next` and never
  miss an event within the window.
- Without `topics`, it behaves as today.
- MCP resource notifications for plans and stories are unchanged.

**The daemon (local mode)**

- The daemon's existing loopback HTTP server adds `/ws` and
  `/api/v1/events`, with the same protocol and topics, for everything the
  daemon writes (the session-derived topics).
- On start it writes a token to `<config dir>/events.token` (mode 0600),
  and every request must present it as a bearer token or ticket.
- The daemon's event paths accept a request with an `Origin` only when it
  carries a ticket (from its own `POST /api/v1/events/ticket`). `/event`
  keeps refusing every `Origin`.
- It also serves `POST /publish` for local writers outside the daemon.
  That route follows `/event`'s rule: loopback only, no `Origin`.
- Plans and stories in local mode come from `mind-palace serve`, which has
  its own `/ws`. A client following both in local mode connects to two
  sockets. Merging them is out of scope.

### 7. Contract artifacts

- **JSON Schemas.** One per event type, embedded in the binary under
  `mind-palace/events/schemas/v1/` (like the plan and story schemas), each
  with `$id` = its `dataschema` URL. They are also served by every server at
  `GET /api/v1/events/schemas/v1/<type>.json` and listed at
  `GET /api/v1/events/types`.
- **AsyncAPI 3 document.** `docs/events/asyncapi.yaml`: the `/ws`
  connection channel, the subscribe and unsubscribe operations, and every
  message referencing its schema. A test checks that every registered type
  has a schema and appears in the AsyncAPI document, and that every schema
  validates the golden examples.
- **PROTOCOL.md.** §7.5 and §7.6 gain the topic mode, tickets, resume and
  the catalogue, linking to the AsyncAPI document.
- **Conformance suite** `events/eventstest`. It runs against any URL and
  token (`mind-palace events conformance --url … --token …`), performs
  writes through the normal APIs and checks the events, schemas, filters,
  scope isolation, resume and gap behaviour. It also runs in `go test`
  against `httptest` servers and the daemon.
- **Reference client.** `mind-palace events tail [--topics …] [--since …]`
  prints events as JSON lines: useful to people and agents, and the
  smallest example of a client.

### 8. Noise and cost controls

- Defaults stay quiet. A bare `subscribe` is today's plan/story feed, and
  `*` excludes `hook` and `transcript`.
- Transcript events are per write batch, not per line. Graph progress is
  throttled. Limits are emitted only for samples the store keeps.
- No producer does extra I/O per event, apart from the one cached
  `GetSession` per session per process lifetime.
- Every buffer has a cap: the ring (count and bytes), each subscriber queue
  and each payload. Overflow becomes `stream.gap`, never unbounded memory.
- `/health` and server logs report hub counters: published, delivered,
  dropped, replayed and ring occupancy.

### 9. Suggested order of delivery

1. **Foundation.**
   - the hub, envelope, ring and resume;
   - WebSocket and SSE topic mode, and tickets;
   - the palace bridge, the `storeapi` publish path and the `ghsync` docs
     fix;
   - the `session` topic (lifecycle);
   - schemas, the AsyncAPI skeleton, the conformance suite and
     `events tail`.
2. **The rest of the session domain**: `hook`, `transcript`, `context`,
   `memory`, `limits`, `usage`.
3. **Code and GitHub**: `code`, `graph`, the remaining `github` types.
4. **Remaining clients**: MCP `watch` topic mode, the daemon socket and
   local forwarding.

## Testing

Not recorded in the original document.

## Scope

**In scope:**

- One event model for every source: plans and stories, sessions, context, memory, limits and usage, code, the code graph, and the GitHub sync.
- A standard envelope (CloudEvents 1.0, structured JSON mode) with one JSON Schema per event type and an AsyncAPI 3 document describing the whole protocol.
- The same events over WebSocket, Server-Sent Events and MCP, with the same filters.
- Usable from a browser, across origins.
- Resumable: every event carries a sequence number, and a client that reconnects gets what it missed from a bounded replay window, or is told plainly that it fell outside it.
- The same protocol in local mode, served by the session daemon.
- A conformance suite that any server, or a client author's recorded stream, can be checked against.

**Out of scope:**

- Installation and webhook events that only the host (clued-cloud) sees. — Only what mind-palace's `ghsync` sees is emitted.
- Durable event storage. — The replay window lives in memory and is lost on restart.
- A multi-replica broker. — The hub goes behind a port so one can be added later; only the in-process implementation ships.
- MCP resource subscriptions for the new topics. — MCP clients get the new topics through `watch`; resource notifications stay as they are for plans and stories.
- Changing what any store persists, or any existing REST route.
- The clued-cloud wiring (its GitHub code opener, graph indexer and retention job). — It gets its own plan in clued-cloud.
- Anti-goal (what would make it a failure even if it works), the user's choice: noisy or costly, meaning a firehose by default, extra MongoDB reads or writes per event, or server memory that grows with traffic or with slow clients. — The design meets this with opt-in high-volume topics, batched events, hard caps on every buffer and on the replay window, and producers that publish from data the write already has.

## Open Questions

- [ ] Exact Go package boundaries and names (`events.Hub` next to `events.Bus`, or a new package), and how the hub is threaded through `CluedOptions` and `server run` flags.
- [ ] The exact final type names and the fields of each `data` schema, within the catalogue above.
- [ ] Ring and queue default sizes, and flag names.
- [ ] How `ghsync` learns which documents a `SyncReport` changed (from the report itself, or a diff before and after).
- [ ] Whether `dataschema` URLs resolve on clued.cloud at launch. Hosting the schemas there is a follow-up; the `$id` value is fixed now.
