package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session/exclusion"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
)

// The start of a session removes the old markers in remote mode. In local mode the
// daemon does, and other events do not.
func TestASessionStartRemovesOldMarkers(t *testing.T) {
	for _, c := range []struct {
		name, event string
		remote      bool
		goes        bool
	}{
		{"remote", "SessionStart", true, true},
		{"remote, another event", "PostToolUse", true, false},
		{"local", "SessionStart", false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			url := ""
			if c.remote {
				url = newRelayServer(t, memsession.New()).srv.URL
			}
			config, projects := relayConfig(t, url, relayToken)
			raw, err := os.ReadFile(config)
			if err != nil {
				t.Fatal(err)
			}
			var cfg map[string]any
			if err := json.Unmarshal(raw, &cfg); err != nil {
				t.Fatal(err)
			}
			cfg["excludePaths"] = []string{"/secret"}
			raw, _ = json.Marshal(cfg)
			if err := os.WriteFile(config, raw, 0o600); err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(filepath.Dir(config), exclusion.DirName)
			marker := exclusion.Marker{Path: exclusion.MarkerPath(dir, "old"), Rules: exclusion.RulesHash([]string{"/secret"}), Covers: redact.FolderRule([]string{"/secret"})}
			if err := marker.Keep([]string{"/secret"}, false, 0); err != nil {
				t.Fatal(err)
			}
			own, other := transcript(t, projects, "old", "{}"), transcript(t, projects, "sid-1", `{"type":"user","n":1}`)
			cleaner := exclusion.Cleaner{Dir: dir, ProjectsDir: projects, Waiting: func(func([]byte)) error { return nil }}
			if n, err := cleaner.Run(t.Context()); n != 0 || err != nil {
				t.Fatal(n, err)
			}
			at := time.Now().Add(-31 * 24 * time.Hour)
			if err := os.Remove(own); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(marker.Path, at, at); err != nil {
				t.Fatal(err)
			}
			runRelay(t, config, hookEvent(c.event, "sid-1", other))
			if _, err := os.Lstat(marker.Path); os.IsNotExist(err) != c.goes {
				t.Errorf("the marker: %v, want it to go: %v", err, c.goes)
			}
		})
	}
}
