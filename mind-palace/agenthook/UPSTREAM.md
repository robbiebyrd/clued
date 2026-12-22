# Upstream

Adapted from github.com/speakeasy-api/agenthooks v0.7.7, Copyright (c) 2026
Speakeasy, MIT licence (`LICENSE.agenthooks`, verbatim from upstream).

## Files taken

| Here | Upstream |
|---|---|
| `detach.go` | `detach.go` (`startDetachedSelf`) |
| `detach_unix.go` | `detach_unix.go` |
| `detach_windows.go` | `detach_windows.go` |

## What changed

- `DetachSelf` takes the payload as bytes, writes it through a pipe before
  returning, sends the child's output to the null device (upstream: a log in
  the temp dir) and drops the `--async` flag handling and the Codex launch
  context and MCP warm-up flags.

## Original files

Clued's own code, not copied (no attribution header): `adapter.go`,
`budget.go`, `dispatch.go`, `event.go`, `projection.go`, `registry.go`, `response.go`, `shellscan.go`, `warmroot.go`, `adapters/adapters.go`, `agenthooktest/suite.go`.
