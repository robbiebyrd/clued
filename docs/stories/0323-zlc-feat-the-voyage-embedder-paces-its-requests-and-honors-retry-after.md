---
id: 0323-zlc
title: The Voyage embedder paces its requests and honors Retry-After
purpose: Keep embedding under the provider's request limit instead of discovering it through 429s.
type: feat
status: complete
priority: "2"
created: "2026-12-27T20:14:46.583Z"
updated: "2026-12-27T21:25:51.344Z"
started: "2026-12-27T20:16:50.972Z"
completed: "2026-12-27T21:25:51.344Z"
tags:
  - embedding
  - voyage
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued.git
    local: ~/clued
    files:
      - mind-palace/session/embed/voyage/voyage.go
progress:
  "1":
    status: complete
  "2":
    status: complete
---

# The Voyage embedder paces its requests and honors Retry-After

## Problem Statement

The Voyage client sends every request at once. Each enrichment pass sends one request per account with pending lines, and semantic-search queries send one each, so under a low limit (3 requests a minute on a key without a payment method) most calls are refused. Even with the refusal made transient, the loop would then retry at every pass and burn the whole allowance on refusals.

**Impact:** Embedding stalls under a low limit, and the log fills with refusals.

## Steps

### 1: A request pacer on the embedder

`voyage.Embedder` gets `RequestsPerMinute` (0: unpaced). Before a call it waits, within the context, until the minimum interval since the last call has passed. A 429 holds the next call for the `Retry-After` the answer carries, or for one interval (or `DefaultRetryAfter` when unpaced) without one.

### 2: The operator sets it

In robbiebyrd/clued-cloud: `--embed-rpm` / `CLUED_CLOUD_EMBED_RPM` on `cmd/clued-cloud/ai.go`, README table row, and `CLUED_CLOUD_EMBED_RPM=3` in Keeping-History/infra while the key has no payment method.

## Acceptance Criteria

- [x] VERIFY: cd mind-palace && go test -race ./session/embed/...
- [~] [MANUAL] With `CLUED_CLOUD_EMBED_RPM=3` on clued.cloud, the log shows no `voyage: rate limited` over an hour of capture and `embed_lines` in `llm_usage` keeps growing.

## Work Log

### 2026-12-27T20:23:55.791Z - Step 1 built with story 0322-ehx on branch `fix/transient-embedding`: `voyage.Embedder.RequestsPerMinute` (0 unpaced) spaces requests a minute divided by it apart, waiting within the context; a 429 holds the next request for `Retry-After` (seconds or HTTP date), else one interval, else `DefaultRetryAfter` (20 s). The pacer is a mutex-guarded next-allowed time shared by every caller (enrichment loop and semantic-search queries). Six tests on an injected clock and sleep. Step 2 (clued-cloud `--embed-rpm` / `CLUED_CLOUD_EMBED_RPM`, infra value 3) waits for the clued release so clued-cloud can pin it.

### 2026-12-27T21:05:22.851Z - Review fixes landed in 687ede70: a cancelled wait gives its slot back, Retry-After is capped at 5 min (MaxRetryAfter), MaxWait refuses at once a call that would wait longer. Merged in clued #198 (v1.2.85). clued-cloud PR #59 adds --embed-rpm / CLUED_CLOUD_EMBED_RPM, MaxWait 10 s and the refund; CI green. A payment method was added to the Voyage account at about 21:00Z (Tier 1), so infra PR Keeping-History/infra#24 (3 a minute) was closed unmerged and production runs unpaced.

### 2026-12-27T21:05:37.274Z - Criterion 2 (an hour with CLUED_CLOUD_EMBED_RPM=3) is not applicable: the key moved to Tier 1 before the setting was deployed. The pacer is covered by its tests; the story completes with the clued-cloud release of PR #59.

### 2026-12-27T21:25:43.478Z - Released: clued-cloud v0.2.39 carries --embed-rpm / CLUED_CLOUD_EMBED_RPM (unset in production, so unpaced on the Tier 1 key), MaxWait 10 s and the refund; rolled out at 21:24Z with embed_rpm=0 in the startup line.
