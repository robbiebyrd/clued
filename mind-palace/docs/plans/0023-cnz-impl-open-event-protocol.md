---
id: 0023-cnz
title: 'Open event protocol: CloudEvents over WebSocket, SSE and MCP'
type: impl
status: complete
priority: "2"
created: "2026-12-17T16:30:09.527Z"
updated: "2026-12-18T00:56:21.906Z"
completed: "2026-12-18T00:56:21.906Z"
tags:
  - events
  - protocol
  - websocket
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  specs:
    - docs/superpowers/specs/2026-12-17-open-event-protocol-design.md
progress:
  "1":
    status: complete
  "1.1":
    status: complete
  "1.2":
    status: complete
  "1.3":
    status: complete
  "1.4":
    status: complete
  "1.5":
    status: complete
  "1.6":
    status: complete
  "1.7":
    status: complete
  "1.8":
    status: complete
  "1.9":
    status: complete
  "2":
    status: complete
  "2.1":
    status: complete
  "2.2":
    status: complete
  "2.3":
    status: complete
  "2.4":
    status: complete
  "3":
    status: complete
  "3.1":
    status: complete
  "3.2":
    status: complete
  "3.3":
    status: complete
  "4":
    status: complete
  "4.1":
    status: complete
  "4.2":
    status: complete
  "4.3":
    status: complete
  "4.4":
    status: complete
sessions:
  - d5a3e1c6-c003-4f41-88d1-16a26f25255c
---

# Open event protocol: CloudEvents over WebSocket, SSE and MCP

## Summary

**Goal:** Every source in mind-palace that takes in or changes data publishes versioned CloudEvents that any client (VSCode, T3 Code, Codex, a browser, an agent) can follow over WebSocket, SSE or MCP, with filters, resume and a published spec.

**Problem:** `/ws`, SSE and MCP `watch` carry only plan, story and template changes, in a clued-only frame. Most plan/story writes on a real server (raw `storeapi` PUTs from remote clients, the GitHub docs sync) publish nothing, and sessions, context, memory, code, the code graph and GitHub activity have no live feed at all.

**Approach:** A process-wide `events.Hub` (sequence, bounded replay ring, routed fan-out) fed by publishing decorators on the write ports (`session.Store`, `code.Store`, the palace bus, `storeapi`) and by explicit publishes in `ghsync` and `codeindex`; WebSocket, SSE and MCP gain a topic mode that sends CloudEvents 1.0 (structured JSON) while today's frames stay unchanged; every type has a JSON Schema, an AsyncAPI 3 message and a conformance check.

---

# Part 1 — Design

## Current State

The approved design is `docs/superpowers/specs/2026-12-17-open-event-protocol-design.md`; read it first. This plan argues from it: the catalogue (§2), payload tiers (§3), producers (§4), hub and resume (§5), transports (§6) and contract artifacts (§7) are implemented section by section below. clued-cloud wiring (its GitHub code opener, graph indexer and retention job) is a separate plan in clued-cloud after a release carries this work.

### Edge Cases

**Review focus** (inputs no section's happy path exercises; each has a pinned test in the owning section):

1. A client resumes with a `since` from another epoch, older than the ring, or *ahead* of the hub's current seq: it must get `stream.gap` (`restart`, `too_old`, `invalid`) and then live events, never silence or a crash (1.3, `TestResumeFutureSeq`).
2. A token limited to some projects (`Principal.Projects`) subscribes account-wide and names a project it may not open: the subscribe is refused for that project and no shared event of it is delivered or replayed (1.7, `TestAccountScopeRespectsTokenProjects`).
3. A slow browser on a busy session (transcript firehose): server memory stays within the ring and queue caps and the client receives `stream.gap` with `overflow` (2.2, `TestSlowSubscriberBoundedUnderTranscriptLoad`).
4. A secret in a hook payload with the server's capture-time redaction configured: the event carries the masked value, never the original (1.5, `TestEventsCarryRedactedValues`).
5. Two members of one workspace namespace: member B never sees member A's client-worktree commits, while both see the GitHub-backed worktree's (3.1, `TestClientWorktreeCommitPrivateToOwner`).

---

# Part 2 — Implementation

**Architecture:** New package `events` grows beside today's `events.Bus`: `CloudEvent` + `Route` (envelope, routing kept off the wire), a static type catalogue, embedded JSON Schemas, and `Hub` (in-process: one seq counter per process with a random epoch, ring of 10 000 events / 32 MiB, per-stream queue of 256 with overflow → `stream.gap`). Producers: `session/sessionevents` (decorator *inside* redaction), `code/codeevents`, the palace-bus bridge, a `storeapi` after-write hook, and `Publisher`/`Route` options on `ghsync` and `codeindex`. Transports (`server/ws`, `server/httpapi` SSE, `server/mcpserver` watch, the daemon) translate selectors to `Hub.Subscribe` and never hold rules of their own.

**Tech Stack:** Go 1.26, gorilla/websocket, modelcontextprotocol/go-sdk, santhosh-tekuri/jsonschema/v6 (schema validation in tests and conformance), gopkg.in/yaml.v3 (AsyncAPI parse in tests). No new module dependencies.

## Constraints

- Run everything from `mind-palace/`: `test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...` must pass after every section; Mongo suites with `MIND_PALACE_TEST_MONGODB_URI` before pushing.
- `Publish` never blocks and returns nothing a writer can fail on; producers publish only after the inner write succeeded.
- Legacy behaviour is frozen: existing tests in `server/ws/ws_test.go`, the httpapi SSE tests and the mcpserver `watch` tests pass unmodified; a request without topic parameters gets byte-identical frames.
- Envelope values: `specversion` "1.0"; `type` prefix `cloud.clued.`; `datacontenttype` "application/json"; `dataschema` = `https://clued.cloud/schemas/events/v1/<short type>.json` (short type = type without the prefix); `id` = `<epoch>-<seq>`; `source` = `/projects/<slug>` or `/accounts/self`; extensions `cluedseq`, `cluedepoch`, `cluedtopic`, `cluedproject`, `cluedsession`, `cluedpayload` (`full`|`preview`|`notice`).
- Limits: `MaxFullBytes` 16384 (encoded `data`); ring 10 000 events and 32 MiB; stream queue 256; ticket TTL 5 min, reusable within it; account-scope recheck every 60 s; graph progress at most 1/s per project and layer; context section body cap 4 KiB; transcript excerpt 512 chars per line and 8 KiB per event; at most 100 paths per `code.committed`.
- High-volume topics `hook` and `transcript` are delivered only when named; `topics: ["*"]` excludes them.
- Subprotocol name `clued.events.v1`; ticket route `POST /api/v1/events/ticket`; daemon token file `<config dir>/events.token` mode 0600, never logged.
- From 1.2 on, every event type added ships in the same commit with: a catalogue row (`events/catalog.go`), `events/schemas/v1/<short>.json` with `$id` equal to its `dataschema`, a golden `events/testdata/golden/<short>.json` and a message in `docs/events/asyncapi.yaml` (1.2 adds them for the 1.1 types). PROTOCOL.md §7.15 (new; §7.10 is taken by Claude Code telemetry) is written in 1.9 for phase 1 and gets one row per type in every later commit that adds one.
- A route with neither `Account` nor `Namespace` is refused by `Hub.Publish` (counted in `Stats.Refused`) unless the hub was built with `HubOptions.SingleTenant` (only `mind-palace serve`). No producer may publish account data with an empty `Account`.
- Cross-origin: `Access-Control-Allow-Origin: *` (never with credentials) on `POST /api/v1/events/ticket` (with preflight allowing `Authorization`, `X-Clued-Project`, `Content-Type`), on ticketed `GET /api/v1/events`, and on the schema routes. WebSocket origin is decided by `CheckOrigin` (ticketed → any origin).
- The request header `X-Clued-Operation` is accepted only when it matches `^[A-Za-z][A-Za-z0-9]{0,63}$`; otherwise the operation is `store`.
- Business rules stay in `events`, `service`, `session/...`, `code/...`; entrypoints (`server/*`, `cli`, `session/daemon`) only translate. Paths and IDs from requests are validated at the point of use.
- Every commit is signed off (`git commit -s`, plus `Co-Authored-By:` for agent commits); never push a `v*` tag or bump the patch version.

## Files

| File | Change | Responsibility |
|---|---|---|
| `mind-palace/events/cloudevent.go` | create | `CloudEvent`, `Route`, `Spec`, `Build`, payload tiers |
| `mind-palace/events/catalog.go` | create | Static type catalogue, topics, high-volume flags |
| `mind-palace/events/schemas.go` | create | Embedded schemas, `Schema`, `ValidateEvent` |
| `mind-palace/events/schemas/v1/` | create | One JSON Schema per type plus `envelope.json` |
| `mind-palace/events/testdata/golden/` | create | One golden event per type |
| `mind-palace/events/hub.go` | create | `Hub`, `NewHub`, ring, fan-out, resume, stats |
| `mind-palace/events/selector.go` | create | `Selector`, `Viewer`, `Position`, visibility and matching |
| `mind-palace/events/bridge.go` | create | Palace `Bus` → hub bridge and doc-event mapping |
| `mind-palace/events/httppublisher.go` | create | Async best-effort publisher that posts to the daemon's `/publish` |
| `mind-palace/events/eventstest/eventstest.go` | create | Conformance checks against a URL and token |
| `mind-palace/session/sessionevents/` | create | `session.Store` publishing decorator (lifecycle, hook, transcript, context, memory, limits, usage) |
| `mind-palace/code/codeevents/codeevents.go` | create | `code.Store` publishing decorator |
| `mind-palace/server/tickets/tickets.go` | create | Reusable 5-minute event tickets |
| `mind-palace/server/ws/topics.go` | create | Topic-mode subscribe/unsubscribe over the socket |
| `mind-palace/server/ws/ws.go` | modify | Options (Hub, Viewer), subprotocol, separate reply and event queues, ticket-aware origin |
| `mind-palace/server/httpapi/httpapi.go` | modify | SSE topic mode, `Last-Event-ID` |
| `mind-palace/server/mcpserver/mcpserver.go` | modify | `watch` topic mode |
| `mind-palace/server/storeapi/storeapi.go` | modify | `AfterWrite` hook, `OperationHeader` |
| `mind-palace/store/remotestore/` | modify | Send `X-Clued-Operation` |
| `mind-palace/service/service.go` | modify | `Palace.PublishSynced`, `Palace.PublishStored`, operation on context |
| `mind-palace/server/server.go` | modify | Options.Hub/Viewer threaded to ws, SSE and MCP; bridge of the fixed palace |
| `mind-palace/server/clued.go` | modify | `CluedOptions.Events`, palace bridge, storeapi publish, code-store wrap, viewer, ticket route and middleware |
| `mind-palace/server/auth/auth.go` | modify | `WithTicket`/`Ticketed` context marks (Middleware itself unchanged) |
| `mind-palace/server/eventstream/` | create | Transport-neutral SSE topic handler, account-scope resolver and recheck loop, shared by the server and the daemon |
| `mind-palace/events/events.go` | modify | `Bus.Observe` synchronous observers (the bridge cannot lose events) |
| `mind-palace/store/store.go` | modify | `WithOperation`/`Operation` on the context, beside `WithForce` |
| `mind-palace/ghsync/` | modify | Docs-sync events, `Options.Events`/`Options.Route`, run/import/installation events |
| `mind-palace/codeindex/` | modify | `Options.Events`/`Options.Route`, index events |
| `mind-palace/session/daemon/daemon.go` | modify | Events endpoints, token, tickets, `/publish` |
| `mind-palace/cli/` | modify | Hub creation, session-store wrapping order, `events tail|conformance`, daemon wiring |
| `docs/events/asyncapi.yaml` | create | AsyncAPI 3 description of the protocol |
| `PROTOCOL.md` | modify | §7.5, §7.6 topic mode; new §7.15 Events (catalogue, tickets, resume); §4 daemon routes |

## Phase 1: Foundation

### 1.1: Envelope, route and catalogue

**Files:**
- Create: `mind-palace/events/cloudevent.go`
- Create: `mind-palace/events/catalog.go`
- Test: `mind-palace/events/cloudevent_test.go`
- Test: `mind-palace/events/catalog_test.go`

**Depends on:** none

**Interfaces:**
- Produces: `type Route struct{ Account, Namespace, Project, Session string }` (Account "" = shared; Namespace = store key; Project = slug). `type Tier string` (`TierFull`, `TierPreview`, `TierNotice`). `type Fetch struct{ REST string \`json:"rest,omitempty"\`; MCP *FetchMCP \`json:"mcp,omitempty"\` }`, `type FetchMCP struct{ Tool string; Args map[string]any }`. `type CloudEvent struct` with the JSON fields of the envelope constraint, `Time time.Time`, `Data json.RawMessage`, `Seq int64`, `Route Route \`json:"-"\``. `type Spec struct{ Type string; Route Route; Subject string; At time.Time; Data, Preview any; Fetch *Fetch }`. `func Build(s Spec) (CloudEvent, error)` (ID/Seq/Epoch left for the hub). `var ErrUnknownType`. Catalogue: `const TypePrefix, SchemaBase`, `const MaxFullBytes = 16 << 10`, topic constants `TopicPlan, TopicStory, TopicTemplate, TopicSession, TopicHook, TopicTranscript, TopicContext, TopicMemory, TopicLimits, TopicUsage, TopicCode, TopicGraph, TopicGitHub, TopicStream`, `type TypeInfo struct{ Type, Topic string; HighVolume bool }`, `func Lookup(typ string) (TypeInfo, bool)`, `func Types() []TypeInfo` (sorted by Type), `func Topics() []string`, `func Short(typ string) string`.

- [ ] **Step 1: Write failing tests** — `TestBuildFullEvent`: `Build(Spec{Type: "cloud.clued.session.state_changed", Route: Route{Account: "a", Project: "github.com__o__r", Session: "s1"}, Subject: "s1", At: 2026-12-17T15:43:04.1204Z, Data: map[string]any{"from": "working", "to": "waiting"}})` marshals with `specversion` "1.0", `cluedtopic` "session", `dataschema` "https://clued.cloud/schemas/events/v1/session.state_changed.json", `source` "/projects/github.com__o__r", `cluedproject`, `cluedsession` "s1", `cluedpayload` "full", `time` "2026-12-17T15:43:04.120Z", and no `Account`/`Route` key. `TestBuildAccountSource`: empty Project → `source` "/accounts/self", no `cluedproject`. `TestBuildDowngradesOversizeToPreview`: 17 KiB Data + Preview `{"excerpt":"x"}` + Fetch → `cluedpayload` "preview", `data.excerpt` and `data.fetch.rest` present. `TestBuildNoticeWithoutPreview`: oversize Data, nil Preview → "notice", `data` == `{"subject":…,"fetch":…}`. `TestBuildUnknownType`: `errors.Is(err, ErrUnknownType)`. `TestCatalogSortedAndUnique`; `TestShort` (`cloud.clued.hook.pre_tool_use` → `hook.pre_tool_use`).
- [ ] **Step 2: Run them and see them fail** — `cd mind-palace && go test ./events/ -run 'TestBuild|TestCatalog|TestShort'`
- [ ] **Step 3: Implement** — Catalogue rows for this phase: `plan.created|updated|deleted`, `story.created|updated|deleted`, `template.updated|deleted`, `session.started|updated|state_changed|model_changed|deleted`, `stream.gap|resumed|revoked`. Later sections add their own rows. `Build` encodes Data once, compares against MaxFullBytes, merges `fetch` into a Preview map (Preview must encode to a JSON object), and formats Time as UTC with millisecond precision.
- [ ] **Step 4: Run them and see them pass** — `cd mind-palace && go test -race ./events/`
- [ ] **Step 5: Commit** — `git commit -s -m "events: the CloudEvents envelope and the type catalogue"`

**Validation:** `cd mind-palace && go test -race ./events/`

### 1.2: Schemas, AsyncAPI document and contract tests

**Files:**
- Create: `mind-palace/events/schemas.go`
- Create: `mind-palace/events/schemas/v1/envelope.json`
- Create: `mind-palace/events/schemas/v1/*.json (one per 1.1 type)`
- Create: `mind-palace/events/testdata/golden/*.json (one per 1.1 type)`
- Create: `docs/events/asyncapi.yaml`
- Test: `mind-palace/events/schemas_test.go`

**Depends on:** 1.1

**Interfaces:**
- Consumes: `Types()`, `Short`, `SchemaBase` (1.1).
- Produces: `func Schema(typ string) ([]byte, bool)`; `func ValidateEvent(raw []byte) error` (envelope schema, then the type's schema on `data`; a `preview`/`notice` event validates `data` against the type schema's `$defs.preview` / `$defs.notice` when present, else only that it is an object); `const AsyncAPIPath = "docs/events/asyncapi.yaml"` (repo-relative, used by tests).

- [ ] **Step 1: Write failing tests** — `TestEveryTypeHasSchema`: the set of `Short(t.Type)+".json"` over `Types()` equals the files under `schemas/v1/` minus `envelope.json`. `TestSchemaIDsMatchDataschema`: each schema's `$id` == `SchemaBase+short+".json"`. `TestGoldensValidate`: every golden passes `ValidateEvent`; a golden with `specversion` changed to "0.3" fails. `TestAsyncAPIListsEveryType`: parse `../docs/events/asyncapi.yaml`; `asyncapi` starts with "3."; `components.messages` keys equal the short types (dots replaced by `_`), each message's `payload.$ref` names its schema file; the channel `events` has address `/ws` and the `ws` binding. The test reads `../../docs/events/asyncapi.yaml` (relative to `mind-palace/events`).
- [ ] **Step 2: Run them and see them fail** — `cd mind-palace && go test ./events/ -run 'Schema|Golden|AsyncAPI'`
- [ ] **Step 3: Write the schemas, goldens and AsyncAPI document** — JSON Schema 2020-12. `envelope.json` requires `specversion, id, source, type, time, datacontenttype, dataschema, cluedseq, cluedepoch, cluedtopic, cluedpayload, data`; `cluedseq` integer ≥ 0 (0 only for `stream.*`). AsyncAPI: one `events` channel at `/ws` (binding `ws`), operations `subscribe` (send) and `receiveEvent` (receive), messages per type with `contentType: application/cloudevents+json`.
- [ ] **Step 4: Implement `Schema` and `ValidateEvent`** — `//go:embed schemas/v1/*.json`; compile once with santhosh-tekuri/jsonschema/v6, loading schemas by `$id`.
- [ ] **Step 5: Run them and see them pass** — `cd mind-palace && go test -race ./events/`
- [ ] **Step 6: Commit** — `git commit -s -m "events: JSON Schemas, goldens and the AsyncAPI document"`

**Validation:** `cd mind-palace && go test -race ./events/`

### 1.3: The hub: sequence, ring, routed fan-out and resume

**Files:**
- Create: `mind-palace/events/hub.go`
- Create: `mind-palace/events/selector.go`
- Test: `mind-palace/events/hub_test.go`
- Test: `mind-palace/events/selector_test.go`

**Depends on:** 1.1

**Interfaces:**
- Consumes: `CloudEvent`, `Route`, `Lookup`, `Build` (1.1).
- Produces: `type Publisher interface{ Publish(e CloudEvent) }`. `type Position struct{ Epoch string \`json:"epoch"\`; Seq int64 \`json:"seq"\` }`, `func ParsePosition(s string) (Position, error)` ("<epoch>:<seq>"), `func (Position) String() string`, and `Position.UnmarshalJSON` accepting either that string or `{epoch, seq}`. `type Selector struct{ Topics, Types, Subjects, Projects []string; Scope string; Shared map[string]string \`json:"-"\` }` (`ScopeProject` default, `ScopeAccount`; `Shared` = project slug → namespace, filled by the transport from `Projects` after its access checks, per selector), `func (Selector) Validate() error`. `type Viewer struct{ Account, Project, Namespace string }`. `type Hub interface{ Publisher; Subscribe(v Viewer) *Stream; Epoch() string; SingleTenant() bool; Stats() Stats }`. `type Stream struct{ C <-chan CloudEvent }` with `Add(sel Selector, since *Position) (id string, err error)`, `Remove(id string) bool`, `Revoke(project string)` (drops it from every selector's Shared and emits `stream.revoked {project}`), `Last() Position`, `Close()`. `type HubOptions struct{ RingEvents int; RingBytes int64; QueueLen int; Now func() time.Time; Epoch string; SingleTenant bool }`, `func NewHub(o HubOptions) Hub`. `type Stats struct{ Published, Delivered, Dropped, Replayed, Refused uint64; RingEvents int; RingBytes int64; Streams int }`. Control events (`stream.*`) have `cluedseq` 0, id `<epoch>-c<n>` (own counter) and are never given an SSE `id:`.

- [ ] **Step 1: Write failing tests** — `TestPublishStampsSeqEpochID` (seq 1,2,3…, same epoch, id `<epoch>-<seq>`). `TestPublishNeverBlocks` (QueueLen 1, unread stream: 10 000 publishes return (guarded by a 10 s test timeout, no wall-clock assertion), `Stats.Dropped` ≥ 9 999). `TestUnroutableRefused` (Route{} on a multi-tenant hub → not delivered, `Stats.Refused` 1; delivered on a SingleTenant hub). `TestResumeLargerThanQueue` (QueueLen 8, ring holds 1 000 matching events, `Add` with since 0-position → all 1 000 delivered in order without a gap, then `stream.resumed`). `TestAddDoesNotHoldPublish` (a publisher goroutine keeps publishing while a 10 000-event replay drains; it is never blocked behind the reader). `TestOverflowSendsGap` (QueueLen 2; publish 1..5; drain → 1,2; publish 6 → `stream.gap` `{reason:"overflow", first_seq:3, last_seq:5}` then 6). `TestResumeReplaysExactly` (publish 1..10; `Add(sel, &{epoch,4})` → 5..10, then `stream.resumed {from:4,to:10}`, then live 11; no duplicates). `TestResumeTooOld` (RingEvents 5, publish 10, since 2 → gap `{reason:"too_old", oldest_seq:6}`). `TestResumeOtherEpoch` (gap `restart`). `TestResumeFutureSeq` (since seq 99 when current is 10 → gap `invalid`). `TestRingByteCap` (RingBytes 4 KiB evicts oldest; `Stats.RingBytes` ≤ cap). `TestAccountIsolation` (Route.Account a → never delivered nor replayed to viewer b in either scope). `TestProjectScope` (account-routed event with Project p2 not delivered to project-scope viewer p1; delivered on account scope; account scope with `Projects:[p1]` filters it out). `TestOwnNamespacedEventInAccountScope` (Route{Account:a, Namespace:n2, Project:p2} reaches viewer a in account scope without `projects`). `TestSharedNamespaceEvents` (Route{Namespace:n1, Project:p1}: project scope needs v.Namespace n1; account scope needs that selector's `Shared[p1] == n1`; a second selector on the same stream without Shared does not widen the first). `TestStarExcludesHighVolume`, `TestTypeWildcard` (`cloud.clued.session.*`), `TestSubjects`, `TestUnionDelivedOnce` (two selectors match → one delivery), `TestRemoveSelector`, `TestSelectorValidate` (unknown topic, scope "x", `a*b` → error).
- [ ] **Step 2: Run them and see them fail** — `cd mind-palace && go test ./events/ -run 'Hub|Publish|Overflow|Resume|Ring|Isolation|Scope|Shared|Star|Wildcard|Subjects|Union|Remove|Selector'`
- [ ] **Step 3: Implement visibility exactly as follows** (code below)

```go
func visible(r Route, sel Selector, v Viewer, singleTenant bool) bool {
	if r.Account != "" {
		if r.Account != v.Account { return false }
		if sel.Scope == ScopeAccount {
			return len(sel.Projects) == 0 || slices.Contains(sel.Projects, r.Project)
		}
		if r.Namespace != "" { return r.Namespace == v.Namespace }
		return r.Project == v.Project
	}
	if r.Namespace == "" { return singleTenant } // only `serve`; refused at Publish otherwise
	if sel.Scope == ScopeAccount { return sel.Shared[r.Project] == r.Namespace }
	return r.Namespace == v.Namespace
}
```
Matching: topic listed, or `*` and not HighVolume; `Types` empty or exact / trailing-`*` prefix; `Subjects` empty or contains `e.Subject`.
- [ ] **Step 4: Implement the hub** — One mutex guards seq, ring and stream set; nothing slow runs under it. `Publish`: stamp Seq/Epoch/ID, append to ring (evict by count then bytes), then for each stream with any visible+matching selector try a non-blocking send to its live queue; on full mark `lagging{first,last}`; a lagging stream's next successful send is preceded by the gap. **Replay by cursor**: `Add` with since validates the position under the lock, slices the ring entries with seq > since (binary search; a copy of pointers, no filtering) into the stream's replay cursor, records the current seq as the replay's end, registers the selector in *pending* state, and releases the lock. Each stream has one pump goroutine feeding `C`: it drains the replay cursor (filtering by visibility and by "not matched by a selector that was already live", outside the lock), emits `stream.resumed {from,to}`, then marks the selector live and continues from the live queue, skipping live events with seq ≤ the replay's end. Live events for a pending selector are held in the live queue (overflow still yields a gap), so nothing is lost or duplicated.
- [ ] **Step 5: Run them and see them pass** — `cd mind-palace && go test -race ./events/`
- [ ] **Step 6: Commit** — `git commit -s -m "events: the hub with routed fan-out, a bounded ring and resume"`

**Validation:** `cd mind-palace && go test -race ./events/`

### 1.4: Plan and story events everywhere: palace bridge, storeapi writes, GitHub docs sync

**Files:**
- Create: `mind-palace/events/bridge.go`
- Modify: `mind-palace/events/events.go`
- Modify: `mind-palace/store/store.go`
- Modify: `mind-palace/service/service.go`
- Modify: `mind-palace/service/templates.go`
- Modify: `mind-palace/server/storeapi/storeapi.go`
- Modify: `mind-palace/store/remotestore/remotestore.go`
- Modify: `mind-palace/ghsync/docs.go`
- Modify: `mind-palace/server/clued.go`
- Modify: `mind-palace/server/server.go`
- Modify: `mind-palace/cli/cli.go`
- Test: `mind-palace/events/bridge_test.go`
- Test: `mind-palace/service/publish_test.go`
- Test: `mind-palace/server/storeapi/storeapi_test.go`
- Test: `mind-palace/ghsync/docs_test.go`
- Test: `mind-palace/server/clued_test.go`

**Depends on:** 1.3

**Interfaces:**
- Consumes: `Hub`, `Publisher`, `Build` (1.1, 1.3).
- Produces: `func (b *Bus) Observe(fn func(Event)) (remove func())` (called synchronously inside `Publish`, before the lossy subscriber fan-out). `func FromDocEvent(e Event, r Route) (CloudEvent, error)` (`<kind>.<action>` → `cloud.clued.<kind>.<action>`, `template.*` → `cloud.clued.template.*`; data `{operation, document}` full; when that exceeds MaxFullBytes, preview `{operation, frontMatter, path}` with fetch `{rest: "GET /api/v1/<kind>/<id>", mcp: {tool: "<kind>_get", args: {"<kind>": id}}}`; deletes and templates as notice `{operation}`; subject = document or template id). `func Bridge(bus *Bus, p Publisher, r Route) (stop func())` built on `Observe`. `func (p *Palace) PublishSynced(src store.Store, rep *store.SyncReport, operation string)` (Copied → created, Overwritten → updated, `rep.Templates` → template.updated; documents read from `src`, the in-memory source the sync already holds). `func (p *Palace) PublishStored(d *model.Document, created bool, operation string)`, `PublishRemoved(kind, id, operation string)`, `PublishTemplate(kind, id string, deleted bool, operation string)`. `store.WithOperation(ctx, op) context.Context` / `store.Operation(ctx) string` (beside `WithForce`), set by `Service.save` and delete before the store call. storeapi: `const OperationHeader = "X-Clued-Operation"`; `type Write struct{ Project, Kind, ID string; Template, Deleted, Created bool; Next *model.Document; Operation string }`; `Options.AfterWrite func(ctx context.Context, w Write)` called after every successful document or template PUT/DELETE; `Created` = operation is `create`, or `prev` was loaded and absent (no extra read). remotestore sends `OperationHeader` from `store.Operation(ctx)`. `CluedOptions.Events events.Hub` (nil → `events.NewHub(events.HubOptions{})`), `func (c *Clued) Hub() events.Hub`. `server.Options.Hub events.Hub`. Palaces: `func (p *Palaces) OnOpen(fn func(key, project string, pal *service.Palace) (stop func()))`; `Palaces.Get` gains the project slug argument it is opened for.

- [ ] **Step 1: Write failing tests** — `TestObserveIsSynchronous` (a subscriber with a full buffer drops, the observer still sees all 1 000 events). `TestFromDocEventMapsTypes` (`plan.updated` + operation setStatus → `cloud.clued.plan.updated`, subject id, full; a 30 KiB plan → preview with frontMatter and fetch; `plan.deleted` → notice; `template.updated` subject = templateId). `TestBridgeForwardsAndStops`. `TestPublishSyncedEmitsCreatedAndUpdated` (palace bus receives `story.created` for a Copied id, `story.updated` for an Overwritten one and `template.updated` for a synced template, Operation "github-sync"). `TestRemoteWriteCarriesOperation` (remotestore over httptest: a `story_setStatus` through a clientcfg palace reaches storeapi with `X-Clued-Operation: setStatus`; a `story_create` with `create`). `TestStoreAPIAfterWrite` (PUT, DELETE, template PUT and DELETE each call AfterWrite once with kind, id and flags; an unconditional PUT with operation setStatus is not Created; a bad header value becomes `store`; a refused BeforePut never calls it). `TestSyncDocsPublishesGitHubSyncEvents` (ghsync docs_test: a story changed on the default branch → palace bus `story.updated`, Operation "github-sync"). `TestCluedPublishesStoreAPIWrites` (server: a legacy `/ws` subscriber and a hub stream on the project both receive the story update made by a remote client PUT, operation setStatus; the same write through the server's own service API arrives exactly once).
- [ ] **Step 2: Run them and see them fail** — `cd mind-palace && go test ./events/ ./service/ ./server/... ./ghsync/ ./store/remotestore/ -run 'FromDocEvent|Bridge|PublishSynced|RemoteWriteCarries|AfterWrite|SyncDocsPublishes|CluedPublishes'`
- [ ] **Step 3: Implement** — In `NewClued`: create or take the hub; `OnOpen` bridges each palace with `Route{Namespace: key, Project: slug}`; storeapi's `AfterWrite` takes the cached palace for the key and calls `PublishStored`/`PublishRemoved`/`PublishTemplate` with `w.Operation`. `mind-palace serve` builds a `SingleTenant` hub and bridges its fixed palace with `Route{}`. ghsync calls `palace.PublishSynced(mem, sr, "github-sync")` after `store.Sync`.
- [ ] **Step 4: Run them and see them pass, plus the legacy suites** — `cd mind-palace && go test -race ./events/ ./service/ ./server/... ./ghsync/ ./store/...`
- [ ] **Step 5: Commit** — `git commit -s -m "events: plan and story events from storeapi writes, the GitHub docs sync and every palace"`

**Validation:** `cd mind-palace && go test -race ./...`

### 1.5: Session lifecycle decorator, wired inside redaction

**Files:**
- Create: `mind-palace/session/sessionevents/sessionevents.go`
- Create: `mind-palace/session/sessionevents/project.go`
- Modify: `mind-palace/cli/session.go`
- Modify: `mind-palace/cli/server_run.go`
- Test: `mind-palace/session/sessionevents/sessionevents_test.go`
- Test: `mind-palace/cli/server_run_test.go`

**Depends on:** 1.4

**Interfaces:**
- Consumes: `Publisher`, `Build`, `Route` (1.1, 1.3); `CluedOptions.Events` (1.4).
- Produces: `func Wrap(inner session.Store, p events.Publisher, o Options) session.Store`; `type Options struct{ ProjectCache int /* 4096 */; ResolveWait time.Duration /* 2s */; Now func() time.Time; Logger *slog.Logger }`. Mapping: `SessionStateChanged` hook event → `session.state_changed {from,to,reason,at}`, preceded by `session.started {state,at}` when `from` is ""; `ModelChanged` → `session.model_changed {from,to,at}`; `SetSessionMeta` → `session.updated {fields}`; `DeleteSessions` → one `session.deleted` per `Forgotten` id. `SetGitInfoIfMissing` publishes nothing (it carries no account) and only feeds the project cache. Every event's Account comes from an explicit account argument or the record's `account_id`; a write without one publishes nothing. **Project resolution** (never on the write path): the cache `session_id → project_slug` is filled from `UpsertSession` (`ProjectSlugOf`) and `SetGitInfoIfMissing` (`projects.Slug(origin)`); misses are never cached. An event whose session's slug is unknown waits in that session's FIFO (≤ 64 events) while one background `GetSession` runs (once, retried after 1 s); the FIFO is published in order as soon as the slug is known (from the lookup or a later `UpsertSession`), or after `ResolveWait` with Project "" (account scope only). `session.deleted` takes the project from the cache, else "". cli: `capturing(store, cfg, pub events.Publisher)` (cli/session.go) returns `redact.FromConfig(sessionevents.Wrap(store, pub, …), cfg)`; nil pub skips the wrap.

- [ ] **Step 1: Write failing tests** — `TestWrapPassesConformance` (`sessiontest` suite over `Wrap(memsession.New(), hub, Options{})`). `TestStartedThenStateChanged` (`livestate.Observe` twice with "working", then "waiting" → `session.started`, `session.state_changed{from:"",to:"working"}`, `session.state_changed{from:"working",to:"waiting"}`; the repeated "working" emits nothing). `TestNoEventOnInnerError` (unknown session → no event). `TestNoAccountNoEvent` (`SetGitInfoIfMissing` publishes nothing; a hook record without `account_id` publishes nothing). `TestProjectFromUpsertNoLookup` (UpsertSession with GitOrigin, then 5 events → zero `GetSession` calls, `cluedproject` = slug). `TestEventBeforeSessionWaitsForSlug` (fake clock: hook event first, `GetSession` → ErrNotFound, then `UpsertSession` → the held event is published with the slug, in order before later ones). `TestUnresolvedPublishesAfterWait` (no slug ever → published after 2 s with no `cluedproject`). `TestWriteNotDelayedByLookup` (a `GetSession` that blocks does not block `InsertHookEvent`). `TestMetaPublishesUpdated`, `TestModelChanged`, `TestDeleteSessionsPublishesDeleted`. `TestEventsCarryRedactedValues` (cli: `capturing` with `redactAtCapture: true`, `redactPatterns: ["sk-[a-z0-9]+"]`; `InsertHookEvent` with tool_input "key sk-abc123" → the `hook.*` event (or, before 2.1, the event recorded by a test publisher) carries the masked value).
- [ ] **Step 2: Run them and see them fail** — `cd mind-palace && go test ./session/sessionevents/ ./cli/ -run 'Wrap|Started|NoEvent|NoAccount|Project|Before|Unresolved|NotDelayed|Meta|Model|DeleteSessions|Redacted'`
- [ ] **Step 3: Implement** — Every method delegates; publishing ones call inner first and publish only on nil error. `server run` creates the hub, passes it to `capturing` and as `CluedOptions.Events`. The daemon passes nil until 4.2.
- [ ] **Step 4: Run them and see them pass** — `cd mind-palace && go test -race ./session/... ./cli/ ./server/...`
- [ ] **Step 5: Commit** — `git commit -s -m "sessionevents: session lifecycle events, published inside redaction"`

**Validation:** `cd mind-palace && go test -race ./session/... ./cli/`

### 1.6: WebSocket topic mode

**Files:**
- Create: `mind-palace/server/ws/topics.go`
- Create: `mind-palace/server/eventstream/resolver.go`
- Modify: `mind-palace/server/ws/ws.go`
- Modify: `mind-palace/server/server.go`
- Test: `mind-palace/server/ws/topics_test.go`
- Test: `mind-palace/server/eventstream/resolver_test.go`

**Depends on:** 1.3, 1.4

**Interfaces:**
- Consumes: `Hub.Subscribe`, `Stream.Add/Remove`, `Selector`, `Position`, `Viewer` (1.3).
- Produces: `ws.Options{ CheckOrigin; WriteTimeout; Hub events.Hub; Resolver eventstream.Resolver; Recheck time.Duration /* 60s */ }`; `server/eventstream` with `Resolver` and `Recheck` (see Step 3); a `projects` entry the resolver refuses fails the subscribe with `ok:false` kind `forbidden`. Subscribe params add `topics, types, subjects, scope, projects, since` (`{epoch, seq}`); topic mode iff `topics` non-empty. Reply result `{subscription, epoch, seq, topics, scope}`; `unsubscribe` with `{subscription}`. Upgrader `Subprotocols: []string{"clued.events.v1"}`. A connection opens one `events.Stream` on its first topic subscribe. Replies go through a reply queue that blocks the reader when full (never dropped); events come only from the stream. `server.Options.Viewer` threads the viewer func.

- [ ] **Step 1: Write failing tests** — `TestTopicSubscribeReceivesCloudEvents` (subscribe `{topics:["story"]}`, then create a story over the same socket → collect frames until both the `ok` reply and a frame with `specversion` "1.0" and type `cloud.clued.story.created` were seen, in either order). `TestLegacyFramesUnchanged` (bare subscribe still yields frames with `event` and no `specversion`). `TestTopicResumeOverSocket`. `TestUnsubscribeBySubscription`. `TestSubprotocolEchoed`. `TestRepliesNeverDropped` (stream saturated by 1 000 events, 50 pings → 50 pongs). `TestUnknownTopicRejected` (`ok:false`, kind BadRequest). Existing `ws_test.go` unmodified.
- [ ] **Step 2: Run them and see them fail** — `cd mind-palace && go test ./server/ws/`
- [ ] **Step 3: Implement** — Writer goroutine selects on replies, legacy events and stream events; legacy `send` keeps its drop-when-full rule for legacy frames only. The account-scope resolution of `projects` into `Selector.Shared` and its periodic recheck live in `server/eventstream` (created here as `type Resolver interface{ Viewer(r *http.Request) (events.Viewer, error); Shared(ctx context.Context, projects []string) (map[string]string, error) }` and `func Recheck(ctx context.Context, s *events.Stream, sels func() []events.Selector, res Resolver, every time.Duration)`), so 1.8 and 4.2 reuse them; 1.7 provides the clued implementation.
- [ ] **Step 4: Run them and see them pass** — `cd mind-palace && go test -race ./server/...`
- [ ] **Step 5: Commit** — `git commit -s -m "ws: topic subscriptions sending CloudEvents"`

**Validation:** `cd mind-palace && go test -race ./server/...`

### 1.7: Clued viewer, account scope and reusable tickets

**Files:**
- Create: `mind-palace/server/tickets/tickets.go`
- Modify: `mind-palace/server/auth/auth.go`
- Modify: `mind-palace/server/clued.go`
- Modify: `mind-palace/server/ws/ws.go`
- Modify: `mind-palace/server/ws/topics.go`
- Test: `mind-palace/server/tickets/tickets_test.go`
- Test: `mind-palace/server/clued_events_test.go`

**Depends on:** 1.6

**Interfaces:**
- Consumes: `eventstream.Resolver`/`Recheck`, `Stream.Revoke` (1.3, 1.6).
- Produces: `tickets.New(o Options) *Store`, `Options{ TTL time.Duration /* 5m */; PerPrincipal int /* 20 */; Max int /* 10000 */; Now func() time.Time }` (expired tickets pruned on every Mint; `ErrFull` when the principal holds `PerPrincipal` live tickets or the store holds `Max`), `func (s *Store) Mint(p auth.Principal, project string) (ticket string, expires time.Time, err error)` (32 random bytes, base64url), `func (s *Store) Redeem(t string) (auth.Principal, string, bool)` (reusable until expiry). `const tickets.Path = "/api/v1/events/ticket"` (POST, bearer, envelope result `{ticket, expires_at, project}`, CORS per the constraints). `auth.Middleware` is **unchanged**; `func auth.WithTicket(ctx) context.Context`, `func auth.Ticketed(ctx) bool`. In clued.go the root handler checks GET `/ws` and GET `/api/v1/events` with a `ticket` query first: a valid ticket dispatches straight to the protected mux with the principal, the ticketed mark and the ticket's project header set; an invalid one is 401; every other request goes through `auth.Middleware` as today. ws `CheckOrigin`: any origin when ticketed, else same host. The clued `Resolver`: Viewer = Account from the principal, Project from `RequestProject`, Namespace from the request's namespace; `Shared(projects)` = for each slug `AllowProject` + the namespace function, refusing the subscribe if any fails; `Recheck` re-resolves every 60 s and calls `Stream.Revoke` for a project that no longer resolves to the same namespace.

- [ ] **Step 1: Write failing tests** — `TestMintRedeemReusableUntilExpiry`, `TestExpired`, `TestFullPerPrincipal` (21st live ticket of one principal → ErrFull; another principal still mints; expired ones are pruned), `TestTicketMintCORS` (OPTIONS preflight from https://example.com allows `Authorization`; POST answer carries `Access-Control-Allow-Origin: *` and no credentials header), `TestBearerPathsUnchanged` (every existing route still requires the bearer header). `TestTicketOpensWSFromForeignOrigin` (Origin https://example.com + ticket → 101). `TestForeignOriginWithoutTicketRefused` (bearer + foreign Origin → 403). `TestTicketBoundToProject` (ticket for p1, `?project=p2` → socket on p1). `TestTicketOnlyOnEventPaths` (GET `/api/v1/plans?ticket=` → 401). `TestAccountScopeRespectsTokenProjects` (token Projects [p1]; account subscribe naming p2 → `ok:false` forbidden; shared p2 events never delivered). `TestRevokedProjectEndsWithRevoked` (NamespaceCtx starts refusing p1 → within one recheck (test clock) `stream.revoked {project:p1}` and no further p1 shared events). `TestOwnAccountEventsAcrossProjects` (account scope without `projects` still receives own session events of every project).
- [ ] **Step 2: Run them and see them fail** — `cd mind-palace && go test ./server/... -run 'Ticket|Mint|Expired|Full|Origin|AccountScope|Revoked|OwnAccount'`
- [ ] **Step 3: Implement** — The recheck interval is a ws option (default 60 s) so tests use a short one.
- [ ] **Step 4: Run them and see them pass** — `cd mind-palace && go test -race ./server/...`
- [ ] **Step 5: Commit** — `git commit -s -m "server: event tickets for browsers and account-scoped subscriptions"`

**Validation:** `cd mind-palace && go test -race ./server/...`

### 1.8: SSE topic mode

**Files:**
- Create: `mind-palace/server/eventstream/sse.go`
- Modify: `mind-palace/server/httpapi/httpapi.go`
- Modify: `mind-palace/server/server.go`
- Test: `mind-palace/server/eventstream/sse_test.go`
- Test: `mind-palace/server/httpapi/events_test.go`

**Depends on:** 1.7

**Interfaces:**
- Consumes: Hub, `eventstream.Resolver`/`Recheck` (1.3, 1.6, 1.7).
- Produces: `func eventstream.SSEHandler(hub events.Hub, res Resolver, o SSEOptions) http.Handler` (no palace; mounted by the server and, in 4.2, the daemon). httpapi's `events` route delegates to it when any of `topics, types, subjects, scope, projects, since` is in the query (comma lists), before resolving a palace; legacy queries keep today's path. `ready` event data `{epoch, seq, topics, scope}`; each hub event `id: <epoch>:<seq>`, `event: <type>`, `data: <CloudEvent>`; control events (`stream.*`) are sent **without** an `id:` line, so `Last-Event-ID` always names a real event; resume from `Last-Event-ID` or `?since=<epoch>:<seq>` (header wins); the same 60 s `Recheck` as the WebSocket; CORS on ticketed requests per the constraints.

- [ ] **Step 1: Write failing tests** — `TestSSETopicStream`, `TestSSELastEventIDResume` (reconnect with the last id → only later events, then `stream.resumed`), `TestSSEControlEventsHaveNoID` (after a gap, the browser's `Last-Event-ID` is still the last real event's), `TestSSESinceParam`, `TestSSELegacyUnchanged` (`?kind=story` frames identical to today), `TestSSEBadTopic400` (envelope kind bad_request), `TestSSETicketReconnect` (same `?ticket=` URL twice within TTL both stream; the answer carries `Access-Control-Allow-Origin: *`), `TestSSERevoked` (same as the WebSocket test, over SSE).
- [ ] **Step 2: Run them and see them fail** — `cd mind-palace && go test ./server/httpapi/ -run SSE`
- [ ] **Step 3: Implement**
- [ ] **Step 4: Run them and see them pass** — `cd mind-palace && go test -race ./server/...`
- [ ] **Step 5: Commit** — `git commit -s -m "httpapi: SSE topic mode with Last-Event-ID resume"`

**Validation:** `cd mind-palace && go test -race ./server/...`

### 1.9: Conformance suite, `events tail` and the protocol docs

**Files:**
- Create: `mind-palace/events/eventstest/eventstest.go`
- Create: `mind-palace/cli/events.go`
- Modify: `mind-palace/server/server.go`
- Modify: `mind-palace/server/clued.go`
- Modify: `mind-palace/cli/server_run.go`
- Modify: `PROTOCOL.md`
- Modify: `docs/server.md`
- Modify: `docs/events/asyncapi.yaml`
- Test: `mind-palace/events/eventstest/eventstest_test.go`
- Test: `mind-palace/cli/events_test.go`

**Depends on:** 1.2, 1.8

**Interfaces:**
- Consumes: `ValidateEvent` (1.2), the WS/SSE topic mode and tickets (1.6–1.8).
- Produces: `type Target struct{ BaseURL, Token, Project, OtherToken string; HTTPClient *http.Client }`; `type Failure struct{ Check, Detail string }`; `func Check(ctx context.Context, tg Target) []Failure` (creates a story through REST and expects `story.created` on WS and SSE; every frame passes `ValidateEvent`; seq strictly increasing; resume and `stream.resumed`; ticket from a foreign origin; with `OtherToken`, that no event of `Token`'s account reaches it); `func Run(t testing.TB, tg Target)`. CLI: `mind-palace events tail [--topics] [--types] [--subjects] [--scope] [--projects] [--since]` (remote mode: serverUrl/serverToken and the repository's project; `--daemon` comes in 4.2) prints one CloudEvent JSON per line and reconnects with resume; `mind-palace events conformance --url --token --project [--other-token]` prints failures and exits 1 on any. Server pieces of the design's §5, §7 and §8: `GET /api/v1/events/types` (the catalogue: type, topic, high_volume, dataschema) and `GET /api/v1/events/schemas/v1/{short}.json` (embedded schema, `application/schema+json`), both public read-only and CORS-open; `/health` gains `"events": Stats` when a hub is set; `server run` flags `--events-ring` (10000), `--events-ring-bytes` (33554432), `--events-queue` (256), env `CLUED_SERVER_EVENTS_RING`, `CLUED_SERVER_EVENTS_RING_BYTES`, `CLUED_SERVER_EVENTS_QUEUE`.

- [ ] **Step 1: Write failing tests** — `TestCheckPassesAgainstServer` (clued server with `--store memory` in httptest, two tokens: `Check` returns no failures). `TestCheckCatchesInvalidFrame` (a fake server sending one event without `cluedseq` → a failure naming `schema`). `TestTailPrintsJSONLines` (story create → one line, valid JSON with type `cloud.clued.story.created`). `TestTypesAndSchemaRoutes` (types list equals `events.Types()`; each listed schema URL answers its embedded bytes; unknown → 404 envelope). `TestHealthReportsEventStats`. `TestServerRunEventFlags` (flags and env reach `HubOptions`).
- [ ] **Step 2: Run them and see them fail** — `cd mind-palace && go test ./events/eventstest/ ./cli/ -run 'Check|Tail'`
- [ ] **Step 3: Implement, then document** — PROTOCOL.md: §7.5 and §7.6 gain the topic parameters, frames and resume; new §7.15 Events with the envelope table, the catalogue (one row per type: topic, subject, payload tier, schema link), tickets, CORS, scopes, `stream.*` and the types/schema routes; link `docs/events/asyncapi.yaml`. docs/server.md: hub flags, limits and the `/health` counters.
- [ ] **Step 4: Run them and see them pass** — `cd mind-palace && go test -race ./...`
- [ ] **Step 5: Commit** — `git commit -s -m "events: conformance suite, events tail and the protocol reference"`

**Validation:** `cd mind-palace && go test -race ./...`

## Phase 2: The session domain

### 2.1: Hook topic

**Files:**
- Modify: `mind-palace/session/sessionevents/sessionevents.go`
- Modify: `mind-palace/events/catalog.go`
- Test: `mind-palace/session/sessionevents/hook_test.go`

**Depends on:** 1.5

**Interfaces:**
- Consumes: `Wrap` (1.5).
- Produces: `InsertHookEvent` of any name other than the synthetic ones (`SessionStateChanged`, `ModelChanged`, `LimitsSampled`, `MemorySaved`, `ContextCollected`, and the `session.*EventName` constants) → `cloud.clued.hook.<snake_case>` for the hook events registered in `hooks/hooks.json` (the catalogue lists them; a test reads `../../hooks/hooks.json` and checks every registered event has a type), `cloud.clued.hook.other` (data carries `hook_event_name`) otherwise; topic `hook`, HighVolume. Preview: `{hook_event_name, tool_name, tool_use_id, created_at, excerpt}` (excerpt = first 512 chars of the JSON of `tool_input` or `prompt`), fetch `{mcp:{tool:"get_activities", args:{session_id}}}`. `func snake(name string) string`.

- [ ] **Step 1: Write failing tests** — `TestHookEventPublished` (PreToolUse → `cloud.clued.hook.pre_tool_use`, full). `TestOversizeHookIsPreview` (20 KiB tool_input → preview with 512-char excerpt). `TestUnknownHookIsOther`. `TestSyntheticNamesNotHook` (a `SessionStateChanged` insert yields no `hook.*`). `TestSnake` (`UserPromptSubmit` → `user_prompt_submit`).
- [ ] **Step 2: Run them and see them fail** — `cd mind-palace && go test ./session/sessionevents/ -run 'Hook|Synthetic|Snake'`
- [ ] **Step 3: Implement, with schemas, goldens, AsyncAPI messages and PROTOCOL rows for each hook type**
- [ ] **Step 4: Run them and see them pass** — `cd mind-palace && go test -race ./session/... ./events/`
- [ ] **Step 5: Commit** — `git commit -s -m "sessionevents: the hook topic"`

**Validation:** `cd mind-palace && go test -race ./session/... ./events/`

### 2.2: Transcript topic

**Files:**
- Modify: `mind-palace/session/sessionevents/sessionevents.go`
- Modify: `mind-palace/events/catalog.go`
- Test: `mind-palace/session/sessionevents/transcript_test.go`
- Test: `mind-palace/events/load_test.go`

**Depends on:** 2.1

**Interfaces:**
- Consumes: `Wrap` (1.5).
- Produces: `UpsertTranscriptLines` → `transcript.lines_appended` per session, **coalesced in the decorator**: lines of one session accumulate until 250 ms pass since the first, 50 lines, or a different call's lines would exceed the 8 KiB excerpt budget, then one event is published (the daemon's tailer writes one line per call, `session/daemon/daemon.go:287`; remote catch-up writes batches). `Options.CoalesceWindow` (250 ms) and `Options.Now` make it testable; `Close()` on the wrapped store (if the inner has none, a no-op wrapper method on the decorator) flushes pending batches. Event data `{session_id, from_seq, to_seq, count, lines:[{seq, type, excerpt}], truncated}` (excerpt 512 chars of the line's text, lines added until 8 KiB, then `truncated:true`), payload preview, fetch `{rest:"POST /api/v1/session/transcript-lines/query", mcp:{tool:"get_lines", args:{session_id, from_seq, to_seq}}}`. `UpsertSubagentLine` → `transcript.subagent_lines_appended {session_id, subagent_id, seq}`. `UpsertBlob` → `transcript.blob_stored` notice `{session_id, path}`. Topic `transcript`, HighVolume. Re-sent lines publish again (at least once; documented).

- [ ] **Step 1: Write failing tests** — `TestLinesAppendedIsOneBatch` (one call with 300 lines → events of ≤ 50 lines each, contiguous seq ranges, encoded data ≤ 16 KiB). `TestPerLineCallsCoalesced` (fake clock: 30 single-line calls within 250 ms → one event, count 30; a 31st after the window → a new event). `TestCloseFlushes`. `TestSubagentLine`, `TestBlobNotice`. `TestSlowSubscriberBoundedUnderTranscriptLoad` (events/load_test.go: hub with defaults, a never-read stream, 10 000 transcript events → `Stats.RingBytes` ≤ 32 MiB and `Stats.Dropped` > 0; draining yields the 256 queued events, then after one more publish a `stream.gap` reason overflow, then that event).
- [ ] **Step 2: Run them and see them fail** — `cd mind-palace && go test ./session/sessionevents/ ./events/ -run 'Lines|Subagent|Blob|SlowSubscriber'`
- [ ] **Step 3: Implement, with schemas, goldens, AsyncAPI messages and PROTOCOL rows**
- [ ] **Step 4: Run them and see them pass** — `cd mind-palace && go test -race ./session/... ./events/`
- [ ] **Step 5: Commit** — `git commit -s -m "sessionevents: the transcript topic, batched"`

**Validation:** `cd mind-palace && go test -race ./session/... ./events/`

### 2.3: Context topic

**Files:**
- Create: `mind-palace/session/sessionevents/context.go`
- Modify: `mind-palace/events/catalog.go`
- Test: `mind-palace/session/sessionevents/context_test.go`

**Depends on:** 1.5

**Interfaces:**
- Consumes: `Wrap` (1.5); the `ContextCollected` payload (`sections` map, `cwd`, `collected_at`) of `collect/snapshot`.
- Produces: `context.changed {session_id?, cwd, initial, changed:[names], removed:[names], sections:{name:{body, truncated}}}` (only changed sections; body capped at 4 KiB). Comparison state: LRU of 1 024 entries keyed by account + (session_id, or `cwd:`+cwd), each holding section name → SHA-256. No event when nothing changed and the entry existed. Subject = session id, else cwd.

- [ ] **Step 1: Write failing tests** — `TestInitialSnapshotAllSections` (initial true, all names). `TestOnlyChangedSections` (BRANCH changed → changed [BRANCH], sections has only BRANCH). `TestNoChangeNoEvent`. `TestRemovedSection`. `TestSectionCap` (10 KiB body → 4 KiB, truncated true). `TestNoSessionKeyedByCwd`.
- [ ] **Step 2: Run them and see them fail** — `cd mind-palace && go test ./session/sessionevents/ -run 'Snapshot|Changed|NoChange|Removed|SectionCap|Cwd'`
- [ ] **Step 3: Implement, with schema, golden, AsyncAPI message and PROTOCOL row**
- [ ] **Step 4: Run them and see them pass** — `cd mind-palace && go test -race ./session/... ./events/`
- [ ] **Step 5: Commit** — `git commit -s -m "sessionevents: context changes by section"`

**Validation:** `cd mind-palace && go test -race ./session/... ./events/`

### 2.4: Memory, limits and usage topics

**Files:**
- Modify: `mind-palace/session/sessionevents/sessionevents.go`
- Modify: `mind-palace/events/catalog.go`
- Test: `mind-palace/session/sessionevents/derived_test.go`

**Depends on:** 1.5

**Interfaces:**
- Consumes: `Wrap` (1.5).
- Produces: `MemorySaved` → `memory.saved {kind, hash, scope fields the record carries (day, month, session_id), text}` full when small, else preview with 1 KiB excerpt and fetch `{mcp:{tool:"search_memory"}}`. `DeleteMemory` → `memory.forgotten {count}` (only when count > 0). `LimitsSampled` → `limits.sampled` (the record minus account_id). `InsertOtelEvents` → when the returned stored count > 0, one `usage.recorded` notice per session in the batch `{session_id, received, stored_in_batch}` (the store does not say which events were new, so no sums), fetch `{mcp:{tool:"get_session_context", args:{session_id}}}`, routed by that session's account and project. Duplicates: a `MemorySaved` the store drops by hash, and WAL replays, publish again (at least once; documented in PROTOCOL).

- [ ] **Step 1: Write failing tests** — `TestMemorySavedKinds` (kinds entry, session-summary, day, checkpoint, digest each publish with that kind). `TestMemoryForgottenCount` (0 deleted → no event). `TestLimitsSampled`. `TestUsageRecordedPerSession` (a batch spanning s1 and s2 → two notices with their own routes; an all-duplicate batch (stored 0) → none).
- [ ] **Step 2: Run them and see them fail** — `cd mind-palace && go test ./session/sessionevents/ -run 'Memory|Limits|Usage'`
- [ ] **Step 3: Implement, with schemas, goldens, AsyncAPI messages and PROTOCOL rows**
- [ ] **Step 4: Run them and see them pass** — `cd mind-palace && go test -race ./session/... ./events/`
- [ ] **Step 5: Commit** — `git commit -s -m "sessionevents: memory, limits and usage topics"`

**Validation:** `cd mind-palace && go test -race ./session/... ./events/`

## Phase 3: Code, code graph and GitHub

### 3.1: `code.Store` decorator and transport wiring

**Files:**
- Create: `mind-palace/code/codeevents/codeevents.go`
- Modify: `mind-palace/server/clued.go`
- Modify: `mind-palace/events/catalog.go`
- Test: `mind-palace/code/codeevents/codeevents_test.go`
- Test: `mind-palace/server/clued_events_test.go`

**Depends on:** 1.4

**Interfaces:**
- Consumes: `Publisher`, `Route` (1.3).
- Produces: `func Wrap(inner code.Store, p events.Publisher, r events.Route) code.Store` (idempotent: wrapping a store already wrapped for the same publisher returns it). `Commit` → `code.committed {worktree, ref, seq, session_id, upserts, deletes, full, paths (≤100), truncated}`; `PutWorktree` → `code.worktree_updated`; `RemoveWorktree` → `code.worktree_removed`; `RemoveRef` → `code.ref_removed`; `AppendEvents` → one `github.activity {kind, delivery, repo, ref, commit, …}` per event. Route: r with `Account` = the change's Owner for client worktrees, "" for GitHub-backed ones (`gh_` prefix) and for activity; worktree removals read the worktree's owner before delegating. clued.go wraps every store `CluedOptions.Code` opens with `Route{Namespace: key, Project: slug}`.

- [ ] **Step 1: Write failing tests** — `TestWrapPassesCodetest` (`codetest` conformance over the wrapper). `TestCommitEvent` (150 paths → 100 listed, truncated). `TestClientWorktreeCommitPrivateToOwner` (two viewers on one namespace: owner receives, other does not; both receive a `gh_` worktree commit). `TestActivityPerEvent`. `TestWrapIdempotent` (double wrap → one event per commit). `TestTransportCommitPublishes` (server: a code-sync commit over codeapi → hub stream receives `code.committed` with `cluedproject` slug).
- [ ] **Step 2: Run them and see them fail** — `cd mind-palace && go test ./code/codeevents/ ./server/ -run 'Codetest|Commit|Private|Activity|Idempotent|Transport'`
- [ ] **Step 3: Implement, with schemas, goldens, AsyncAPI messages and PROTOCOL rows**
- [ ] **Step 4: Run them and see them pass** — `cd mind-palace && go test -race ./code/... ./server/...`
- [ ] **Step 5: Commit** — `git commit -s -m "codeevents: code and activity-log events"`

**Validation:** `cd mind-palace && go test -race ./code/... ./server/...`

### 3.2: GitHub sync events

**Files:**
- Modify: `mind-palace/ghsync/ghsync.go`
- Modify: `mind-palace/ghsync/service.go`
- Modify: `mind-palace/ghsync/docs.go`
- Modify: `mind-palace/events/catalog.go`
- Test: `mind-palace/ghsync/events_publish_test.go`

**Depends on:** 3.1

**Interfaces:**
- Consumes: `codeevents.Wrap` (3.1), `Publisher`.
- Produces: `ghsync.Options.Events events.Publisher` and `Options.Route func(t Target, slug string) events.Route` (nil either → no events; the host maps targets to namespaces). `ghsync.New` wraps `Options.Code` so every store it opens (code runs and `ActivityDocsRecorder` alike) goes through `codeevents.Wrap` with the claim's route. Events (shared route): `github.sync_started|sync_completed|sync_failed {repo, worktree, ref, run: "code"|"docs"|"import", report?, error?}` around each job (error text without tokens or URLs with credentials); `github.import_completed`. Installation events arrive before any target is known, so `github.installation_changed {installation, action, repository}` and `github.import_queued {installation, repository}` are published **per repository**: `Handle` calls `Claims.Claim(installation, repository)` for each listed repository and publishes with that claim's route; an unclaimed repository (ErrNotFound) publishes nothing.

- [ ] **Step 1: Write failing tests** — Using `ghapp/ghapptest`: `TestPushPublishesSyncLifecycle` (started then completed with the code report; failure path → sync_failed). `TestInstallationEventsPerClaimedRepository` (installation created listing r1 (claimed) and r2 (unclaimed) → `installation_changed` and `import_queued` for r1 only, routed to r1's namespace). `TestDocsActivityPublishes` (a docs sync's activity entries reach the publisher). `TestActivityAndCommitsPublishedOnce` (host opener already wrapped → no duplicates). `TestNoPublisherNoEvents`.
- [ ] **Step 2: Run them and see them fail** — `cd mind-palace && go test ./ghsync/ -run 'Publishes|Installation|ActivityAndCommits|NoPublisher'`
- [ ] **Step 3: Implement, with schemas, goldens, AsyncAPI messages and PROTOCOL rows**
- [ ] **Step 4: Run them and see them pass** — `cd mind-palace && go test -race ./ghsync/ ./events/`
- [ ] **Step 5: Commit** — `git commit -s -m "ghsync: sync, import and installation events"`

**Validation:** `cd mind-palace && go test -race ./ghsync/ ./events/`

### 3.3: Code graph indexing events

**Files:**
- Modify: `mind-palace/codeindex/service.go`
- Modify: `mind-palace/codeindex/lifecycle.go`
- Modify: `mind-palace/cli/server_run.go`
- Modify: `mind-palace/events/catalog.go`
- Test: `mind-palace/codeindex/events_test.go`

**Depends on:** 1.3

**Interfaces:**
- Consumes: `Publisher`, `Route`.
- Produces: `codeindex.Options.Events events.Publisher`, `Options.Route func(project string) events.Route` (project = the namespaced key the indexer works on). Shared events: `graph.index_started {layer, pending}` when a consumer run takes a lease with work; `graph.index_progress {layer, applied, pending}` at most once per second per project and layer; `graph.index_completed {layer, cursor, files, duration_ms}`; `graph.index_failed {layer, error, retry_in_ms}`; `graph.rebuilt` (RebuildResult); `graph.checked {ok, mismatched_layers, repaired}` only when a check finds a mismatch or repairs one (a clean `RunChecks` round publishes nothing). `server run --graph` passes the hub and a route built from the key.

- [ ] **Step 1: Write failing tests** — `TestIndexRunPublishesLifecycle` (memgraph + memcode: commit, run → started, ≥1 progress, completed). `TestProgressThrottled` (fake clock: 100 batches within 1 s → one progress). `TestIndexFailurePublishesFailed`. `TestRebuildPublishes`. `TestCleanCheckPublishesNothing` and `TestMismatchCheckPublishes`.
- [ ] **Step 2: Run them and see them fail** — `cd mind-palace && go test ./codeindex/ -run 'Publishes|Throttled|Failure|RebuildAndCheck'`
- [ ] **Step 3: Implement, with schemas, goldens, AsyncAPI messages and PROTOCOL rows**
- [ ] **Step 4: Run them and see them pass** — `cd mind-palace && go test -race ./codeindex/ ./events/ ./cli/`
- [ ] **Step 5: Commit** — `git commit -s -m "codeindex: code graph indexing events"`

**Validation:** `cd mind-palace && go test -race ./codeindex/ ./events/`

## Phase 4: Remaining clients

### 4.1: MCP `watch` topic mode

**Files:**
- Modify: `mind-palace/server/mcpserver/mcpserver.go`
- Modify: `mind-palace/server/server.go`
- Modify: `mind-palace/server/clued.go`
- Test: `mind-palace/server/mcpserver/watch_topics_test.go`

**Depends on:** 1.7

**Interfaces:**
- Consumes: Hub, Viewer (from the MCP request context's principal and project).
- Produces: `watch` input schema adds `topics, types, subjects, scope, projects` (arrays/strings) and `since` (the string "<epoch>:<seq>" or the `{epoch, seq}` object `next` returns, via `Position.UnmarshalJSON`). With `topics`: result `{events:[CloudEvent], next:{epoch, seq}, timedOut}`, at most 500 events per call (the rest stay in the ring for the next call's `since`), same wait and 100 ms settle as today. Without: unchanged. `mcpserver.Options.Hub`, `Options.Resolver func(ctx context.Context, req *mcp.CallToolRequest) (eventstream.Resolver-compatible viewer and shared map)`: the clued server builds the viewer from the principal on the context and `X-Clued-Project` from `req.Extra.Header` (go-sdk v1.8.0 `RequestExtra.Header`), for both the single-palace server and `Multi`. The stdio `mind-palace mcp` server (cli/cli.go) creates a `SingleTenant` hub bridged to its palace, so topic mode covers its plan/story/template topics.

- [ ] **Step 1: Write failing tests** — `TestWatchTopicsReturnsCloudEvents`. `TestWatchNextLosesNothing` (two calls, events published between them → all delivered once). `TestWatchLegacyUnchanged` (existing watch tests unmodified). `TestWatchCapsAt500` (1 200 queued → 500, then `since: next` → 500, then 200). `TestWatchSinceAcceptsObject`. `TestWatchMultiUsesHeaderProject`.
- [ ] **Step 2: Run them and see them fail** — `cd mind-palace && go test ./server/mcpserver/ -run Watch`
- [ ] **Step 3: Implement**
- [ ] **Step 4: Run them and see them pass** — `cd mind-palace && go test -race ./server/...`
- [ ] **Step 5: Commit** — `git commit -s -m "mcpserver: watch topics and resume"`

**Validation:** `cd mind-palace && go test -race ./server/...`

### 4.2: The daemon's event socket

**Files:**
- Modify: `mind-palace/session/daemon/daemon.go`
- Modify: `mind-palace/cli/session.go`
- Modify: `mind-palace/server/ws/ws.go`
- Test: `mind-palace/session/daemon/events_test.go`

**Depends on:** 1.8, 2.4

**Interfaces:**
- Consumes: ws and SSE handlers with Hub and Viewer (1.6, 1.8), `tickets.Store` (1.7), `sessionevents.Wrap` (1.5).
- Produces: `daemon.Options.Events events.Hub`, `Options.EventsTokenPath string`. On start: token file created when missing (32 random bytes hex, mode 0600, re-chmod if wider). Routes (all refuse a non-loopback `RemoteAddr`, since `--addr` may bind elsewhere): GET `/ws` and GET `/api/v1/events` (`eventstream.SSEHandler`) requiring `Authorization: Bearer <token>` or `?ticket=`; a request with `Origin` is accepted on them only with a ticket. POST `/api/v1/events/ticket` requires the bearer token and refuses any `Origin`, so tickets are minted by non-browser code (the VSCode extension host, a CLI) and handed to the webview or page. `/event` unchanged. Resolver: Viewer Account = daemon AccountID, Project from `X-Clued-Project`/`?project=`, no Namespace; `Shared` always empty (no shared events locally). `ws` accepts a nil palace: service ops and the legacy `subscribe` answer `ok:false` kind `unavailable`; topic mode works. The daemon is built with the hub; cli's daemon command passes it to `capturing`. `mind-palace events tail --daemon` reads the token file and the daemon port from config.

- [ ] **Step 1: Write failing tests** — `TestDaemonEventsRequireToken` (no/wrong token → 401). `TestDaemonTokenFileMode0600` (and a 0644 file is tightened). `TestDaemonStreamsStateChange` (POST a Stop hook to `/event` → `session.state_changed` on `/ws`). `TestDaemonForeignOriginNeedsTicket` (Origin without ticket → 403, with ticket → 101). `TestDaemonEventStillRefusesOrigin`. `TestDaemonTicketMintRefusesOrigin`. `TestDaemonEventsRefuseNonLoopback` (RemoteAddr 10.0.0.2 → 403). `TestDaemonLegacyOpsUnavailable`. `TestTailDaemon`.
- [ ] **Step 2: Run them and see them fail** — `cd mind-palace && go test ./session/daemon/ -run Daemon`
- [ ] **Step 3: Implement**
- [ ] **Step 4: Run them and see them pass** — `cd mind-palace && go test -race ./session/... ./server/... ./cli/`
- [ ] **Step 5: Commit** — `git commit -s -m "daemon: the local event socket"`

**Validation:** `cd mind-palace && go test -race ./session/... ./cli/`

### 4.3: Local writers forward to the daemon

**Files:**
- Create: `mind-palace/events/httppublisher.go`
- Modify: `mind-palace/session/daemon/daemon.go`
- Modify: `mind-palace/cli/session.go`
- Test: `mind-palace/events/httppublisher_test.go`
- Test: `mind-palace/cli/forward_test.go`

**Depends on:** 4.2

**Interfaces:**
- Consumes: `sessionevents.Wrap` (1.5), daemon hub (4.2).
- Produces: `func NewHTTPPublisher(url string, o HTTPPublisherOptions) *HTTPPublisher` (`Publish` enqueues into a 256-entry queue and never blocks; a goroutine POSTs JSON arrays; `Close(ctx)` flushes for at most 500 ms; errors are dropped and counted). Daemon `POST /publish`: loopback `RemoteAddr`, refused with any `Origin` (same rule as `/event`), body ≤ 1 MiB `{"events": [CloudEvent…]}`; each event's type must be in the catalogue and its topic one of the session-derived topics; the daemon builds the route itself (Account = its own AccountID, Project from `cluedproject`, Session from `cluedsession`; the posted `id`, `cluedseq` and `cluedepoch` are ignored) and re-publishes to its hub. cli: `capturing` gets an `events.HTTPPublisher` for the daemon's `/publish` only when the config is in local mode (no `serverUrl`) **and** the command is neither the daemon nor `server run`; the publisher is closed (flushed) when the command exits.

- [ ] **Step 1: Write failing tests** — `TestHTTPPublisherNeverBlocks` (a transport that blocks forever: 10 000 publishes return, guarded by a 10 s test timeout, and the 256-entry queue overflow is counted). `TestHTTPPublisherFlushOnClose`. `TestPublishRouteRejectsOrigin`, `TestPublishRouteRejectsUnknownType`, `TestPublishRouteStampsDaemonAccount` (a posted event is delivered to the daemon's account viewer whatever it claimed). `TestServerRunDoesNotForward`. `TestRememberReachesDaemonSocket` (cli: `remember` via the stdio session MCP tool in local mode with a running test daemon → `memory.saved` on the daemon's `/ws`). `TestNoDaemonNoError` (same tool with no daemon succeeds).
- [ ] **Step 2: Run them and see them fail** — `cd mind-palace && go test ./events/ ./cli/ ./session/daemon/ -run 'HTTPPublisher|PublishRoute|Remember|NoDaemon'`
- [ ] **Step 3: Implement**
- [ ] **Step 4: Run them and see them pass** — `cd mind-palace && go test -race ./...`
- [ ] **Step 5: Commit** — `git commit -s -m "events: local writers forward their events to the daemon"`

**Validation:** `cd mind-palace && go test -race ./...`

### 4.4: Repository docs and the clued-cloud hand-off

**Files:**
- Modify: `.claude/CLAUDE.md`
- Modify: `README.md`
- Modify: `mind-palace/README.md`
- Modify: `PROTOCOL.md`

**Depends on:** 4.3

- [ ] **Step 1: Document** — CLAUDE.md layout rows for `events/` (hub, envelope, schemas, conformance), `session/sessionevents`, `code/codeevents`, `server/tickets`, `docs/events/asyncapi.yaml`. README: a short "Live events" section linking PROTOCOL.md §7.15 and the AsyncAPI document. PROTOCOL.md §4 (the daemon): its routes (`/ws`, `/api/v1/events`, ticket, `/publish`); §7.15: per-mode topic availability (local mode has the session-derived topics on the daemon and plan/story/template on `serve`/stdio `mcp`; no code, graph or github topics).
- [ ] **Step 2: Create the clued-cloud follow-up story** — `story_create` (type feat) titled "clued-cloud: wire the event hub, ghsync and codeindex publishers, retention deletes" linked to this plan with `story_addPlanLink`; criteria: cloud passes the hub as `CluedOptions.Events`, sets `ghsync.Options.Events/Route` and `codeindex.Options.Events/Route`, wraps its base session store with `sessionevents.Wrap` inside redaction so retention `DeleteSessions` publishes, and the web board subscribes with tickets.
- [ ] **Step 3: Full check** — `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`
- [ ] **Step 4: Commit** — `git commit -s -m "docs: the open event protocol"`

**Validation:** `cd mind-palace && go test -race ./...`

## Acceptance Criteria

- [ ] Every type in the spec's catalogue (minus `config.updated`) is in `events.Types()` with a schema, a golden and an AsyncAPI message, and `TestEveryTypeHasSchema` / `TestAsyncAPIListsEveryType` pass.
- [ ] A topic subscription over WebSocket, SSE and MCP `watch` receives CloudEvents that pass `events.ValidateEvent`, filtered by topic, type, subject, scope and projects.
- [ ] Resume works on all three transports; a stale, future or other-epoch position yields `stream.gap`; an overflowing client gets `stream.gap` `overflow` and the server's memory stays within the configured caps.
- [ ] Plan and story changes made through `storeapi` (remote clients), the GitHub docs sync and the service API all reach legacy and topic subscribers exactly once.
- [ ] No event crosses accounts; shared events in account scope reach only projects the token may open, and a revoked project ends with `stream.revoked` within 60 s.
- [ ] Session events carry redacted values when redaction is configured.
- [ ] A browser page on another origin can stream from the server and from the daemon with a ticket, and `EventSource` reconnects within 5 minutes resume.
- [ ] In local mode, `remember`, `forget_memory`, `forget_session` and `session memory`/`digest` writes appear on the daemon's socket.
- [ ] Existing `/ws`, SSE and MCP `watch` tests pass unmodified.
- [ ] `mind-palace events conformance` passes against a local clued server with two tokens.
- [ ] `gofmt`, `go vet` and `go test -race ./...` (with and without MongoDB) pass.

## Self-Review

| Requirement | Delivered by |
|---|---|
| CloudEvents envelope, extensions, tiers (spec §1, §3) | 1.1 |
| Schemas, AsyncAPI, PROTOCOL rows (§7) | 1.2, every producer section, 1.9 |
| Hub, seq, ring, resume, gap, overflow (§5) | 1.3 |
| plan/story/template topics, storeapi gap, GitHub docs fix (§2, §4) | 1.4 |
| Session lifecycle, redaction order (§2, §4) | 1.5 |
| WebSocket topic mode, subprotocol (§6) | 1.6 |
| Tickets, cross-origin, account scope and recheck (§5, §6) | 1.7 |
| SSE topic mode, Last-Event-ID (§6) | 1.8 |
| Conformance suite, reference client (§7) | 1.9 |
| hook, transcript, context, memory, limits, usage topics (§2) | 2.1–2.4 |
| code topic and privacy (§2, calls) | 3.1 |
| github topic (§2) | 3.1 (activity), 3.2 |
| graph topic (§2) | 3.3 |
| MCP watch topics (§6) | 4.1 |
| Daemon socket, token, origin rule (§6) | 4.2 |
| Local writers forwarding (decisions) | 4.3 |
| Noise and cost controls (§8): high-volume opt-in, batching and coalescing, throttling, caps, stats | 1.3, 2.2, 3.3; `/health` counters, flags and schema routes in 1.9 |
| Cross-account safety: unroutable events refused, git info unpublished, daemon re-stamps forwarded events | 1.3, 1.5, 4.3 |
| Browser access: CORS on mint/SSE/schemas, tickets reusable for `EventSource` reconnects | 1.7, 1.8 |
| clued-cloud wiring (separate plan) | 4.4 follow-up story |

**Placeholder scan:** Steps titled only "Implement" rely on the section's Interfaces block and tests, which fix names, signatures, values and behaviour; no TBDs remain.
**Residual risk:** `ws.go` gets a second outbound queue and a nil-palace mode; a regression there breaks today's clients, which is why the legacy suites must stay unmodified. The `storeapi` publish path takes the cached palace per write; a cold key opens one. The per-stream replay pump (1.3) is the subtlest code in the plan: its tests pin order, no loss and no duplicates, and a reviewer should read it line by line. Several streams (`hook`, `memory`, transcript re-sends) are at-least-once by nature; PROTOCOL states it and clients dedupe by `subject` + content where it matters.

## Next Steps

1. Approve this plan, then move it to ready with `plan_setStatus`.
2. Create the clued-cloud plan once a release carries Phase 3.
3. Publish the schemas at https://clued.cloud/schemas/events/v1/ (clued-cloud follow-up).
