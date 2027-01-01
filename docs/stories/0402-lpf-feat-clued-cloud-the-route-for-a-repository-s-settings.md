---
id: 0402-lpf
title: 'Clued Cloud: the route for a repository''s settings'
purpose: A client can ask Clued Cloud what applies in one project.
type: feat
status: pending
priority: "3"
effort: S
created: "2027-01-01T04:51:04.946Z"
updated: "2027-01-01T04:51:04.946Z"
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
    status: pending
  "2":
    status: pending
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

- [ ] VERIFY: `cd ../clued-cloud && go test -race ./api/ ./cloud/`
- [ ] The body decodes into the module's `Answer`
- [ ] A request with the revision in `If-None-Match` gets 304
- [ ] A request without a token gets 401
- [ ] The store transport under the same prefix still answers
- [ ] The README lists the route

## Files

- `api/reposettings.go`
- `api/api_test.go`
- `cloud/cloud.go`
- `cloud/reposettings_test.go`
- `README.md`

## Work Log
