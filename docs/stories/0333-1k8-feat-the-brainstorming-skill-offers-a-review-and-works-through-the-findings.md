---
id: 0333-1k8
title: The brainstorming skill offers a review and works through the findings
purpose: The second opinion improves the design instead of adding a list to read.
type: feat
status: complete
priority: "3"
effort: M
created: "2026-12-27T20:20:36.656Z"
updated: "2026-12-28T14:50:32.176Z"
started: "2026-12-27T21:12:02.806Z"
completed: "2026-12-28T14:26:43.267Z"
tags:
  - plans
  - review
  - skills
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - mind-palace/plugin/brainstorm_skill_test.go
      - skills/clued-brainstorm/SKILL.md
  stories:
    - ["0324-czs", "depends"]
    - ["0330-6h0", "depends"]
  plans:
    - ["0069-8a8", "included", ["4.1"]]
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
---

# The brainstorming skill offers a review and works through the findings

## Problem Statement

The skill ends at the design.

**Impact:** Users would have to run the command and judge the findings themselves.

## Steps

### 1: Offer

The ready reviewers, one from another company recommended, with what is sent and to whom.

### 2: Work through

Merge, check, fix, and ask only about findings that change a decision.

### 3: Record and repeat

The outcome in the plan; a second round, also with another reviewer.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test ./plugin`
- [x] In Codex the skill recommends Claude, in Claude Code it recommends Codex or OpenAI
- [x] Nothing is sent before the user chose a reviewer

## Files

- `mind-palace/plugin/brainstorm_skill_test.go`
- `skills/clued-brainstorm/SKILL.md`

## Work Log

### 2026-12-27T21:24:48.269Z - The clued-brainstorm skill has a review step: offer, say what is sent, run, work through the findings, record and repeat. Five new tests tie it to the real commands and flags, the recommendations, the order before anything is sent, the handling of keys and the review statuses; go test ./plugin passes. Open: no real review and no live interview was run, and the codex and claude reviewers are not in this branch's build yet.

### 2026-12-27T21:26:26.717Z - Reviewed by the lead and committed; on the local branch feat/0069-plan-review as the cherry-pick of e4001497 (not pushed). The agent's whole go test ./plugin passed (174 s); the lead's run on the joined branch is noted with the first criterion. Added by the lead: the skill says that a reviewer's answer is masked like the plan. Open, found while writing: the fix that plan reviewers prints names mind-palace, which a plugin user may not have on PATH (the skill names scripts/clued); no command shows planReview.timeoutSeconds, so the skill assumes 300 seconds; a run reads the plan again, so only the skill's text binds it to its dry run. The interviews and a real review are stories 0326 and 0337.

### 2026-12-28T14:50:32.176Z - The work is on pull request 202 (branch feat/0069-plan-review, stacked on pull request 201, a draft until the decisions of 2026-12-28 are built). Format, vet for Linux and Windows, build and the race suite with the MongoDB suites passed on it with main merged in (e6db7d3a) before the push.
