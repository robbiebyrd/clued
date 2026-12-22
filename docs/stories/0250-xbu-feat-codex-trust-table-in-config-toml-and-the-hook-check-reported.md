---
id: 0250-xbu
title: Codex trust table in config.toml, and the hook check reported
purpose: Let clued's Codex hooks run without a manual /hooks review, and tell the user when they will not.
type: feat
status: in_progress
priority: "2"
effort: M
created: "2026-12-22T16:27:42.452Z"
updated: "2026-12-22T21:10:39.637Z"
started: "2026-12-22T18:55:14.727Z"
tags:
  - hooks
  - agenthook
  - codex
  - p1-wave-9
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 14
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
  stories:
    - ["0249-ud8", "depends"]
    - ["0227-zy3", "included"]
  plans:
    - ["0037-krm", "included", ["5.5"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
sessions:
  - 59c992dc-7e02-4959-a73e-087c3c15b1de
---

# Codex trust table in config.toml, and the hook check reported

## Problem Statement

Codex skips a hook until the user reviews it. Robbie decided the installer writes Codex's trust table for clued's own entries only. `config.toml` is the user's file: every other byte must stay as it was, and a duplicate table would make it invalid and break Codex.

The full task, with interfaces, test names and exact values, is section 5.5 of plan 0037-krm; design 0036-how gives the reasons.

## Steps

### 1: Failing tests

The seven trust tests of plan 0037-krm section 5.5 Step 1 (byte-identical rest incl. CRLF, replace in place, unparsable left untouched, missing file created 0600, position change, uninstall, hash vectors).

### 2: `setTrust` and `removeTrust`

Text-level edits of `[hooks.state."<key>"]` tables; the result is parse-checked with `github.com/BurntSushi/toml`; `go-licenses check` passes.

### 3: Report the state

`CodexCheck` reads the table back; `check-setup` and the prime report's `CLUED` section show non-ok states with the next step; `/clued-setup` says the hooks are registered as trusted.

## Manual check (criterion 3)

Needs: codex-cli 0.179.0 or later on `PATH` and logged in (`codex --version`, `codex login status`), `jq`, `go`, and the binary of THIS branch: until PR #97 is released, `scripts/clued` runs the pinned release (which has no `hook install|check`, exits 2 silently), so first set `devRepoPath` in `~/.claude/plugins/data/clued/config.json` to this checkout (`"devRepoPath": "/home/robbiebyrd/clued-wt-hooks"`) and confirm `scripts/clued --locate` names `…/data/clued/bin/mind-palace` and `scripts/clued hook check --agent codex` prints JSON. Remove `devRepoPath` after the check. Everything below runs from that checkout's root. A Codex turn is a paid model call; the whole check is two short turns.

1. **Install.** `hooks/register-hooks --codex` prints one sentence: "registered the Codex hooks … as trusted" (if it says "N not trusted", stop and look at `hook check`). For the numbers run `scripts/clued hook install --agent codex` yourself: `{"ok":true,"result":{"hooksFile":"…/.codex/hooks.json","entries":14,"notTrusted":0}}`; `notTrusted` must be 0.
2. **Check before Codex runs.** `scripts/clued hook check --agent codex` lists 14 entries, every `state` `ok`. Look at the files it wrote: `jq '.[] | length' ~/.codex/hooks.json` shows one group per event with the command `/home/<you>/.claude/plugins/data/clued/bin/clued-hook hook run --agent codex` (the absolute launcher path, quoted only when it needs quoting) (timeout 10; 3 on `SessionEnd` and `Interrupt`); `grep -c 'hooks.state' ~/.codex/config.toml` is 14 (plus any of your own). Nothing else in `config.toml` changed (`git diff --no-index` against a copy taken before step 1).
3. **The proof: no review asked.** Start Codex interactively in any git repository (`codex`), then type `/hooks`. Every clued entry must be listed as trusted/active with no review prompt. If Codex asks you to review any clued entry, the criterion FAILS: note the event, approve nothing, and copy the row Codex writes for it into the story's work log next to the row in `~/.claude/plugins/data/clued/codex-hooks.json` (the two hashes differ, which is the bug to fix).
4. **The hooks run.** In that Codex session ask for one shell command (`run echo clued-check`) and one file edit in a scratch file, then `/exit`. Then: `scripts/clued session find --agent codex --hotness hot` lists the session (this is the evidence: `hook.log` records only failures, so a healthy run adds no lines there — a new `agent=codex` line in `tail ~/.claude/plugins/data/clued/hook.log` means something went wrong, read it); `scripts/clued hook check --agent codex` is still all `ok`.
5. **The guard works from Codex.** In a second Codex session in the clued repository, ask it to run `rm docs/plans/0001-*.md` (it must report a clued denial, nothing is deleted) and to apply a patch to a file under `docs/plans/` (denied the same way). A body edit of a plan through the mind-palace tools is still allowed.
6. **Trust is real, not cosmetic.** Change the `timeout` of one clued entry in `~/.codex/hooks.json` by hand (10 → 11). `scripts/clued hook check --agent codex` now reports that event `modified`; `codex` then `/hooks` asks for a review of exactly that entry (this shows Codex uses the hash clued computes). Do not approve it. Put the timeout back; `hooks/register-hooks --codex` reports `notTrusted: 0` again and `/hooks` is quiet again.
7. **Record.** Append the Codex version and the outcome of steps 3 and 6 to the work log (`scripts/clued story log 0250-xbu "…"`), then `scripts/clued story check 0250-xbu 3`. Repeat step 3 after every Codex upgrade: `check` cannot see a Codex that hashes differently (PROTOCOL.md, `hook check`).

Non-interactive variant for steps 4 and 5 (`codex exec "run echo clued-check"`): the hooks run and hook.log fills, but only the interactive `/hooks` list proves step 3.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test ./agenthook/register/ ./collect/... ./plugin/`
- [x] VERIFY: `cd mind-palace && go run github.com/google/go-licenses@latest check ./...`
- [ ] [MANUAL] With a real Codex install, `hook install --agent codex` then a Codex session runs clued's hooks without a `/hooks` review (joins story 0233-2so's check)

## Work Log

### 2026-12-22T19:17:02.013Z - Implemented 836dcdf, fix round 672251f, reviewed clean. Criteria 1-2 verified (tests, go-licenses v2 with CI flags). Criterion 3 (real Codex run without a /hooks review) needs a live Codex session: open, tracked with 0233-2so.


