---
id: 0285-bbw
title: Manual checks for the Codex work
purpose: Every check of plan 0033's work that needs a person, a real machine or Clued Cloud, in one place, run once at the end.
type: task
status: pending
priority: "3"
created: "2026-12-23T06:27:54.757Z"
updated: "2027-01-02T15:35:32.934Z"
tags:
  - codex
  - manual
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  stories:
    - ["0222-7wb", "depends"]
    - ["0228-wu4", "depends"]
    - ["0229-nqn", "depends"]
    - ["0266-xho", "depends"]
    - ["0283-hqm", "depends"]
    - ["0282-j9o", "depends"]
    - ["0337-cr8", "depends"]
    - ["0339-sve", "depends"]
    - ["0341-yad", "depends"]
    - ["0342-egj", "depends"]
    - ["0343-9tu", "depends"]
    - ["0359-exk", "depends"]
    - ["0360-mir", "depends"]
  plans:
    - ["0033-tlp", "included"]
    - ["0069-8a8", "included"]
    - ["0068-a00", "included", ["3.1"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
  "4":
    status: pending
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# Manual checks for the Codex work

## Problem Statement

Robbie asked (2026-12-23) to leave the manual checks of the Codex work to the very end, in a single story. The manual acceptance criteria of 0222-7wb, 0228-wu4, 0229-nqn, 0266-xho and 0283-hqm moved here; each names the story it came from. The automated work of those stories is merged or in review.

**Impact:** Without these runs nobody has seen the Codex work on a real machine and on Clued Cloud: the relabelled sessions, remote-mode capture, the uninstall and a plugin update.

## Steps

### 1: Clued Cloud

Where the store is: `mind-palace session migrate session-agents --dry-run`, then without `--dry-run`; then `session migrate agent-events --requeue-skipped` once Codex events are on the cloud. clued-cloud must first implement `session.Store.AgentEventSessions` (added in #104).

### 2: A live Codex session in remote mode

With the Codex hooks installed and the plugin config in remote mode, one Codex turn, then one Claude Code session in the same repository.

### 3: Plugin update without Claude Code

On a machine (or user) with Codex only: install the plugin, update it to a newer version, start a Codex session, run `hook check --agent codex`. Needs 0228-wu4 merged.

### 4: Uninstall

Last, on a machine with clued's status line, a settings.json hook mirror and the Codex hooks: run `/clued-uninstall`.

## Acceptance Criteria

- [ ] [MANUAL] (0222-7wb) The Codex sessions already stored without an agent (on Clued Cloud: 01a29fbc…, 01a29fbe…, 01a29fbf…) are relabelled codex from their agent_event rows (`session migrate session-agents`), or this story records why not
- [ ] [MANUAL] (0266-xho) A Codex turn with the hooks installed in remote mode: `scripts/clued session find --agent codex --hotness hot` lists the session and `hook.log` gains no line
- [ ] [MANUAL] (0266-xho) With one Codex and one Claude Code session on the cloud, file_history lists both, search_commands finds a command from each and peers names the other
- [ ] [MANUAL] (0266-xho) Once the first Codex events are on Clued Cloud, the agent_event requeue of the Claude-Code-only enrichers (`session migrate agent-events --requeue-skipped`, run where the store is) was run once, so the events they skipped are enriched
- [ ] [MANUAL] (0228-wu4) After a Codex plugin update on a machine without Claude Code, `hook check --agent codex` reports every entry `ok`
- [ ] [MANUAL] (0229-nqn) After `/clued-uninstall` on a machine with Codex hooks, `~/.codex/hooks.json` holds only the user's entries and Codex's `/hooks` lists no clued entry
- [ ] [MANUAL] (0283-hqm) After `/clued-uninstall` on a machine with clued's status line and a settings mirror, settings.json holds neither and the user's own entries are unchanged
- [ ] [MANUAL] (0282-j9o) Running `/clued-setup` in a repository with an `AGENTS.md` asks before adding the pointer and adds it between the markers only on yes
- [ ] [MANUAL] (0282-j9o) Running `/clued-uninstall` removes the marked block and nothing else from that file
- [x] [MANUAL] A Codex session restored from masked text: `codex resume` opens it, or says clearly why not
- [ ] [MANUAL] After the Clued Cloud deployment of 0299-fop, one real Codex session shows on its page and is complete in the account export
- [ ] [MANUAL] Every machine that shares a MongoDB is upgraded before `codexCapture` is turned on (upgrade order: plan 0033-tlp, section 8.2)
- [ ] [MANUAL] (clued PR 140) On clued.cloud, two accounts keep their own sessions: with an access token of each of two accounts, `~/clued-backup/check-fix.sh` (on the machine that runs Clued Cloud) ends with `RESULT: OK, the fix works.`; both tokens are revoked afterwards
- [ ] [MANUAL] (0233-2so) One session in the Codex extension of an editor, with `codexCapture` on: `docs/codex.md` says whether it is recorded
- [ ] [MANUAL] (0180-sxn) On macOS, a `claude -p` started with only the settings `otlp-settings --on` wrote reaches the daemon over HTTPS with the CA in the login keychain, and fails the handshake without it
- [ ] [MANUAL] (0337-cr8, 0343-9tu) Plan review by each API reviewer: with a key that you stored yourself with `mind-palace plan review-key set <provider>`, `mind-palace plan review <a design> --reviewer openai`, then `anthropic`, then `gemini`, each returns a valid review, and the `gemini` review shows a cost
- [ ] [MANUAL] (0337-cr8) Plan review across agents: started from Codex, `claude` and `anthropic` each return a valid review; started from Claude Code, `openai` does
- [ ] [MANUAL] (0339-sve, 0342-egj) In a live `/clued:clued-brainstorm` session, the review step asks whether `codex` or `claude` may read the repository in a message apart from the send, takes no answer as a no, and passes the `digest` of the dry run in `--expect`
- [ ] [MANUAL] (0341-yad) A login from the environment with a real key: with an empty `CLAUDE_CONFIG_DIR` and `ANTHROPIC_API_KEY` set, `mind-palace plan reviewers` shows `claude` as `ready` with a notice that names the variable and no value, and one review succeeds
- [ ] [MANUAL] (0326-abs) Three interviews with `/clued:clued-brainstorm` in Claude Code, a new idea, an idea with history, and one stopped early and continued in a new session, each end in a valid design or a draft that can be continued
- [ ] [MANUAL] (0326-abs) The same three interviews in Codex
- [ ] [MANUAL] (0326-abs) In the interview with history, nothing that clued has recorded is asked again; each needless question and each gap of the skill becomes a story
- [ ] [MANUAL] Plan review (0350-qn3): a real send with the digest of its dry run in --expect goes through, and a send after the plan or a reviewer changed is refused before anyone is contacted
- [ ] [MANUAL] Plan review (0350-qn3): with a cloud switched on for claude (Bedrock, Vertex or Foundry) or a gateway set in ANTHROPIC_BASE_URL or OPENAI_BASE_URL, the dry run names it as provider or gateway, and Claude Code and Codex really send there
- [ ] [MANUAL] Plan review (0351-2hr): a real run that is ended from outside (the shell's time limit, or kill) leaves the finished reviews readable with --results and the digest, and the file is gone once the run has ended and was read
- [ ] [MANUAL] Plan review on Windows (0347-bd3, 0350-qn3, 0351-2hr): a review runs, its time limit ends the reviewer, and --results reads a run; only go vet was run for Windows
- [ ] [MANUAL] [0359-exk] In VSCode with the build of the fix (clued-vscode after 1.3.0, or the .vsix built in the worktree), run `scripts/clued story set-status <id> <status>` in a terminal: the Stories section shows the new status within a second or two without a press on Refresh, and Open as Text on a row opens the file.
- [ ] [MANUAL] [0360-mir] In VSCode with the same build, leave the Plans and Stories sections open for three minutes with nothing changing: no progress bar shows and no row flickers or loses its place.
- [ ] [MANUAL] From 0361-ys6: two pull requests merged within a few seconds of the first one's release job both end green, and every change is in a release (the release job's retry on a rejected push, scripts/release-bump.sh, was only tested against a local remote)
- [ ] [MANUAL] From plan 0072-bp4, task 4.2: with a copy whose value loosens the machine's own (for example `redactAtCapture` off in Clued Cloud, on in `config.json`), a session start in Claude Code shows the notice "clued cloud changed what leaves this machine" to the user, not only to the agent; in Codex the same notice is shown with the session's first prompt and not at the second.
- [ ] [MANUAL] Settings from Clued Cloud, a session nobody watches: with a loosened value waiting for its notice, run `claude -p "hello"` in the repository; note whether the notice is anywhere in that run's output, and that `mind-palace session repo-settings` shows the value as applying afterwards (the documents say such a run counts as told)
- [ ] [MANUAL] From plan 0072-bp4, task 6.3: with guidance set in Clued Cloud for a repository, a real Claude Code session holds the guidance block before the prime report in its context at the start, and a real Codex session holds both in its context at its start
- [ ] [MANUAL] From plan 0072-bp4, task 6.3: a value set on a page of the deployed Clued Cloud reaches `mind-palace session repo-settings` on a linked machine within 10 minutes, and at once with `--refresh`

## Work Log

### 2026-12-23T18:34:13.135Z - Added on request: the two-account check of PR 140 on clued.cloud. The script asks for the tokens, stores neither, and deletes its one test session.

### 2026-12-26T06:17:24.170Z - 2026-12-26: the masked session is checked: scripts/verify-codex.sh (0233-2so) restores one and continues it with the real Codex. New here: the check of the Codex extension of an editor.

### 2026-12-26T15:44:29.683Z - 2026-12-26: the macOS check of 0180-sxn moved here.

### 2026-12-28T15:38:51.664Z - 2026-12-28: Robbie asked to move the manual checks of the plan review work (plan 0069-8a8) here and to complete its stories. Added: a review by each API reviewer with a stored key (0337-cr8, 0343-9tu), the runs across agents (0337-cr8), a live session of the brainstorming skill (0339-sve, 0342-egj), and a login from the environment with a real key (0341-yad). A key never passes through an agent: store it in your own terminal with mind-palace plan review-key set.

### 2026-12-28T16:27:41.915Z - 2026-12-28: Robbie decided to move the interviews of 0326-abs here: three interviews with the brainstorming skill in Claude Code and three in Codex, and the check that nothing recorded is asked again. Each needless question or gap that they show becomes a story.

### 2026-12-28T17:30:31.462Z - 2026-12-28: four manual checks of plan review were added from 0350-qn3 and 0351-2hr (a real send with --expect, a real cloud or gateway, a run ended from outside, Windows). Those stories are completed with their automated criteria; nothing was dropped.

### 2026-12-28T17:42:34.529Z - 2026-12-28: two checks of the VSCode refresh work were added. 0359-exk: a status set from a terminal shows without Refresh, and Open as Text opens the file. 0360-mir: the minute timer shows no progress bar and no flicker. Both stories are built and verified by tests; these two need a person in an editor.

### 2026-12-28T18:06:20.471Z - 2026-12-28: 0359-exk and 0360-mir are complete: merged in pull request #216 and released as clued-vscode 1.4.0. Their two checks here stay open, to be done with the released build.
