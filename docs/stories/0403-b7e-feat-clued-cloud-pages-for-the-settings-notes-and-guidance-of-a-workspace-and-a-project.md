---
id: 0403-b7e
title: 'Clued Cloud: pages for the settings, notes and guidance of a workspace and a project'
purpose: Owners, admins and members enter in the app what reaches the repositories.
type: feat
status: pending
priority: "3"
effort: M
created: "2027-01-01T04:51:05.587Z"
updated: "2027-01-01T04:51:05.587Z"
tags:
  - config
  - cloud
  - context
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 17
links:
  repo:
    remote: https://github.com/robbiebyrd/clued-cloud
    local: ../clued-cloud
    files:
      - web/reposettings.go
      - web/reposettings_test.go
      - web/templates/repo_settings.html
      - web/web.go
      - web/templates/workspace.html
      - web/templates/workspace_policy.html
      - web/templates/project.html
      - README.md
  stories:
    - ["0400-5d5", "depends"]
  plans:
    - ["0072-bp4", "included", ["6.2"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
---

# Clued Cloud: pages for the settings, notes and guidance of a workspace and a project

## Problem Statement

The web app has a Policy page for a workspace and nothing for a repository's settings, and no page whose text reaches a session's context.

**Impact:** The feature could be used only through the service's code.

## Steps

### 1: Tests first

The tests of plan 0072-bp4, section 6.2, Step 1.

### 2: Implement

One template with three forms for the three scopes, the six routes, and links from the workspace page, the policy page and the project pages; the routes in the README.

## Acceptance Criteria

- [ ] VERIFY: `cd ../clued-cloud && go test -race ./web/`
- [ ] Each of the three pages has one control for each of the thirteen keys and the two texts
- [ ] A member sees a project read-only and can save its notes
- [ ] Saving needs the CSRF token
- [ ] A refused input comes back with its key named, and nothing is stored
- [ ] Each part shows who changed it last and when
- [ ] The README lists the routes

## Files

- `web/reposettings.go`
- `web/reposettings_test.go`
- `web/templates/repo_settings.html`
- `web/web.go`
- `web/templates/workspace.html`
- `web/templates/workspace_policy.html`
- `web/templates/project.html`
- `README.md`

## Work Log
