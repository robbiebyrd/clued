---
id: 0288-40f
title: An empty lastKnownAccountUuid is stored as an empty account without a warning
purpose: Every capture carries a usable account id, or a warning says that isolation is degraded.
type: bugs
status: complete
priority: "4"
created: "2026-12-23T07:21:53.369Z"
updated: "2026-12-23T07:45:41.350Z"
started: "2026-12-23T07:22:13.219Z"
completed: "2026-12-23T07:45:41.350Z"
tags:
  - session
  - daemon
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  web:
    pull-request: https://github.com/robbiebyrd/clued/pull/119
progress:
  "1":
    status: complete
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# An empty lastKnownAccountUuid is stored as an empty account without a warning

## Problem Statement

`readAccountID` (`session/account.go`) returns `unknown` and warns when the Claude app config lacks `lastKnownAccountUuid`, but returns an empty string silently when the key is there and empty. Hook events are then stored with `account_id: ""` and transcript lines with no account at all.

**Issue:** Found in the review of 0267-2fb, which made the hook linker tolerate both forms.

**Impact:** Rare; account-scoped reads find only part of such an installation's data, and nothing tells the user.

## Steps

### 1: Decide and fix

Treat an empty value as absent (`unknown`, with the warning). Data already stored under the empty account then sits beside the new data: decide whether to migrate it or to leave it, and record why.

## Acceptance Criteria

- [x] VERIFY: A config with an empty `lastKnownAccountUuid` gives `unknown` and the warning (test)
- [x] [MANUAL] The work log records what happens to data already stored under the empty account

## Work Log

### 2026-12-23T07:22:17.290Z - Decision: an empty value counts as absent. Data already stored under the empty account stays as it is: the case is rare, reads never merged accounts, and rewriting account ids is riskier than leaving a few old sessions apart.

### 2026-12-23T07:45:39.766Z - Merged to main in PR #119.
