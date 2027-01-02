package cli

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// TestMain runs the tests without the machine's CLUED_* variables and
// with an empty home directory. In a container linked to a clued cloud,
// CLUED_SERVER_URL and CLUED_SERVER_KEY would otherwise send the tests'
// config reads, logins and relays to that server with the container's real
// key; on a machine in remote mode, the plugin's config.json under the real
// home would send every plan and story the tests create to the machine's
// clued server. Tests that want a variable or a config set them with
// t.Setenv and a config file of their own. CLUED_PORT names a port no
// daemon listens on, so a command in local mode never forwards its events
// to the machine's real daemon on the default port.
func TestMain(m *testing.M) {
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); strings.HasPrefix(name, "CLUED_") {
			os.Unsetenv(name)
		}
	}
	os.Setenv("CLUED_PORT", "1")
	// A run inside a Claude Code session would credit every test write to it.
	os.Unsetenv("CLAUDE_CODE_SESSION_ID")
	home, err := os.MkdirTemp("", "cli-test-home-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	// A hook run that detaches would start this test binary, and so would a command that
	// finds a stale copy of a repository's settings: tests that look at the detaching
	// replace these in turn.
	detachSelf = func([]string, []byte) error { return nil }
	startRepoRefresh = func([]string) error { return nil }
	os.Setenv("HOME", home)
	os.Setenv("USERPROFILE", home)
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}
