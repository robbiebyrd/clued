---
id: 0341-yad
title: A login that is an environment variable reaches its own CLI reviewer
purpose: A user who signs in with a token or through Bedrock or Vertex can use the CLI as a reviewer.
type: feat
status: complete
priority: "3"
effort: S
created: "2026-12-28T14:47:14.854Z"
updated: "2026-12-28T16:11:53.511Z"
started: "2026-12-28T14:47:56.561Z"
completed: "2026-12-28T16:03:38.577Z"
tags:
  - plans
  - review
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - mind-palace/planreview/process.go
      - mind-palace/planreview/claude.go
      - mind-palace/planreview/codex.go
      - mind-palace/planreview/testdata/README.md
  stories:
    - ["0331-5jm", "depends"]
  plans:
    - ["0069-8a8", "included", ["7.3"]]
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
---

# A login that is an environment variable reaches its own CLI reviewer

## Problem Statement

A CLI reviewer's environment loses every variable that looks like a secret, so a Claude Code OAuth token and Bedrock or Vertex credentials are removed.

**Impact:** Such a user shows as not signed in. The user decided on 2026-12-28 to pass each CLI its own login variables and the cloud credentials when Bedrock or Vertex is switched on.

## Steps

### 1: The variables

From each CLI's documentation; recorded in the testdata README with what was not observed.

### 2: Tests first

Without a stored login the variables stay and the CLI counts as signed in; with one they are removed, as the API key is today; everything else that looks like a secret is removed in both cases.

### 3: The notice

Names the variables that are passed, never a value.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./planreview`
- [x] [MANUAL] No value of a kept variable appears in output, errors or arguments
- [x] [MANUAL] With a stored login the login variables are removed

## Files

- `mind-palace/planreview/process.go`
- `mind-palace/planreview/claude.go`
- `mind-palace/planreview/codex.go`
- `mind-palace/planreview/testdata/README.md`

## Work Log

### 2026-12-28T15:18:50.873Z - Built by an Opus agent on feat/0339-cli-reviewer-reach (aae50d33); not yet on feat/0069-plan-review. Without a stored login, codex keeps CODEX_API_KEY and CODEX_ACCESS_TOKEN, and claude keeps ANTHROPIC_API_KEY, ANTHROPIC_AUTH_TOKEN and CLAUDE_CODE_OAUTH_TOKEN; with Bedrock or Vertex switched on claude also keeps the AWS or Google credentials. The notice names the variables that were kept, never a value, and the values are hidden in output and errors. Two things the lead fixes before this is done. First, a security review of the commit found that Microsoft Foundry is not handled: CLAUDE_CODE_USE_FOUNDRY stays in the environment, so the text could go to Foundry while the notice names Anthropic. Second, with a stored login the cloud switch is removed, although Claude Code itself lets the cloud switch win over a login; the user chose that the cloud credentials pass when Bedrock or Vertex is on, so the switch and its credentials stay in both cases, and only the login variables depend on a stored login.

### 2026-12-28T15:57:55.025Z - Verified on feat/0069-plan-review at 5c7f1c40, which is pushed to pull request 202: gofmt, go vet for Linux and Windows, go build, and go test -race ./... with the MongoDB suites, 126 packages ok and none failed. Criteria: go test -race ./planreview passes; TestNoValueOfALoginVariableIsShown finds no value of a kept variable in output, errors or arguments; TestLoginFromTheEnvironment and TestClaudeKeyIsRemovedWhenThereIsALogin show the login variables removed with a stored login. Three fixes by the lead after automated security reviews of the commits: 11cab46e adds Microsoft Foundry as a third cloud, removes every other CLAUDE_CODE_USE_ switch and the two federation variables, and keeps a cloud that is switched on also with a stored login, as Claude Code itself does (the login variables still depend on a stored login); c356712a runs the login check as claude --restricted auth status in an empty folder, because a review started with --restricted leaves the settings files unread (seen: a cloud switch in settings.json makes the plain check say bedrock, and a review still says Not logged in), and names the provider that Claude Code reports for the environment of the review; 39fb7007 names a provider that is on without any variable. Not observed: any real key, token or cloud account in the environment; that check is in 0285-bbw.

### 2026-12-28T16:03:45.096Z - Merged on 2026-12-28 as cb4e9260, pull request 202, after all 19 checks passed. The release that follows carries it.

### 2026-12-28T16:11:53.511Z - Released in clued v1.2.88 on 2026-12-28.
