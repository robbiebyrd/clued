package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
	"github.com/robbiebyrd/clued/mind-palace/session/exclusion"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

// In local mode too, a backfill leaves out what only a hook event put into an
// excluded folder: a marker of the daemon says it, or an event that waits.
func TestALocalBackfillAsksTheMarker(t *testing.T) {
	const id = "01a2b000-0000-7000-8000-000000000001" // codexFolder's
	marked := `{"version":1,"rules":"` + exclusion.RulesHash([]string{"/secret"}) + `","folders":["/secret"]}`
	for name, c := range map[string]struct {
		codex, marker bool
		text, want    string
	}{
		"a marker":                       {marker: true, text: marked, want: "sessions:0 left_out:1 untold:<nil> stopped:0"},
		"an event that waits":            {text: `{"session_id":"` + id + `","cwd":"/secret"}`, want: "sessions:0 left_out:1 untold:<nil> stopped:0"},
		"an event from elsewhere":        {text: `{"session_id":"` + id + `","cwd":"/work"}`, want: "sessions:1 left_out:0 untold:<nil> stopped:0"},
		"none can be read":               {marker: true, want: "sessions:0 left_out:0 untold:1 stopped:0"},
		"Codex, a marker":                {codex: true, marker: true, text: marked, want: "sessions:0 left_out:1 untold:<nil> stopped:0"},
		"Codex, an event that waits":     {codex: true, text: `{"clued_agent":"codex","session_id":"` + id + `","cwd":"/work","tool_name":"Bash","tool_input":{"command":"ls","workdir":"/secret"}}`, want: "sessions:0 left_out:1 untold:<nil> stopped:0"},
		"Codex, an event from elsewhere": {codex: true, text: `{"clued_agent":"codex","session_id":"` + id + `","cwd":"/work"}`, want: "sessions:1 left_out:0 untold:<nil> stopped:0"},
		"Codex, none can be read":        {codex: true, marker: true, want: "sessions:1 left_out:0 untold:<nil> stopped:1"},
	} {
		t.Run(name, func(t *testing.T) {
			projects, _ := sessionEnv(t, memsession.New())
			codexFolder(t)
			config := filepath.Join(t.TempDir(), "config.json")
			write := func(path, text string) {
				t.Helper()
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			write(config, `{"excludePaths":["/secret"]}`)
			write(filepath.Join(projects, "-work", id+".jsonl"), `{"type":"user","cwd":"/work"}`+"\n")
			path := exclusion.MarkerPath(filepath.Join(filepath.Dir(config), exclusion.DirName), id)
			args := []string{"backfill"}
			if c.codex {
				path = exclusion.CodexMarkerPath(filepath.Dir(path), id)
				args = append(args, "--codex")
			}
			switch {
			case !c.marker:
				write(os.Getenv("CLUED_WAL_PATH"), c.text+"\n")
			case c.text != "":
				write(path, c.text)
			default:
				if err := os.MkdirAll(path, 0o700); err != nil { // no file
					t.Fatal(err)
				}
			}
			r := runSessionConfig(t, config, args...)
			var out struct{ Result map[string]any }
			if err := json.Unmarshal([]byte(r.stdout), &out); err != nil || r.code != 0 {
				t.Fatalf("backfill: %+v", r)
			}
			res := out.Result
			stopped, _ := res["stopped"].([]any)
			for _, s := range stopped {
				if reason := s.(map[string]any)["reason"]; reason != codex.Unreadable {
					t.Errorf("reason = %v", reason)
				}
			}
			if got := fmt.Sprintf("sessions:%v left_out:%v untold:%v stopped:%d", res["sessions"], res["left_out"], res["untold"], len(stopped)); got != c.want {
				t.Errorf("%s, want %s", got, c.want)
			}
		})
	}
}
