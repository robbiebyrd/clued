@../AGENTS.md

# Claude Code notes

- The plugin's skills are the slash commands `/clued:<name>`; `/clued-setup`
  and `/clued-uninstall` are user-invoked only.
- A `PreToolUse` hook (the `write-guard` listener of `mind-palace hook run`)
  guards `docs/plans/` and `docs/stories/`: it denies creating or
  overwriting a file and any `Edit` of front matter, the H1, acceptance
  criteria or the work log, and allows a body `Edit`; under
  `docs/superpowers/` it denies writes to `plans/` and new files in `specs/`.
  Each denial names the `plan_*` or `story_*` tool and the `mind-palace`
  command to use instead. Follow it rather than retrying.
- This file lives under `.claude/` because a `CLAUDE.md` at the plugin root
  fails `claude plugin validate . --strict`; the `@` import above keeps
  `AGENTS.md` the one source for every agent.
