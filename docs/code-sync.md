# Code sync

In remote mode clued can also mirror the code Claude Code works on to the
server, which builds a [code graph](code-graph.md) from it. It is **off** until you turn it
on: `"codeSync": true` in `config.json` (or `CLUED_CODE_SYNC=true`), which
`/clued-setup` asks about. Turned on, **the source of every git repository
Claude Code works in on this machine is uploaded to the clued server**, and
kept up to date as files are added, edited and deleted:

- **What is uploaded.** For each repository (each worktree and branch apart),
  every file `git ls-files -co --exclude-standard` lists: tracked files and
  untracked ones that are not ignored, so `.gitignore` is respected. With
  each file go its path, size, mode, language, git blob id and whether it is
  committed and pushed; with each worktree its root path, host name, origin
  URL (credentials removed), branch, HEAD and upstream commits and the
  sessions that worked in it. Content is stored once per project by
  SHA-256, so branches and repeated syncs cost only what changed.
- **What is not.** A built-in deny list that cannot be switched off: `.env`,
  `.env.*`, `*.pem`, `*.key`, `*.p12`, `*.pfx`, `id_rsa*`, `id_ed25519*`,
  `*.kdbx`, `.npmrc`, `.pypirc`, `.netrc`, `credentials*.json` (in any
  directory, any case) and any name containing `secret` under a `config/`
  directory; these are not sent at all, not even their names. Files under
  `excludePaths` and `codeSyncExclude` are left out the same way. Binary
  files (a binary format's extension such as images, archives, fonts and
  executables, a NUL byte in the first 8 KiB, or not UTF-8), symbolic links
  (never followed) and files over `codeSyncMaxFileBytes` (1 MiB) go as path
  and size only. With `redactAtCapture` on, file content passes through the
  same redaction as transcripts (API keys, tokens, private keys, the login
  in an address, `redactPatterns`, `<private>…</private>` spans) before it is hashed and
  sent. A file that only names the opening tag is masked from there to its end
  ([Private spans](session-capture.md#private-spans)). Repositories without a git origin (and no `remote.project`) are not
  synced at all.
- **When.** On the hook events that change files: an edit (`Write`,
  `Edit`, `MultiEdit`, `NotebookEdit`), after each Bash command (moves,
  deletes, generators, commits, pushes), `Stop`, `SubagentStop`,
  `SessionStart`, `SessionEnd`, `FileChanged`, `CwdChanged` and the
  creation or removal of a worktree.
  Each run takes at most 3 s and 8 MiB of changed content inside the
  relay's 5 s; the rest waits in a queue for the next hook, and a run
  after the branch changed, or the first hook 6 hours after the last full
  reconcile, reconciles everything again. `scripts/clued session code-sync --full`
  imports a large repository in one go, `--dry-run` shows what would be
  sent, and `scripts/clued session code-sync status` shows the local state
  (`~/.claude/plugins/data/clued/codesync/`, paths and hashes only).
- **Opting out.** Leave `codeSync` unset or set it to `false` for the whole
  machine; put `codeSync: false` in a repository's
  `mind-palace.config.yaml` to keep that repository out whatever the
  machine says; `captureContent: false` turns it off too. A clued cloud
  can set `codeSync` for an account (`session config-pull`). A server
  without a code store (`server run --code-store off`) answers 404, as one
  that refuses the feature answers 403 or 413 (quota full), and the
  client stops trying for 24 hours.
- **On the server.** The code goes to the code store of the project
  (`--code-store`, MongoDB by default; see
  [`docs/server.md`](server.md#collected-code)) through a write-only
  API: none of the code transport's seven routes serves code back; only
  the [code graph](code-graph.md) (`server run --graph`) reads it, for
  the caller's own account. The routes and the state format are in
  [`PROTOCOL.md`](../PROTOCOL.md) sections 7.12 and 4.4.1.
- **From GitHub.** On Clued Cloud, the clued GitHub App (read-only) can
  keep a repository's pushed branches, its plans and stories from the
  default branch and a log of its pushes, pull requests and CI results up
  to date from GitHub, whether or not anyone runs Claude Code. On such a
  project the client uploads only what is not on GitHub yet (dirty and
  unpushed files). Nothing is written back to GitHub, and the data stays
  until it is wiped; the branch policy is set per repository with
  `github:` in `mind-palace.config.yaml`. See
  [`docs/github-app.md`](github-app.md).
