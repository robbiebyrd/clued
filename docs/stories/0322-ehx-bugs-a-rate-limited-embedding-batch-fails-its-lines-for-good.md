---
id: 0322-ehx
title: A rate-limited embedding batch fails its lines for good
purpose: A transient refusal from the embedding provider must leave the lines pending, not mark them failed forever.
type: bugs
status: complete
priority: "2"
created: "2026-12-27T20:14:40.432Z"
updated: "2026-12-27T21:25:50.147Z"
started: "2026-12-27T20:16:50.265Z"
completed: "2026-12-27T21:25:50.147Z"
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
    status: complete
  "2":
    status: complete
  "3":
    status: complete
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

- [x] VERIFY: cd mind-palace && go test -race ./session/enrich/ ./session/embed/... ./session/enrichers/
- [x] VERIFY: cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && GOOS=windows go vet ./...
- [x] [MANUAL] On clued.cloud, after the release, a 429 from Voyage logs a Warn and the lines are embedded on a later pass; `transcript_lines` gains no new `enrichments.embedding_failed` with message `voyage: rate limited`.

## Work Log

### 2026-12-27T20:23:52.295Z - Root cause confirmed on clued.cloud: 123 `transcript_lines` carry `enrichments.embedding_failed` with `voyage: rate limited` (53 embedded) fifteen minutes after the opt-in at 20:05 UTC; the Voyage key is on the free tier (3 requests, 10K tokens a minute). Fix on branch `fix/transient-embedding` (worktree ~/clued-wt-embed): `session.ErrTransient` and `session.Transient`, `enrich.settle` logs a Warn and writes nothing, `runEnricher` reports a `held` result that `watermark.done` leaves untouched so the next pass re-reads the same range; `voyage.ErrRateLimited` and a transport error are transient. Tests first (compile failure as RED), then green: `go test -race ./...` whole module, gofmt, vet on Linux and Windows. PROTOCOL.md (embedding enricher and Voyage passages) and docs/session-capture.md updated. Open: the 123 failed lines need a one-off requeue once the fix is deployed.

### 2026-12-27T21:05:19.914Z - Second commit 687ede70 (held page yields after 10 passes, refund hook, 32 KB request cap) passed CI; PR robbiebyrd/clued#198 merged as 2da24375 and released as v1.2.85. clued-cloud wiring (RefundEmbedding, EmbeddingWith) is PR robbiebyrd/clued-cloud#59, CI green, awaiting merge. The 1,228 lines of account 55fc17fbc7767a38 marked embedding_failed with "rate limited" (123 at the time of the report, growing while the free-tier key kept refusing) were requeued at 21:02Z by clearing the mark; afterwards embedded 751, failed 0, no new refusals.

### 2026-12-27T21:25:40.774Z - clued-cloud v0.2.39 (PR #59, pinning clued 2da24375) rolled out at 21:24Z; the pod's startup line reads hosted=true semantic=true embed_rpm=0. Since the requeue the account shows embedded 1,219, failed 0, no error lines; the Voyage key is on Tier 1 since about 21:00Z so no 429 occurs to observe the Warn, which the loop and embedder tests cover. The first main CI run of #59 failed in TestWipeDropsDatabase on a MongoDB service timeout, unrelated; the rerun passed and released.
