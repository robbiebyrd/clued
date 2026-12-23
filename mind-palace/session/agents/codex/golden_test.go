package codex_test

import (
	"crypto/sha256"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/agentlinetest"
)

var update = flag.Bool("update", false, "rewrite testdata/golden from the adapter's records")

// TestGoldenRecords compares the record of every line with the golden of its
// file (-update accepts the new records).
func TestGoldenRecords(t *testing.T) {
	files := map[string][]fixtureLine{"synthetic": synthetic(t)}
	for name := range rollouts {
		files[name] = recorded(t, name)
	}
	for name, lines := range files {
		t.Run(name, func(t *testing.T) {
			var got strings.Builder
			for _, l := range lines {
				r := agentline.Decode(session.AgentCodex, l.seq, l.line)
				if err := agentlinetest.Validate(r); err != nil {
					t.Errorf("%s: %v", l.name, err)
				}
				if len(r.Notes) > 0 && name != "synthetic" {
					t.Errorf("%s: a recorded line has the notes %q", l.name, r.Notes)
				}
				fmt.Fprintf(&got, "%s\n    %s\n", l.name, shorten(jsonText(t, r)))
				for _, note := range r.Notes {
					fmt.Fprintf(&got, "    note: %s\n", note)
				}
			}
			path := filepath.Join("testdata", "golden", name+".txt")
			if *update {
				if err := os.WriteFile(path, []byte(got.String()), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("%v (run with -update to create it)", err)
			}
			wantLines, gotLines := strings.Split(string(want), "\n"), strings.Split(got.String(), "\n")
			for i := range max(len(wantLines), len(gotLines)) {
				var w, g string
				if i < len(wantLines) {
					w = wantLines[i]
				}
				if i < len(gotLines) {
					g = gotLines[i]
				}
				if w != g {
					t.Fatalf("line %d of %s (run with -update to accept it)\n got %s\nwant %s", i+1, path, g, w)
				}
			}
		})
	}
	golden, err := filepath.Glob(filepath.Join("testdata", "golden", "*"))
	if err != nil || len(golden) != len(files) {
		t.Errorf("%d golden files for %d fixture files (%v)", len(golden), len(files), err)
	}
	recordings, err := filepath.Glob(filepath.Join("testdata", "rollouts", "*", "*.jsonl"))
	if err != nil || len(recordings) != len(rollouts) {
		t.Errorf("%d recordings, %d of them tested (%v)", len(recordings), len(rollouts), err)
	}
}

// shorten cuts a record that holds a very long text, with its size and hash.
func shorten(s string) string {
	const limit = 2500
	if len(s) <= limit {
		return s
	}
	return fmt.Sprintf("%s… (%d bytes, sha256 %x)", strings.ToValidUTF8(s[:300], ""), len(s), sha256.Sum256([]byte(s)))
}
