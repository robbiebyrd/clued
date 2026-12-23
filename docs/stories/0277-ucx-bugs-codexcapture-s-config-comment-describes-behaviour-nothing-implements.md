---
id: 0277-ucx
title: CodexCapture's config comment describes behaviour nothing implements
purpose: 'The comment on the `codexCapture` and `codexSessionsDir` keys says what the code does today: nothing.'
type: bugs
status: pending
priority: "4"
effort: XS
created: "2026-12-23T04:23:47.461Z"
updated: "2026-12-23T04:23:47.461Z"
tags:
  - codex
  - config
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
progress:
  "1":
    status: pending
sessions:
  - 7d27cf17-fb92-477e-b060-e69bfbeb42bb
---

# CodexCapture's config comment describes behaviour nothing implements

## Problem Statement

`mind-palace/session/config.go:57-64` says that `codexCapture: false` means nothing reads, watches or tails the Codex sessions folder, which implies that `true` does. No code outside `config.go` reads `CodexCapture` or `CodexSessionsDir`: Codex hook events are captured through `hook install --agent codex` regardless of the key, and no rollout tailer exists yet (story 0226-8wq). Found by the verification of `docs/session-capture.md` and `docs/other-agents.md` (story 0271-i33); `PROTOCOL.md` 11.1 now says the keys are reserved.

**Impact:** A reader of the config code, or an agent, believes setting the key turns Codex capture on or off; it does neither.

## Steps

### 1: Rewrite the comment

Say the two keys are parsed and kept for the Codex rollout tailer (story 0226-8wq) and that nothing reads them today; or, if the tailer lands first, make the comment describe it.

## Acceptance Criteria

- [ ] [MANUAL] The comment on `CodexCapture` and `CodexSessionsDir` in `session/config.go` matches the readers of those fields (`grep -rn 'CodexCapture\|CodexSessionsDir' mind-palace --include='*.go'`)

## Work Log
