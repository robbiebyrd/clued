package codex

import (
	"errors"
	"fmt"
	"strings"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
)

// ParsePatch reads Codex's apply_patch format (`*** Begin Patch` … `*** End
// Patch`) into one FileOp per file, in order. Paths are returned as written,
// unvalidated. Add gives op write with New = the added lines, each ended by a
// newline; Update gives op edit with Hunks; Delete gives op delete; a
// `*** Move to:` under an update gives op move (From the old path, Path the new).
// On a parse error it returns the operations read so far with the error.
// An `*** Environment ID:` line after `*** Begin Patch` is skipped.
// A context line between two changes splits the hunk in two, the context
// ending the first and starting the second.
func ParsePatch(patch string) ([]agenthook.FileOp, error) {
	lines := strings.Split(strings.ReplaceAll(patch, "\r\n", "\n"), "\n")
	i := 0
	for i < len(lines) && strings.TrimSpace(lines[i]) != "*** Begin Patch" {
		i++
	}
	if i == len(lines) {
		return nil, errors.New("patch: no *** Begin Patch")
	}
	// Where several environments are attached, the next line names one
	// (apply-patch/src/streaming_parser.rs). An empty name is an error there
	// and, as any other line, here.
	if i+1 < len(lines) {
		id, named := strings.CutPrefix(strings.TrimSpace(lines[i+1]), "*** Environment ID:")
		if named && strings.TrimSpace(id) != "" {
			i++
		}
	}
	var ops []agenthook.FileOp
	var cur *agenthook.FileOp
	var added []string
	var h *agenthook.Hunk
	var pending []string // context since the hunk's last change
	flushHunk := func() {
		if h != nil && (len(h.Removed) > 0 || len(h.Added) > 0) {
			h.After = pending
			cur.Hunks = append(cur.Hunks, *h)
		}
		h, pending = nil, nil
	}
	flushFile := func() {
		if cur == nil {
			return
		}
		flushHunk()
		if cur.Op == agenthook.OpWrite && len(added) > 0 {
			cur.New = strings.Join(added, "\n") + "\n"
		}
		ops = append(ops, *cur)
		cur, added = nil, nil
	}
	fail := func(err error) ([]agenthook.FileOp, error) {
		flushFile()
		return ops, err
	}
	for n := i + 1; n < len(lines); n++ {
		raw := lines[n]
		l := raw
		// Inside an update hunk a header is only a line that starts with ***
		// in column 0; an indented one is context. Between files Codex trims
		// header lines.
		bodyOpen := cur != nil && (cur.Op == agenthook.OpEdit || cur.Op == agenthook.OpMove) && (h != nil || len(pending) > 0)
		if t := strings.TrimSpace(raw); strings.HasPrefix(t, "*** ") && !bodyOpen {
			l = t
		}
		switch {
		case strings.TrimSpace(l) == "*** End Patch" && (!bodyOpen || strings.HasPrefix(raw, "***")):
			flushFile()
			for _, rest := range lines[n+1:] {
				if strings.TrimSpace(rest) != "" {
					return ops, errors.New("patch: content after *** End Patch")
				}
			}
			return ops, nil
		case strings.HasPrefix(l, "*** Add File: "):
			flushFile()
			cur = &agenthook.FileOp{Path: strings.TrimSpace(strings.TrimPrefix(l, "*** Add File: ")), Op: agenthook.OpWrite}
		case strings.HasPrefix(l, "*** Update File: "):
			flushFile()
			cur = &agenthook.FileOp{Path: strings.TrimSpace(strings.TrimPrefix(l, "*** Update File: ")), Op: agenthook.OpEdit}
		case strings.HasPrefix(l, "*** Delete File: "):
			flushFile()
			cur = &agenthook.FileOp{Path: strings.TrimSpace(strings.TrimPrefix(l, "*** Delete File: ")), Op: agenthook.OpDelete}
		case strings.HasPrefix(l, "*** Move to: "):
			if cur == nil || cur.Op != agenthook.OpEdit {
				return fail(errors.New("patch: *** Move to outside an update"))
			}
			cur.From, cur.Path, cur.Op = cur.Path, strings.TrimSpace(strings.TrimPrefix(l, "*** Move to: ")), agenthook.OpMove
		case strings.HasPrefix(l, "*** End of File"):
		case strings.HasPrefix(l, "@@"):
			if cur == nil {
				return fail(errors.New("patch: hunk outside a file"))
			}
			flushHunk()
		case l == "" && cur != nil && cur.Op != agenthook.OpWrite && h == nil:
			// a blank line between sections
		case cur == nil:
			return fail(fmt.Errorf("patch: line outside a file: %q", l))
		case cur.Op == agenthook.OpWrite:
			if !strings.HasPrefix(l, "+") {
				return fail(fmt.Errorf("patch: add line without +: %q", l))
			}
			added = append(added, l[1:])
		case cur.Op == agenthook.OpDelete:
			return fail(fmt.Errorf("patch: content under a delete: %q", l))
		default:
			if l != "" && !strings.ContainsRune(" +-@", rune(l[0])) {
				// Codex ends the chunk on any other first byte and parses
				// what follows as a header: what this line is cannot be told.
				return fail(fmt.Errorf("patch: unexpected line in a hunk: %q", l))
			}
			if h == nil {
				h = &agenthook.Hunk{}
			}
			body := ""
			if len(l) > 1 {
				body = l[1:]
			}
			switch {
			case strings.HasPrefix(l, "-"), strings.HasPrefix(l, "+"):
				if len(pending) > 0 && (len(h.Removed) > 0 || len(h.Added) > 0) {
					ctx := pending
					flushHunk()
					h = &agenthook.Hunk{Before: ctx}
				} else if len(pending) > 0 {
					h.Before, pending = pending, nil
				}
				if l[0] == '-' {
					h.Removed = append(h.Removed, body)
				} else {
					h.Added = append(h.Added, body)
				}
			default: // context line (leading space, or a blank line)
				pending = append(pending, body)
			}
		}
	}
	flushFile() // End Patch missing: take what was read
	return ops, errors.New("patch: no *** End Patch")
}
