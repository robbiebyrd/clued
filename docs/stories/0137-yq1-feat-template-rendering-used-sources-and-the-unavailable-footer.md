---
id: 0137-yq1
title: Template rendering, used sources and the unavailable footer
purpose: A template gets exactly the context it names, within its size, and says what is missing.
type: feat
status: complete
priority: "3"
effort: L
created: "2026-12-15T19:16:33.844Z"
updated: "2026-12-15T21:16:30.768Z"
started: "2026-12-15T20:23:51.740Z"
completed: "2026-12-15T21:16:30.768Z"
tags:
  - context
  - templates
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 8
links:
  repo:
    remote: https://github.com/robbiebyrd/clued.git
    files:
      - mind-palace/collect/ctxtmpl/uses.go
      - mind-palace/collect/ctxtmpl/render.go
      - mind-palace/collect/ctxtmpl/uses_test.go
      - mind-palace/collect/ctxtmpl/render_test.go
  stories:
    - ["0130-9ob", "depends"]
    - ["0136-u1j", "depends"]
  plans:
    - ["0014-tqk", "included", ["3.2"]]
    - ["0013-r1f", "included"]
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
  "4":
    status: complete
  "5":
    status: complete
---

# Template rendering, used sources and the unavailable footer

## Problem Statement

Only the sources a template uses should be collected, and the output must stay inside its limit without hiding that something was unavailable.

This is section 3.2 of plan 0014-tqk, which holds the exact types and signatures to build and the constraints every story shares.

## Steps

### 1: Write the failing tests

`TestUses`, a table: `{{.Git.Branch}}` gives Git; `{{with .Git}}{{.Branch}}{{end}}` gives Git only; `{{range .Plans.Items}}{{$.PR.Title}}{{end}}` gives Plans and PR; a field inside `if`, a pipeline argument and a variable declaration are found; `{{template "x" .}}`, `{{printf "%v" .}}` and `{{$x := .}}` give all sources; `sources:` wins. `TestUnknownSource`: `{{range .Records.Items}}x{{end}}` renders nothing and lists `records` as unavailable. `TestFooter`: exact text `[context unavailable: pr (timeout), session (unauthorized)]`, absent for `Disabled` sources and with `HandlesUnavailable`. `TestSections`: data holding a line `=== PLANS ===` does not start a section. `TestCap`: with sections as `Report.Capped`; without, cut at a line break and marked; the result is at most `MaxChars` bytes, valid UTF-8, and the footer is intact. `TestRunaway`: a template printing without end stops at 1 MiB with an error; one looping without output returns at the context deadline. `TestMissingVarIsEmpty`.

### 2: Run the new tests and see them fail

They fail to compile or on the named assertions, not on setup.

`go test ./collect/ctxtmpl/`

### 3: Implement

Root is a `map[string]any` keyed by field, with `Vars` as `map[string]string`; an unknown root name gets a map holding `State` and `Error`. Functions: those of `render/render.go` (export them as `render.Funcs()`), plus `head n s` (lines), `trunc n s` (runes), `default d v`, `age t`, `indent s` (two spaces per line), `rfc3339 t`, `section name`. `section` writes a marker holding a random nonce made for this render, and the output is split on it.

### 4: Run the tests and see them pass

`go test -race ./collect/ctxtmpl/ ./render/`

### 5: Commit

`git commit -s -m "context: render templates over the collected data"`

## Acceptance Criteria

- [x] Used sources are found from the template, and all count as used when that cannot be told
- [x] Unavailable sources are named in a footer that trimming never removes; disabled ones are not
- [x] A README holding a line `=== PLANS ===` does not start a section
- [x] A template naming a source this version does not know still renders
- [x] Endless output stops at 1 MiB, and rendering returns at its deadline
- [x] VERIFY: `cd mind-palace && go test -race ./collect/ctxtmpl/ ./render/`

## Files

- `mind-palace/collect/ctxtmpl/uses.go` - new
- `mind-palace/collect/ctxtmpl/render.go` - new
- `mind-palace/collect/ctxtmpl/uses_test.go` - tests
- `mind-palace/collect/ctxtmpl/render_test.go` - tests

## Work Log
