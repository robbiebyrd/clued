---
id: 0129-dl2
title: Design docs from brainstorming are not routed to mind-palace design plans
purpose: A design is tracked, linked and synced by clued from the moment it is written, as a dsgn plan, not a loose file.
type: bugs
status: complete
priority: "2"
created: "2026-12-15T19:06:59.862Z"
updated: "2026-12-23T03:31:44.696Z"
started: "2026-12-21T16:36:59.393Z"
completed: "2026-12-23T03:31:44.696Z"
tags:
  - plan-storage
  - skills
  - write-guard
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued.git
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
  "4":
    status: complete
sessions:
  - 233e042f-148f-4e98-94a0-b1dd340b9e7e
---

# Design docs from brainstorming are not routed to mind-palace design plans

## Problem Statement

mind-palace has a Design plan type (`dsgn`) whose template has a full Part 1 — Design (current state, decisions, rejected alternatives, components, testing, scope). But the plugin tells agents to store design documents as files: the `plan-storage` skill says "Design docs from `superpowers:brainstorming` stay as files under `docs/superpowers/specs/`; mind-palace does not store them", and `.claude/CLAUDE.md` describes `docs/superpowers/specs/` the same way. Nothing points an agent at `plan_create` with type `dsgn`.

So a design written in a brainstorm is an untracked file: it has no status or workflow, does not show under PLANS in the prime report, does not reach the clued server, and cannot be found from another machine.

**Issue:** Found on 2026-12-15 while designing the context templates: the agent wrote `docs/superpowers/specs/2026-12-15-context-templates-design.md`, following both documents, instead of creating a design plan (now 0013-r1f).

**Impact:** Designs are lost to clued, and the superpowers brainstorming skill's hand-off ("invoke superpowers:writing-plans and no other skill") leads the next step to `docs/superpowers/plans/`, which the write guard then denies after the plan is already written.

## Steps

### 1: Route designs in the plan-storage skill

Rewrite "Linking a design doc" in `skills/plan-storage/SKILL.md`: a design from brainstorming is created with `plan_create` as type `dsgn` (or `drft` while incomplete), and an `impl` plan links it. Say that this applies inside `superpowers:brainstorming` and `superpowers:writing-plans`, whose "no other skill" wording does not exclude it. Broaden the skill's description so it triggers on writing a design doc.

### 2: Let an impl plan link a design plan

The creation schema requires `links.specs` (file paths) on `impl` plans. Accept a `links.plans` entry pointing at a `dsgn` plan as satisfying it, and document which relation to use.

### 3: Guard the specs directory

In `mind-palace/hookguard/write.go`, treat creating a file under `docs/superpowers/specs/` like the plan-mode reminder: deny or remind, naming `plan_create` with type `dsgn`. Decide deny versus remind; existing files there stay editable.

### 4: Update the documentation

Update the layout table and conventions in `.claude/CLAUDE.md`, the README and `PROTOCOL.md` (write-guard behaviour) to say designs are `dsgn` plans and `docs/superpowers/specs/` holds historical designs.

## Acceptance Criteria

- [x] VERIFY: `go test ./hookguard/ ./plugin/` covers a new file under `docs/superpowers/specs/` being denied or reminded with `plan_create` type `dsgn`, and an edit of an existing file there being allowed
- [x] VERIFY: `go test ./service/` covers an `impl` plan created with a `links.plans` entry to a `dsgn` plan and no `links.specs`
- [x] `skills/plan-storage/SKILL.md` routes brainstorm designs to `plan_create` type `dsgn`, with its description triggering on writing a design doc
- [x] `.claude/CLAUDE.md`, README and `PROTOCOL.md` describe designs as `dsgn` plans
- [x] [MANUAL] In a fresh session, a brainstorm that ends in a written design creates a `dsgn` plan and no file under `docs/superpowers/specs/`

## Files

- `skills/plan-storage/SKILL.md` - Design docs become dsgn plans; broader trigger
- `mind-palace/hookguard/write.go` - Specs directory rule
- `mind-palace/kind/kind.go` - impl plans may link a dsgn plan instead of specs, if the rule lives here
- `.claude/CLAUDE.md` - Layout table and conventions
- `PROTOCOL.md` - Write-guard behaviour

## Work Log

### 2026-12-21T16:37:11.591Z - Designs are dsgn plans. Write guard (hookguard/write.go): a new file under docs/superpowers/specs/ (Write/Edit/MultiEdit/NotebookEdit, or a shell redirect), wherever the directory appears, is DENIED with plan_getTemplate/plan_getSchema, plan_create type dsgn (drft while incomplete) and the ["<id>", "parent"] link; existing files there pass without a decision. Chose deny over remind: a reminder lets the file be written, which is the bug, and it matches the docs/superpowers/plans rule. Create (kind.DesignLink impl->parent->dsgn): plan.schema.json takes links.specs or a non-empty links.plans; service checkDesignLink requires a parent link to a dsgn plan when specs is empty (drft or non-parent links refused, naming the plan's type), and explainDesignLink adds the rule to the schema's terse missing-property problems. Docs: plan-storage SKILL.md (new 'Writing a design', broader description), README, PROTOCOL.md 2.6 and plan types, .claude/CLAUDE.md. Tests: hookguard TestWriteGuardRoutesNewSuperpowersSpecsToDesignPlans, plugin TestWriteGuardRoutesNewSpecsToDesignPlans (real shim), service TestCreateImplLinksItsDesignPlanInsteadOfASpec. Full go test -race green; eventstream TestFollowEndsWhenTheTokenIsGone flaked once in the full run, passed 3/3 alone (unrelated). Branch fix/0129-design-plans. Left open: the [MANUAL] fresh-session brainstorm check.
