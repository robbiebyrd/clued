---
id: 0270-107
title: 'The human tree: README front door, topic guides moved out, links rewritten'
purpose: A person opens README.md and finds install, a short tour and a map of guides; the internals live in one page per topic.
type: chor
status: pending
priority: "2"
effort: L
created: "2026-12-23T03:32:00.121Z"
updated: "2026-12-23T03:32:00.121Z"
tags:
  - docs
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
  plans:
    - ["0040-q5c", "included", ["3.1", "3.2", "3.3"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
sessions:
  - 7d27cf17-fb92-477e-b060-e69bfbeb42bb
---

# The human tree: README front door, topic guides moved out, links rewritten

## Problem Statement

README.md is 1100 lines and mixes the install guide with the daemon's internals, the data model, enrichers, configuration, code sync, the context collector, the hooks the binary serves and the release mechanics. Design 0039-u8z moves those sections verbatim into `docs/plugin.md`, `docs/session-capture.md`, `docs/code-sync.md`, `docs/context.md`, `docs/plans-and-stories.md` and `docs/development.md`, folds *Code graph* into `docs/code-graph.md`, renames `docs/agents.md` to `docs/other-agents.md`, rewrites README as a 250-line front door, and rewrites every link that pointed at a moved section.

**Impact:** Ten deep links from other pages and the extension's Marketplace README point at README anchors; a move without the rewrite leaves them dead.

## Steps

### 1: Topic guides moved out of README verbatim

Plan 0040-q5c section 3.1: cut and paste by heading line range, anchors preserved, relative links adjusted, `git mv docs/agents.md docs/other-agents.md`.

### 2: README.md as the front door

Plan section 3.2: logo, one paragraph, Prerequisites, Install, A short tour, Remote mode (short), Guides table in three groups, Free and paid, Contributing, License; near 250 lines, first 80 lines end inside Install.

### 3: Link rewrite

Plan section 3.3: every `README.md#<anchor>` link from another page follows its section; `docs/agents.md` links become `docs/other-agents.md`; the extension's two links in their own `docs(vscode):` commit.

## Acceptance Criteria

- [ ] VERIFY: cd mind-palace && go test ./plugin/ -run 'TestDocs|TestHeadingSlugs'
- [ ] VERIFY: for f in plugin session-capture code-sync context plans-and-stories development other-agents; do test -f docs/$f.md || exit 1; done && ! test -e docs/agents.md && test $(wc -l < README.md) -lt 320
- [ ] VERIFY: grep -q '^## Configuration' docs/session-capture.md && grep -q '^## Code sync' docs/code-sync.md && grep -q '^## Plans and stories' docs/plans-and-stories.md && grep -q 'Hooks served by the binary' docs/plugin.md && grep -q '^## Development' docs/development.md && grep -q '^## Remote mode' README.md
- [ ] [MANUAL] The move commit's diff reads as moves: `git diff --stat` of the move commit shows the README shrinking by what the new pages gain, and `git log --oneline` shows the extension README in a separate `docs(vscode):` commit

## Work Log
