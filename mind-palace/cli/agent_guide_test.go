package cli

import (
	"encoding/json"
	"os"
	osexec "os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/agentguide"
)

type guideOut struct {
	OK     bool `json:"ok"`
	Result struct {
		File, Action, Block string
		DryRun              bool
		Files               []agentguide.Change
	} `json:"result"`
}

func guide(t *testing.T, args ...string) guideOut {
	t.Helper()
	r := execStdin(t, "", append([]string{"agent-guide"}, args...)...)
	var out guideOut
	if err := json.Unmarshal([]byte(r.stdout), &out); err != nil || r.code != 0 || !out.OK {
		t.Fatalf("agent-guide %v: %d %s %s (%v)", args, r.code, r.stdout, r.stderr, err)
	}
	return out
}

func TestAgentGuideInARepository(t *testing.T) {
	home, repo := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if repo2, err := filepath.EvalSymlinks(repo); err == nil {
		repo = repo2
	}
	if out, err := osexec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Skipf("git init: %v %s", err, out)
	}
	sub := filepath.Join(repo, "sub")
	os.Mkdir(sub, 0o755)
	claude := filepath.Join(repo, "CLAUDE.md")
	os.WriteFile(claude, []byte("# Rules\n"), 0o644)
	t.Chdir(sub)

	dry := guide(t, "add", "--dry-run")
	if dry.Result.File != claude || dry.Result.Action != "appended" || !dry.Result.DryRun || dry.Result.Block != agentguide.Block {
		t.Errorf("dry run: %+v", dry.Result)
	}
	if b, _ := os.ReadFile(claude); string(b) != "# Rules\n" {
		t.Errorf("the dry run wrote %q", b)
	}
	guide(t, "add", "--file", dry.Result.File)
	if _, err := os.Stat(filepath.Join(home, ".claude", "plugins", "data", "clued", "agent-guide.json")); err != nil {
		t.Errorf("no record in the data folder: %v", err)
	}
	if got := guide(t, "remove", "--dry-run").Result; !got.DryRun || len(got.Files) != 1 || got.Files[0].Action != "removed" {
		t.Errorf("remove --dry-run: %+v", got)
	}
	guide(t, "remove")
	if b, _ := os.ReadFile(claude); string(b) != "# Rules\n" {
		t.Errorf("after remove: %q", b)
	}
	if got := guide(t, "remove").Result.Files; got == nil || len(got) != 0 {
		t.Errorf("remove without a record: %+v, want an empty list", got)
	}
}

func TestAgentGuideOutsideARepository(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(home))
	t.Chdir(home)
	if got, want := guide(t, "add", "--dry-run").Result.File, filepath.Join(home, ".claude", "CLAUDE.md"); got != want {
		t.Errorf("file = %s, want %s", got, want)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, "cfg"))
	if got, want := guide(t, "add", "--dry-run").Result.File, filepath.Join(home, "cfg", "CLAUDE.md"); got != want {
		t.Errorf("file = %s, want %s", got, want)
	}
}

func TestAgentGuideRefusesDamagedMarkers(t *testing.T) {
	d := t.TempDir()
	file, record := filepath.Join(d, "AGENTS.md"), filepath.Join(d, "record.json")
	guide(t, "add", "--file", file, "--record-file", record)
	start, _, _ := strings.Cut(agentguide.Block, "\n")
	os.WriteFile(file, []byte(start+"\nmine\n"), 0o644)
	for _, args := range [][]string{{"add", "--file", file}, {"remove"}} {
		r := execStdin(t, "", append(append([]string{"agent-guide"}, args...), "--record-file", record)...)
		if r.code != 9 || !strings.Contains(r.stderr, "end marker") || !strings.Contains(r.stderr, file) {
			t.Errorf("%v: %d %s", args, r.code, r.stderr)
		}
	}
	if b, _ := os.ReadFile(file); string(b) != start+"\nmine\n" {
		t.Errorf("the file changed: %q", b)
	}
}
