---
id: 0363-a7f
title: On Clued Cloud a reader does not find the account's masking rules
purpose: What reads a session on Clued Cloud goes by the same masking rules as what writes it.
type: bugs
status: complete
priority: "3"
effort: M
created: "2026-12-28T18:16:13.444Z"
updated: "2026-12-28T19:32:58.908Z"
started: "2026-12-28T18:39:36.200Z"
completed: "2026-12-28T19:32:58.908Z"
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
      - mind-palace/session/query/links.go
      - mind-palace/session/links/links.go
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
  "4":
    status: complete
---

# On Clued Cloud a reader does not find the account's masking rules

## Problem Statement

Since 0355-awl and 0357-939 some rules are applied when a session is read or when a user changes its links, and the reader asks the store for its redactor (`redact.Of(store)`). Clued Cloud's store picks the masking of an account when it writes (`policySessions` in clued-cloud's `cloud/policystore.go`) and has no way for `redact.Of` to find those rules: they differ by account, and `redact.Of` knows no account. Found on 2026-12-28 by the agents that built 0357-939 and 0362-hgu, partly with a throwaway probe and partly by reading: (1) a ticket in a branch name that a rule of the workspace hides still shows as a link there; (2) on `/mcp`, a link whose name is hidden can be dropped without an error when the user added another link within the same second, because the check compares whole seconds; nothing hidden is stored; (3) on `/mcp`, removing a masked link by its original address fails with "the session has no link".

**Impact:** On Clued Cloud a hidden ticket key can be read from a session's links when the branch is named after it, and two operations on links behave differently than on a self-hosted server.

## Steps

### 1: Reproduce

In clued-cloud, failing tests for the three cases through the transport and `/mcp`.

### 2: Decide

How a reader gets the rules of the account it reads for: the store answers for an account (an interface beside `redact.Of`, which the cloud's store implements), or `query.Service` is given the redactor by who builds it for a request. The first changes the public module and the cloud; the second only who builds the service.

### 3: Build

In clued (`session/redact`, `session/query`) and in clued-cloud, which also needs `links.Of` with its new argument once its module is raised past 0357-939.

### 4: Release

clued first, then clued-cloud with the module raised; a release of clued-cloud deploys.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./session/... ./server/...`
- [x] VERIFY: clued-cloud's tests pass, with the three new cases
- [x] [MANUAL] The release of clued-cloud that holds the change is deployed

## Files

- `mind-palace/session/redact/store.go`
- `mind-palace/session/query/links.go`
- `mind-palace/session/links/links.go`

## Work Log

### 2026-12-28T18:39:39.303Z - Started on 2026-12-28 by the lead. Decided by the lead, as an engineering choice that changes no promise: the store answers for an account. A reader asks for the masking rules of the account whose sessions it reads (every query.Service is built for one account, on Clued Cloud the owner of the sessions), through a function beside redact.Of that also asks a store which picks its masking per account; Clued Cloud's store then answers with the rules it writes that account's sessions by. The other way, handing the redactor to each query.Service, was not taken: Clued Cloud builds that service in eight places, and one that forgets shows a hidden key. Order: the part in clued first (an Opus agent, own worktree), released; then clued-cloud raises the module, answers for an account and gets tests for the three cases.

### 2026-12-28T18:52:17.679Z - The part in clued is built by an Opus agent and reviewed by the lead: commit acbb036b, pull request 221. session/redact has the interface ByAccount (RedactorFor(ctx, accountID)) and For(ctx, store, accountID), which walks the wrapped stores as Of did and also asks a store that masks by account; Of is removed. Every reader in session/query asks with its service's account, once per call. A test store that masks by account (sessiontest.MaskedByAccount) shows the three cases in session/query and through a real /mcp with two tokens: the branch's ticket is no link for the account whose rule hides it; adding a hidden link gives an error before anything is written, also with another link in the same call; a masked link is removed by its original address too, because the address is masked by the same rules. Nothing changes for a local store or for mind-palace server run. For the half in clued-cloud the agent names what is needed: RedactorFor on its store, the store reachable through every wrapper around it (a wrapper without Unwrap ends the search), and links.Of with its new argument. Left open and outside this story: a remote client that changes links against a server whose rules it does not know still relies on the check after the write, which compares whole seconds.

### 2026-12-28T18:59:38.099Z - The part in clued was merged on 2026-12-28 as e9bbb9a4, pull request 221, after all 19 checks passed; go test -race ./session/... ./server/... passed on the agent's machine and in CI. The half in clued-cloud started the same hour: an Opus agent in its own worktree raises the module to e9bbb9a4, writes the three cases as tests through the transport, has the policy store answer RedactorFor, and checks every reader of the web app, the API, the shared pages, the analytics and the jobs, which read a store that is under no policy store today.

### 2026-12-28T19:08:24.731Z - The part in clued is released in clued v1.2.97 (2026-12-28). The half in clued-cloud is built by an Opus agent (one local commit on fix/0363-account-masking): the module is raised to e9bbb9a4, the policy store answers RedactorFor with the redactor that the account's writes go through, and every reader outside the transport reads through one pass-through store that also answers it, so the eight places that build a query service need no change; there is one policy store, shared, so no write passes the capture policy. Tests through the real /mcp and the shares API, in memory and on MongoDB, failed first: the branch's ticket is hidden for the account with the rule and shown for one without; a hidden link beside another gives an error; a masked link is removed by its original address; a shared session goes by its owner's rule. Sent back to the agent by the lead, on its own point and on the automated security review of the commit: when an account's settings can not be read, the rules last read for it still hold for writes and readers, and a reader fails closed (everything hidden) when nothing is known; a write then keeps the built-in rules as before.

### 2026-12-28T19:20:23.004Z - The half in clued-cloud is on pull request 62 of clued-cloud, commit 8a8c7cc. Since the last entry the agent folded in: the module pin 86a3a14c (with 0364-xzc); and what happens when an account's settings can not be read: a cached entry that masks keeps masking writes and readers; a cached entry that does not mask gets the built-in rules around its store for writes, as before the change, and its excluded paths hold; with nothing cached a write gets the built-in rules as before and a reader gets a redactor that hides everything. Tests for each case failed first. Checks on the final tree: gofmt, vet, build, go-licenses clean; go test -race ./... passed in memory and against a local test database. The lead read the wiring: one policy store is shared, the readers' wrapper hides no optional interface because nothing asks a session store for one, and the module's server, store and MongoDB packages did not change between the pins.

### 2026-12-28T19:25:17.813Z - Pull request 62 of clued-cloud was merged on 2026-12-28 as 48765ec3 after lint, test, image and image-from-source passed (Robbie allowed merging any pull request that passes its checks, and confirmed the same hour where a span ends in a patch of several files, which this release brings to the service). clued-cloud's tests pass with the new cases for the three findings, the shares API and unreadable settings.

### 2026-12-28T19:32:58.159Z - Main's run of clued-cloud released v0.2.42 on 2026-12-28 at 19:30 UTC (lint, test, image, image-from-source and release green). The manual criterion was observed by the lead: at 19:32 UTC the cluster ran the image v0.2.42 with one pod ready and no restart, and this entry was written through the service after that. Still to come for the service: the pin does not hold 0365-58g yet (a script for Codex's tool exec); one more raise follows with 0367-39o.
