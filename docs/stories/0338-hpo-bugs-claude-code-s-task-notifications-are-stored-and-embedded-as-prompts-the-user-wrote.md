---
id: 0338-hpo
title: Claude Code's task notifications are stored and embedded as prompts the user wrote
purpose: Stop the harness's background-task notifications from counting as the user's prompts, so they are not embedded, summarised or shown as conversation.
type: bugs
status: pending
priority: "2"
effort: S
created: "2026-12-27T21:01:42.444Z"
updated: "2026-12-27T21:01:42.444Z"
tags:
  - session-capture
  - claude-code
  - embedding
  - cost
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
      - mind-palace/session/agents/claudecode/claudecode.go
      - mind-palace/session/agents/claudecode/fixture_test.go
      - mind-palace/session/agents/claudecode/testdata
      - docs/session-capture.md
  stories:
    - ["0322-ehx", "depends"]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
  "4":
    status: pending
---

# Claude Code's task notifications are stored and embedded as prompts the user wrote

## Problem Statement

When a background task finishes, Claude Code writes a `<task-notification>` message into the conversation as a `user` turn. The line carries `promptSource: "system"`, `turnOrigin: "task_notification"` and `origin.kind: "task-notification"`, but not `isMeta`, which is the only flag the Claude Code adapter reads (`claudecode.go:143`) to mark a step as injected by the harness. The adapter therefore records these lines as prompts the user wrote.

Everything downstream trusts that mark: the embedding enricher embeds them, the hosted summaries read them, the stored view shows them as the user's words, and search finds them. An audit of one account's lines on 2026-12-27 (73,320 prompt and reply lines from the 2026-12-26 backup, read with `enrichers.EmbedText`) found 2,200 such lines, 4.3 MB: 43% of all bytes that would be sent to the embedder, against 1.2% for prompts the user typed. They are also nearly all of the exact duplicates: one "queued remote notifications pending" notification repeats 333 times.

**Impact:** Roughly half of every account's embedding tokens, and a share of its summary tokens, pay for harness plumbing. Semantic search and summaries are diluted by hundreds of identical notifications. On a Voyage key with a per-minute token budget, the waste is what pushes a batch over the limit (see 0322-ehx).

## Steps

### 1: A failing fixture

Add a Claude Code session fixture under `mind-palace/session/agents/claudecode/testdata` with a `user` line that has `promptSource: "system"` and `origin.kind: "task-notification"` and no `isMeta`, and a test asserting its step is recorded with `Injected{Role: "user"}`, `enrichers.EmbedText` returns false for it, and a line with `origin.kind: "human"` is still a prompt. Watch it fail.

### 2: The adapter rule

In `readMessage` (`claudecode.go`, beside the `isMeta` check) treat a `user` line as injected when `promptSource` is `system`, or `origin.kind` is `task-notification`, or `turnOrigin` is `task_notification`; a compaction summary keeps its `Compaction` so it stays conversation. Do not mark lines whose `origin.kind` is `human`, `promptSource` is `typed`, `queued`, `sdk` or `suggestion_accepted`.

### 3: Goldens and docs

Regenerate the golden records that change, note the rule in `docs/session-capture.md` where injected lines are described, and run the module's checks: `gofmt`, `go vet ./...` (also `GOOS=windows`), `go test -race ./...`.

### 4: Measure

Run the audit program (the enricher's own `EmbedText` over an export of the account's prompt and reply lines) against the new adapter and record in the work log how many lines and bytes it now excludes; expect the task-notification rows to drop to zero.

## Acceptance Criteria

- [ ] VERIFY: cd mind-palace && go test -race ./session/agents/claudecode/ ./session/enrichers/
- [ ] VERIFY: cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && GOOS=windows go vet ./...
- [ ] [MANUAL] The audit over the account's exported lines shows no `<task-notification>` text among the lines `EmbedText` selects, and the prompts the user typed are all still selected.

## Files

- `mind-palace/session/agents/claudecode/claudecode.go` - The injected rule reads `promptSource`, `origin.kind` and `turnOrigin` beside `isMeta`.
- `mind-palace/session/agents/claudecode/fixture_test.go` - A task-notification line is injected; a human line is not.
- `mind-palace/session/agents/claudecode/testdata` - The new fixture and any golden records that change.
- `docs/session-capture.md` - Names task notifications among the lines the harness wrote.

## Work Log

### 2026-12-27T21:02:00.000Z - Raised from the embedding audit of 2026-12-27 (session 089e1e84-a5b2-404f-bae4-49ae15abeeb6): 2,200 of 11,238 embeddable lines, 43% of the bytes, are task notifications; the audit program is in that session's scratchpad and reads an export of `transcript_lines` with `enrichers.EmbedText`.
