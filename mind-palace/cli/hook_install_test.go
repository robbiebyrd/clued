package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/adapters"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/codex"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/register"
)

// The entry timeout of an event must cover the synchronous listeners Codex
// runs for it with a second to spare, or Codex kills the hook mid-answer. A
// listener added later that breaks this fails here, not in a user's session.
func TestCodexEntryTimeoutCoversDeadlines(t *testing.T) {
	reg := New().hookRegistry()
	ad := adapters.Default()["codex"]
	for _, native := range ad.NativeEvents() {
		timeout := time.Duration(register.CodexEntryTimeout) * time.Second
		if native == "SessionEnd" || native == "Interrupt" {
			timeout = time.Second
		}
		worst := time.Duration(0)
		for _, ev := range eventVariants("codex", ad.KindOf(native), reg) {
			var sum time.Duration
			for _, l := range reg.Select(ev, agenthook.Sync, false) {
				sum += l.Timeout
			}
			worst = max(worst, sum)
		}
		if worst > timeout-time.Second {
			t.Errorf("%s: synchronous listeners add up to %v, over the %v entry timeout less 1 s", native, worst, timeout)
		}
	}
	if register.CodexEntryTimeout != int(codex.EntryTimeout/time.Second) {
		t.Error("CodexEntryTimeout is not codex.EntryTimeout")
	}
}

// eventVariants is the event with no tool, with each tool kind, and with each
// native tool a listener names, so every listener a kind can select is seen.
func eventVariants(agent string, k agenthook.Kind, reg *agenthook.Registry) []*agenthook.Event {
	out := []*agenthook.Event{{Agent: agent, Kind: k}}
	for _, tk := range everyToolKind {
		out = append(out, &agenthook.Event{Agent: agent, Kind: k, Tool: &agenthook.Tool{Kind: tk}})
	}
	for _, l := range reg.All() {
		for _, name := range l.NativeTools[agent] {
			out = append(out, &agenthook.Event{Agent: agent, Kind: k, Tool: &agenthook.Tool{Kind: agenthook.ToolOther, Name: name}})
		}
	}
	return out
}

func codexArgs(t *testing.T, verb string) []string {
	t.Helper()
	d := t.TempDir()
	// The layout hooks/register-hooks writes: the launcher, and plugin-root
	// next to its bin folder naming a plugin root that holds scripts/clued.
	root := filepath.Join(d, "plugin")
	for path, body := range map[string]string{
		filepath.Join(d, "bin", "clued-hook"):   "#!/bin/sh\n",
		filepath.Join(d, "plugin-root"):         root + "\n",
		filepath.Join(root, "scripts", "clued"): "#!/bin/sh\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return []string{"hook", verb, "--agent", "codex",
		"--hooks-file", filepath.Join(d, "codex", "hooks.json"),
		"--config-toml", filepath.Join(d, "codex", "config.toml"),
		"--record-file", filepath.Join(d, "codex-hooks.json"),
		"--launcher", filepath.Join(d, "bin", "clued-hook")}
}

func TestHookInstallCheckUninstallCodex(t *testing.T) {
	args := codexArgs(t, "install")
	r := execStdin(t, "", args...)
	if r.code != 0 {
		t.Fatalf("install: %d %s", r.code, r.stderr)
	}
	var out struct {
		OK     bool `json:"ok"`
		Result struct {
			HooksFile string
			Entries   int
		}
	}
	if err := json.Unmarshal([]byte(r.stdout), &out); err != nil || !out.OK || out.Result.Entries != 14 {
		t.Fatalf("install output %s (%v)", r.stdout, err)
	}
	if _, err := os.Stat(out.Result.HooksFile); err != nil {
		t.Fatal(err)
	}
	args[1] = "check"
	r = execStdin(t, "", args...)
	if r.code != 0 || !strings.Contains(r.stdout, `"state": "ok"`) {
		t.Fatalf("check: %d %s %s", r.code, r.stdout, r.stderr)
	}
	args[1] = "uninstall"
	r = execStdin(t, "", args...)
	if r.code != 0 {
		t.Fatalf("uninstall: %d %s", r.code, r.stderr)
	}
	if _, err := os.Stat(out.Result.HooksFile); !os.IsNotExist(err) {
		t.Error("hooks.json kept")
	}
}

func TestHookInstallRejectsOtherAgents(t *testing.T) {
	if r := execStdin(t, "", "hook", "install", "--agent", "claude-code"); r.code == 0 {
		t.Error("claude-code is registered by hooks.json, not installed here")
	}
}

// Review N-2: an install whose launcher cannot reach clued yet (run before
// register-hooks wrote it) still writes the trust rows, so its entries are
// not counted as notTrusted.
func TestHookInstallDoesNotCountUnreachableAsNotTrusted(t *testing.T) {
	args := codexArgs(t, "install")
	launcher := args[len(args)-1]
	if err := os.Remove(filepath.Join(filepath.Dir(filepath.Dir(launcher)), "plugin-root")); err != nil {
		t.Fatal(err)
	}
	r := execStdin(t, "", args...)
	if r.code != 0 {
		t.Fatalf("install: %d %s", r.code, r.stderr)
	}
	var out struct {
		Result struct{ NotTrusted int }
	}
	if err := json.Unmarshal([]byte(r.stdout), &out); err != nil || out.Result.NotTrusted != 0 {
		t.Fatalf("install output %s (%v): want notTrusted 0", r.stdout, err)
	}
	args[1] = "check"
	if r = execStdin(t, "", args...); !strings.Contains(r.stdout, `"state": "unreachable"`) {
		t.Fatalf("check does not report the launcher unreachable: %s", r.stdout)
	}
}
