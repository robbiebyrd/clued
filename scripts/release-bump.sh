#!/usr/bin/env bash
# The step of the release job that settles which version the run releases and,
# when that takes a bump, commits it to main and pushes it.
#
#   scripts/release-bump.sh EVENT COMMIT BUILT
#       EVENT   the event that started the run ($GITHUB_EVENT_NAME)
#       COMMIT  the commit that was pushed ($GITHUB_SHA)
#       BUILT   the version that the matrix stamped into the binaries
#
# A try takes the latest main, asks scripts/release-plan.sh what to release
# and, for the action "bump", writes the version into the manifests, commits
# "Release v<version> [skip ci]" and pushes it. When the push is rejected
# because main moved meanwhile, the next try starts over on the new main,
# TRIES times in all. A push that fails for any other reason ends the script
# at once.
#
# Appends key=value lines to $GITHUB_OUTPUT once everything is settled, all of
# them about the last try:
#   version  the version to release
#   tag      v<version>
#   sha      the commit to release: main as taken, or the bump on top of it
#   exists   whether the release already exists (see release-plan.sh)
#   publish  whether this run releases anything
#   rebuild  whether the binaries carry another version than the one released
#
# It resets the checkout to origin's main and pushes to it, so it runs only in
# GitHub Actions.
set -euo pipefail

TRIES=5

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

if (( $# != 3 )) || [[ -z "$1" || -z "$2" || -z "$3" ]]; then
  echo "usage: $0 EVENT COMMIT BUILT" >&2
  exit 2
fi
if [[ "${GITHUB_ACTIONS:-}" != true || -z "${GITHUB_OUTPUT:-}" ]]; then
  echo "release-bump: runs only in GitHub Actions: it resets the checkout and pushes to main" >&2
  exit 2
fi
event=dispatch
[[ "$1" != push ]] || event=push
commit="$2"
built="$3"
cd "$ROOT"

# Writes version $1 into every manifest that carries one, and checks it.
write_version() {
  local current
  current=$(jq -r .version .claude-plugin/plugin.json)
  echo "v$current is released; bumping main to v$1"
  sed -i -E "s/\"version\": \"$current\"/\"version\": \"$1\"/" .claude-plugin/plugin.json .claude-plugin/marketplace.json plugin.json .agents/plugins/marketplace.json
  jq -e --arg v "$1" '.version == $v' .claude-plugin/plugin.json >/dev/null
  jq -e --arg v "$1" 'all(.plugins[]; .version == $v)' .claude-plugin/marketplace.json >/dev/null
  jq -e --arg v "$1" '.version == $v' plugin.json >/dev/null
  # The Codex marketplace's entries carry no version today (Codex reads it
  # from plugin.json); one that does must follow.
  jq -e --arg v "$1" 'all(.plugins[]; (.version // $v) == $v)' .agents/plugins/marketplace.json >/dev/null
}

# Whether the output $1 of `git push --porcelain` says that main moved: git
# saw commits that this checkout lacks, or the remote's main changed while the
# push was running, so the remote found it at another value than git had seen.
main_moved() {
  local rejected=$'^!\t[^\t]*\t'
  grep -qE \
    -e "${rejected}\[rejected\] \((fetch first|non-fast-forward)\)" \
    -e "${rejected}\[remote rejected\] \(incorrect old value provided\)" \
    -e "cannot lock ref 'refs/heads/main': is at [0-9a-f]+ but expected [0-9a-f]+" <<<"$1"
}

git config user.name "github-actions[bot]"
git config user.email "41898282+github-actions[bot]@users.noreply.github.com"

for (( try = 1; ; try++ )); do
  # Also drops the bump of a try whose push was rejected.
  git fetch -q origin refs/heads/main
  git reset -q --hard FETCH_HEAD

  # Only a push that starts a run of its own is a reason to leave the release
  # to it: one of documents or stories starts none.
  later=$(scripts/release-plan.sh --later "$commit")
  if [[ "$later" == yes ]]; then
    echo "::notice::main's code moved past $commit; the later push's run releases it"
    plan="version=$built"$'\n'"action=none"$'\n'"exists=false"
  else
    plan=$(scripts/release-plan.sh "$event")
  fi
  version=$(sed -n 's/^version=//p' <<<"$plan")
  action=$(sed -n 's/^action=//p' <<<"$plan")
  exists=$(sed -n 's/^exists=//p' <<<"$plan")
  [[ "$action" == bump ]] || break

  write_version "$version"
  git commit -qam "Release v$version [skip ci]"
  if pushed=$(LC_ALL=C git push --porcelain origin HEAD:refs/heads/main 2>&1); then
    printf '%s\n' "$pushed"
    break
  fi
  printf '%s\n' "$pushed" >&2
  if ! main_moved "$pushed"; then
    echo "::error::the push of the bump to v$version failed, and not because main moved"
    exit 1
  fi
  if (( try == TRIES )); then
    echo "::error::main kept moving: the push of the bump to v$version was rejected $TRIES times; run the job again"
    exit 1
  fi
  echo "main moved before the push; trying again on the new main ($((try + 1)) of $TRIES)"
done

publish=false
rebuild=false
if [[ "$action" != none ]]; then
  publish=true
  if [[ "$version" != "$built" ]]; then
    echo "::notice::the matrix's binaries carry v$built but this run releases v$version; rebuilding them"
    rebuild=true
  fi
fi
{
  echo "version=$version"
  echo "tag=v$version"
  echo "sha=$(git rev-parse HEAD)"
  echo "exists=$exists"
  echo "publish=$publish"
  echo "rebuild=$rebuild"
} >> "$GITHUB_OUTPUT"
