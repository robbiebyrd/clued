package codex

import (
	"bytes"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	agenthook "github.com/robbiebyrd/clued/mind-palace/agenthook/codex"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/record"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/value"
)

// LineFolders is the folders that a line names, each as a whole path or as a
// file: address. r is the line's neutral record. It is the one rule for
// excludePaths: Capture and redact.Store both go by it, so that a session that
// the store leaves out is one that Capture knows as excluded.
//
// The folders the line has in its own fields count beside its record's, which
// has none for an agent without an adapter, a line the adapter panicked on, the
// history a file copies from its parent and an address that cannot be decoded.
//
// A folder that is no whole path is below base, the folder that the session is
// in at that line: Codex joins the workdir of a command to the turn's cwd, by
// the names alone (core/src/tools/handlers/unified_exec.rs, utils/path-uri).
// Versions before that took "~" for the home folder, so it stands for both. base
// is the folder that is sent with the line, so both callers have the same one:
// Capture's is Cursor.Cwd, the store's is the line's Cwd. known is false when a
// folder is meant that cannot be told, because base is not known or no whole path
// either, or because a command names its environment and no whole path: an
// environment has a folder of its own, which only a world_state line before this
// one says. It can be an excluded one, and a caller has to take it for that.
func LineFolders(line any, r record.Record, base string) (folders []string, known bool) {
	known = true
	add := func(dir, base string) {
		if dir == "" {
			return
		}
		whole := wholePaths(base, dir)
		known = known && len(whole) > 0
		for _, dir := range whole {
			if !slices.Contains(folders, dir) {
				folders = append(folders, dir)
			}
		}
	}
	l := value.Object(line)
	payload := value.Object(l["payload"])
	for _, dir := range []string{r.Cwd, value.Str(l, "cwd"), value.Str(payload, "cwd"),
		value.Str(value.Object(payload["item"]), "cwd"), value.Str(value.Object(payload["thread_settings"]), "cwd")} {
		add(dir, base)
	}
	for _, e := range value.Object(value.Object(value.Object(payload["state"])["environments"])["environments"]) {
		add(value.Str(value.Object(e), "cwd"), base)
	}
	for _, e := range r.Events {
		if e.Action == nil || e.Action.Canonical == nil || e.Action.Canonical.ShellCommand == nil {
			continue
		}
		from := base
		workdir, directory := value.Str(e.Action.Arguments, "workdir"), value.Str(e.Action.Arguments, "working_directory")
		if value.Str(e.Action.Arguments, "environment_id") != "" {
			from = ""
			known = known && workdir+directory != ""
		}
		add(workdir, from)
		add(directory, from)
	}
	return folders, known
}

// TurnFolder is the folder that the line says its turn is in, the base for the lines
// after it; "" for a line that says none.
func TurnFolder(line any) string {
	l := value.Object(line)
	if value.Str(l, "type") != "turn_context" {
		return ""
	}
	return value.Str(value.Object(l["payload"]), "cwd")
}

// EventFolders is LineFolders for a hook event of Codex: the folder it came from,
// and the one that its command was started in.
func EventFolders(event session.Doc) (folders []string, known bool) {
	r := record.Record{Cwd: value.Str(event, "cwd")}
	if agenthook.RunsCommand(value.Str(event, "tool_name")) {
		r.Events = []record.Event{{Action: &record.Action{Arguments: value.Object(event["tool_input"]),
			Canonical: &record.Canonical{ShellCommand: &record.ShellCommand{}}}}}
	}
	return LineFolders(nil, r, r.Cwd)
}

// wholePaths is the whole paths that dir can stand for in the folder base, none
// when that cannot be told. An address stays as it is.
func wholePaths(base, dir string) []string {
	if value.IsAddress(dir) || onWindows(dir) {
		return []string{dir}
	}
	base, ok := value.Folder(base)
	windows := ok && (onWindows(base) || strings.HasPrefix(base, "//"))
	if windows {
		base, dir = strings.ReplaceAll(base, `\`, "/"), strings.ReplaceAll(dir, `\`, "/")
	}
	switch {
	case path.IsAbs(dir) && windows && base[1] == ':': // in the drive of base
		return []string{dir, base[:2] + dir}
	case path.IsAbs(dir):
		return []string{dir}
	case !ok || !windows && !path.IsAbs(base), windows && len(dir) > 1 && dir[1] == ':': // C:sub is below the drive's own folder
		return nil
	}
	joined := path.Join(base, dir)
	if strings.HasPrefix(base, "//") { // a share
		joined = "/" + joined
	}
	out := []string{joined}
	if slices.Contains(strings.Split(dir, "/"), "..") {
		// Codex takes ".." from the names. Where the system does it, it leads out
		// of the folder that a symlink stands for.
		out = append(out, base+"/"+dir)
	}
	if below, is := strings.CutPrefix(dir+"/", "~/"); is {
		if home, err := os.UserHomeDir(); err == nil {
			out = append(out, path.Join(filepath.ToSlash(home), below))
		}
	}
	return out
}

// onWindows reports whether p is a whole path of Windows.
func onWindows(p string) bool {
	return strings.HasPrefix(p, `\\`) || len(p) > 2 && p[1] == ':' && (p[2] == '\\' || p[2] == '/')
}

// folderKeys are the names by which LineFolders finds a folder, or that one is
// meant, and how the escape of a character of theirs begins (a small letter or
// "_", from 5f to 7a): a name with one is no text to search for. The common
// escapes, those of controls and of <, > and &, begin otherwise.
var folderKeys = [][]byte{[]byte("cwd"), []byte("workdir"), []byte("working_directory"), []byte("environment_id"),
	[]byte(`\u005`), []byte(`\u006`), []byte(`\u007`)}

// namesFolder reports whether LineFolders can find a folder in the line, to
// decode only those lines.
func namesFolder(text []byte) bool {
	return slices.ContainsFunc(folderKeys, func(key []byte) bool { return bytes.Contains(text, key) })
}

// foldersOf is LineFolders of a decoded line of a rollout. A line that the
// adapter panics on still has the folders of its own fields.
func foldersOf(seq int, line session.Doc, base string) ([]string, bool) {
	return LineFolders(line, func() (r record.Record) {
		defer func() {
			if recover() != nil {
				r = record.Record{}
			}
		}()
		return Decode(seq, line)
	}(), base)
}
