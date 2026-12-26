package codex

import (
	"bytes"
	"slices"
	"strings"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/record"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/value"
)

// LineFolders is the folders that a line names, each as a path or as a file:
// address. r is the line's neutral record. It is the one rule for excludePaths:
// Capture and redact.Store both go by it, so that a session that the store
// leaves out is one that Capture knows as excluded.
//
// The folders the line has in its own fields count beside its record's, which
// has none for an agent without an adapter, a line the adapter panicked on, the
// history a file copies from its parent and an address that cannot be decoded.
func LineFolders(line any, r record.Record) []string {
	l := value.Object(line)
	payload := value.Object(l["payload"])
	folders := []string{r.Cwd, value.Str(l, "cwd"), value.Str(payload, "cwd"), value.Str(value.Object(payload["item"]), "cwd")}
	for _, e := range r.Events {
		if e.Action == nil || e.Action.Canonical == nil || e.Action.Canonical.ShellCommand == nil {
			continue
		}
		// A plain path is the record's when it is a whole one.
		for _, key := range []string{"workdir", "working_directory"} {
			if dir := value.Str(e.Action.Arguments, key); len(dir) >= 5 && strings.EqualFold(dir[:5], "file:") {
				folders = append(folders, dir)
			}
		}
	}
	out := folders[:0]
	for _, dir := range folders {
		if dir != "" && !slices.Contains(out, dir) {
			out = append(out, dir)
		}
	}
	return out
}

// folderKeys are the names under which LineFolders finds a folder.
var folderKeys = [][]byte{[]byte("cwd"), []byte("workdir"), []byte("working_directory")}

// namesFolder reports whether LineFolders can find a folder in the line, to
// decode only those lines.
func namesFolder(text []byte) bool {
	for _, key := range folderKeys {
		if bytes.Contains(text, key) {
			return true
		}
	}
	return false
}

// foldersOf is LineFolders of a decoded line of a rollout. A line that the
// adapter panics on still has the folders of its own fields.
func foldersOf(seq int, line session.Doc) []string {
	return LineFolders(line, func() (r record.Record) {
		defer func() {
			if recover() != nil {
				r = record.Record{}
			}
		}()
		return Decode(seq, line)
	}())
}
