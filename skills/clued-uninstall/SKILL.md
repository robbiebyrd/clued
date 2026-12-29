---
name: clued-uninstall
description: Stop the clued daemon (local mode) or the server stack this machine hosts, remove the MongoDB launchd plist, clean up config, catch-up state and logs, and tell you how to uninstall the plugin itself
disable-model-invocation: true
---

You are helping the user uninstall or clean up the clued plugin.

## Locating the plugin

Commands below run `"${CLAUDE_PLUGIN_ROOT}/scripts/clued"` and the bash hooks next to it. In Claude Code `${CLAUDE_PLUGIN_ROOT}` is filled in for you. In other agents set `CLAUDE_PLUGIN_ROOT` to the absolute path of the clued checkout (the folder that holds `scripts/clued`), with symlinks resolved (for example `realpath`); never use a path inside the repository you are working in. Set it in each command you run, since every shell call starts fresh.

## Step 1 — Detect platform and current state

If these lines were not already replaced by their output (Claude Code does that when it loads the skill), run each command yourself and use its output.

!`uname -s 2>/dev/null || echo "Unknown"`

Run these checks to discover what exists on this machine:

!`test -f ~/.claude/plugins/data/clued/config.json && jq -r 'if (.serverUrl // "") != "" then "mode: clued server (\(.serverUrl))" else "mode: local MongoDB" end' ~/.claude/plugins/data/clued/config.json 2>/dev/null || echo "mode: unknown (no config.json)"`
!`test -f ~/Library/LaunchAgents/org.mongodb.mongod.plist && echo "plist: present" || echo "plist: absent"`
!`curl -sf --max-time 1 --unix-socket ~/.claude/plugins/data/clued/daemon.sock http://daemon/health 2>/dev/null && echo "daemon: running" || { curl -sf --max-time 1 http://127.0.0.1:8085/health >/dev/null 2>&1 && echo "daemon: something answers on port 8085 (an older daemon, or another process)" || echo "daemon: stopped"; }`
!`test -S ~/.claude/plugins/data/clued/daemon.sock && echo "daemon socket: present" || echo "daemon socket: absent"`
!`test -d ~/.claude/plugins/data/clued && echo "config dir: present" || echo "config dir: absent"`
!`test -d ~/.claude/plugins/data/clued/bin && echo "binary dir: present" || echo "binary dir: absent"`
!`test -d ~/.claude/plugins/data/clued/catchup && echo "catch-up state: present" || echo "catch-up state: absent"`
!`test -d ~/.claude/plugins/data/clued/codesync && echo "code sync state: present" || echo "code sync state: absent"`
!`test -f ~/.claude/plugins/data/clued/codex-hooks.json && echo "codex hooks: installed" || echo "codex hooks: absent"`
!`test -f ~/.claude/plugins/data/clued/agent-guide.json && echo "agent guide block: added" || echo "agent guide block: absent"`
!`test -f ~/.claude/plugins/data/clued/hook.log -o -f ~/.claude/plugins/data/clued/relay.log && echo "hook log: present" || echo "hook log: absent"`
!`test -d ~/mongodb && echo "mongodb tarball: present at ~/mongodb" || echo "mongodb tarball: absent"`
!`docker ps -a --filter name=transcripts-mongo --format '{{.Names}} {{.Status}}' 2>/dev/null | grep -q . && echo "docker mongodb: container present" || echo "docker mongodb: absent"`
!`if test -f ~/.clued-server/down.sh; then echo "server stack: present at ~/.clued-server (Apple Containers; $(container ls --quiet 2>/dev/null | grep -c '^clued-') containers running)"; elif test -f ~/.clued-server/docker-compose.yml; then echo "server stack: present at ~/.clued-server (Docker; $(docker compose -f ~/.clued-server/docker-compose.yml ps --status running -q 2>/dev/null | wc -l | tr -d ' ') containers running)"; else echo "server stack: absent"; fi`

`CLUED_SERVER_URL` in the environment also puts the plugin in server mode, whatever `config.json` says.

## Step 2 — Ask the user what to remove

Based on the detection results above, present only the items that are actually present.
Use AskUserQuestion to confirm scope before touching anything. Example options:

- **Services** (only if the daemon is running; in clued server mode nothing runs on this machine): stop the daemon (its socket `~/.claude/plugins/data/clued/daemon.sock` and port 8085); the MCP server is started by Claude Code and ends with the session
- **launchd plist** (macOS, only if plist is present): unload and remove `~/Library/LaunchAgents/org.mongodb.mongod.plist`
- **Codex hooks** (only if Step 1 said `codex hooks: installed`): remove clued's Codex hooks (the entries clued wrote to Codex's `hooks.json`, and their trust rows in `config.toml`). They run the launcher `bin/clued-hook` in the config folder and are removed by the record `codex-hooks.json` there, so recommend this whenever the config folder goes
- **Agent guide block** (only if Step 1 said `agent guide block: added`): take clued's block out of the `AGENTS.md` or `CLAUDE.md` files the setup added it to. List them with `"${CLAUDE_PLUGIN_ROOT}/scripts/clued" agent-guide remove --dry-run`, which writes nothing; `result.files` on stdout lists every file even when the command fails because of one (`"action": "failed"`, with its `error`). They are found by the record `agent-guide.json` in the config folder, so recommend this whenever that folder goes
- **Config** (only if present): remove `~/.claude/plugins/data/clued/` (includes `bin/`, which holds the downloaded release binary, and in server mode the token in `config.json`, the WAL of events the server has not received yet, the catch-up state and the hook log; a WAL kept elsewhere through `walPath` or `CLUED_WAL_PATH` stays, with the `.event` and `.lock` files beside it: name its path to the user, since they can hold session content) and remove any legacy `mcpServers.clued` entry from `~/.claude/settings.json`
- **Context cache** (when the user keeps the config, only if present): remove `~/.claude/plugins/data/clued/context/` (the collected context of each project: memory notes, recent commands, git state); the next render collects again. `context-templates/` holds the user's own templates and stays
- **Relay state** (when the user keeps the config, only if present): remove `~/.claude/plugins/data/clued/catchup/` (per-session transcript offsets and lock files, and in both modes the marks of sessions that a hook found in a folder of `excludePaths`: without them such a session can be stored again), `~/.claude/plugins/data/clued/codesync/` (per-worktree code sync state: paths and hashes, never content) and `~/.claude/plugins/data/clued/hook.log` (and the remote-mode log older clued versions wrote); the next hook resumes from the start of each transcript, which the server deduplicates
- **MongoDB binaries** (only if `~/mongodb/` is present): remove the tarball install at `~/mongodb/`
  - Note: MongoDB data at `~/data/db/` contains session transcripts — offer to keep or remove separately
- **MongoDB data** (only if `~/data/db/` exists): remove `~/data/db/` — warn that this deletes all captured session transcripts
- **Docker MongoDB** (only if the `transcripts-mongo` container is present): stop and remove the container; separately offer to remove its `transcripts_data` volume — warn that the volume holds all captured session transcripts
- **Server stack** (only if `~/.clued-server/docker-compose.yml` or `~/.clued-server/down.sh` is present): stop its containers (`nginx`, `clued-server`, `mongo`, `falkordb`; on Apple Containers `down.sh` also removes the launchd agent `com.robbiebyrd.clued-server`); separately offer to remove its volumes (`clued_mongo_data` and `clued_falkordb_data`, the code graphs) and the `~/.clued-server` directory (tokens, CA, certificates), which also takes the CA out of this machine's trust stores — warn that the MongoDB volume holds every session, plan and story the server received from every machine, and that other machines using this server lose it

In clued server mode the sessions, plans and stories on the server are not touched by anything here; revoking the token is the operator's `mind-palace server token revoke <name>`.

clued's status line and a `settings.json` hook mirror are not options: Step 4c takes them out on every uninstall, so say that it will.

Wait for the user's answers before doing anything destructive.

## Step 3 — Stop services (local MongoDB mode, if a daemon is running and the user confirmed)

Skip this step in clued server mode or when the daemon check in Step 1 said `stopped`: there is nothing to stop. The daemon is stopped by the pid it writes in `daemon.pid` next to its socket (the configured `socketPath` or `CLUED_SOCKET_PATH`, else `~/.claude/plugins/data/clued/daemon.sock`), and only after checking that the pid is a `mind-palace session daemon` of this user's; never stop processes by name. Without a pid file (a daemon from before it, answering on its port only), the process listening on the port is stopped after the same check, unless it holds a `daemon.lock` open: that is a daemon of another config, which its own pid file names, and it is left alone. When Step 1 saw only something answering on port 8085 and neither names a daemon, that is another process, which is left alone. This is what `hooks/uninstall` does.

Stop the daemon (it removes its socket and pid file as it stops), then remove a socket a daemon that died left behind (one that no longer answers), when the user keeps the config:
```bash
D=~/.claude/plugins/data/clued
C=$D/config.json
S="${CLUED_SOCKET_PATH:-$(jq -r '.socketPath // empty' "$C" 2>/dev/null)}"
S="${S:-$D/daemon.sock}"
[[ "$S" == "~/"* ]] && S="$HOME/${S#\~/}"
[[ "$S" == /* ]] || S="$D/daemon.sock"
PORT="${CLUED_PORT:-$(jq -r '.port // empty' "$C" 2>/dev/null)}"
PORT="${PORT:-8085}"
is_daemon() {
  [[ "$1" =~ ^[1-9][0-9]*$ ]] || return 1
  [[ "$(ps -o uid= -p "$1" 2>/dev/null | tr -d ' ')" == "$(id -u)" ]] || return 1
  local args; args="$(ps -ww -o args= -p "$1" 2>/dev/null)"
  [[ "$args" == */"mind-palace session daemon" || "$args" == "mind-palace session daemon" ]]
}
P=""
PF="${S%/*}/daemon.pid"
if [[ -f "$PF" && ! -L "$PF" && -O "$PF" ]]; then
  P=$(head -n 1 "$PF" 2>/dev/null)
elif command -v lsof >/dev/null; then
  P=$(lsof -nP -t -iTCP:"$PORT" -sTCP:LISTEN 2>/dev/null | head -n 1)
  if [[ -n "$P" ]] && lsof -a -p "$P" -Fn 2>/dev/null | grep -q '/daemon\.lock$'; then P=""; fi
fi
if is_daemon "$P"; then
  kill "$P" && echo "daemon stopped"
  for _ in $(seq 1 50); do is_daemon "$P" || break; sleep 0.1; done
fi
if [[ -S "$S" && ! -L "$S" && -O "$S" ]] \
  && ! curl -sf --max-time 1 --unix-socket "$S" http://daemon/health >/dev/null 2>&1; then
  rm -f "$S" && echo "daemon socket removed"
fi
```


## Step 4 — Remove launchd plist (macOS, if present and confirmed)

Skip this step when Step 1 said `plist: absent` (always the case for a setup that never installed a local MongoDB).

```bash
launchctl unload ~/Library/LaunchAgents/org.mongodb.mongod.plist 2>/dev/null || true
rm ~/Library/LaunchAgents/org.mongodb.mongod.plist
echo "launchd plist removed"
```

## Step 4b — Remove clued's Codex hooks (if the record is present)

Skip this step when Step 1 said `codex hooks: absent`. Do it before Step 5: removing `~/.claude/plugins/data/clued` takes away both the launcher the Codex hooks run and the record of what clued wrote.

If the user chose to remove the config folder but not the Codex hooks, warn them that Codex will be left with hooks pointing at a missing launcher and that the record needed to remove them will be gone, and ask again. If they still want the hooks left in place, do not run the command below; keep a copy of the record (the second block) before Step 5 and tell them where it is.

If they chose to remove the hooks, check them first:
```bash
"${CLAUDE_PLUGIN_ROOT}/scripts/clued" hook check --agent codex --record-file ~/.claude/plugins/data/clued/codex-hooks.json
```
An entry reported `modified` was edited by the user: the removal leaves it in Codex's `hooks.json` and still deletes the record, so tell the user to remove it by hand. Then remove them:
```bash
"${CLAUDE_PLUGIN_ROOT}/scripts/clued" hook uninstall --agent codex --record-file ~/.claude/plugins/data/clued/codex-hooks.json
```
It prints JSON. If `result.warning` is there (Codex's `config.toml` does not parse, so clued's trust rows were left in it), show the user the warning; the hooks and the record are removed all the same.

If the command fails (a non-zero exit or `"ok": false`), show the user the error. If the record is still there and they keep the config folder, it stays at `~/.claude/plugins/data/clued/codex-hooks.json`; tell them so. (A failure to write `config.toml` can come after the hooks and the record are already gone; then there is no record to keep, and the error names what is left.) When the config folder is about to be removed, keep a copy of the record first:
```bash
(umask 077; mkdir -p ~/.clued-uninstall && cp ~/.claude/plugins/data/clued/codex-hooks.json ~/.clued-uninstall/codex-hooks.json) && chmod 600 ~/.clued-uninstall/codex-hooks.json && echo "record kept at ~/.clued-uninstall/codex-hooks.json"
```
In both cases, when there is a record, tell the user where it is and that they must remove the entries that run `clued-hook hook run --agent codex` from Codex's `hooks.json` (in `$CODEX_HOME`, else `~/.codex`) by hand. If the copy fails too, say so and ask before Step 5 removes the only record.

## Step 4c — Restore the status line and remove a settings.json hook mirror

Always run this, even when the config folder is kept, and do it before Step 5: the status line clued replaced is recorded in `statusline.json` in that folder.

The setup may have set clued's status line (`statusLine: true`), and `register-hooks --settings` may have mirrored clued's hooks into `~/.claude/settings.json` (or `$CLAUDE_CONFIG_DIR/settings.json`). This puts the previous status line command back (or removes clued's when there was none) and removes clued's mirrored hooks; the user's own status line and hooks stay. It prints a line for each thing it changed, and nothing when there was nothing to change. It needs `jq`; without it, it says on stderr that it left the file as it was. If it says the status line was not restored, tell the user and ask before Step 5, which removes the record of the previous command.
```bash
bash "${CLAUDE_PLUGIN_ROOT}/hooks/settings-cleanup"
```

## Step 4d — Remove the agent guide block (if the record is present and confirmed)

Skip this step when Step 1 said `agent guide block: absent`. Do it before Step 5, which removes the record of the files. Never edit the files yourself:
```bash
"${CLAUDE_PLUGIN_ROOT}/scripts/clued" agent-guide remove
```
It removes the block and nothing else, and deletes a file only when the setup created it and nothing else is in it. `result.files` says what happened to each: `removed`, `deleted`, `missing` (the file is gone; if the user moved it or its disk is not mounted, that copy still has the block, so name the old path) or `absent` (someone took the block out already). In a repository the removal is a change for the user to commit.

If it fails, it still did the files it could: `result.files` on stdout lists them all, and those it could not do are `failed` with an `error`. Show those to the user, and tell them to delete the lines from `<!-- clued agent guide: start -->` to `<!-- clued agent guide: end -->` by hand. If the user wants the block left in place and the config folder goes, give them the list of files first, since nothing remembers it afterwards.

## Step 5 — Remove config and unregister MCP (if confirmed)

If Step 1 said `codex hooks: installed`, finish Step 4b before anything here; if it said `agent guide block: added`, finish Step 4d.

The stdio MCP server is declared by the plugin's `.mcp.json` and goes away with the plugin. Older setups may have left a `"clued"` key under `mcpServers` in `~/.claude/settings.json`; if present, remove it with the Edit tool. If `mcpServers` becomes empty, remove it entirely.

First take Claude Code's telemetry settings that point at the daemon out of `~/.claude/settings.json` (the HTTPS endpoint the clued-setup skill wrote, or an older `http://127.0.0.1:8085` one, and `NODE_EXTRA_CA_CERTS` / `OTEL_EXPORTER_OTLP_CERTIFICATE` when they name clued's CA; values the setup replaced are put back, an `otlp` exporter that is left without an endpoint once clued's endpoint is removed is turned off, and the user's other entries stay) and the CA out of the system's trust store (`session otlp-trust --remove`; macOS may ask for the password, and on Linux without passwordless `sudo` it prints the root commands to show the user), then the receiver's certificate and CA. Do this even when the config is kept, so no setting is left naming a CA file that is gone.
```bash
bash "${CLAUDE_PLUGIN_ROOT}/hooks/otlp-settings" --off
rm -rf ~/.claude/plugins/data/clued/otlp-tls
```
If `NODE_EXTRA_CA_CERTS` names another file to which the user appended the clued CA (clued 1.2.37's setup told them how), tell them they may remove that certificate from the file.

Then remove the config directory, which also holds `bin/` with the downloaded release binary, `catchup/`, and in server mode `hook.log`. A `mind-palace` installed with `go install` lives in `$(go env GOPATH)/bin` and is not touched:
```bash
rm -rf ~/.claude/plugins/data/clued
echo "config and binary dirs removed"
```

If the user keeps the config but asked for the relay state to go:
```bash
rm -rf ~/.claude/plugins/data/clued/catchup
rm -rf ~/.claude/plugins/data/clued/codesync
rm -f ~/.claude/plugins/data/clued/hook.log ~/.claude/plugins/data/clued/relay.log
echo "catch-up state and hook log removed"
```

The non-interactive `hooks/uninstall` overlaps with these steps but is not the same, and it asks nothing. It stops the daemon only in local mode and only when one answers (on its socket, or an older one on its port) and removes a socket a dead daemon left (a socket of the user's, never a symlink). It stops the server stack when `~/.clued-server/docker-compose.yml` or `down.sh` exists (unless `--keep-server`; `--purge-server` also removes its volume and directory, after `server trust --remove`, printing the commands that still need root and keeping the CA as `~/clued-server-ca.pem` for them). It removes the launchd plist when present, `~/mongodb` (unless `--keep-mongo-binary`) and the config directory (unless `--keep-config`). Even with `--keep-config` it removes `catchup/`, `codesync/`, the hook logs, the context cache `context/`, the peer guard's state, the kept plan reviews `plan-reviews/`, the memory run state, what older versions left (the claude-remember listener and its ingest state), the hook launcher, the telemetry settings (`otlp-settings --off`) and the OTLP certificate folder `otlp-tls/`, and clued's Codex hooks when the record `codex-hooks.json` is there (if that fails and the config directory is about to go, it keeps a copy of the record in `~/.clued-uninstall/`), and the agent guide block from the files the setup added it to (as in Step 4d; it names the files it could not clean or find). It also puts back the status line clued replaced and removes a `settings.json` hook mirror (`hooks/settings-cleanup`, as in Step 4c). It does not remove `~/data/db`, the `transcripts-mongo` container or its volume, or a legacy `mcpServers.clued` entry: for those, follow the steps here.

## Step 6 — Remove MongoDB binaries (if confirmed)

```bash
rm -rf ~/mongodb
echo "~/mongodb removed"
```

## Step 7 — Remove MongoDB data (if confirmed — warn first)

Before running this, re-confirm: "This will permanently delete all captured session transcripts in ~/data/db. Are you sure?"

```bash
rm -rf ~/data/db
echo "~/data/db removed"
```

## Step 7b — Remove the Docker MongoDB (if confirmed)

Stop and remove the container started by the setup wizard:

```bash
docker rm -f transcripts-mongo 2>/dev/null && echo "container removed"
```

Only if the user confirmed deleting the data too (re-confirm first: "This will permanently delete all captured session transcripts in the Docker volume. Are you sure?"):

```bash
docker volume rm $(docker volume ls -q --filter name=transcripts_data) 2>/dev/null && echo "volume removed"
```

## Step 7c — Stop the server stack (if present and confirmed)

Stop the containers `mind-palace server init` set up; the data volume and the directory stay:

```bash
docker compose -f ~/.clued-server/docker-compose.yml down && echo "server stack stopped"   # Docker
bash ~/.clued-server/down.sh && echo "server stack stopped"                                # Apple Containers
```

Only if the user confirmed deleting the server's data too (re-confirm first: "This will permanently delete every session, plan and story on this server, for every machine that uses it. Are you sure?"), first take its CA out of this machine's trust stores (it is harmless when it was never trusted), while `~/.clued-server/tls/ca.pem` still exists:

```bash
"${CLAUDE_PLUGIN_ROOT}/scripts/clued" server trust --remove
```

If its result lists `pending` commands (the Linux system store needs root, or the macOS keychain could not show its dialog), show them to the user and ask them to run them in their own terminal, or in this prompt prefixed with `!`, before you continue; once the directory is gone the commands cannot find the CA. Then:

```bash
docker compose -f ~/.clued-server/docker-compose.yml down --volumes && rm -rf ~/.clued-server && echo "server stack and its data removed"   # Docker
bash ~/.clued-server/down.sh --volumes && rm -rf ~/.clued-server && echo "server stack and its data removed"                                # Apple Containers
```

Plans and stories keep their Markdown files in each repository either way.

## Step 8 — Confirm to user

Summarise what was removed and what was kept (in clued server mode: that the data on the server is untouched and the token is still valid until the operator revokes it). Say what Step 4c changed in `settings.json`: the status line, the hook mirror, both or neither (or that `jq` was missing and both are still there). When Step 1 said `agent guide block: added`, name the files Step 4d took the block out of or deleted, and any that still have it (`failed`) or may (`missing`). When Step 1 said `codex hooks: installed`, say what state the Codex hooks are in: removed (with any warning, and any `modified` entry left behind), left in place because the user chose so, or not removed because the command failed. When hooks are left and the config folder is kept, they still work and `hook uninstall --agent codex` can remove them later. When the config folder is gone, name where the record copy is and say that the entries running `clued-hook hook run --agent codex` must be removed by hand.

## Step 9 — Tell the user to uninstall the Claude Code plugin

Nothing above removes the plugin itself: its hooks, the clued commands and skills and the `clued` and `mind-palace` MCP servers stay registered until the plugin is uninstalled, and you cannot uninstall it from here. End by telling the user, in so many words, that the cleanup is not complete until they do this themselves:

1. Uninstall the plugin: `/plugin uninstall clued@clued` in this prompt (or open `/plugin`, pick clued under **Installed** and choose **Uninstall**), or `claude plugin uninstall clued@clued` in a terminal. Uninstall it from the scope it was installed in; a project-scope install is listed in the repository's `.claude/settings.json` and goes for every collaborator once that change is committed.
2. Optionally remove the marketplace too: `/plugin marketplace remove clued`.
3. Run `/reload-plugins`, or start a new session.

Until the plugin is uninstalled its hooks keep firing in this session, and when the config is kept with `statusLine: true`, a new session puts clued's status line back. In local mode a hook that finds no daemon writes the event to `~/.claude/plugins/data/clued/events.wal`, or to a file of its own beside it (`events.wal.<anything>.event`), and the log has lock files there (`events.wal.lock`, `events.wal.replay.lock`), so the config directory removed in Step 5 can reappear; if it does after the plugin is gone, remove it again with `rm -rf ~/.claude/plugins/data/clued`.
