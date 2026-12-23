# The context collector

`scripts/clued context <probe> [args] [--limit n] [--root dir]` answers one question about the working directory with a single plain-text line (or block) so skills can gather facts without parsing JSON. Every probe always exits 0 and prints a sentinel (`yes`/`no`, `none`, `0`, `unknown`, `not a git repo`, `store unavailable`, `[FALLBACK: ...]`) instead of an error.

The composite report that primes a session:

```
scripts/clued context prime [--no-store] [--no-docs]
```

`--no-store` skips the SESSION lookup in MongoDB, `--no-docs` skips the STORIES and PLANS sections. When the daemon is running, the report is also posted to it as a `ContextCollected` hook event, so every snapshot is stored next to its session; `--no-snapshot` skips that. The FILES section inlines the first 80 lines of `README.md` and 60 of `AGENTS.md` (also `SPEC.md` 120, `CHANGELOG.md` 30, `CLAUDE.md` 60). The `prime` listener of the session-start hook adds the same report to every session (on startup, resume, clear and after compaction) within 3 s, unless `primeOnStart` is `false` in `config.json` (or `CLUED_PRIME_ON_START`); `primeTemplate` (or `CLUED_PRIME_TEMPLATE`) names a context template to render in place of the built-in `prime`.

| Group | Probes |
|---|---|
| Filesystem | `file-exists`, `dir-exists`, `count-files`, `list-files`, `file-head`, `count-lines`, `find-files`, `count-files-with-content`, `pwd` |
| Git | `git` (read-only passthrough), `git-is-clean`, `git-commits-since-tag`, `git-origin`, `git-branch`, `git-default-branch` |
| GitHub | `gh` (read-only passthrough), `gh-pr-for-branch` |
| JSON/config | `json-field`, `json-count`, `json-count-where`, `json-count-with-key`, `mcp-configured` |
| Environment | `command-exists`, `detect-stack`, `detect-coverage`, `detect-frontend`, `detect-css-framework`, `detect-build-tool`, `detect-port` |
| clued | `host`, `account`, `project-path`, `daemon-status`, `session`, `prime` |
| Templates | `render`, `templates`, `refresh`, `data` |

The `clued-context` skill (`skills/clued-context/SKILL.md`) documents every probe, its arguments and its sentinels, and `/clued-prime` runs the report and summarises it. The clued MCP server exposes the same report as the `prime_context` tool, which takes an optional `cwd`, `no_store`, `no_docs`, `no_snapshot` and `max_tokens` (default 8000; the longest sections are cut first).

## Context templates

A context template turns what clued knows about a project into a short block of text for a prompt; the built-in ones, the user's and the repository's, their functions and limits are described in [context-templates.md](context-templates.md). `scripts/clued context render <template>` fills one and `context templates` lists them; the MCP tools `render_context` and `list_context_templates` do the same. In remote mode the `context-warm` listener of the event relay keeps the project's context cache warm after `SessionStart`, each prompt, a file-writing, file-editing or shell tool call, `FileChanged`, `Stop` and `CwdChanged`, within what is left of the relay's budget and at most 2 s; in local mode the daemon warms it itself.
