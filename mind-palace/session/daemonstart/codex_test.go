package daemonstart

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

func TestForCodex(t *testing.T) {
	recorded, bare := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(recorded, "codex-hooks.json"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	linked := t.TempDir()
	if err := os.Symlink(filepath.Join(recorded, "codex-hooks.json"), filepath.Join(linked, "codex-hooks.json")); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
	local := session.Config{Port: 8085, SocketPath: filepath.Join(recorded, "daemon.sock")}
	remote := local
	remote.ServerURL = "https://clued.example"
	for name, c := range map[string]struct {
		cfg       session.Config
		dir       string
		cloud     string
		noSockets bool
		want      bool
	}{
		"local mode, hooks installed": {cfg: local, dir: recorded, want: true},
		"a linked codex record":       {cfg: local, dir: linked, want: true},
		"remote mode":                 {cfg: remote, dir: recorded},
		"no codex record":             {cfg: local, dir: bare},
		"a config elsewhere":          {cfg: local, dir: ""},
		"cloud container":             {cfg: local, dir: recorded, cloud: "true"},
		"windows":                     {cfg: local, dir: recorded, noSockets: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("CLAUDE_CODE_REMOTE", c.cloud)
			prev := supported
			supported = func() bool { return !c.noSockets }
			t.Cleanup(func() { supported = prev })
			o, ok := ForCodex(c.cfg, c.dir)
			if ok != c.want {
				t.Fatalf("ok = %v, want %v", ok, c.want)
			}
			if ok && (o.Dir != c.dir || o.Launcher != filepath.Join(c.dir, "bin", "clued-hook") || o.Endpoint.Socket != local.SocketPath || o.Port != 8085) {
				t.Errorf("options = %+v", o)
			}
		})
	}
}
