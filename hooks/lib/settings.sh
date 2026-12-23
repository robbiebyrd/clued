# Sourced by register-hooks, otlp-settings and settings-cleanup: the one way they
# rewrite Claude Code's settings.json.
#
# settings_write FILE JQ_ARGS... runs `jq JQ_ARGS... FILE` and puts the
# result in place only when it differs:
#   - a symlinked FILE is written through to its target, so the link (a
#     dotfiles checkout) stays a link;
#   - the file keeps its mode (it can hold an API key helper or a key): the
#     temp file starts as a copy (`cp -p`) and jq's output truncates it;
#   - when jq or the rename fails (a file that is not JSON, a full disk)
#     the file is left as it was, and no temp file is left behind, an
#     interrupted run included.
# It returns 0 when FILE changed, 1 when nothing changed, 2 on failure.

SETTINGS_TMP=""
trap '[[ -n "$SETTINGS_TMP" ]] && rm -f "$SETTINGS_TMP"' EXIT

# settings_target FILE prints the file a symlink chain at FILE ends at.
settings_target() {
  local p="$1" l n=0
  while [[ -L "$p" ]] && (( n++ < 40 )); do
    l=$(readlink "$p") || break
    [[ "$l" == /* ]] || l="$(dirname "$p")/$l"
    p="$l"
  done
  printf '%s' "$p"
}

settings_write() {
  local file="$1" target
  shift
  target=$(settings_target "$file")
  SETTINGS_TMP="${target}.tmp.$$"
  if ! cp -p "$target" "$SETTINGS_TMP" 2>/dev/null || ! jq "$@" "$target" > "$SETTINGS_TMP"; then
    rm -f "$SETTINGS_TMP"
    SETTINGS_TMP=""
    return 2
  fi
  if cmp -s "$SETTINGS_TMP" "$target"; then
    rm -f "$SETTINGS_TMP"
    SETTINGS_TMP=""
    return 1
  fi
  if ! mv "$SETTINGS_TMP" "$target"; then
    rm -f "$SETTINGS_TMP"
    SETTINGS_TMP=""
    return 2
  fi
  SETTINGS_TMP=""
  return 0
}
