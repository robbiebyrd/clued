---
id: 0172-qtc
title: 'clued-cloud: wire the event hub, ghsync and codeindex publishers, retention deletes'
purpose: Clued Cloud serves the open event protocol that mind-palace now implements, so its users get live events for every topic.
type: feat
status: pending
priority: "2"
created: "2026-12-17T20:14:27.917Z"
updated: "2026-12-17T20:32:46.939Z"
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
    status: pending
  "2":
    status: pending
  "3":
    status: pending
  "4":
    status: pending
sessions:
  - d5a3e1c6-c003-4f41-88d1-16a26f25255c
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

- [ ] Clued Cloud passes its hub as `CluedOptions.Events`, and the ticket store checks tickets against Clued Cloud's token source through `auth.Checker`
- [ ] `ghsync.Options.Events`/`Route` and `codeindex.Options.Events`/`Route` are set, and GitHub, code and graph events reach a subscriber of the owning account
- [ ] The base session store is wrapped with `sessionevents.Wrap` inside redaction, and a retention delete publishes `session.deleted`
- [ ] The web board subscribes with a ticket and shows live events
- [ ] [MANUAL] `mind-palace events conformance --url https://clued.cloud --token … --project … --other-token …` reports no failures
- [ ] One account cannot exhaust shared event capacity: live tickets are capped per account (not only by the global 10 000), and open event streams are capped per account
- [ ] Bridged plan, story and template events carry the right `cluedproject` when a namespace key serves several project slugs (today the slug of whoever opened the palace first), and account-scope `Shared` checks match them
- [ ] storeapi's AfterWrite publishing resolves the namespace once per write (it calls NamespaceCtx twice today), which matters if Clued Cloud's NamespaceCtx does I/O

## Work Log
