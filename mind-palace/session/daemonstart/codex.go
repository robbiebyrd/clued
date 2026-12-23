package daemonstart

import (
	"os"
	"path/filepath"

	"github.com/robbiebyrd/clued/mind-palace/agenthook/register"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock"
)

// supported is daemonsock.Supported; a test replaces it.
var supported = daemonsock.Supported

// ForCodex says whether a Codex session start starts the daemon of cfg, and
// with which options. dir is the default config folder, "" for a config
// elsewhere: the launcher and the daemon it runs read the default one. It
// does not in remote mode, in a Claude Code cloud container (reclaimed
// after the session), before Codex's hooks are installed (no
// codex-hooks.json in dir), or on Windows, where the launcher, a bash
// script, cannot be executed.
func ForCodex(cfg session.Config, dir string) (Options, bool) {
	if !supported() || cfg.Remote() || os.Getenv("CLAUDE_CODE_REMOTE") == "true" || dir == "" ||
		!register.CodexRecorded(filepath.Join(dir, register.CodexRecordName)) {
		return Options{}, false
	}
	return Options{
		Endpoint: cfg.DaemonEndpoint(), Port: cfg.Port, Dir: dir,
		Launcher: filepath.Join(dir, "bin", register.LauncherName),
	}, true
}
