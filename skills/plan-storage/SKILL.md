---
name: plan-storage
description: Use when writing a design doc or spec (including at the end of superpowers:brainstorming), when writing, saving, linking or reading an implementation plan, or when a plan template is needed. Routes designs and plans through the mind-palace MCP tools (a design is a plan of type dsgn) instead of files under docs/superpowers/specs or docs/superpowers/plans.
---

# Plan storage via mind-palace

Plans are documents managed by the `mind-palace` MCP server, not loose
markdown files. The superpowers skills still decide *how* a plan is written;
this skill only changes where the layout comes from and where the result goes.
In Claude Code, a PreToolUse hook (the write guard of `scripts/clued hook run --agent claude-code`) denies
`Write` and `Edit` under `docs/superpowers/plans/`, denies creating a file
under `docs/superpowers/specs/` (the designs already there stay editable),
and in the plans and stories directories
(`docs/plans` and `docs/stories` by default) it denies creating a file,
overwriting one, editing front matter, the H1, acceptance criteria or the
work log, and shell commands that change those directories. Only an `Edit`
inside a document's body is allowed. Every denial names the MCP tool and
`mind-palace` command to use instead; follow it rather than retrying.
On a project a Clued Cloud workspace shares (the guard's answer says so),
the file is a copy of the server's: a body `Edit` reaches the server at the
next `mind-palace` call on that document, which sends the file first. If
that call stops with a `Conflict` (another member changed the document
since), nothing was lost: keep the edit with `plan_update` (or `mind-palace
plan update <id> --content <file>`), or restore the file to keep the other
change. Call `plan_update` right after the edit to send it at once.

## Writing a plan

1. Fetch the layout first: call `plan_getTemplate` (default template) or pick
   one from `plan_listTemplates`. The template shows which sections a plan
   body has (summary, design, implementation phases, acceptance criteria).
2. Run `superpowers:writing-plans` as usual to work out the tasks and steps.
3. Save the result with `plan_create`. Its single `input` object holds an
   optional `slug`, the `frontMatter` (title, type, status, priority, links)
   and a structured `body` that matches the creation schema from
   `plan_getSchema`. Do not write the plan to `docs/superpowers/plans/`.
4. To change the content of a plan that already exists, call `plan_update`
   with its id. Front matter fields change through their own setters
   (`plan_setStatus`, `plan_setTitle`, and so on), never through `plan_update`
   and never by editing the file; `plan_getTransitions` lists the statuses a
   plan can move to.

## Plan mode (Claude Code only)

Other agents have no such mode or reminder; the rule is the same: save the plan with `plan_create`. Entering or leaving plan mode adds a reminder from the
same hook: fetch `plan_getTemplate` before drafting, and when the plan is
approved save it with `plan_create` rather than leaving it in the plan file.
Then create a story per unit of work with `story_create` and attach it to
the plan sections it implements with `story_addPlanLink`.

## Planning fields

Every plan and story carries `tags`, `milestone`, `due_date`,
`planned_start`, `planned_end` and `order` in its front matter (always
present, empty until set); stories also take an `assignee` as
`provider:handle` (`github:robbiebyrd`). Set them on creation inside
`frontMatter`, or later in one call with `plan_patchFrontMatter` /
`story_patchFrontMatter` (`{"tags": […], "milestone": "…", "due_date":
"…", "order": 3}`) and (stories) `story_setAssignee`; `plan_list` and
`story_list` filter on `tag`, `milestone` and `assignee`. The plugin serves
the core tool tier, which leaves out the single-field setters (tags,
milestone, dates, order); `mind-palace mcp --tools full` serves them.
Dates are `YYYY-MM-DD`.

## Writing a design

A design is a plan of type `dsgn`, not a file. To get from an idea to a
design, use the `clued-brainstorm` skill: it interviews the user and saves the
plan itself. The rules below are for a design that comes from elsewhere:
another brainstorming skill that already leads the task, or a document that
exists. When `superpowers:brainstorming` (or anything else) reaches the step
that writes the design document, save it with `plan_create` instead of
writing `docs/superpowers/specs/<date>-<topic>-design.md`:

1. Fetch the layout with `plan_getTemplate` and the input shape with
   `plan_getSchema`. A `dsgn` plan fills `summary` and Part 1, `design`
   (current state, decisions, rejected alternatives, components, testing,
   scope); `decisions`, `components`, `testing` and `scope` are required.
2. Create it with `plan_create` and `frontMatter.type` `"dsgn"`. A design
   that is still incomplete is a `"drft"` plan (Part 1 expected, nothing in
   it required yet); move it on with `plan_setType` when it is whole.
3. Ask for review on the plan (its id and the file path `plan_create`
   returns), and change it with `plan_update`.

The implementation plan that executes the design links it with
`["<design id>", "parent"]` in `frontMatter.links.plans` (or later with
`plan_addPlanLink`). An `impl` plan must link its design: that parent link
to a `dsgn` plan, or a file path in `links.specs`. `links.specs` and
`plan_addSpec` remain for a design that is a file outside the repository's
plans.

This applies inside `superpowers:brainstorming` and
`superpowers:writing-plans` too: their "write the spec to
`docs/superpowers/specs/`" and "invoke writing-plans and no other skill"
steps are about what to do next, not about where the result is stored, so
they do not exclude this skill. In Claude Code, the write guard denies a
new file under `docs/superpowers/specs/` and names `plan_create` with type
`dsgn`.

## Reading a plan

When executing, reviewing or resuming a plan, it lives in mind-palace's
plans directory (`docs/plans` by default), not `docs/superpowers/plans/`.
Fetch it with `plan_get` (front matter and content) or `plan_getContent`
(markdown only), or read the file at the path `plan_get` returns.

## Stories

The same server manages stories (bugs, features, improvements, chores,
tasks) under `docs/stories` with `story_*` tools of the same shape:
`story_getTemplate`, `story_create`, `story_update`, `story_setStatus`,
`story_addPlanLink` (optionally naming the plan sections the story
implements), `story_setProgress`, `story_setCriterion` and
`story_appendWorkLog`. Use a story for a unit of tracked work; use a plan
for the design and phased implementation it belongs to. A story completes
only when every acceptance criterion is checked, so a commit message that
says `closes <story-id>` is denied while the story is still open: close it
first with `story_setStatus`, or reference the id without a closing
keyword.
