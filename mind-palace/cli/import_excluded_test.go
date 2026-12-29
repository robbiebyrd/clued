package cli

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/internal/realpath"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/exclusion"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

// importModes run a test in local mode and through the client of remote mode. st is
// what the import writes to, or what the server has.
func importModes(t *testing.T, run func(t *testing.T, st session.Store)) {
	for mode, env := range map[string]func(*testing.T, session.Store){
		"local":  func(t *testing.T, st session.Store) { sessionEnv(t, st) },
		"remote": func(t *testing.T, st session.Store) { remoteEnv(t, st) },
	} {
		t.Run(mode, func(t *testing.T) {
			st := memsession.New()
			env(t, st)
			run(t, st)
		})
	}
}

func excludeConfig(t *testing.T, patterns ...string) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"excludePaths": patterns})
	if err != nil {
		t.Fatal(err)
	}
	return writeIn(t, filepath.Join(t.TempDir(), "config.json"), string(raw))
}

func writeIn(t *testing.T, path, text string) string {
	t.Helper()
	if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(text), 0o600)); err != nil {
		t.Fatal(err)
	}
	return path
}

// aSession is a session.json of the session with everything that import stores. more
// has a place for each list, and "session" for more fields of the record.
func aSession(id string, more map[string]string) string {
	with := func(list, own string) string {
		if more[list] != "" {
			return own + "," + more[list]
		}
		return own
	}
	return `{"format":"clued-session/1",` +
		`"blobs":[{"blob_type":"tool-result","name":"r","content":"x","encoding":"utf8"}],` +
		`"hook_events":[` + with("hook_events", `{"hook_event_name":"Stop","cwd":"/work"}`) + `],` +
		`"session":{` + with("session", `"session_id":"`+id+`","cwd":"/work","project_path":"/work"`) + `},` +
		`"subagent_lines":[` + with("subagent_lines", `{"seq":0,"subagent_id":"a","line":{"type":"user","cwd":"/work"}}`) + `],` +
		`"transcript_lines":[` + with("transcript_lines", `{"seq":0,"line":{"type":"user","cwd":"/work"}}`) + `]}`
}

// sessionsZip is a zip of the sessions, each an id and its session.json.
func sessionsZip(t *testing.T, sessions ...[2]string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "in.zip")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for _, s := range sessions {
		w, err := zw.Create(s[0] + "/session.json")
		if err == nil {
			_, err = w.Write([]byte(s[1]))
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(zw.Close(), f.Close()); err != nil {
		t.Fatal(err)
	}
	return path
}

// heldOf is how many documents of the session the store has, of any account.
func heldOf(t *testing.T, st session.Store, id string) string {
	t.Helper()
	ctx := context.Background()
	records := 0
	for _, account := range []string{testAccount, "another"} {
		if _, err := st.GetSession(ctx, account, id); err == nil {
			records++
		} else if !errors.Is(err, session.ErrNotFound) {
			t.Fatal(err)
		}
	}
	out := fmt.Sprintf("records:%d", records)
	for _, collection := range []string{"transcript_lines", "subagent_lines", "blobs", "hook_events"} {
		docs, err := st.Unenriched(ctx, collection, "none", 0)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, d := range docs {
			if of, _ := d.String("session_id"); of == id {
				n++
			}
		}
		out += fmt.Sprintf(" %s:%d", collection, n)
	}
	return out
}

const (
	heldNone = "records:0 transcript_lines:0 subagent_lines:0 blobs:0 hook_events:0"
	heldFull = "records:1 transcript_lines:1 subagent_lines:1 blobs:1 hook_events:1"
)

// imported is the result of an import that reports no error.
func imported(t *testing.T, r run) map[string]any {
	t.Helper()
	var out struct {
		OK     bool
		Result map[string]any
	}
	if err := json.Unmarshal([]byte(r.stdout), &out); err != nil || r.code != 0 || !out.OK {
		t.Fatalf("import: %+v (%v)", r, err)
	}
	return out.Result
}

// wantCounts checks the whole result, and that stderr has one line for left_out only.
func wantCounts(t *testing.T, r run, sessions []any, each, leftOut int) {
	t.Helper()
	want := map[string]any{"sessions": sessions}
	for _, name := range []string{"lines", "subagent_lines", "blobs", "hook_events"} {
		want[name] = float64(each)
	}
	if leftOut > 0 {
		want["left_out"] = float64(leftOut)
	}
	if got := imported(t, r); !reflect.DeepEqual(got, want) {
		t.Errorf("result = %v, want %v", got, want)
	}
	if n := strings.Count(r.stderr, "\n"); n != min(leftOut, 1) || leftOut > 0 && !strings.Contains(r.stderr, "left out") {
		t.Errorf("stderr = %q", r.stderr)
	}
	if strings.Contains(r.stdout+r.stderr, "secret") {
		t.Errorf("the output names the excluded folder: %+v", r)
	}
}

// Nothing of a session that was in an excluded folder is stored, its record included,
// and it is counted. The other sessions of the zip are imported.
func TestImportLeavesOutAnExcludedSessionOfAZip(t *testing.T) {
	const codexSession = `"agent":"codex"`
	for name, more := range map[string]map[string]string{
		"the folder of its record":     {"session": `"cwd":"/secret/client"`},
		"the project of its record":    {"session": `"project_path":"/secret/client"`},
		"a later line":                 {"transcript_lines": `{"seq":1,"line":{"type":"user","cwd":"/secret/client"}}`},
		"only a line of a subagent":    {"subagent_lines": `{"seq":1,"subagent_id":"a","line":{"type":"user","cwd":"/secret/client"}}`},
		"only a hook event":            {"hook_events": `{"hook_event_name":"Stop","cwd":"/secret/client"}`},
		"the payload of a Codex line":  {"session": codexSession, "transcript_lines": `{"seq":1,"agent":"codex","line":{"type":"turn_context","payload":{"cwd":"/secret/client"}}}`},
		"a Codex line of a subagent":   {"session": codexSession, "subagent_lines": `{"seq":1,"subagent_id":"a","agent":"codex","line":{"type":"turn_context","payload":{"cwd":"/secret/client"}}}`},
		"the folder of a Codex event":  {"session": codexSession, "hook_events": `{"hook_event_name":"PreToolUse","clued_agent":"codex","cwd":"/work","tool_name":"Bash","tool_input":{"command":"ls","workdir":"/secret/client"}}`},
		"a file: address":              {"transcript_lines": `{"seq":1,"line":{"type":"user","cwd":"file:///secret/client"}}`},
		"an address of another system": {"transcript_lines": `{"seq":1,"line":{"type":"user","cwd":"file:nowhere"}}`},
	} {
		t.Run(name, func(t *testing.T) {
			importModes(t, func(t *testing.T, st session.Store) {
				path := sessionsZip(t, [2]string{"a", aSession("a", more)}, [2]string{"b", aSession("b", nil)})
				r := runSessionConfig(t, excludeConfig(t, "/secret"), "import", path)
				if got := heldOf(t, st, "a"); got != heldNone {
					t.Errorf("of the excluded session is stored: %s", got)
				}
				if got := heldOf(t, st, "b"); got != heldFull {
					t.Errorf("of the other session is stored: %s", got)
				}
				wantCounts(t, r, []any{"b"}, 1, 1)
			})
		})
	}
}

// Codex joins the folder of a command to that of its turn, which is not the session's.
func TestImportJudgesACommandOfCodexInTheFolderOfItsTurn(t *testing.T) {
	const turn = `{"seq":%d,%s"agent":"codex","line":{"type":"turn_context","payload":{"cwd":"%s"}}}`
	const command = `{"seq":%d,%s"agent":"codex","line":{"type":"response_item","payload":{"type":"function_call","name":"exec_command","call_id":"c","arguments":"{\"cmd\":\"ls\",\"workdir\":\"client\"}"}}}`
	for list, sub := range map[string]string{"transcript_lines": "", "subagent_lines": `"subagent_id":"a",`} {
		for folder, held := range map[string]string{"/secret": heldNone, "/open": "records:1"} {
			st := memsession.New()
			sessionEnv(t, st)
			lines := fmt.Sprintf(turn+","+command, 1, sub, folder, 2, sub)
			r := runSessionConfig(t, excludeConfig(t, "/secret/client"), "import",
				sessionsZip(t, [2]string{"a", aSession("a", map[string]string{"session": `"agent":"codex"`, list: lines})}))
			if got := heldOf(t, st, "a"); !strings.HasPrefix(got, held) {
				t.Errorf("%s, a turn in %s: %s, %+v", list, folder, got, r)
			}
		}
	}
}

func TestImportLeavesOutAnExcludedJSONL(t *testing.T) {
	const outside = `{"type":"user","sessionId":"a","cwd":"/work"}` + "\n"
	const inside = `{"type":"user","sessionId":"a","cwd":"/secret/client"}` + "\n"
	for name, text := range map[string]string{"the first line": inside + outside, "the second line": outside + inside + outside} {
		t.Run(name, func(t *testing.T) {
			importModes(t, func(t *testing.T, st session.Store) {
				path := writeIn(t, filepath.Join(t.TempDir(), "a.jsonl"), text)
				r := runSessionConfig(t, excludeConfig(t, "/secret"), "import", path)
				if got := heldOf(t, st, "a"); got != heldNone {
					t.Errorf("stored: %s", got)
				}
				wantCounts(t, r, []any{}, 0, 1)
			})
		})
	}
}

// What only a hook event said is in the marker of the session, or in the event while
// it waits. A marker that cannot be read stores nothing, and the others go on.
func TestImportAsksTheMarker(t *testing.T) {
	const id = "01a2b000-0000-7000-8000-000000000001"
	marked := `{"version":1,"rules":"` + exclusion.RulesHash([]string{"/secret"}) + `","folders":["/secret"]}`
	for name, c := range map[string]struct {
		codex, marker, jsonl bool
		text                 string
		want                 string // "" taken, else left or failed
	}{
		"a marker":                      {marker: true, text: marked, want: "left"},
		"an event that waits":           {text: `{"session_id":"` + id + `","cwd":"/secret"}`, want: "left"},
		"an event from elsewhere":       {text: `{"session_id":"` + id + `","cwd":"/work"}`},
		"none can be read":              {marker: true, want: "failed"},
		"JSONL, a marker":               {jsonl: true, marker: true, text: marked, want: "left"},
		"JSONL, none can be read":       {jsonl: true, marker: true, want: "failed"},
		"Codex, a marker":               {codex: true, marker: true, text: marked, want: "left"},
		"Codex, an event that waits":    {codex: true, text: `{"clued_agent":"codex","session_id":"` + id + `","cwd":"/work","tool_name":"Bash","tool_input":{"command":"ls","workdir":"/secret"}}`, want: "left"},
		"Codex, none can be read":       {codex: true, marker: true, want: "failed"},
		"Codex, of a zip without agent": {codex: true, marker: true, text: marked, want: "left"},
	} {
		t.Run(name, func(t *testing.T) {
			importModes(t, func(t *testing.T, st session.Store) {
				config := excludeConfig(t, "/secret")
				dir := filepath.Join(filepath.Dir(config), exclusion.DirName)
				marker, more := exclusion.MarkerPath(dir, id), map[string]string{}
				if c.codex {
					marker = exclusion.CodexMarkerPath(dir, id)
					if !strings.Contains(name, "without agent") {
						more["session"] = `"agent":"codex"`
					}
				}
				switch {
				case !c.marker:
					writeIn(t, os.Getenv("CLUED_WAL_PATH"), c.text+"\n")
				case c.text != "":
					writeIn(t, marker, c.text)
				default:
					if err := os.MkdirAll(marker, 0o700); err != nil { // no file
						t.Fatal(err)
					}
				}
				path := sessionsZip(t, [2]string{id, aSession(id, more)}, [2]string{"z", aSession("z", nil)})
				others, each := []any{"z"}, 1
				if c.jsonl {
					path = writeIn(t, filepath.Join(t.TempDir(), id+".jsonl"), `{"type":"user","cwd":"/work"}`+"\n")
					others, each = []any{}, 0
				}
				r := runSessionConfig(t, config, "import", path)
				held := heldOf(t, st, id)
				if (held == heldNone) != (c.want != "") {
					t.Errorf("stored: %s", held)
				}
				switch {
				case c.want == "":
					wantCounts(t, r, []any{id, "z"}, 2, 0)
				case c.want == "left":
					wantCounts(t, r, others, each, 1)
				case c.jsonl:
					if r.code != 10 || r.stdout != "" || !strings.Contains(r.stderr, "cannot be told") {
						t.Errorf("import = %+v", r)
					}
				default:
					got, _ := importOutcome(t, r)
					if len(got.Failed) != 1 || got.Failed[0].SessionID != id || !strings.Contains(got.Failed[0].Reason, "cannot be told") || !reflect.DeepEqual(got.Sessions, []string{"z"}) {
						t.Errorf("result = %+v", got)
					}
				}
				if strings.Contains(r.stdout+r.stderr, "secret") {
					t.Errorf("the output names the excluded folder: %+v", r)
				}
			})
		})
	}
}

// What is stored of an excluded session stays as it is.
func TestImportLeavesWhatIsStoredOfAnExcludedSession(t *testing.T) {
	importModes(t, func(t *testing.T, st session.Store) {
		imported(t, runSessionConfig(t, excludeConfig(t, "/nowhere"), "import", sessionsZip(t, [2]string{"a", aSession("a", nil)})))
		before, err := st.GetSession(context.Background(), testAccount, "a")
		if err != nil {
			t.Fatal(err)
		}
		more := map[string]string{"session": `"git_branch":"later"`, "transcript_lines": `{"seq":1,"line":{"type":"user","cwd":"/secret"}}`}
		r := runSessionConfig(t, excludeConfig(t, "/secret"), "import", sessionsZip(t, [2]string{"a", aSession("a", more)}))
		wantCounts(t, r, []any{}, 0, 1)
		after, err := st.GetSession(context.Background(), testAccount, "a")
		if err != nil || !reflect.DeepEqual(before, after) || heldOf(t, st, "a") != heldFull {
			t.Errorf("%s, the record was %v and is %v, %v", heldOf(t, st, "a"), before, after, err)
		}
	})
}

// A session that the server holds for another account is left out in the same way,
// also without excludePaths.
func TestImportCountsASessionOfAnotherAccount(t *testing.T) {
	st := memsession.New()
	remoteEnv(t, st)
	if err := st.UpsertSession(context.Background(), session.Session{SessionID: "a", AccountID: "another", Cwd: "/work", LastSeen: time.Now()}); err != nil {
		t.Fatal(err)
	}
	r := runSessionConfig(t, writeIn(t, filepath.Join(t.TempDir(), "config.json"), "{}"), "import",
		sessionsZip(t, [2]string{"a", aSession("a", nil)}, [2]string{"b", aSession("b", nil)}))
	wantCounts(t, r, []any{"b"}, 1, 1)
}

// linkedFolders is a folder real, and a symlink to it.
func linkedFolders(t *testing.T) (real, link string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	real, link = filepath.Join(base, "real"), filepath.Join(base, "link")
	if err := errors.Join(os.Mkdir(real, 0o700), os.Symlink(real, link)); err != nil {
		t.Fatal(err)
	}
	return real, link
}

// thisHost is the name that a session of this machine has in a zip.
func thisHost(t *testing.T) string {
	t.Helper()
	name, err := os.Hostname()
	if err != nil {
		t.Skip(err)
	}
	return name
}

// A symlink of this machine says something only of a session that can be from here.
// For one of another machine the file system is not asked, in the judging and in
// every write.
func TestImportFollowsSymlinksForThisMachineOnly(t *testing.T) {
	for name, c := range map[string]struct {
		host    string
		follows bool
	}{
		"this machine":                    {thisHost(t), true},
		"this machine in another network": {strings.ToUpper(strings.SplitN(thisHost(t), ".", 2)[0]) + ".example", true},
		"no host":                         {"", true},
		"a masked host":                   {"[REDACTED:pattern-1]", true},
		"another machine":                 {"another-" + thisHost(t), false},
	} {
		t.Run(name, func(t *testing.T) {
			importModes(t, func(t *testing.T, st session.Store) {
				real, link := linkedFolders(t)
				defer realpath.Replace(func(dir string) (string, error) {
					if !c.follows && strings.HasPrefix(dir, link+"/") { // link itself is a pattern below
						t.Errorf("the file system is asked for %s", dir)
					}
					return filepath.EvalSymlinks(dir)
				})()
				named := filepath.ToSlash(link) + "/client"
				more := map[string]string{
					"transcript_lines": `{"seq":1,"line":{"type":"user","cwd":"` + named + `"}}`,
					"subagent_lines":   `{"seq":1,"subagent_id":"a","line":{"type":"user","cwd":"` + named + `"}}`,
					"hook_events":      `{"hook_event_name":"Stop","cwd":"` + named + `"}`,
				}
				if c.host != "" {
					more["session"] = `"host":{"hostname":"` + c.host + `"},"cwd":"` + named + `"`
				}
				r := runSessionConfig(t, excludeConfig(t, real), "import", sessionsZip(t, [2]string{"a", aSession("a", more)}))
				if c.follows {
					wantCounts(t, r, []any{}, 0, 1)
				} else {
					imported(t, r)
				}
				if got := heldOf(t, st, "a"); (got == heldNone) != c.follows {
					t.Errorf("stored: %s", got)
				}

				// Its folders still go by their names.
				r = runSessionConfig(t, excludeConfig(t, link), "import", sessionsZip(t, [2]string{"n", aSession("n", more)}))
				wantCounts(t, r, []any{}, 0, 1)
			})
		})
	}
}

// A file can name any host, so no folder on the network is asked for, also when the
// file says that it is from here. Such a folder goes by its name.
func TestImportNeverAsksForAFolderOnTheNetwork(t *testing.T) {
	const folder = "file://server/share/client"
	more := map[string]string{
		"session":          `"host":{"hostname":"` + thisHost(t) + `"},"cwd":"` + folder + `","project_path":"` + folder + `"`,
		"transcript_lines": `{"seq":1,"line":{"type":"user","cwd":"` + folder + `"}}`,
		"subagent_lines":   `{"seq":1,"subagent_id":"a","line":{"type":"user","cwd":"` + folder + `"}}`,
		"hook_events":      `{"hook_event_name":"Stop","cwd":"` + folder + `"}`,
	}
	jsonl := writeIn(t, filepath.Join(t.TempDir(), "j.jsonl"), `{"type":"user","cwd":"`+folder+`"}`+"\n")
	importModes(t, func(t *testing.T, st session.Store) {
		defer realpath.Replace(func(dir string) (string, error) {
			if strings.Contains(dir, "server") {
				t.Errorf("the file system is asked for %s", dir)
			}
			return filepath.EvalSymlinks(dir)
		})()
		if got := imported(t, runSessionConfig(t, excludeConfig(t, "/elsewhere"), "import", sessionsZip(t, [2]string{"a", aSession("a", more)}))); got["lines"] != 2.0 || got["subagent_lines"] != 2.0 || got["hook_events"] != 2.0 {
			t.Errorf("result = %v", got)
		}
		imported(t, runSessionConfig(t, excludeConfig(t, "/elsewhere"), "import", jsonl))
		if got := heldOf(t, st, "j"); !strings.HasPrefix(got, "records:1 transcript_lines:1") {
			t.Errorf("of the JSONL is stored: %s", got)
		}
		defer realpath.Replace(filepath.EvalSymlinks)() // the pattern is the user's
		wantCounts(t, runSessionConfig(t, excludeConfig(t, "//server/share"), "import", sessionsZip(t, [2]string{"n", aSession("n", more)})), []any{}, 0, 1)
	})
}

// A folder whose file system does not answer stores nothing, and names nothing.
func TestImportOfAFolderThatCannotBeTold(t *testing.T) {
	for _, jsonl := range []bool{false, true} {
		importModes(t, func(t *testing.T, st session.Store) {
			_, link := linkedFolders(t)
			gone := make(chan struct{})
			restore := realpath.Replace(func(dir string) (string, error) {
				if strings.HasPrefix(dir, link) {
					<-gone
				}
				return filepath.EvalSymlinks(dir)
			})
			t.Cleanup(func() { close(gone); restore() })
			line := `{"type":"user","cwd":"` + filepath.ToSlash(link) + `/x"}`
			path := sessionsZip(t, [2]string{"a", aSession("a", map[string]string{"transcript_lines": `{"seq":1,"line":` + line + `}`})}, [2]string{"b", aSession("b", nil)})
			if jsonl {
				path = writeIn(t, filepath.Join(t.TempDir(), "a.jsonl"), `{"type":"user","cwd":"/work"}`+"\n"+line+"\n")
			}
			r := runSessionConfig(t, excludeConfig(t, "/secret"), "import", path)
			if got := heldOf(t, st, "a"); got != heldNone {
				t.Errorf("stored: %s", got)
			}
			if r.code != 10 || !strings.Contains(r.stderr, "cannot be told") || strings.Contains(r.stdout+r.stderr, link) || strings.Contains(r.stdout+r.stderr, "secret") {
				t.Errorf("import = %+v", r)
			}
			if !jsonl {
				if got, _ := importOutcome(t, r); len(got.Failed) != 1 || got.Failed[0].SessionID != "a" || !reflect.DeepEqual(got.Sessions, []string{"b"}) {
					t.Errorf("result = %+v", got)
				}
			}
		})
	}
}
