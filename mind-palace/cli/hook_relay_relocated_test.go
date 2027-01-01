package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A session that is relocated into an excluded folder works there from that line on,
// whatever folder its hooks run in.
func TestASessionRelocatedIntoAnExcludedFolderIsNotSent(t *testing.T) {
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	secrets := folderIn(t, blog, "secrets")
	relocated := func(dir string) string {
		raw, _ := json.Marshal(map[string]any{"type": "relocated", "sessionId": claudeSession, "relocatedCwd": dir})
		return string(raw)
	}
	own := func(t *testing.T) *claudeRelay { return newClaudeRelay(t, excluding(secrets)) }
	for name, relay := range map[string]func(t *testing.T) *claudeRelay{
		"by the machine": own,
		"by Clued Cloud": func(t *testing.T) *claudeRelay {
			r := newClaudeRelay(t, nil)
			keep(t, appFor(r.configPath), blogSlug, excludingAnswer(blogSlug, "secrets"), time.Now())
			hookIn(t, r.configPath, blog) // keeps its folder
			return r
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := relay(t)
			r.step(shop, "a")
			r.want("a | a")
			r.writes()
			appendLine(t, r.transcript, relocated(secrets))
			appendLine(t, r.transcript, `{"type":"user","message":{"role":"user","content":"line b"}}`)
			r.file(filepath.Join(filepath.Dir(r.transcript), claudeSession, "tool-results", "image-1.png"), "x")
			for range 2 {
				r.event("PostToolUse", shop, "event b")
				r.nothing()
			}
			r.want("a | a")
			if r.wantBlobs("relocated"); len(fileLines(t, filepath.Join(r.configDir, catchupDirName, claudeSession+"-excluded.json"))) == 0 {
				t.Error("the session is not marked")
			}
		})
	}
	t.Run("looked through by an older version", func(t *testing.T) {
		r := own(t)
		r.step(shop, "a")
		appendLine(t, r.transcript, relocated(secrets))
		info, err := os.Stat(r.transcript)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(r.state)
		if err != nil {
			t.Fatal(err)
		}
		var st map[string]any
		if err := json.Unmarshal(raw, &st); err != nil {
			t.Fatal(err)
		}
		st["offset"], st["seq"] = info.Size(), 2
		looked := st["looked"].(map[string]any)
		delete(looked, "reading")
		for key := range looked["files"].(map[string]any) {
			looked["files"].(map[string]any)[key] = map[string]any{"size": info.Size(), "mtime": info.ModTime().UnixNano(), "offset": info.Size()}
		}
		raw, _ = json.Marshal(st)
		r.file(r.state, string(raw))
		r.writes()
		r.line(shop, "line b")
		r.event("PostToolUse", shop, "event b")
		r.nothing()
		if lines := r.log(); len(lines) != 1 || !strings.Contains(lines[0], "excluded folder") {
			t.Errorf("hook.log = %q, want one line on the session", lines)
		}
	})
}
