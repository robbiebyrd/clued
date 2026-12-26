#!/usr/bin/env bash
# Checks clued end to end with the real Codex program: the hooks and their
# trust, the prime report, the capture, the write guard, the restore and a
# plugin upgrade. A small server on 127.0.0.1 stands in for the model, so the
# run needs no login, costs nothing and gives the same result each time. Run
# it by hand when Codex or clued's Codex code changes; CI has no Codex.
#
#   scripts/verify-codex.sh [--codex <bin>] [--mongo <uri>] [--keep]
#
#   --codex <bin>    the Codex program (default: codex on PATH)
#   --mongo <uri>    a MongoDB to use (default: a mongo:7 container, started for
#                    the run and removed after it). The run makes a database of
#                    its own there and drops it.
#   --keep           keep the work folder (home folder, logs of each command)
#
# It needs codex, jq, git, go, and docker or --mongo. It takes two to three minutes.
#
# Everything happens in a new work folder under /tmp: a copy of this checkout
# as the plugin marketplace, mind-palace built from it, and a home folder that
# holds Codex's folder, clued's data and a repository. Your own home folder,
# ~/.codex and ~/.claude are neither read nor written. In Codex's scratch
# config.toml everything that reaches the internet is off, and the stand-in is
# also its proxy, which refuses each request and reports it as a check. The
# program is mind-palace/plugin/verifycodex.
#
# Prints the version of Codex and a line for each check, "ok" or "FAILED" with
# the cause. Exits 0 when all are ok, 1 when one failed, 2 on a usage error or
# when the run could not be set up, and 3 when something it needs is missing.
# Ctrl-C and SIGTERM stop it, and it cleans up first (after a SIGKILL a
# container clued-verify-*, a folder /tmp/cvx.* and a daemon can stay).
set -uo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
CODEX=codex
MONGO=""
KEEP=0
usage() { echo "usage: $0 [--codex <bin>] [--mongo <uri>] [--keep]" >&2; exit 2; }
while (( $# > 0 )); do
  case "$1" in
    --codex) [[ -n "${2:-}" ]] || usage; CODEX="$2"; shift 2 ;;
    --mongo) [[ -n "${2:-}" ]] || usage; MONGO="$2"; shift 2 ;;
    --keep) KEEP=1; shift ;;
    -h|--help) sed -n '2,30p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) usage ;;
  esac
done

missing() { echo "verify-codex: $1" >&2; exit 3; }
fail() { echo "verify-codex: $1" >&2; exit 2; }
CODEX="$(command -v "$CODEX")" || missing "codex not found"
[[ "$CODEX" == /* ]] || CODEX="$PWD/$CODEX"
for tool in jq git go; do
  command -v "$tool" >/dev/null || missing "$tool not found"
done
if [[ -z "$MONGO" ]]; then
  docker info >/dev/null 2>&1 || missing "no docker for a MongoDB; name one with --mongo"
fi

WORK=""
CHILD=""

cleanup() {
  local code=$? pids
  trap '' INT TERM HUP
  [[ -n "$WORK" ]] || exit "$code"
  if [[ -n "$CHILD" ]] && kill -TERM "$CHILD" 2>/dev/null; then
    wait "$CHILD" 2>/dev/null
  fi
  # What is still there, such as a daemon that had just started: every program
  # of the run has the work folder in its command.
  pids="$(pgrep -f "$WORK/")" && kill -KILL $pids 2>/dev/null
  [[ -n "$MONGO" ]] || docker rm -f "$CONTAINER" >/dev/null 2>&1
  if (( KEEP )); then
    echo "verify-codex: kept $WORK" >&2
  else
    chmod -R u+w "$WORK" 2>/dev/null
    rm -rf "$WORK"
  fi
  exit "$code"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
trap 'exit 129' HUP

# The path is short: the daemon's Unix socket is below it.
WORK="$(mktemp -d /tmp/cvx.XXXXXX)" || exit 2
CONTAINER="clued-verify-${WORK##*.}"

# run_child runs a command in the background and waits for it, since bash runs
# a trap only when the command in the foreground is over.
run_child() {
  "$@" &
  CHILD=$!
  wait "$CHILD"
  local code=$?
  CHILD=""
  return "$code"
}

# Codex runs with a home folder of its own, also for this.
mkdir -p "$WORK/home" "$WORK/market" "$WORK/version" || exit 2
VERSION="$(env -i HOME="$WORK/version" CODEX_HOME="$WORK/version" PATH="$PATH" "$CODEX" --version 2>/dev/null)" ||
  fail "$CODEX --version failed"
echo "$VERSION"

if [[ -z "$MONGO" ]]; then
  docker image inspect mongo:7 >/dev/null 2>&1 || run_child docker pull -q mongo:7 >/dev/null || fail "no mongo:7 image"
  # Not to be stopped halfway: the container would come after the cleanup.
  (trap '' INT TERM HUP; exec docker run -d --rm --name "$CONTAINER" -p 127.0.0.1:0:27017 mongo:7) >/dev/null ||
    fail "MongoDB did not start"
  MONGO_PORT="$(docker port "$CONTAINER" 27017/tcp | head -1)"
  [[ -n "$MONGO_PORT" ]] || fail "MongoDB has no port"
fi

# The files of the checkout as they are now, with what is not committed.
(cd "$ROOT" && git ls-files -co --exclude-standard -z | while IFS= read -r -d '' f; do
  [[ -e "$f" ]] && printf '%s\0' "$f"
done | tar --null -T - -cf -) | tar -C "$WORK/market" -xf - || fail "could not copy the checkout"
cd "$ROOT/mind-palace" || exit 2
run_child go build -o "$WORK/mind-palace" ./cmd/mind-palace || fail "mind-palace does not build"
run_child go build -o "$WORK/verifycodex" ./plugin/verifycodex || fail "the check does not build"

run_child "$WORK/verifycodex" -codex "$CODEX" -market "$WORK/market" -binary "$WORK/mind-palace" \
  -home "$WORK/home" -mongo "${MONGO:-mongodb://$MONGO_PORT}"
