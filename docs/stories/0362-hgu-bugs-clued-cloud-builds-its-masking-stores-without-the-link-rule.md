---
id: 0362-hgu
title: Clued Cloud builds its masking stores without the link rule
purpose: On Clued Cloud a link that a client sends is stored without what a masking rule hides, as on a self-hosted server.
type: bugs
status: pending
priority: "3"
effort: S
created: "2026-12-28T17:33:42.140Z"
updated: "2026-12-28T17:33:42.140Z"
tags:
  - cloud
  - privacy
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - mind-palace/session/redact/store.go
      - mind-palace/session/links/mask.go
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
---

# Clued Cloud builds its masking stores without the link rule

## Problem Statement

Since 0355-awl a store that masks applies a rule to the links it is given: the title and the key are made from the masked fields, and a link whose name is hidden is not stored (`links.MaskStored`). The store gets that rule as an option when it is built, `redact.Links(links.MaskStored)`, because `links` imports `redact`. `mind-palace server run` and the local store pass it. Clued Cloud builds its stores itself, with `redact.Wrap(p.Store, r, …)` in two places of `cloud/policystore.go` in the clued-cloud repository, and does not pass it. Read from clued-cloud's code by the agent that built 0355-awl, on 2026-12-28; not built or tried against clued-cloud.

**Impact:** On Clued Cloud, a link sent by a client that does not mask, or by a client from before 0355-awl, keeps a title and a key made from the unmasked address, although the workspace's masking rules hide that address.

## Steps

### 1: Reproduce

In clued-cloud, a failing test: a link with a title made from an address that a rule of the workspace masks, sent through the session route, is stored without that title.

### 2: Build

Pass `redact.Links(links.MaskStored)` in both calls of `redact.Wrap` in `cloud/policystore.go`, with the clued module at the release that holds 0355-awl.

### 3: Release

Through clued-cloud's own release; Argo CD deploys it.

## Acceptance Criteria

- [ ] VERIFY: clued-cloud's tests pass, with the new one for a link that a client sent
- [ ] [MANUAL] The release of clued-cloud that holds the change is deployed

## Files

- `mind-palace/session/redact/store.go`
- `mind-palace/session/links/mask.go`

## Work Log
