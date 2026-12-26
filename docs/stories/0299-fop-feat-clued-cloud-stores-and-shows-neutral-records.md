---
id: 0299-fop
title: Clued Cloud stores and shows neutral records
purpose: Clued Cloud keeps, shows and exports Codex transcripts, so clients may send them.
type: feat
status: complete
priority: "2"
created: "2026-12-23T14:28:33.992Z"
updated: "2026-12-24T01:29:05.470Z"
started: "2026-12-23T22:24:47.038Z"
completed: "2026-12-24T01:29:05.470Z"
tags:
  - agents
  - transcripts
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  stories:
    - ["0293-ana", "depends"]
    - ["0296-3qi", "depends"]
    - ["0298-imh", "depends"]
  plans:
    - ["0042-xa0", "included", ["6.1", "6.2"]]
    - ["0041-he5", "included"]
progress:
  "1":
    status: complete
  "2":
    status: complete
---

# Clued Cloud stores and shows neutral records

## Problem Statement

Clued Cloud is a separate, private repository (clued-cloud) with its own store chain, session page and account export. Without the decorator it would store no record, and the hidden original would be missing from its account export without notice. This is story G of design 0041-he5.

The work is a pull request there, not here, and it needs a deployment by the owner. It must be deployed before the client release that captures Codex.

**Impact:** Until its server names the capability, clients refuse to send it Codex lines.

## Steps

### 1: Store chain and capability

Section 6.1: goldens of today's page and export first, then the module pin, the decorator, reads of originals through every wrapper, and the capability last.

### 2: Page, account export and deployment

Section 6.2: the page reads the record, the account export writes the originals, the owner deploys.

## Acceptance Criteria

- [x] VERIFY: In the checkout of clued-cloud: `go test ./...` passes, with the goldens of the page and of the account export unchanged for Claude Code
- [x] VERIFY: `curl -fsS -H "Authorization: Bearer $TOKEN" https://clued.cloud/api/v1/session/capabilities | jq -e '.transcriptLines == 1'` after the owner's deployment

## Work Log

### 2026-12-23T14:28:35.180Z - Blocked (2026-12-23): waits on the stories that store the record, move the output readers and keep the original text, and on a module release that holds them. Changes the private repository clued-cloud and needs the owner to deploy it.

### 2026-12-23T15:59:55.918Z - 2026-12-23: 0293-ana is merged; still waits on 0296-3qi and 0298-imh.

### 2026-12-23T22:24:45.234Z - Unblocked and started 2026-12-23: 0293-ana, 0296-3qi and 0298-imh are merged. The change is built and rehearsed on a branch; its release goes live by itself, so it waits for the owner's word.

### 2026-12-24T01:15:31.142Z - 2026-12-24: store, page and account export are built and reviewed without findings, and the new build started on a restored copy of the backup with the live user's rights. Only the deployment is left; it waits for the owner's word.

### 2026-12-24T01:29:03.288Z - 2026-12-24: released with the owner's go-ahead and live as Clued Cloud v0.2.35. The live server answers transcriptLines 1. Seeing one real Codex session on its page is a check by a person, in 0285-bbw.
