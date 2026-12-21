---
id: 0172-qtc
title: 'clued-cloud: wire the event hub, ghsync and codeindex publishers, retention deletes'
purpose: Clued Cloud serves the open event protocol that mind-palace now implements, so its users get live events for every topic.
type: feat
status: complete
priority: "2"
created: "2026-12-17T20:14:27.917Z"
updated: "2026-12-21T16:31:41.381Z"
started: "2026-12-18T14:45:28.180Z"
completed: "2026-12-21T16:31:41.381Z"
tags:
  - events
  - clued-cloud
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  specs:
    - docs/superpowers/specs/2026-12-17-open-event-protocol-design.md
  plans:
    - ["0023-cnz", "depends", ["4.4"]]
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
  "4":
    status: complete
sessions:
  - b139f028-41f6-4518-9cdb-e5698bb83936
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# clued-cloud: wire the event hub, ghsync and codeindex publishers, retention deletes

## Problem Statement

Plan 0023-cnz gave mind-palace a process-wide event hub (`events.Hub`), CloudEvents producers for every data source, tickets for browsers, and the topic modes of `/ws`, `GET /api/v1/events` and MCP `watch`. `mind-palace server run` wires all of it, but Clued Cloud builds its own server from the mind-palace packages (`server.NewClued`, `ghsync`, `codeindex`, its own session store and token source) and wires none of it yet.

Until it does, clued.cloud users get no code, graph or GitHub events, plan and story writes from the GitHub sync publish nothing, retention deletes of sessions publish no `session.deleted`, and the web board cannot follow events from a browser.

**Impact:** Clients built on the open protocol (VSCode, T3 Code, Codex, a browser) see an incomplete stream on clued.cloud, the main deployment.

## Steps

### 1: Pass the hub to the clued server

Build one `events.NewHub` with the ring, byte and queue limits and pass it as `CluedOptions.Events`; give the ticket store an `auth.Checker` over Clued Cloud's token source so a ticket dies when the token that minted it is revoked (controller ruling R27).

### 2: Wire the GitHub and code graph publishers

Set `ghsync.Options.Events`/`Route` and `codeindex.Options.Events`/`Route` from the same hub, with the account and namespace of the installation or project.

### 3: Publish session events, retention deletes included

Wrap the base session store with `sessionevents.Wrap` inside redaction (`redact(sessionevents(base))`), so retention's `DeleteSessions` publishes `session.deleted`.

### 4: Follow events from the web board

The web board mints a ticket (`POST /api/v1/events/ticket`) and subscribes with it over `/ws` or `GET /api/v1/events`.

## Acceptance Criteria

- [x] Clued Cloud passes its hub as `CluedOptions.Events`, and the ticket store checks tickets against Clued Cloud's token source through `auth.Checker`
- [x] `ghsync.Options.Events`/`Route` and `codeindex.Options.Events`/`Route` are set, and GitHub, code and graph events reach a subscriber of the owning account
- [x] The base session store is wrapped with `sessionevents.Wrap` inside redaction, and a retention delete publishes `session.deleted`
- [x] The web board subscribes with a ticket and shows live events
- [~] [MANUAL] `mind-palace events conformance --url https://clued.cloud --token … --project … --other-token …` reports no failures
- [x] One account cannot exhaust shared event capacity: live tickets are capped per account (not only by the global 10 000), and open event streams are capped per account
- [x] Bridged plan, story and template events carry the right `cluedproject` when a namespace key serves several project slugs (today the slug of whoever opened the palace first), and account-scope `Shared` checks match them
- [x] storeapi's AfterWrite publishing resolves the namespace once per write (it calls NamespaceCtx twice today), which matters if Clued Cloud's NamespaceCtx does I/O

## Work Log

### 2026-12-17T21:15:35.504Z - Implemented, committed locally, not pushed. mind-palace 3075a50 on feat/events-cloud (worktree ~/clued-wt/cloud, from feat/open-event-protocol e14cad2): tickets.PerAccount (100), Hub.Open with StreamsPerAccount (64; WS/watch rate_limited, SSE 429), shared events relabelled per viewer's slug and matched by namespace in account scope, storeapi.SetNamespace/Namespace (one NamespaceCtx per write), Clued.MintTicket. clued-cloud c45b471 on feat/open-event-protocol: one hub (serve --events-*), account.Service.Current (auth.Checker; tokens cannot pass for web:<id>), ghsync/codeindex Events+Route, sessionevents under capture and redaction (Close flushes), board script by nonce + POST …/board/ticket. Race suites green in both (MongoDB suites skipped locally); board checked in Chromium against serve --store memory: notice appears on a story created through the API, no CSP errors, ticket not in the log. clued-cloud builds only via go.work until go.mod pins a mind-palace commit carrying 3075a50. Status stays ready: plan 0023-cnz is still pending. Conformance [MANUAL] open until deploy.

### 2026-12-17T21:31:34.387Z - Fixed two of the three limitations left by the first pass. Duplicate token names: auth.Principal.TokenID (mind-palace 5d092eb), set by account.Service from the client token's id; Current checks that token, so revoking one of two same-named tokens ends its tickets (clued-cloud c41728b). Slow shutdown: Hub.Drain ends client streams and refuses Open with ErrDraining (unavailable, SSE 503); clued.go, server.go and cloud Serve register it with RegisterOnShutdown, and tests that fail without it show Serve returning at once with an open stream. Per-replica hub: not fixed here. Production runs replicas: 1 (infra apps/clued-cloud/app.yaml), and a resume on another replica already reports a restart gap. Sharing events across replicas needs a shared event log and sequence, which is protocol design work beyond this story. Full race suites green in both repos.

### 2026-12-17T21:40:37.272Z - Rebased feat/events-cloud onto feat/open-event-protocol 70a99e4, which includes the sdd/final fix wave. Its shutdown hook (Clued.endStreams) replaced my Hub.Drain, so mind-palace now exports Clued.EndStreams for Clued Cloud's own Serve. The new Allowed check matches any slug that maps to the event's namespace (allowedIn). Commits 205ccff and f18275b. Pushed and opened PRs: robbiebyrd/clued#80 (stacked on feat/open-event-protocol, which is now pushed too) and robbiebyrd/clued-cloud#47 (draft, base main, commits c45b471 and bba5e59; waits for the go.mod pin). Full race suites pass in both repos.

### 2026-12-18T14:45:31.708Z - Landed and deployed. robbiebyrd/clued#80 merged into feat/open-event-protocol, and #81 merged that into main (released as v1.2.37). robbiebyrd/clued-cloud#47 merged after re-pinning to clued main 02a7afa (c3879a4), with test and image passing; #48 moved the pin on to v1.2.38. clued-cloud v0.2.23 is live on clued.cloud (/health reports v0.2.23, one ready replica), and POST /api/v1/events/ticket answers 401 without a token. Moved to in_progress now that plan 0023-cnz is complete. Still open: the [MANUAL] conformance run against https://clued.cloud, which needs tokens from two different accounts.

### 2026-12-21T16:31:40.756Z - The two-account conformance run against clued.cloud is waived at Robbie's request (2026-12-21); every other criterion is done.
