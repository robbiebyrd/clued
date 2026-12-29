---
id: 0362-hgu
title: Clued Cloud builds its masking stores without the link rule
purpose: On Clued Cloud a link that a client sends is stored without what a masking rule hides, as on a self-hosted server.
type: bugs
status: complete
priority: "3"
effort: S
created: "2026-12-28T17:33:42.140Z"
updated: "2026-12-28T18:31:25.655Z"
started: "2026-12-28T18:01:37.266Z"
completed: "2026-12-28T18:31:25.655Z"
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
    status: complete
  "2":
    status: complete
  "3":
    status: complete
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

- [x] VERIFY: clued-cloud's tests pass, with the new one for a link that a client sent
- [x] [MANUAL] The release of clued-cloud that holds the change is deployed

## Files

- `mind-palace/session/redact/store.go`
- `mind-palace/session/links/mask.go`

## Work Log

### 2026-12-28T18:01:38.871Z - Decided by Robbie on 2026-12-28 in the question dialog: an agent opens a pull request in clued-cloud and Robbie merges it, since a release of clued-cloud deploys. An Opus agent builds it on branch fix/0362-link-rule in a worktree of clued-cloud.

### 2026-12-28T18:16:16.660Z - Built by an Opus agent and reviewed by the lead; commit bb3979b6 in clued-cloud on branch fix/0362-link-rule, pull request 61 of clued-cloud. It is left for Robbie to merge, as decided: a merge to main releases and deploys. Both calls of redact.Wrap in cloud/policystore.go get redact.Links(links.MaskStored); the clued module goes from 61b9286a to de11a7fc, and nothing else had to be adapted. TestSessionLinksFollowTheWorkspacesMasking (through the transport, in memory and on MongoDB) and TestPolicySessionsMasksLinksWithoutSettings failed on the raised module before the change. Checks: gofmt, go vet, go build and go-licenses clean; go test -race ./... passed, 20 packages, in memory and against a local test database; govulncheck was not run locally. The pull request lists what a release changes beyond the link rule, above all that private spans hide more, also in code synced from GitHub. Three gaps of the cloud's readers were found and filed as their own story. Step 3 and the manual criterion wait for the merge.

### 2026-12-28T18:31:23.474Z - Robbie allowed the merge on 2026-12-28 (any pull request that passes its checks). Pull request 61 of clued-cloud was merged as 148e0355 after lint, test, image and image-from-source passed; main's run released clued-cloud v0.2.41. Before the merge the lead checked that the module raise changes nothing in the module's store, server or MongoDB packages and no index or view, so no rehearsal on the backup was needed. The manual criterion was observed by the lead: about a minute after the release the cluster ran the image v0.2.41 with one pod ready and no restart.
