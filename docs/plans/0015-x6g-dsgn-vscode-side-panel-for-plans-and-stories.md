---
id: 0015-x6g
title: VSCode side panel for plans and stories
type: dsgn
status: complete
priority: "3"
effort: M
created: "2026-12-15T20:31:58.837Z"
updated: "2026-12-16T15:44:37.028Z"
completed: "2026-12-16T15:44:37.028Z"
tags:
  - vscode
  - extension
  - stories
  - plans
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued.git
---

# VSCode side panel for plans and stories

## Summary

**Goal:** A VSCode side panel with a Plans section and a Stories section, each a tree the user can group and sort, so the status of every document is visible without opening it, and a document's status can be advanced from the tree.

**Problem:** Plans and stories are Markdown files under docs/plans and docs/stories, so the only view is the Explorer file list. The status, priority, effort and the plan a story belongs to are in the front matter, and the user has to open each file to learn them.

**Approach:** A TypeScript extension in vscode-extension/ that runs the mind-palace CLI (list, transitions, set-status) for its data and status changes and renders two TreeViews, with grouping and sorting chosen from the view toolbars.

---

# Part 1 — Design

## Current State

mind-palace plan list and story list print {ok, result:[{kind, path, frontMatter}]} as JSON and take the filters --status, --type, --priority, --milestone, --tag, --plan and --archived. frontMatter carries id, title, type, status, priority (string 0-5), effort (XS-XL), created, updated, tags, milestone and due_date (empty string when unset), planned_start, planned_end, order, links.plans for stories as [planId, relation, sections?] and a progress map. path is relative to the configured plans or stories directory. `mind-palace story transitions <id>` returns {id, status, transitions:[...]}, the statuses the workflow allows next, and `story set-status <id> <status>` makes the move (the same pair exists for plans). The service refuses moves its rules forbid, for example completing a story with an open acceptance criterion. scripts/clued locates the binary (dev checkout, pinned release, PATH). The write-guard hook denies hand edits to these files, which is why the extension writes only through the CLI. Statuses, types, priorities and efforts are configurable per repository, so the extension must not hard-code their lists.

## Decisions

- **Read data by running the mind-palace CLI, not by parsing the files in the extension.** — The user chose this. It reuses the CLI's own parsing and validation, so the extension cannot drift from the schema, and it keeps working in remote mode, where the CLI reads from the clued server.
- **The extension can advance a document's status and nothing else. Each plan and story row has an inline button; it asks the CLI for that document's eligible next statuses (`transitions`), shows them in a dropdown (quick pick, labelled with the configured status labels), and applies the choice with `set-status`. Nothing else is written: no other field, no file edits.** — The user asked for this. Using the CLI's own transitions list means the dropdown can only offer moves the workflow allows, and the write goes through the service that holds the rules and conflict checks. A row click still opens the Markdown file.
- **A refused move (open acceptance criteria, someone else's claim, a conflicting update) shows the CLI's message in an error notification and leaves the tree unchanged. A successful move refreshes the tree.** — The rules live in the service; the extension reports them and does not duplicate them. After a move the tree is re-read, not patched locally, so it never shows a status the store does not hold.
- **When a document has no eligible next status (an archived or terminal one), the button shows a message saying so instead of an empty dropdown.** — An empty pick list reads as a bug.
- **Two TreeViews in one activity-bar container, Plans and Stories. Each has its own group-by and sort-by, set from toolbar buttons and remembered per workspace.** — The user asked for a separate panel section for each. Their group and sort needs differ, because only stories can be grouped by plan.
- **Plans group by type, status, priority, effort or none. Stories group by those, or by plan, or none. A story linked to several plans is listed under each, and a story with no plan goes under Unplanned.** — The user listed these groupings. Listing a story under each of its plans avoids hiding it; the duplication is shown by the same id in two groups. This is my default and the user can change it.
- **Archived documents are hidden by default. A toolbar toggle on each view (and the setting clued.showArchived, which it writes) turns them on. When on, they appear in a separate top-level group named "Archived", after the other groups, and are not mixed into the status, type or plan groups. Inside it they follow the view's sort. The group is not shown when it is empty or the toggle is off.** — The user asked for this. Keeping them out of the normal groups stops finished work from cluttering the live tree. The list call adds --archived only when the toggle is on. An archived row still has the advance button, because the workflow allows moving one back (archived goes to pending or ready).
- **Sort fields are type, status, priority, effort, created, updated, tags, milestone, due_date and order, ascending or descending. Ordering for status, priority, effort and type follows the configured order of the values, not the alphabet. Empty milestone and due_date sort last in either direction. Tags sort by the first tag, then the joined list.** — Alphabetical order puts 'in_progress' before 'pending' and 'L' before 'S', which is useless. The CLI config is the source of the workflow order.
- **Within a group, the sort applies to its rows. Groups themselves follow the configured order of the grouping field, with plan groups ordered by plan id. The Archived group is always last.** — One predictable rule; the user need not sort twice.
- **Row: title as the label; status as an icon coloured per status; id, priority and effort in the description; a tooltip with all other fields. Groups show a count.** — The goal is to read status at a glance.
- **The binary is found by a setting clued.binaryPath, else the workspace's scripts/clued, else mind-palace on PATH, else the plugin's data directory. The CLI is run with the workspace folder as cwd so mind-palace.config.yaml is picked up.** — Matches how the shim and hooks locate it; no new install step.
- **The extension refreshes on a file-system watcher over the plans and stories directories (debounced), on a Refresh button, after each status change, and on workspace folder changes. Each refresh is one plan list and one story list call, run in parallel.** — Files change while Claude works; remote-mode changes by others will only show after a manual refresh, which the README states.
- **Source code lives in vscode-extension/, TypeScript bundled with esbuild, tests with vitest for the pure group and sort code. The CLI calls sit behind a small DataSource interface.** — The repo has no Node code today, so the extension stays self-contained and out of the Go build and CI. The interface keeps the door open for another data source.

### Rejected alternatives

- **Parse the front matter in the extension and watch the files.** — The user chose the CLI. It would duplicate the schema rules and not cover remote mode.
- **Offer every configured status in the dropdown and let the CLI refuse bad ones.** — The CLI already lists the eligible ones; offering the rest invites errors.
- **Editing other fields (priority, effort, order by drag and drop).** — Not asked for. Left for a later plan.
- **Show a story under only its first plan.** — It hides it from every other plan the user may group by.
- **Archived documents as one more status group.** — The user wants them separate from the live groups.

## Design

### Data source

list(kind, {archived}) spawns the binary with --compact and list (adding --archived when the toggle is on), in the workspace folder, with a timeout, and parses the {ok,result} envelope. transitions(kind, id) and setStatus(kind, id, status) wrap `transitions` and `set-status` the same way. A non-zero exit, ok:false or invalid JSON becomes an error row in the view with a Retry action and the stderr in an output channel, never an empty tree. For a failed setStatus the message goes to a notification. The extension also reads the configured statuses, types, priorities and efforts, with their order and labels, from the CLI's getConfig output, and falls back to the order in which values first appear if that fails.

### Model, grouping and sorting

Pure functions with no VSCode imports: toItems(result), groupBy(items, field), sortItems(items, field, direction, config), and a final step that moves archived items into the Archived group. Everything the user asked for lives here and is unit tested.

### Tree providers

Two TreeDataProviders (plans, stories) built on the model. Group nodes are collapsible and show a count; document nodes open the file from the directory plus path. State (group, sort, direction, show-archived) is kept in workspaceState.

### Status change

An inline button on document rows runs the Advance Status command: fetch the transitions for that id, show the quick pick with labels, call setStatus, refresh. The call is skipped if the user dismisses the pick. While it runs, the row shows a progress indicator so a second click cannot start another move on the same document.

### Commands and contributions

package.json contributes the activity-bar container, the two views, and commands: Group By..., Sort By..., Reverse Sort, Show/Hide Archived, Refresh, Open, Advance Status. Group By and Sort By use a quick pick listing the allowed fields, with a check on the current one.

### Edge Cases

No workspace folder, or one without a mind-palace config or docs directories: the views show a welcome message. Binary missing: a message pointing at the clued.binaryPath setting. Empty tags or milestone: shown as empty and sorted last. Unknown status or priority values (a repo's custom ones): placed after the known values, alphabetically. A document moved by someone else between the list and the click: the CLI's refusal or the new transitions are shown, and the tree is refreshed. Multi-root workspaces use the first folder with a docs directory, and the folder name is shown in the view title.

## Considerations

- **Security:** The binary is spawned with an argument array, not a shell, and ids and statuses are passed as separate arguments, not spliced into a command string. The workspace's scripts/clued is only run in a trusted workspace; in an untrusted one the extension uses the setting or PATH, and says so, and the status change is disabled.
- **Performance:** The stories list was about 156 KB for this repository's roughly 150 stories, so one process per refresh is cheap. Refreshes are debounced and never overlap; a refresh requested during one runs once afterwards. Transitions are fetched only when the button is pressed.

## Testing

vitest on the model, covering every group field, every sort field in both directions, empty-value placement, multiple-plan stories, Unplanned, unknown values and the Archived group. The data source is tested against a fixture of real CLI output and a fake binary that succeeds, fails and refuses a move. The Advance Status command is tested with a fake data source: the pick lists exactly the returned transitions, dismissing writes nothing, and a refusal shows the message and does not change the tree. A manual check in the Extension Development Host against this repository confirms the views, the file watcher, a real status move and the archived toggle.

## Scope

**In scope:**

- Plans and Stories tree views in an activity-bar container
- Group by type, status, priority, effort, and plan for stories
- Sort by type, status, priority, effort, created, updated, tags, milestone, due_date and order, in both directions
- Advance a plan's or story's status from a dropdown of its eligible next statuses
- An Archived toggle and a separate "Archived" group
- Open a document on click, refresh, error and empty states
- Persisted view settings per workspace

**Out of scope:**

- Editing any other field, creating or deleting documents — Only the status change was asked for
- Filters and search — Not requested; the CLI filters make this easy later
- Publishing to the Marketplace — Packaging as a .vsix is enough for now
- Live updates in remote mode — Manual refresh only

## Open Questions

- [ ] Does getConfig expose the configured value order and labels in a form the extension can use, or does it need a small CLI change? — builder
