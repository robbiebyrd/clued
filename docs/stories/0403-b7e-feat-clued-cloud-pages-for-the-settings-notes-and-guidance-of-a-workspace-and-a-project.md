---
id: 0403-b7e
title: 'Clued Cloud: pages for the settings, notes and guidance of a workspace and a project'
purpose: Owners, admins and members enter in the app what reaches the repositories.
type: feat
status: complete
priority: "3"
effort: M
created: "2027-01-01T04:51:05.587Z"
updated: "2027-01-01T22:27:48.537Z"
started: "2027-01-01T22:09:28.904Z"
completed: "2027-01-01T22:27:48.536Z"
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
    status: complete
  "2":
    status: complete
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

- [x] VERIFY: `cd ../clued-cloud && go test -race ./web/`
- [x] Each of the three pages has one control for each of the thirteen keys and the two texts
- [x] A member sees a project read-only and can save its notes
- [x] Saving needs the CSRF token
- [x] A refused input comes back with its key named, and nothing is stored
- [x] Each part shows who changed it last and when
- [x] The README lists the routes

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

### 2027-01-01T22:27:37.007Z - Built in Clued Cloud's worktree on branch feat/0072-phase-6 (commits 1aaf3a7 and 1b18dd2 on 1338600). web/reposettings.go and web/templates/repo_settings.html serve three pages, each GET and POST behind protect: /workspaces/{ws}/repository-settings, /workspaces/{ws}/projects/{slug}/settings and /projects/{slug}/settings. One template serves the three scopes with three forms (settings, notes, guidance); a POST names what it saves in the field part. The controls are built from the module's reposettings.Keys: a boolean is a choice of not set, on and off, a number and a name are not set when empty, a list is a text area with one entry a line. Every right is the service's: the pages read through RepoSettingsOf and save through the three setters, and account now exports the rule that names an author, the check whether a user may change a part, and a project's name as people write it, so that web holds no rule. Owners and admins edit everything of a workspace and of its projects; a member sees the workspace's page read-only (decided while building: the service lets members read what reaches their machines anyway), sees a project's settings and guidance read-only and can save its notes; an outsider gets 404 exactly as for something that does not exist; an account edits its own project. A refused input comes back with status 400 as the field's name, a colon and the problem, with the typed values still in the form and nothing stored or logged. Each part shows who changed it last and when, by the rule of the client's answer and never with an e-mail address. A project's page shows the workspace's value beside its own. The pages say where values apply and what wins, what a loosening value does, what an excludePaths entry is, and warn when the workspace's plan has no enforced settings. The page of an own project says when the project belongs to a workspace, whose records its clients then get. Links from the workspace page, the policy page and the project page; the README lists the routes. Review (task): approved, nothing critical or important; four minor points go to the phase's list (the notice is untrue when the workspace lacks the entitlement; no page says that an enforced policy wins; an entry's number in an error does not count blank lines; an unused template variable).
