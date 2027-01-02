---
name: clued-setup
description: Configure the clued plugin — choose a local MongoDB, a clued server or Clued Cloud (clued.cloud; the only choices in a Claude Code cloud container, linked through the environment's settings), write config, register the hooks, and start the daemon (local mode only)
disable-model-invocation: true
---

You are helping the user configure the `clued` Claude Code plugin for the first time.

## Locating the plugin

Commands below run `"${CLAUDE_PLUGIN_ROOT}/scripts/clued"` and the bash hooks next to it. In Claude Code `${CLAUDE_PLUGIN_ROOT}` is filled in for you. In other agents set `CLAUDE_PLUGIN_ROOT` to the absolute path of the clued checkout (the folder that holds `scripts/clued`), with symlinks resolved (for example `realpath`); never use a path inside the repository you are working in. Set it in each command you run, since every shell call starts fresh.

## Step 1 — Detect platform

If these lines were not already replaced by their output (Claude Code does that when it loads the skill), run each command yourself and use its output.

!`uname -s 2>/dev/null || echo "Windows"`
!`uname -m`
!`[ "${CLAUDE_CODE_REMOTE:-}" = "true" ] && echo "cloud container: yes (Claude Code on the web)" || echo "cloud container: no"`
!`[ -n "${CLUED_SERVER_URL:-}" ] && echo "server from the environment: ${CLUED_SERVER_URL} (token $([ -n "${CLUED_SERVER_TOKEN:-}" ] && echo set || echo "not set"), environment key $([ -n "${CLUED_SERVER_KEY:-}" ] && echo set || echo "not set"))" || echo "server from the environment: none"`

- `Darwin` → macOS
- `Linux`  → Linux
- anything else / `Windows` → Windows
- `cloud container: yes` → a Claude Code cloud container (`CLAUDE_CODE_REMOTE=true`): follow "Cloud container" below instead of Step 2
- `server from the environment` names what `CLUED_SERVER_URL`, `CLUED_SERVER_TOKEN` and `CLUED_SERVER_KEY` already provide (neither secret is ever printed)

## Cloud container (Claude Code on the web) — Clued Cloud or a clued server only

When Step 1 reports `cloud container: yes`, this section replaces Step 2: do not ask Step 2's question, and skip Steps 3 and 4. The container is reclaimed when the session ends, so anything clued would keep on it (a MongoDB, a container stack, `config.json` and its token) is lost, and a device login has to be approved again in every new container. Local MongoDB and a clued server in containers on this machine are therefore not offered. clued works here only against a server reached over HTTPS, and it stays linked from one container to the next when the server's URL and token come from the **environment's settings**, which every new container starts with.

**Already linked by the environment.** When Step 1 reports `server from the environment: <URL>` with the token or the environment key `set`, ask nothing: do Step 5, then the "clued server" check (`session whoami`, `check-setup`, `register-hooks`). Write no config file, and tell the user it is sticky: every new container in this environment is linked the same way. When the URL is set but neither secret is (or a secret without the URL), name the missing variable and continue below with the same choice.

**Otherwise ask:**

> "This is a Claude Code cloud container: it is reclaimed after the session, so clued keeps nothing on it. Where should it send your sessions, plans and stories?
>
> 1. **Clued Cloud** (recommended) — the hosted service at https://clued.cloud, with an account of your own (another clued cloud works the same with its URL); its free plan keeps 30 days of sessions and links 3 clients and 1 environment key, Pro (14-day free trial) lifts those limits and adds hosted AI — plans and prices on https://clued.cloud/pricing
> 2. **A clued server someone runs** — a `mind-palace server run` reachable over HTTPS, with a token from its operator"

Wait for the answer. For Clued Cloud, pick the region first ("Clued Cloud region" in Step 6: it is asked only when more than one region answers) and use its URL wherever `https://clued.cloud` appears below. Then:

1. **Check that the container can reach the server**, the Clued Cloud region's URL or the URL the user gave (`https://` only):

   ```bash
   curl -sS --max-time 8 -o /dev/null -w '%{http_code}\n' <URL>/health
   ```

   `200` is fine. Anything else (a `403` from the egress proxy, a timeout, a TLS error) usually means the environment's network policy does not allow the host: tell the user to open the cloud environment menu in the session's title bar, choose **Edit**, and either pick a broader **Network access** level or add the host under **Allowed domains** (leave the package managers allowed), as https://code.claude.com/docs/en/cloud-environments#network-access describes; it applies to new sessions. A server whose certificate comes from a private CA is not trusted here unless its CA file is part of the repository (then `CLUED_SERVER_CA_FILE` is its path in the checkout); a certificate from a public CA (Let's Encrypt) needs nothing.

2. **Get an environment key** (recommended). It is not a token: it authenticates nothing but the server's token exchange, where each container trades it at its first request for a token of its own that expires within a day (24 hours by default) and is renewed in place. The containers appear one by one in the server's list of tokens, and revoking the key cuts all of them off.
   - **Clued Cloud:** the user signs in at the region's URL, https://clued.cloud or https://eu.clued.cloud (or the cloud's URL), opens **Linked clients** (`/links`), creates an **environment key** named for this environment (for example `claude-code-cloud`) and copies it: it is shown once.
   - **A clued server:** the operator mints one: `mind-palace server token create --environment --name claude-code-cloud --project '*'` (or with the `--project` slugs this environment's repositories need; `--ttl 8h` shortens the containers' tokens).

   A server that offers no token exchange (an older release) needs a plain token instead: one created on the Linked clients page, or with `server token create` without `--environment`, as `CLUED_SERVER_TOKEN` below. It covers every container and lasts until it is revoked.

3. **Put the URL and the key in the environment's settings.** Tell the user to open the cloud environment menu in the session's title bar, choose **Edit**, and add the environment variables:

   ```
   CLUED_SERVER_URL=https://clued.cloud
   CLUED_SERVER_KEY=<the environment key>
   ```

   (`CLUED_SERVER_URL=https://eu.clued.cloud` for the EU region, or the server's URL.)

   Ask the code sync question of Step 6 ("Code sync") here too, with the same plain statement that the source of every repository Claude works in will be uploaded; on yes, add `CLUED_CODE_SYNC=true` to the same variables.

   (`CLUED_SERVER_TOKEN=<the token>` instead of the key for a server without the exchange, and `CLUED_SERVER_CA_FILE=<path in the checkout>` for a private CA). **Never ask for the key or a token in the chat** and never write either into a file or a command line here: they belong only in the environment's settings, which every new session of this environment reads at its start. The hooks, the relay and both MCP servers take these variables over `config.json`, so no config file is needed; the exchanged token is cached in `~/.claude/plugins/data/clued/server-token.json` (mode 0600), which goes with the container.

4. **Start a new session** in this environment: the variables are read when a session starts, so this one does not see them yet. In the new session `check-setup` probes the server with `session whoami` and reports nothing when the link works; running the clued-setup skill there again only verifies it ("Already linked by the environment" above).

   If the user wants this container captured too, before the new session: for Clued Cloud, link it with the device flow of Step 6 ("clued cloud", `session login --server <the region's URL>`), which lasts only as long as this container (the extra linked client it creates can be revoked on the Linked clients page); for a clued server there is nothing to do here, since the key must not be typed into this session.

Then confirm (Step 9): where the data goes, that the link comes from the environment's settings and survives new containers, and that revoking the environment key on the cloud's Linked clients page (or `mind-palace server token revoke <name>` on the server) unlinks them all, the tokens its containers hold included. `session logout` in a container revokes only that container's token (with a plain `CLUED_SERVER_TOKEN` it would revoke the one every future container uses).

## Step 2 — Ask where clued stores its data

First question. Present the user with three options. **Local MongoDB is the default.**

> "Where should clued keep your sessions, plans and stories?
>
> 1. **Local MongoDB** (recommended for one machine) — a MongoDB this machine can reach and a capture daemon that runs on this machine
> 2. **clued server in containers on this machine** — the clued server, its MongoDB and an nginx HTTPS front-end run as containers here, with Docker or, on a Mac (macOS 26 or later) that has no Docker, with Apple Containers; other machines and cloud containers can connect to it with a token. Plans and stories stay as Markdown in each repository and are copied to the server
> 3. **clued server someone else runs** — a `mind-palace server run` operated for you over HTTPS; nothing runs on this machine between hooks, and no MongoDB is installed here. You need its URL and a bearer token: one minted with `mind-palace server token create`, or one the server mints when `scripts/clued session login --server <url>` is approved from a machine already linked to it with `scripts/clued server device approve <code>` (see `docs/server.md` in the plugin repository)
> 4. **clued cloud** — a hosted, multi-tenant clued (the `clued-cloud` server) with an account of your own: you log in once in a browser and this machine is linked to the account; no token to copy, and the account's client settings are applied here at every session start. The public service is https://clued.cloud (free plan with limits, Pro with a 14-day trial; https://clued.cloud/pricing); a clued cloud of your own works the same with its URL, and self-hosting stays free"

Wait for their answer before continuing.

- **clued server someone else runs**: skip Steps 3 and 4 entirely; continue with Step 5. Nothing in Step 3 is installed, started or touched.
- **clued cloud**: skip Steps 3 and 4 entirely; continue with Step 5, then the "clued cloud" part of Step 6, which links the machine with a browser log-in instead of a token.
- **clued server in containers on this machine**: skip Step 4; do Step 5 first (the binary generates the stack), then the "clued server in containers" part of Step 3, then Step 6.
- **Local MongoDB**: ask the second question below, then continue with Step 3.

The server options and the cloud are "server mode" below: the config file names a server, the hooks relay to it, and the daemon is never started.

### Local MongoDB — ask how to run it

Present three options. **Local binary is the default.**

> "How would you like to run MongoDB for clued?
>
> 1. **Local binary** (recommended) — install MongoDB directly on this machine; no Docker required
> 2. **Docker** — run MongoDB in a container via docker-compose
> 3. **Remote** — connect to an existing instance (Atlas, VPS, self-hosted, etc.)"

Wait for their answer before continuing.

## Step 3 — Install and start MongoDB (local MongoDB), or the server stack (clued server in containers)

### clued server in containers on this machine — generate and start the stack

Do this after Step 5 (it needs the binary).

**1. Check for conflicts and find the runtime first.** One machine can host this stack next to other
clued pieces, but not on the same port, and an earlier stack must be recognised
rather than overwritten:

```bash
command -v docker && docker info 2>&1 | head -1 && docker compose version                 # Docker
sw_vers -productVersion 2>/dev/null; command -v container && container system status    # Apple Containers (macOS 26 or later)
test -f ~/.clued-server/stack.json -o -f ~/.clued-server/docker-compose.yml && echo "stack: already generated at ~/.clued-server" || echo "stack: none yet"
docker ps --format '{{.Names}}\t{{.Ports}}' 2>/dev/null | grep -E 'clued|8443|8080' || container ls 2>/dev/null | grep clued || echo "no clued containers running"
for port in 8443 8080 8085 8087; do (echo >/dev/tcp/127.0.0.1/$port) 2>/dev/null && echo "port $port: in use" || echo "port $port: free"; done
```

- Docker is the runtime whenever it is installed; Apple Containers is used only when Docker is not installed and the Mac has the `container` CLI. `server init --runtime auto` (the default) applies the same rule, and `--runtime compose|apple` forces one.
- Docker not running: ask the user to start Docker Desktop (or the daemon) and confirm before continuing. Neither installed: ask the user to install Docker Desktop, or on macOS 26 Apple Containers (`brew install --cask container`, then `container system start`), and confirm before continuing.
- A stack already generated: this machine was set up before. Rerunning `server init` keeps its CA, certificate and tokens (below), so it is safe; do not delete `~/.clued-server`.
- **Port 8443 in use** by something that is not this stack's `clued-nginx` container: pick another port and pass `--port <n>` to `server init` (for example 9443); every URL below then uses it.
- **Port 8080** belongs to a local **clued cloud** (`clued-cloud serve` or the clued-cloud repository's `docker compose up`). It does not conflict: the stack uses 8443 and its own Compose project (`clued`), containers (`clued-nginx`, `clued-server`, `clued-mongo`) and volumes (`clued_clued_mongo_data` and `clued_clued_falkordb_data`; `clued_mongo_data` and `clued_falkordb_data` on Apple Containers), while the cloud uses port 8080, the `clued-cloud` project and its own MongoDB volume. Neither publishes its MongoDB. The one thing they share is this machine's `config.json`, which names **one** server: see "One machine, two servers" in Step 6 before switching it.
- **Ports 8085 and 8087** are the local capture daemon's (local MongoDB mode): its TCP port (capture itself goes over its Unix socket) and its HTTPS receiver for Claude Code's telemetry. The stack never uses them; leave them alone.

**2. Generate the stack directory**, `~/.clued-server`:

```bash
"${CLAUDE_PLUGIN_ROOT}/scripts/clued" server init --name "$(hostname -s 2>/dev/null || hostname)"
```

It writes the runtime's files (Docker: `docker-compose.yml` with the services `nginx`, `clued-server` and `mongo`, every value literal; Apple Containers: `up.sh`, `down.sh` and `launchd/com.robbiebyrd.clued-server.plist`, an agent `up.sh` installs so the stack starts at login), `stack.json` (which runtime runs the stack), `nginx/clued.conf`, `mind-palace.config.yaml`, a private CA with a certificate for `localhost`, `127.0.0.1`, `::1` and this host's name under `tls/`, and mints the first token into `tokens.json`. The CA is name-constrained to those names: trusted on this machine (step 4), it vouches for this server and nothing else. The JSON result carries what the next steps need:

- `runtime` (`compose` or `apple`), `server_url` (`https://localhost:8443`), `ca_file` (`~/.clued-server/tls/ca.pem`), `ca_fingerprint`, `token.token` (printed once; never echo it, never put it on a command line), `up`, `down`, `logs` and `health`.
- If `token` is absent and `notes` says the name already exists, this machine was set up before: reuse the token already in `config.json`, or mint another with `"${CLAUDE_PLUGIN_ROOT}/scripts/clued" server token create --tokens ~/.clued-server/tokens.json --name <another name> --project '*'` and use its `token`.
- A rerun keeps `tls/` and `tokens.json`. `--force` reissues the server certificate under the **same** CA (kept while it covers every host), so a machine that already trusts the CA keeps trusting the server; only `--new-ca`, or a `--host` the CA does not cover, makes a new CA, and the result's `notes` then say "the CA changed": do step 4 again on this machine and give other clients the new `ca.pem`.

Options to offer only when the user asks: `--runtime compose|apple` to force a runtime; `--port <n>` for another public port; `--host <name>` (repeatable) for every other name or address other machines will use in the URL (the certificate must cover it; rerun with `--force` to add one later); `--proxy none` to leave nginx out and publish the server as plain HTTP on `127.0.0.1:8443` for a terminator the user runs (Caddy, Traefik, their own nginx; the local client then uses `http://127.0.0.1:8443` and other machines go through their terminator); `--no-tls` to use certificates they supply as `~/.clued-server/tls/cert.pem` and `key.pem` (mkcert, a real CA; then no `serverCaFile` is written and step 4 is skipped).

**3. Start it** with the result's `up` command and wait for the health check (the first start pulls the images; on Apple Containers `up.sh` also starts `container system` when needed and installs the launchd agent):

```bash
docker compose -f ~/.clued-server/docker-compose.yml up -d    # runtime compose
bash ~/.clued-server/up.sh                                    # runtime apple
for i in $(seq 1 60); do curl -sf --cacert ~/.clued-server/tls/ca.pem https://localhost:8443/health && break; sleep 2; done
```

(`--proxy none`: `curl -sf http://127.0.0.1:8443/health`; `--no-tls`: without `--cacert`.) If it never answers, show the result's `logs` command (`docker compose -f ~/.clued-server/docker-compose.yml logs clued-server nginx`, or `container logs clued-server`) to the user; the usual causes are a port already in use (rerun `server init --port <other>`, then `up` again: `bash ~/.clued-server/up.sh --recreate` on Apple Containers) and the image tag not yet published (the generated files pin the plugin's release; rerun `server init --image ghcr.io/robbiebyrd/clued-server:latest` and `up` again to work around it).

**4. Trust the CA on this machine.** The plugin's own client trusts the server through `serverCaFile` (Step 6) and needs nothing more; this step is for browsers, `curl` without `--cacert`, other MCP clients and tools. Ask once:

> "Should this machine trust the clued server's certificate, so browsers, curl and other tools accept https://localhost:8443? (The CA only vouches for this server's names.) (yes/no)"

On yes:

```bash
"${CLAUDE_PLUGIN_ROOT}/scripts/clued" server trust
```

It installs `~/.clued-server/tls/ca.pem` where this platform keeps trusted roots: the macOS login keychain (macOS may show a password dialog: tell the user to approve it), the Linux system store (`update-ca-certificates`, `update-ca-trust` or `trust`) plus the NSS databases Chrome and Firefox use on Linux, or the Windows user Root store (Windows asks to confirm). Read the result:

- `pending` empty and `verified: true`: done; `curl https://localhost:8443/health` now works without `--cacert`.
- `pending` lists commands (the Linux system store needs root, or the keychain could not show its dialog): show them to the user and ask them to run them in their own terminal, or in this prompt prefixed with `!` so the password prompt reaches them, then run `"${CLAUDE_PLUGIN_ROOT}/scripts/clued" server trust` again to check (it reports `verified`).
- `notes` names what it could not reach (certutil missing for Chrome and Firefox on Linux: `libnss3-tools` on Debian and Ubuntu, `nss-tools` on Fedora). Firefox on macOS and Windows reads the system roots.
- A browser that was open before keeps its old view until it restarts.

`server trust --dry-run` lists the commands without running them; `server trust --remove` takes the CA out of the same stores (the clued-uninstall skill does it).

Then continue with Step 6, "clued server", using `server_url`, the token and `ca_file`.

### clued server from a source checkout (developers)

For someone working on the server itself: the same HTTPS endpoint, served by the binary built from their checkout instead of the published image, with no Docker. Do this only when the user asks for it, or when `devRepoPath` is set in the config (the shim then builds and runs the checkout).

1. Do the conflict check of step 1 above. Port 8443 must be free: stop the container stack first if it runs (`docker compose -f ~/.clued-server/docker-compose.yml stop`, or `bash ~/.clued-server/down.sh` on Apple Containers), or use another port everywhere below.
2. Generate the certificates and the token the same way, without starting anything: `"${CLAUDE_PLUGIN_ROOT}/scripts/clued" server init --name "$(hostname -s 2>/dev/null || hostname)"` (the compose file or scripts it writes are simply not used).
3. Trust the CA as in step 4 above (optional).
4. Run the server from the checkout in its own terminal (it serves until Ctrl-C), with sessions, plans and stories in memory:

   ```bash
   cd <checkout>/mind-palace
   go run ./cmd/mind-palace server run --addr 127.0.0.1:8443 \
     --tls-cert ~/.clued-server/tls/cert.pem --tls-key ~/.clued-server/tls/key.pem \
     --tokens ~/.clued-server/tokens.json --store memory
   ```

   To keep data, drop `--store memory` and give it a MongoDB: sessions go where `CLUED_MONGO_URL` and `CLUED_DB_NAME` say, plans and stories to the storage of the config passed with `--config`. Copy `~/.clued-server/mind-palace.config.yaml` to `~/.clued-server/dev.config.yaml`, change its `uri` to `mongodb://127.0.0.1:27017` and its `database` to `clued_server_dev_docs`, and run `CLUED_MONGO_URL=mongodb://127.0.0.1:27017 CLUED_DB_NAME=clued_server_dev go run ./cmd/mind-palace --config ~/.clued-server/dev.config.yaml server run …` with the same TLS and token flags. Keep these databases apart from the `claude_sessions` a local-mode daemon writes and the `clued_cloud` a local clued cloud writes. The server ignores the `serverUrl` and `serverToken` of the config file it reads, so it never relays to itself.
5. Check it: `curl -sf --cacert ~/.clued-server/tls/ca.pem https://localhost:8443/health`.

Then continue with Step 6, "clued server", exactly as for the container stack.

---

### Option A: Local binary

#### macOS

**Try Homebrew first.** Homebrew has a hard dependency on the current Xcode version and
will refuse to install even pre-built bottles if Xcode is outdated. Attempt the install
and check for errors before proceeding:

```bash
brew tap mongodb/brew 2>&1
brew install mongodb/brew/mongodb-community 2>&1 | grep -E "Error:|successfully installed|already installed"
```

**If Homebrew succeeds:** `brew services start mongodb/brew/mongodb-community`
Homebrew's `brew services` registers a launchd agent automatically — mongod restarts at login without any additional steps.

**If Homebrew fails** (common error: "Your Xcode (X.Y) is too outdated"), fall back to the
**direct binary tarball** — a pre-compiled binary that requires no compiler or Xcode:

```bash
ARCH=$(uname -m)   # arm64 or x86_64
curl -fsSL "https://fastdl.mongodb.org/osx/mongodb-macos-${ARCH}-8.0.10.tgz" -o /tmp/mongodb.tgz
mkdir -p ~/mongodb && tar -xzf /tmp/mongodb.tgz -C ~/mongodb --strip-components=1
mkdir -p ~/data/db
~/mongodb/bin/mongod --dbpath ~/data/db --port 27017 --fork --logpath ~/data/mongod.log
```

**Create a launchd plist** for auto-start at login. Use absolute paths — launchd does not expand `~`:

```bash
HOME_DIR="$HOME"
cat > ~/Library/LaunchAgents/org.mongodb.mongod.plist << EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>org.mongodb.mongod</string>
  <key>ProgramArguments</key>
  <array>
    <string>${HOME_DIR}/mongodb/bin/mongod</string>
    <string>--dbpath</string><string>${HOME_DIR}/data/db</string>
    <string>--port</string><string>27017</string>
  </array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>StandardOutPath</key><string>${HOME_DIR}/data/mongod.log</string>
  <key>StandardErrorPath</key><string>${HOME_DIR}/data/mongod.log</string>
</dict>
</plist>
EOF
launchctl load ~/Library/LaunchAgents/org.mongodb.mongod.plist
```

**Verify** — `mongosh` is not in the server tarball, use netcat instead:

```bash
nc -z 127.0.0.1 27017 && echo "port 27017 open"
```

If the port is closed: `tail -20 ~/data/mongod.log`

---

#### Linux

```bash
grep ^ID= /etc/os-release 2>/dev/null
```

- `ubuntu`/`debian`: add the official MongoDB apt repo and `sudo apt-get install -y mongodb-org`
- `rhel`/`centos`/`fedora`/`amzn`: `sudo yum install -y mongodb-org`
- Other: download the Linux tarball:
  ```bash
  ARCH=$(uname -m)
  curl -fsSL "https://fastdl.mongodb.org/linux/mongodb-linux-${ARCH}-ubuntu2204-8.0.10.tgz" -o /tmp/mongodb.tgz
  mkdir -p ~/mongodb && tar -xzf /tmp/mongodb.tgz -C ~/mongodb --strip-components=1
  mkdir -p ~/data/db
  ~/mongodb/bin/mongod --dbpath ~/data/db --port 27017 --fork --logpath ~/data/mongod.log
  ```

After package install: `sudo systemctl start mongod && sudo systemctl enable mongod`

---

#### Windows

Try in order: `winget install MongoDB.Server` → `choco install mongodb` → MSI from
`https://www.mongodb.com/try/download/community` (select "Run as a Network Service").

After install: `net start MongoDB`

---

**Local binary default port: `27017`**

---

### Option B: Docker

```bash
docker info 2>&1 | head -1
```

If Docker is not running, ask the user to start Docker Desktop first.

```bash
docker compose -f "${CLAUDE_PLUGIN_ROOT}/docker-compose.transcripts.yml" up -d
```

**Docker default port: `27018`**

The compose file publishes that port on every interface with no authentication. If this machine is reachable from an untrusted network, tell the user to change the mapping in `docker-compose.transcripts.yml` to `127.0.0.1:27018:27017` (or enable authentication) before continuing.

---

### Option C: Remote

Ask the user for their full connection string (e.g. `mongodb+srv://...` for Atlas,
`mongodb://user:pass@host:27017/` for self-hosted). Skip straight to Step 4.

---

## Step 4 — Gather clued config (local MongoDB only)

| Setting | Binary default | Docker default | Remote |
|---------|---------------|----------------|--------|
| MongoDB URL | `mongodb://localhost:27017` | `mongodb://localhost:27018` | *(user-provided)* |
| Database name | `claude_sessions` | `claude_sessions` | `claude_sessions` |

## Step 5 — Check the mind-palace binary

clued runs a single Go binary, `mind-palace`, for the daemon, backfill and MCP servers (in server mode: for the hooks, backfill and MCP servers). Every release publishes it pre-built for macOS (Intel and Apple Silicon), Linux (amd64, arm64 and 32-bit arm) and Windows (amd64 and arm64), so no Go toolchain is needed. The `scripts/clued` shim downloads the asset for this machine from the release the plugin pins (the `version` in `.claude-plugin/plugin.json`) on first use into `~/.claude/plugins/data/clued/bin/releases/v<version>/` and checks it against the release's `SHA256SUMS`; it needs `curl` or `wget` and `sha256sum` or `shasum`.

Confirm the shim can find a binary (`${CLAUDE_PLUGIN_ROOT}` is the plugin root; see Step 8 if it is not set):

```bash
"${CLAUDE_PLUGIN_ROOT}/scripts/clued" --locate
```

It prints the path of the binary that will run and exits 0 (the first run downloads, so give it a moment). Nothing more to do when it succeeds.

Only when it exits 1 (no network access to github.com, an unsupported platform, or `curl`/`wget`/`sha256sum`/`shasum` missing; its stderr says which) install the binary another way. If `go` is present (`command -v go`):

```bash
go install github.com/robbiebyrd/clued/mind-palace/cmd/mind-palace@latest
```

Make sure `$(go env GOPATH)/bin` is on the PATH that Claude Code inherits.

Otherwise copy the release asset for this machine (from another machine, or a browser) into the plugin data directory. The release is `v<version>` for the `version` in `${CLAUDE_PLUGIN_ROOT}/.claude-plugin/plugin.json`; `uname -s` gives `darwin` or `linux` once lowercased; `x86_64` maps to `amd64`, `aarch64` to `arm64`, `armv7l` to `arm`:

```bash
VERSION=$(jq -r .version "${CLAUDE_PLUGIN_ROOT}/.claude-plugin/plugin.json")
OS=$(uname -s | tr '[:upper:]' '[:lower:]')
case "$(uname -m)" in x86_64) ARCH=amd64 ;; aarch64|arm64) ARCH=arm64 ;; armv7l) ARCH=arm ;; esac
mkdir -p ~/.claude/plugins/data/clued/bin
curl -fsSL "https://github.com/robbiebyrd/clued/releases/download/v${VERSION}/mind-palace_${OS}_${ARCH}" \
  -o ~/.claude/plugins/data/clued/bin/mind-palace
chmod +x ~/.claude/plugins/data/clued/bin/mind-palace
```

`scripts/clued` resolves the binary in this order: a dev build when `devRepoPath` is set, the pinned release, `mind-palace` on PATH, then `~/.claude/plugins/data/clued/bin/mind-palace`.

## Step 6 — Write config file

### Local MongoDB

The block writes the whole file anew. It keeps the settings of an earlier setup that this skill does not ask about here (`codexCapture`, `excludePaths`, `redactPatterns`, `socketPath` and the others in its list), so run it as one command:

```bash
mkdir -p ~/.claude/plugins/data/clued
CFG=~/.claude/plugins/data/clued/config.json
OLD=$(jq -c 'with_entries(select(.key | IN("codexCapture", "codexSessionsDir", "excludePaths", "captureLinks", "ticketProjects", "modelPrices", "otelEndpoint", "otelHeaders",
  "planReview", "redactPatterns", "retentionDays", "socketPath", "statusLine", "walPath")))' "$CFG" 2>/dev/null)
cat > "$CFG" << 'EOF'
{
  "mongoUrl": "<chosen URL>",
  "dbName": "<chosen DB name>",
  "port": 8085,
  "projectsDir": "~/.claude/projects",
  "disabledEnrichers": [],
  "enabledEnrichers": [],
  "redactAtCapture": true
}
EOF
[ -z "$OLD" ] || { TMP=$(mktemp) && printf '%s' "$OLD" | jq -s '.[0] + .[1]' "$CFG" - > "$TMP" && mv "$TMP" "$CFG"; }
chmod 600 "$CFG"
```

### clued server

For the container stack of Step 3 nothing is asked: the URL is the `server_url` `server init` printed (`https://localhost:8443`), the token is `token.token`, and the CA file is `ca_file` (omit it with `--no-tls` or `--proxy none`). Otherwise ask the user for, in this order:

1. **The server URL**, e.g. `https://clued.example.com` (no trailing path). It must be `https://`: the binary refuses a plain `http://` URL unless the host is `localhost`, `127.0.0.1` or `::1`. If the user gives `http://` for another host, stop and explain that the token and the transcripts would cross the network in clear; only on a private network they trust may they add `"serverInsecure": true` to the file by hand.
2. **The token** the server operator minted (`mind-palace server token create --name <name> --project <slug>`; it is printed once). Never echo it back, never put it on a command line, never log it.
3. **A CA file** (optional): only when the server uses a certificate from a private CA, the path of its PEM bundle; it is trusted in addition to the system roots. Skip the key otherwise.

**Before writing, look at the config this machine already has.** The heredoc replaces the whole file:

```bash
test -f ~/.claude/plugins/data/clued/config.json && jq '{serverUrl, linked: (.serverToken != null), redactAtCapture, statusLine}' ~/.claude/plugins/data/clued/config.json || echo "no config yet"
```

If it already names a `serverUrl` other than the one about to be written (a clued cloud such as `http://localhost:8080`, another server), say so and ask before replacing it: the plugin talks to **one** server at a time, and replacing the file drops that link (its token stays valid on that server until revoked). On yes, keep a copy first so the user can switch back, then write the file:

```bash
cp -p ~/.claude/plugins/data/clued/config.json ~/.claude/plugins/data/clued/config.json.bak-$(date +%Y%m%d%H%M%S)
```

The block below keeps these keys of the old file: `codexCapture`, `codexSessionsDir`, `excludePaths`, `captureLinks`, `ticketProjects`, `modelPrices`, `otelEndpoint`, `otelHeaders`, `planReview` (it can hold API keys: never print it), `redactPatterns`, `retentionDays`, `socketPath`, `statusLine` and `walPath`. Run it as one command. If the old file set any other key that the heredoc does not, add it back to the new file.

**One machine, two servers.** A developer can run the clued server stack (8443) and a clued cloud (8080) side by side; they do not share ports, Compose projects, containers or MongoDB volumes. Only the client config is shared. To point one shell, or one test, at the other server without touching the file, set `CLUED_SERVER_URL` and `CLUED_SERVER_TOKEN` (and `CLUED_SERVER_CA_FILE`) in that shell; they override the file. To switch the plugin for good, restore the backup or rerun this step.

Write the file with the heredoc below so the token never appears in a command line, and keep it private: it is the only credential on this machine. `mongoUrl` stays at its default and is ignored while `serverUrl` is set (`dbName` and `port` likewise; they are kept so the file can go back to local mode by removing the two server keys).

```bash
mkdir -p ~/.claude/plugins/data/clued
umask 077
CFG=~/.claude/plugins/data/clued/config.json
OLD=$(jq -c 'with_entries(select(.key | IN("codexCapture", "codexSessionsDir", "excludePaths", "captureLinks", "ticketProjects", "modelPrices", "otelEndpoint", "otelHeaders",
  "planReview", "redactPatterns", "retentionDays", "socketPath", "statusLine", "walPath")))' "$CFG" 2>/dev/null)
cat > "$CFG" << 'EOF'
{
  "mongoUrl": "mongodb://localhost:27018",
  "dbName": "claude_sessions",
  "port": 8085,
  "projectsDir": "~/.claude/projects",
  "disabledEnrichers": [],
  "enabledEnrichers": [],
  "redactAtCapture": true,
  "serverUrl": "<server URL>",
  "serverToken": "<token>"
}
EOF
[ -z "$OLD" ] || { TMP=$(mktemp) && printf '%s' "$OLD" | jq -s '.[0] + .[1]' "$CFG" - > "$TMP" && mv "$TMP" "$CFG"; }
chmod 600 "$CFG"
```

When a CA file was given, add `"serverCaFile": "<path>"` next to `serverToken` (a leading `~/` is expanded).

### clued cloud

Use the public service, `https://clued.cloud` or the region the user picks below, unless the user names another clued cloud (then its URL, `https://` only, as above, and no region question).

**Clued Cloud region.** Clued Cloud runs one separate deployment per region, each with its own accounts and data, which stay in that region (an account lives where it signed up; moving means exporting and signing up in the other region):

| Region | URL |
|---|---|
| US (default) | `https://clued.cloud` |
| EU | `https://eu.clued.cloud` (deployed when a customer asks for EU residency) |

A region is offered only when its deployment answers. Probe each URL other than the default:

```bash
curl -sS --max-time 5 https://eu.clued.cloud/health
```

It is listed when the answer is JSON whose `region` is that region (`"eu"`); anything else (a DNS error, a timeout, another answer) means the region is not deployed, and is not worth mentioning (in a cloud container the egress proxy may block the probe too; a user who names the EU region still gets it). With only the US region listed, ask nothing and use `https://clued.cloud`. With more than one, ask:

> "Which Clued Cloud region should hold your data? Your account and everything clued captures stay in that region.
>
> 1. **US** — https://clued.cloud
> 2. **EU** — https://eu.clued.cloud"

and use the chosen region's URL as the server from here on: as `--server` below, which writes it as `serverUrl`, or as `CLUED_SERVER_URL` in a cloud container's environment settings. An existing account belongs to the region it signed up in, so a user who already has one picks that region. Device linking works the same against every region.

Then link the machine with the device flow; the command writes `serverUrl` and `serverToken` into the config file itself (mode 0600, every other key kept) once the user approves in a browser:

```bash
"${CLAUDE_PLUGIN_ROOT}/scripts/clued" session login --server https://clued.cloud --name "$(hostname -s 2>/dev/null || hostname)"
```

For the EU region or another clued cloud, pass its URL as `--server` instead.

The command prints on stderr a line like `clued: open https://cloud.example.com/link?code=BCDF-GHJK in a browser and approve the code BCDF-GHJK`, then waits (up to 15 minutes) for the approval. **Show the user that link and the code immediately** (as a clickable link; in the Claude Code app it renders as one) and tell them to open it in any browser, sign up or log in there, check that the page shows this code and this machine's name, and approve. The command then finishes with a JSON result (`server`, `name`, `account_id`, `token_id`, `config`) and has already checked the token with `whoami`. A denied or expired request fails it: run it again.

If the cloud uses a certificate from a private CA, add `--ca-file <PEM bundle>` (written as `serverCaFile`). The config file is created when missing, so no heredoc is needed; the other keys keep their defaults.

Later, `session logout` revokes this machine's token on the cloud and takes the server keys out of the file (back to local mode), and removes what the machine keeps of the settings that Clued Cloud gives repositories, the user's yes or no for a checkout included. The account's **Settings** page in the cloud manages `enabledEnrichers`, `disabledEnrichers`, `projectsDir` and `fileHistoryDir` for every linked machine; `session-start` applies them with `session config-pull`. A workspace whose policy is metadata-only capture (zero retention) also sends `captureContent: false`, which `config-pull` writes so this machine stops sending transcripts and the content of hook events; the cloud drops them for such accounts anyway.

### Memory — choose the engine (every mode)

clued keeps its own memory of the work (see `docs/memory.md`): a note of each session when it ends, rolled up into a day, the last seven days and a monthly archive, plus the notes, handoffs (the clued-remember skill) and pinned note you write; the prime report injects a bundle of it within `memory.budgetTokens` (1500 by default). Ask the user which engine writes the notes, with AskUserQuestion:

- **extract** (default, free): a deterministic note built from what the session did (its first request, commits, the files it edited, unresolved errors, its last reply). No model runs and nothing leaves the machine. On a machine linked to a server the note is stored on that server, and clued asks that server for the repository's settings; no text goes to a model there either.
- **claude**: your own `claude -p` on your Claude Code subscription, model `haiku`, at most `memory.maxRunsPerDay` (20) runs a day; past the cap, or when a run fails, the free engine takes over. The run is never captured as a session (`CLUED_NO_CAPTURE=1`).
- **hosted** (Clued Cloud Pro only): the cloud writes the notes within the plan's monthly AI allowance, then with your own Anthropic key, then falls back to extract.
- **off**: no memory runs; earlier records stay searchable.

Then ask whether any projects must stay out of memory, as path globs (`["~/work/client-*"]`); their sessions get no note. One session can opt out on its own when it is started with `CLUED_MEMORY=off`.

Write the choice into the config file, keeping every other key and the mode `0600` (with a config file; skip this when the environment links the machine and there is none):

```bash
CFG=~/.claude/plugins/data/clued/config.json
TMP=$(mktemp) && jq --arg engine "<extract|claude|hosted|off>" --argjson exclude '<["~/work/client-*"] or []>' \
  '.memory = ((.memory // {}) + {engine: $engine, exclude: $exclude})' "$CFG" > "$TMP" && chmod 600 "$TMP" && mv "$TMP" "$CFG"
```

In a Claude Code cloud container (no config file) the engine is the environment variable `CLUED_MEMORY_ENGINE` in the environment's settings, next to `CLUED_SERVER_URL`. `mind-palace session memory status` shows the engine, the records per layer, the runs used today and what the notes cost this month.

### Code sync — ask (clued server and clued cloud only)

Skip this for local MongoDB: code sync runs only in remote mode. In both server modes (and in a cloud container) ask, with AskUserQuestion, and **say plainly what leaves the machine** — do not soften it:

> "clued can also upload your code to the server, for a code graph built there. **If you turn this on, the source of every git repository Claude works in on this machine will be uploaded to <the server URL or Clued Cloud>** and kept up to date as files change: every file git tracks or would track (`.gitignore` is respected), with paths, branches and commit ids. Secret files (`.env*`, `*.pem`, `*.key`, SSH keys, `.npmrc`, `.netrc`, `credentials*.json`, …) are never sent, binaries and files over 1 MiB go as name and size only, and the redaction rules mask keys and tokens in the content first. The server offers no way to read the code back yet. Any repository can opt out with `codeSync: false` in its `mind-palace.config.yaml`. Turn on code sync? (yes / no — no is the default)"

On **no** (or no answer), write nothing: code sync stays off. On **yes**, ask whether any directories should stay out (globs relative to each repository's root, such as `["vendor", "*.gen.go", "web/dist"]`; empty by default), then set the keys, keeping every other key and the mode `0600`:

```bash
CFG=~/.claude/plugins/data/clued/config.json
TMP=$(mktemp) && jq --argjson exclude '<["vendor"] or []>' \
  '.codeSync = true | .codeSyncExclude = $exclude' "$CFG" > "$TMP" && chmod 600 "$TMP" && mv "$TMP" "$CFG"
```

The content is redacted only while `redactAtCapture` is on (the config above writes it); code sync is off whenever `captureContent` is `false`. In a Claude Code cloud container (no config file) the switch is the environment variable `CLUED_CODE_SYNC=true` in the environment's settings, next to `CLUED_SERVER_URL`; it applies to new sessions. A clued cloud may also set `codeSync` for the account; `session config-pull` writes it at each session start.

Nothing is sent until the next hook event. For a large repository the user may run the first import once, with no time limit, from inside it, after Step 8 has checked the server:

```bash
"${CLAUDE_PLUGIN_ROOT}/scripts/clued" session code-sync --dry-run   # what would be sent
"${CLAUDE_PLUGIN_ROOT}/scripts/clued" session code-sync --full      # send it
```

A result with `"skipped": "repository opted out (codeSync: false)"`, `"… (directory-name slug)"` (no git origin) or `"not in a git repository"` is expected for such a directory; `"backed_off": "unsupported"` means the server has no code store (`server run --code-store off`) and the client stays quiet for 24 hours.

## Step 7 — MCP servers (no action needed)

The plugin ships its own `.mcp.json`, so Claude Code launches both MCP servers
itself over stdio: `clued` (`${CLAUDE_PLUGIN_ROOT}/scripts/clued session mcp`, the
session tools) and `mind-palace` (`${CLAUDE_PLUGIN_ROOT}/scripts/clued mcp
--no-session-tools`, the plan and story tools) — no settings edit is required.
Their tools appear in the next fresh session. In server mode both talk to the
server: the session tools read from it directly and the plan and story tools
keep the files in the repository and mirror every write to it.

Claude Code does not read `mcpServers` from `~/.claude/settings.json`. If an older
setup left a `mcpServers.clued` entry there, remove it:

```bash
jq 'del(.mcpServers.clued) | if .mcpServers == {} then del(.mcpServers) else . end' \
  ~/.claude/settings.json > ~/.claude/settings.json.tmp && mv ~/.claude/settings.json.tmp ~/.claude/settings.json
```

## Step 8 — Start the daemon (local MongoDB) or check the server (clued server)

### Local MongoDB — start the daemon

```bash
bash "${CLAUDE_PLUGIN_ROOT}/hooks/session-start"
```

Wait 2 seconds, then verify:

```bash
curl -sf --unix-socket ~/.claude/plugins/data/clued/daemon.sock http://daemon/health && echo "daemon running"
```

The daemon takes hook events on its Unix socket in the owner-only config folder (`~/.claude/plugins/data/clued/daemon.sock`; it makes that folder `0700`, and the socket is `0600`), never on its port 8085, so no other user of the machine can receive them while it is down. To see the socket and the port's state, run `"${CLAUDE_PLUGIN_ROOT}/scripts/clued" context daemon-status`: `healthy (socket <path>; port 8085)` is all well; `… port 8085 unavailable, held by another process …` means capture works but the editors' live events are off until that process lets the port go (find it with `lsof -iTCP:8085 -sTCP:LISTEN`); `not running (socket <path>)` means the daemon is down. The line ends with `; OTLP https://127.0.0.1:8087` when the telemetry receiver runs, `; OTLP port 8087 unavailable …` when another process holds that port (the telemetry is off; that process cannot read it; `lsof -iTCP:8087 -sTCP:LISTEN`), or `; OTLP off …` when its certificate could not be made (the daemon log `~/.claude/plugins/data/clued/daemon.log` says why: a symlink or another user's file under `otlp-tls/`; show it to the user before removing anything). On Windows there is no socket: check `curl -sf http://127.0.0.1:8085/health` instead.

If the health check fails: `timeout 3 "${CLAUDE_PLUGIN_ROOT}/scripts/clued" session daemon 2>&1 || true`

Most common failure: MongoDB not reachable. Confirm with `nc -z <host> <port>`. When the error says the socket path is too long (a very long home directory), set `socketPath` in `config.json` to an absolute path (or `~/…`) in a folder of its own that only the user can open, such as `~/.clued/daemon.sock` (`mkdir -m 700 ~/.clued`), keeping every other key and the mode `0600`, and start the daemon again. When it says the socket folder lets other users in, the folder of a custom `socketPath` (or of a `--config` file) is wider than `0700`: the daemon never changes it; ask the user to `chmod 700` it or to remove `socketPath`. When it says `daemon lock: …` (operation not supported), the home folder is on a network file system without `flock`: set `socketPath` to a path in a `0700` folder on a local disk (on Linux, `/run/user/<uid>/clued/daemon.sock`) and `walPath` in `config.json` to an absolute path in a folder of the user's on a local disk (not `/run/user/<uid>`, cleared at logout). When it says the socket path is a symlink, not a socket or another user's, show the path to the user and ask before removing anything. `clued daemon already running (…)` means a daemon of this user's already holds the lock next to the socket or the WAL (a daemon started while an old one stops waits up to 15 seconds for it first); the message names its pid and socket, and `daemon.pid` next to the lock holds them. Stop a daemon only by that pid after checking `ps -o args= -p <pid>` ends in `mind-palace session daemon`, never with `pkill`. When it says the WAL path is not absolute or its folder lets every user write, fix `walPath` in `config.json`, or `CLUED_WAL_PATH` when it is set (it wins).

### Local MongoDB — Claude Code's telemetry (ask)

Claude Code can export its own OpenTelemetry events (each API request with its model, cost, tokens and duration; API errors; tool results), which the daemon stores and `get_session_context` sums under `telemetry`. Ask the user with AskUserQuestion whether to turn it on: "Send Claude Code's own telemetry (cost, tokens and errors per API request, tool results) to the local daemon?" Options: **Yes** / **No**.

- **Yes**:

  ```bash
  bash "${CLAUDE_PLUGIN_ROOT}/hooks/otlp-settings" --on
  ```

  It makes the daemon's certificate (a CA of the user's under `~/.claude/plugins/data/clued/otlp-tls/`, key `0600`, reused across restarts and renewed before it expires) and writes into the `env` block of `~/.claude/settings.json`: `CLAUDE_CODE_ENABLE_TELEMETRY=1`, `OTEL_LOGS_EXPORTER=otlp`, `OTEL_EXPORTER_OTLP_PROTOCOL=http/json`, `OTEL_EXPORTER_OTLP_ENDPOINT=https://127.0.0.1:8087` (`otlpPort`) and the CA's path as `OTEL_EXPORTER_OTLP_CERTIFICATE`. Then it puts the CA in the system's trust store (`scripts/clued session otlp-trust`: the macOS login keychain, the Linux system store, the Windows user Root store), because that is where Claude Code's exporter looks for it: `NODE_EXTRA_CA_CERTS` in `settings.json` is not read for the export. Tell the user why it is HTTPS: Claude Code cannot use the daemon's socket, so the export goes over TCP, and with the daemon down another user of the machine could bind the port; the CA's key stays in the owner-only folder and the CA is name-constrained to `localhost`, `127.0.0.1` and `::1`, so it vouches for nothing else, and a process squatting the port fails the TLS handshake and is sent nothing. macOS may show a password dialog for the keychain: tell the user to approve it. When it prints commands that need root (the Linux system store without passwordless `sudo`), show them and ask the user to run them in their own terminal, or in this prompt prefixed with `!`; check-setup reports at each session start until the CA is trusted. Until then the export fails its handshake (nothing is sent). A user who trusts the CA another way sets `CLUED_OTLP_TRUST=off`. When `OTEL_EXPORTER_OTLP_ENDPOINT` already names a collector of the user's own, it is left alone and only the logs go to the daemon (`OTEL_EXPORTER_OTLP_LOGS_ENDPOINT`); when `OTEL_EXPORTER_OTLP_LOGS_ENDPOINT` names one of the user's own, `--on` exits 1 without changing anything: tell the user and leave it. New sessions pick the settings up.
- **No**: `bash "${CLAUDE_PLUGIN_ROOT}/hooks/otlp-settings" --off` removes telemetry settings an earlier setup wrote, puts back the values it replaced (nothing else) and takes the CA out of the system's trust store.

An older setting `OTEL_EXPORTER_OTLP_ENDPOINT=http://127.0.0.1:8085` in `~/.claude/settings.json` is moved to HTTPS at every session start; the daemon's plain port refuses it. One set in the shell or a project's settings is not edited: if `env | grep OTEL_EXPORTER_OTLP` shows `http://127.0.0.1:8085`, tell the user to remove it there, since it reaches whoever holds port 8085 while the daemon is down.

### clued server — check the server and register the hooks

Nothing is started: no daemon, no MongoDB. Every hook event goes through `scripts/clued hook run --agent claude-code --background`,
which sends its event and the transcript delta to the server and exits. Ask the
server who the token is:

```bash
"${CLAUDE_PLUGIN_ROOT}/scripts/clued" session whoami
```

On success it prints `{"ok": true, "result": {"name", "account_id", "projects", "version", "server", "project"}}` (`project` is the one the plan and story tools use in this folder).
Report the token's `name`, its `projects` (`*` means every project) and the server `version` to the user.

If it fails, the message in the `error` envelope on stderr says why; do not retry blindly:

- exit 2 (`BadRequest`, "no server configured"): the config file was not written where the binary reads it, go back to Step 6
- exit 10 (`StorageError`) with `unauthorized`: the server rejected the token; ask for it again and rewrite the file
- exit 10 with `connection refused`, `no such host`, `deadline exceeded`, `certificate` or `TLS`: the server is unreachable or its certificate is not trusted; check the URL, the network and (private CA) `serverCaFile`
- exit 10 with `plain http://`: see Step 6, the URL must be `https://`

Then check that the token covers the repository you are in. Plans and stories live
under a project on the server, the `project` that `session whoami` just printed:
`remote.project` of the repository's `mind-palace.config.yaml` when it is set, else the
git origin with host and path lower-cased, `/` written as `__` and a trailing `.git`
dropped (`git@github.com:Owner/Repo.git` → `github.com__owner__repo`), else the
directory name. `check-setup` compares that `project` with `projects` and prints the
exact warning, with the command that fixes it, or nothing when all is well (an answer
without `project` is not compared; whoami's line on stderr says why):

```bash
bash "${CLAUDE_PLUGIN_ROOT}/hooks/check-setup"
```

When it reports that the token does not cover this project, tell the user: sessions
are captured regardless, but plans and stories stay local here until the server
operator runs `mind-palace server token grant <token name> --project <slug>` (both
names are in the message).

Finally run `register-hooks` now rather than at the next session start: it writes
the hook launcher and removes any clued hook an older version mirrored into
`~/.claude/settings.json` (the plugin's `hooks/hooks.json` registers every hook):

```bash
bash "${CLAUDE_PLUGIN_ROOT}/hooks/register-hooks"
```

Then offer the status line, once:

> "Should clued also run Claude Code's status line? It prints your current status line unchanged (or `ctx 37% of 1M · 5h 12% · 7d 40%` when there is none) and records the context window's fill and, on a Pro or Max plan, the five-hour and seven-day usage limits as `LimitsSampled` events you can query with `get_limits`. (yes/no)"

On yes, set `statusLine` in the config file and register again, which keeps the
status line command configured today to run after each sample:

```bash
jq '.statusLine = true' "${HOME}/.claude/plugins/data/clued/config.json" > "${HOME}/.claude/plugins/data/clued/config.json.tmp" && mv "${HOME}/.claude/plugins/data/clued/config.json.tmp" "${HOME}/.claude/plugins/data/clued/config.json" && chmod 600 "${HOME}/.claude/plugins/data/clued/config.json"
bash "${CLAUDE_PLUGIN_ROOT}/hooks/register-hooks"
```

The status line takes effect on the next Claude Code start. Setting `statusLine`
back to `false` and registering again puts the previous command back.

## Step 8a — Codex (ask, only when it is installed)

For a local MongoDB, a clued server and Clued Cloud alike. Skip this step in a cloud container. See whether Codex is there, and what is set already:

```bash
command -v codex >/dev/null && echo "codex: installed" || echo "codex: absent"
jq '{codexCapture, redactAtCapture, linked: (.serverUrl != null)}' ~/.claude/plugins/data/clued/config.json
```

On `codex: absent` skip the rest of this step and ask nothing.

clued takes two things from Codex, and the hooks alone do not record the whole sessions:

- **The hooks** give Codex the prime report and the guards for plans, stories and edits, and record events: the commands it ran, the files it changed, the state of the session. Each event is stored whole, so your prompts, the last reply of each turn and the output of its tools are stored with the hooks alone too.
- **The transcripts** (`codexCapture`, off by default) are what Codex writes under `~/.codex/sessions` (`$CODEX_HOME/sessions`): the full record, with every reply, all tool calls and their results, errors, tokens. Without them `search_transcripts`, `find_errors`, `usage` and the automatic notes have nothing of Codex.

Ask with AskUserQuestion, and say plainly what is stored and where it goes. Say the sentence about masking only when `redactAtCapture` is `true`; otherwise say that keys and tokens are stored as they are, and that `redactAtCapture` would mask them:

> "Codex is installed here. Should clued work with it too? Both ways below store **your prompts, Codex's replies and the output of its tools, in every folder, in <the MongoDB URL without its login, the server URL or Clued Cloud>**. The hooks store the prompts, the last reply of each turn and the output of tools as you work; the transcripts store everything, for the sessions of the last day and all that follow. `redactAtCapture` masks keys and tokens first, and folders in `excludePaths` stay out. Both are off by default. For the transcripts, if other machines use the same store, update clued on all of them first, and the clued server before them: an older clued takes Codex's lines for Claude Code's, and an older server does not take them.
>
> 1. **Hooks and transcripts** — everything above
> 2. **Hooks only** — the report, the guards and the events, which hold your prompts, the last reply of each turn and the output of tools; not the full transcripts
> 3. **No** (default) — nothing is changed in Codex or in clued's config"

A user who wants no prompts, replies or tool output of Codex in the store needs **No**: say so when they pick **Hooks only** for that reason.

On **No** (or no answer) write nothing and go on with Step 8b. On **Hooks only** skip part 1 and do not touch the config file. When `codexCapture` was `true` already, say so before you ask; if the user then does not choose the transcripts, leave the file as it is and tell them that transcripts are stored until they take `codexCapture` out of it (and, with a local MongoDB, restart the daemon as in part 2).

**1. Turn the transcripts on** (only for **Hooks and transcripts**; when other machines or a server share the store, only once the user says that they are up to date), keeping every other key and the mode `0600`:

```bash
CFG=~/.claude/plugins/data/clued/config.json
TMP=$(mktemp) && jq '.codexCapture = true' "$CFG" > "$TMP" && chmod 600 "$TMP" && mv "$TMP" "$CFG"
```

With no config file, because the environment links this machine, the switch is the environment variable `CLUED_CODEX_CAPTURE=true` next to `CLUED_SERVER_URL`: the user sets it.

**2. Restart the daemon** (local MongoDB only, after part 1): it reads the config file only when it starts. This stops the daemon that `daemon.pid` names, after checking that it is one, and starts it again:

```bash
D=~/.claude/plugins/data/clued
S="${CLUED_SOCKET_PATH:-$(jq -r '.socketPath // empty' "$D/config.json")}"
S="${S:-$D/daemon.sock}"
[[ "$S" == "~/"* ]] && S="$HOME/${S#\~/}"
P=$(head -n 1 "${S%/*}/daemon.pid" 2>/dev/null)
is_daemon() { [[ "$P" =~ ^[1-9][0-9]*$ && "$(ps -ww -o args= -p "$P" 2>/dev/null)" == *"mind-palace session daemon" ]]; }
if is_daemon; then
  kill "$P"
  for _ in $(seq 1 50); do is_daemon || break; sleep 0.1; done
fi
bash "${CLAUDE_PLUGIN_ROOT}/hooks/session-start"
```

Then `"${CLAUDE_PLUGIN_ROOT}/scripts/clued" session status` shows `"running": true` and, under `codex`, `"capture": true`. In server mode there is nothing to restart, and the command always shows `"running": false`: the hooks read the file each time and send the transcripts to the server themselves, so they are needed for the transcripts too. The server must be able to keep them (the capability `transcriptLines`); one that is too old gets none, and `~/.claude/plugins/data/clued/hook.log` says so once.

**3. Register the hooks** (both yes answers):

```bash
bash "${CLAUDE_PLUGIN_ROOT}/hooks/register-hooks" --codex
```

It writes the entries into Codex's `hooks.json` (`$CODEX_HOME` or `~/.codex`) and registers them as trusted in Codex's `config.toml`, so Codex runs them without a review. Tell the user to restart Codex, that `/hooks` in Codex lists them and is where an entry that was changed by hand is reviewed, and that `scripts/clued hook check --agent codex` reports each entry as `ok`, `untrusted`, `unreachable`, `modified` and so on. Say plainly that `ok` means the trust rows are the ones clued computes, not that Codex accepted them: clued's hash is a reimplementation of Codex's, and the only proof is `/hooks` in Codex listing every clued entry as Active with no review asked for. Ask the user to look once; if Codex asks to review them, they approve them there and tell us (it means Codex hashes the entries differently). If it says `config.toml` is not valid TOML, nothing was written: the user fixes the file first.

**4. Offer the older sessions** (only with the transcripts). Ask with AskUserQuestion: "Import the Codex sessions from before today too? Every session that Codex still has on this machine is stored in the same place." Options: **Yes** / **No**. On yes:

```bash
"${CLAUDE_PLUGIN_ROOT}/scripts/clued" session backfill --codex
```

It can take a while, and it may be run again at any time: nothing is stored twice. Report the `sessions` and `lines` it stored, and what it names under `stopped`. When it says that the server is too old to keep Codex's transcripts, nothing was sent: the server has to be updated first. `docs/codex.md` in the plugin repository explains the rest.

## Step 8b — Offer to point the user's agents at the guide (ask)

A short block in the user's `AGENTS.md` or `CLAUDE.md` tells every agent that reads the file which clued tools to reach for, with a link to the full guide. Skip this step in a cloud container. `mind-palace` does the edit and records the file for the clued-uninstall skill: never write the block yourself.

First see which file it would change, from the folder the user is working in. This writes nothing:

```bash
"${CLAUDE_PLUGIN_ROOT}/scripts/clued" agent-guide add --dry-run
```

It picks the repository's `AGENTS.md`, its `CLAUDE.md` (or `.claude/CLAUDE.md`) when only that exists, a new `AGENTS.md` when neither does, and the user's own `~/.claude/CLAUDE.md` outside a repository. By `result.action`:

- `unchanged`: the block is there already. Say so and ask nothing.
- `created`, `appended` or `replaced`: ask with AskUserQuestion, every time, even if the user agreed in an earlier setup. Name `result.file` in full (and `result.target`, the file behind a symlink), show `result.block`, and say what would happen: the file does not exist and would be created, the block would go at its end, or an older block of clued's would be replaced. In a repository, say that everyone who shares it gets the block once the file is committed. Options: **Yes** / **No** / **Another file**.

When it picked `AGENTS.md` and the repository also has a `CLAUDE.md` that does not import it, tell the user before asking: Claude Code then reads only the `CLAUDE.md` by default, so for Claude Code the block belongs there.

On yes, run it for the file the user agreed to; without a yes write nothing. For another file, run the dry run with that `--file` first and ask again.

```bash
"${CLAUDE_PLUGIN_ROOT}/scripts/clued" agent-guide add --file "<result.file>"
```

If it is refused (exit 9), a start or end marker of clued's in that file has lost its other half. Show the user the message and leave the file to them.

## Step 9 — Confirm to user

- Where the data goes: the MongoDB option and URL, the clued server URL and the token name and projects `session whoami` reported, or the clued cloud URL and the account `session login` linked (its web app manages linked machines and client settings)
- Config written to `~/.claude/plugins/data/clued/config.json` (mode `0600` in server mode, it holds the token)
- mind-palace binary location as printed by `scripts/clued --locate` (the downloaded release under `~/.claude/plugins/data/clued/bin/releases/`, on PATH, or `~/.claude/plugins/data/clued/bin/mind-palace`)
- MCP servers (`clued` session tools, `mind-palace` plan and story tools) provided by the plugin's `.mcp.json` over stdio — start a new session to load them
- Local MongoDB: daemon status: the line `scripts/clued context daemon-status` printed (`healthy (socket <path>; port 8085; OTLP https://127.0.0.1:8087)`, a port unavailable, or not running) / failed with error
- Local MongoDB: Claude Code's telemetry on or off as chosen; when on, it goes to `https://127.0.0.1:8087`, whose CA (`~/.claude/plugins/data/clued/otlp-tls/ca.pem`) is in the system's trust store or awaits the root commands shown (new sessions), and the clued-uninstall skill removes the settings, the trust and the certificate
- clued server: nothing runs on this machine between hooks; each hook sends its event to the server, failures are logged to `~/.claude/plugins/data/clued/hook.log` and buffered in the WAL until the server answers; if the project was not covered, the `server token grant` command the operator must run
- clued server in containers: the stack lives in `~/.clued-server` (`stack.json` names the runtime; the compose file or `up.sh` and `down.sh`; `tokens.json`; `tls/`); with Docker it restarts with Docker, with Apple Containers the launchd agent `com.robbiebyrd.clued-server` starts it at login; it stops with the result's `down` command (`docker compose -f ~/.clued-server/docker-compose.yml down`, or `bash ~/.clued-server/down.sh`) or the clued-uninstall skill. Another machine connects with `https://<this host's name>:8443` (add the name with `server init --host <name> --force` if it was not covered), a copy of `~/.clued-server/tls/ca.pem` as its `serverCaFile`, and its own token from `scripts/clued server token create --tokens ~/.clued-server/tokens.json --name <machine> --project '*'`
- In both server modes plans and stories keep their Markdown files under `docs/plans` and `docs/stories` in each repository (the primary store) and every write is also sent to the server; `mind-palace sync --from file --to clued-server` catches the server up after an outage
- macOS tarball: launchd plist at `~/Library/LaunchAgents/org.mongodb.mongod.plist` auto-restarts mongod at login
- Hooks registered once, by the plugin's `hooks/hooks.json` (Claude Code loads it from the installed plugin; `scripts/verify-prime.sh` checks the prime report arrives) — no settings edit needed: `register-hooks` keeps only the status line in `~/.claude/settings.json` and removes the mirror older clued versions wrote there, since a hook registered in both places runs twice ([anthropics/claude-code#16538](https://github.com/anthropics/claude-code/issues/16538) was why the mirror existed). `register-hooks --settings` mirrors them into settings through the launcher `~/.claude/plugins/data/clued/bin/clued-hook` only where the plugin's hooks are not loaded. One command serves the synchronous ones: `scripts/clued hook run --agent claude-code` on PreToolUse (the write guard: plans and stories change only through mind-palace; and for file edits the peer guard, a warning when another live agent edited the same file in the last 30 minutes), on Stop (the stop guard), on SessionStart (the status review and the prime report) and on UserPromptSubmit (the status review, at most every 30 minutes); in server mode `hooks/event-relay` runs `scripts/clued hook run --agent claude-code --background` for every other event
- Native memory with the chosen engine (`memory.engine`): a note of each session at SessionEnd, a checkpoint at PreCompact, day, recent and monthly archive roll-ups, injected as the prime report's MEMORY section; the clued-remember skill writes a handoff for the next session, `search_memory` searches it all (with the records claude-remember wrote before, which stay searchable). If an older clued installed a listener into claude-remember, `session-start` removed it once; clued writes nothing into claude-remember
- Codex, when it is installed: the hooks registered or not, the transcripts (`codexCapture`) on or off as the config file now says, and what was imported. With the hooks, remind the user to restart Codex and look once in `/hooks`. When the transcripts are off, say that the full record of Codex sessions is not stored, and that running the clued-setup skill again turns it on; with the hooks, say too that their events still store the prompts, the last reply of each turn and the output of tools
- The agent guide block: the file it was added to, or that it was not added; the clued-uninstall skill takes it out again
- Code sync (server modes): on or off as chosen. When on, say again that the source of every git repository Claude works in on this machine is uploaded to the server (minus the deny list of secret files, `excludePaths` and `codeSyncExclude`, redacted, binaries and large files as name and size only), that `codeSync: false` in a repository's `mind-palace.config.yaml` keeps that repository out, that `scripts/clued session code-sync status` shows what was synced, and that removing `codeSync` from `config.json` (or `CLUED_CODE_SYNC`) turns it off
- Capture-time redaction is on (`"redactAtCapture": true`): API keys, AWS access key ids, JWTs, GitHub and Slack tokens, PEM private keys, the login in an address (`https://user:password@host`) and `<private>…</private>` spans are masked before anything is written to MongoDB or sent to the server. Add regular expressions to `redactPatterns` to mask more (e-mail addresses, internal host names), and globs to `excludePaths` (`["~/work/client-*"]`) to keep whole directories out; `mind-palace session forget --session <id>` (or `--project <re>`, `--before <day>`) deletes what was captured, and `retentionDays` lets MongoDB expire it.
- To enable the privacy-redact enricher (off by default): add `"privacy-redact"` to `enabledEnrichers` in `config.json` and restart the daemon (local MongoDB; in server mode enrichers run on the server and are configured there). It stores a masked copy of each transcript line (`sk-` API keys, AWS access key ids, JWTs, the login in an address, e-mail addresses) under `enrichments.privacy-redact`, and of each memory record (native records are redacted before they are stored anyway; claude-remember records captured before native memory) under `enrichments.privacy-redact-memory`; the raw text is still stored. `disabledEnrichers` only switches enrichers off.
