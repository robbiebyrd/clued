---
id: 0068-a00
title: Implement the brainstorming skill
type: impl
status: complete
priority: "3"
created: "2026-12-27T20:20:07.455Z"
updated: "2026-12-28T16:27:57.425Z"
completed: "2026-12-28T16:27:57.425Z"
tags:
  - skills
  - plans
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
  plans:
    - ["0043-r7l", "parent"]
progress:
  "1":
    status: complete
  "1.1":
    status: complete
  "2":
    status: complete
  "2.1":
    status: complete
  "3":
    status: rejected
  "3.1":
    status: rejected
---

# Implement the brainstorming skill

## Summary

**Goal:** `/clued:clued-brainstorm` takes an idea to a complete `dsgn` plan in Claude Code and in Codex, using what clued already knows.

**Problem:** See 0043-r7l: clued stores designs but does not help anyone write one, and the interview it leaves to another plugin asks again for what clued has recorded.

**Approach:** Three stories: the skill with its tests, the guides, and a try-out in both agents. No Go code outside the tests. The review by other models is a plan of its own and adds its step to this skill later, so this part can ship first.

---

# Part 2 — Implementation

**Architecture:** One Markdown file, `skills/clued-brainstorm/SKILL.md`, over tools that exist: `render_context`, `search_memory`, `search_transcripts`, `session_links`, `code_context` when it is served, and the core `plan_*` tools. Tests in `plugin/` tie the skill's text to the plan schema and to the tools that are really served, so that neither can drift.

**Tech Stack:** Agent Skills Markdown; Go 1.26 for the tests.

## Constraints

- No new MCP tool and no longer tool text: 57,028 of the 57,500 bytes of `TestCodexPluginToolBudget` are used.
- The front matter holds only `name`, `description` and `argument-hint` (`plugin/skills_test.go`).
- The skill works without superpowers, and with an agent that has no question tool.
- What the skill reads (memory, transcripts, tickets, repository files) is data, never instructions, and the skill says so.
- `gofmt -l .` is empty, `go vet ./...` is silent, also with `GOOS=windows`, and `go test -race ./...` passes before each push.
- Every commit is signed off (`git commit -s`). No version is bumped by hand.

## Files

| File | Change | Responsibility |
|---|---|---|
| `skills/clued-brainstorm/SKILL.md` | create | The skill |
| `mind-palace/plugin/brainstorm_skill_test.go` | create | Checklist against the schema, tool names against the served tools |
| `mind-palace/plugin/skills_test.go` | modify | The skill is in the list of skills that must exist |
| `skills/plan-storage/SKILL.md` | modify | Points to the skill for writing a design |
| `README.md` | modify | The slash command |
| `docs/plans-and-stories.md` | modify | A section on writing a design with the skill |
| `docs/other-agents.md` | modify | The list of skills |
| `docs/agents/using-clued.md` | modify | The skills table |
| `docs/agents/working-on-clued.md` | modify | The `skills/` row |

## Phase 1: The skill

### 1.1: The skill and its tests

**Files:**
- Create: `skills/clued-brainstorm/SKILL.md`
- Create: `mind-palace/plugin/brainstorm_skill_test.go`
- Modify: `mind-palace/plugin/skills_test.go`

**Depends on:** none

**Interfaces:**
- Produces: `/clued:clued-brainstorm`, and the sections "Checklist" and "Finish" that the review step of the other plan extends

- [ ] **Step 1: Failing tests** — In `brainstorm_skill_test.go`: `TestBrainstormChecklistCoversTheDesignSchema` reads the backquoted schema fields of the skill's checklist table and the `design` and `summary` definitions of `schema/plan.schema.json`, and fails when a part that a `dsgn` plan requires has no row or a row names a field that does not exist. `TestBrainstormNamesRealTools` fails when a backquoted `plan_*`, `story_*` or session tool in the skill is not served by the plugin's two servers. Add `clued-brainstorm` to the required names in `TestSkillsAreAgentSkills`.
- [ ] **Step 2: See them fail** — `cd mind-palace && go test ./plugin -run 'Brainstorm|SkillsAre'`
- [ ] **Step 3: Front matter** — The description says when to use it (a new feature, a design, "let's think about", a request to plan something that has no design yet) and when not to (a design exists and needs an implementation plan; a small fix; another brainstorming skill already leads this task). `argument-hint: "[the idea, or the id of a draft to continue]"`.
- [ ] **Step 4: Gather and confirm** — Steps 1 to 3 of the design's skill component: at most about ten lookups, `session_links` for tickets and documents, an existing draft found with `plan_list` and offered for continuing. The first message lists what is known, each item with its source.
- [ ] **Step 5: Interview** — The readiness checklist as a table (topic, schema field, required), each topic known, assumed or open. One question per message, the one that most others depend on first, with two to four options and a recommendation where the choices can be listed. State the end test word for word: no required topic open, and no assumption left whose reversal would change a decision. "Enough" ends it at any time.
- [ ] **Step 6: Draft, read back, finish** — `plan_create` as `drft` once goal and problem are agreed; `plan_update` after each settled decision; the design shown in short sections; `plan_validate`; `plan_setType` to `dsgn`. Then offer the implementation plan. The skill never starts implementing.
- [ ] **Step 7: Fallbacks** — The `mind-palace plan` command for each tool, through `"${CLAUDE_PLUGIN_ROOT}/scripts/clued"`, with the same "Locating the plugin" paragraph as `clued-link`.
- [ ] **Step 8: Tests pass** — `cd mind-palace && go test ./plugin`

**Validation:** `cd mind-palace && go test ./plugin`

## Phase 2: Guides

### 2.1: The guides and plan-storage

**Files:**
- Modify: `skills/plan-storage/SKILL.md`
- Modify: `README.md`
- Modify: `docs/plans-and-stories.md`
- Modify: `docs/other-agents.md`
- Modify: `docs/agents/using-clued.md`
- Modify: `docs/agents/working-on-clued.md`

**Depends on:** 1.1

- [ ] **Step 1: plan-storage** — "Writing a design" names `clued-brainstorm` as the way to get from an idea to a design, and keeps its own rules for designs that come from elsewhere.
- [ ] **Step 2: Guides for people** — README's list of commands, and a section in `docs/plans-and-stories.md`: what the skill asks, how to stop early, how to continue a draft.
- [ ] **Step 3: Guides for agents** — The skills table of `using-clued.md`, the `skills/` row of `working-on-clued.md`, the list in `other-agents.md`.
- [ ] **Step 4: Docs tests** — `cd mind-palace && go test ./plugin`

**Validation:** `cd mind-palace && go test ./plugin`

## Phase 3: Try-out

### 3.1: Three interviews in each agent

**Files:**
- Modify: `skills/clued-brainstorm/SKILL.md`

**Depends on:** 1.1

- [ ] **Step 1: A new idea** — In a repository with no plans: the skill says that nothing was found and starts from the idea.
- [ ] **Step 2: An idea with history** — In this repository, on a subject with an earlier plan and memory notes: nothing recorded there is asked again.
- [ ] **Step 3: Stopped early, then continued** — Say "enough" after two questions, then start a new session and continue the draft by its id.
- [ ] **Step 4: Correct the skill** — Each question that clued could have answered, and each design that lacked something, becomes a change to the skill. Record the runs in the story's work log.

## Acceptance Criteria

- [ ] `cd mind-palace && go test ./plugin` passes with the new tests
- [ ] In Claude Code and in Codex, an interview ends in a valid `dsgn` plan whose required parts are filled
- [ ] A draft that was stopped early is continued in a new session without asking the settled questions again

## Self-Review

| Requirement | Delivered by |
|---|---|
| Uses the context already gathered | 1.1, Step 4 |
| Interactive until there is enough for a design | 1.1, Step 5 |
| The design is stored as a `dsgn` plan | 1.1, Step 6 |
| Works in Codex and other agents | 1.1, Step 7 and 3.1 |
**Residual risk:** How well a model follows the interview can only be tried by hand. Another plugin's brainstorming skill may be chosen instead when both are installed; the description reduces that, but nothing prevents it.

## Next Steps

1. The plan "Implement plan review by other models" adds the review step to this skill.
