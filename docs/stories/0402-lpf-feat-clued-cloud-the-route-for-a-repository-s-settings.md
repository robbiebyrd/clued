---
id: 0402-lpf
title: 'Clued Cloud: the route for a repository''s settings'
purpose: A client can ask Clued Cloud what applies in one project.
type: feat
status: complete
priority: "3"
effort: S
created: "2027-01-01T04:51:04.946Z"
updated: "2027-01-01T22:09:15.790Z"
started: "2027-01-01T21:39:04.707Z"
completed: "2027-01-01T22:09:15.790Z"
tags:
  - config
  - cloud
  - context
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 16
links:
  repo:
    remote: https://github.com/robbiebyrd/clued-cloud
    local: ../clued-cloud
    files:
      - api/reposettings.go
      - api/api_test.go
      - cloud/cloud.go
      - cloud/reposettings_test.go
      - README.md
  stories:
    - ["0401-pb3", "depends"]
  plans:
    - ["0072-bp4", "included", ["6.1"]]
progress:
  "1":
    status: complete
  "2":
    status: complete
---

# Clued Cloud: the route for a repository's settings

## Problem Statement

The resolution has no way out of the server. The route shares its prefix with the store and code transports, so it has to be mounted before them.

**Impact:** Every client gets 404 and applies nothing.

## Steps

### 1: Tests first

The tests of plan 0072-bp4, section 6.1, Step 1, in `api` and in `cloud`.

### 2: Implement

`api.ClientSettingsHandler` for `GET /api/v1/projects/{project}/client-settings`, mounted in `cloud/cloud.go` behind `auth.Middleware`; the route in the README.

## Acceptance Criteria

- [x] VERIFY: `cd ../clued-cloud && go test -race ./api/ ./cloud/`
- [x] The body decodes into the module's `Answer`
- [x] A request with the revision in `If-None-Match` gets 304
- [x] A request without a token gets 401
- [x] The store transport under the same prefix still answers
- [x] The README lists the route

## Files

- `api/reposettings.go`
- `api/api_test.go`
- `cloud/cloud.go`
- `cloud/reposettings_test.go`
- `README.md`

## Work Log

### 2027-01-01T22:09:10.019Z - Built in Clued Cloud's worktree on branch feat/0072-phase-6 (commits ead49ac, 2eb9c21, 61a81e8 and 1338600 on a6070e6, which is v0.2.48). api/reposettings.go has ClientSettingsHandler for GET /api/v1/projects/{project}/client-settings, mounted in cloud/cloud.go before the transport's /api/. It answers with what account.Service.ClientSettings gives the token's account for the slug, as the module's Answer in the result envelope, with the revision as ETag; a request with that revision in If-None-Match gets 304 without a body. Every answer has Cache-Control: no-store. A client clears its copy only on a 401, 403 or 404 in the error envelope, so the route gives those only where clearing is right: 401 when the store was read and the token is not usable, 403 when the token may not have the project (asked as the store route asks), 404 for a text that is no slug and for an account that is gone. A slug that no project has is answered like a project with nothing set, with the workspace policy on top. Every other failure is a 5xx, so that clients keep their copy: a store that does not answer (also during the token lookup, for which the route has its own refusal, api.ClientSettingsDenied, and account.Service has UsableToken, which Lookup now wraps), and an answer larger than the client takes (reposettings.MaxAnswerBytes). Log lines hold the account's id, the status and the cause of a 5xx, and no part of an answer. The released client's own Fetch runs against the route in a test (Fresh, Same, Failed, Gone). The README lists the route. Before the route, three changes in account closed what phase 5's last review left: no selector stays after an ASCII character except before a keycap and no joiner beside an ASCII character, so that a credential split on purpose is masked; the mail for a removed guidance says that it was removed; and a workspace's settings are deleted also when a later step of the store's deletion failed. Review (task): one important finding, a valid token could get a 401 when the store failed on one of several reads in a request; fixed in one round and re-reviewed as addressed.
