---
id: 0322-ehx
title: A rate-limited embedding batch fails its lines for good
purpose: A transient refusal from the embedding provider must leave the lines pending, not mark them failed forever.
type: bugs
status: in_progress
priority: "2"
created: "2026-12-27T20:14:40.432Z"
updated: "2026-12-27T20:16:50.265Z"
started: "2026-12-27T20:16:50.265Z"
tags:
  - enrichers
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
      - mind-palace/session/enricher.go
      - mind-palace/session/enrich/loop.go
      - mind-palace/session/embed/voyage/voyage.go
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
---

# A rate-limited embedding batch fails its lines for good

## Problem Statement

When Voyage AI answers 429 (the free tier allows 3 requests and 10K tokens a minute), the embedding enricher returns `embedding: voyage: rate limited` for every line of the batch, and `enrich.recordFailure` writes `enrichments.embedding_failed` on each. `pendingFilter` excludes a failed document for good and only skipped documents have a requeue (`RequeueSkipped`), so a momentary refusal leaves those lines unembedded forever. Seen on clued.cloud on 2026-12-27 right after the operator's account opted in: 7 lines embedded, 4 marked failed within two minutes.

**Impact:** Semantic search silently misses a growing share of prompts and replies; nothing retries them and nothing tells the operator.

## Steps

### 1: A transient error the enrichers can return

`session.ErrTransient` beside `ErrSkip`: an error that wraps it means the document could not be enriched now and should be tried again on a later pass, with nothing written on it.

### 2: The loop leaves a transient document pending

`enrich.settle` logs a transient error at Warn (`enricher deferred; will retry`) and writes neither a failure nor a skip. A query that left documents pending that way does not move the enricher's watermark (sweep page or since), so the next pass reads the same range again instead of waiting for the next full sweep.

### 3: A 429 from Voyage is transient

`voyage.ErrRateLimited` satisfies `errors.Is(err, session.ErrTransient)`, as does a transport error (the request never reached the provider).

## Acceptance Criteria

- [ ] VERIFY: cd mind-palace && go test -race ./session/enrich/ ./session/embed/... ./session/enrichers/
- [ ] VERIFY: cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && GOOS=windows go vet ./...
- [ ] [MANUAL] On clued.cloud, after the release, a 429 from Voyage logs a Warn and the lines are embedded on a later pass; `transcript_lines` gains no new `enrichments.embedding_failed` with message `voyage: rate limited`.

## Work Log
