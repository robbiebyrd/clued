package register

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// cluedRoot makes a folder holding scripts/clued under dir.
func cluedRoot(t *testing.T, dir string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "scripts", "clued"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// repairEnv is a data folder in a temp dir: the options naming it and its
// plugin-root file.
func repairEnv(t *testing.T, record bool) (CodexOptions, string) {
	t.Helper()
	dir := t.TempDir()
	data := filepath.Join(dir, "data")
	if err := os.MkdirAll(data, 0o700); err != nil {
		t.Fatal(err)
	}
	o := CodexOptions{
		HooksFile:  filepath.Join(dir, "codex", "hooks.json"),
		ConfigToml: filepath.Join(dir, "codex", "config.toml"),
		RecordFile: filepath.Join(data, "codex-hooks.json"),
		Launcher:   filepath.Join(data, "bin", "clued-hook"),
	}
	if record {
		if err := os.WriteFile(o.RecordFile, []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return o, filepath.Join(data, "plugin-root")
}

func TestRepairPluginRoot(t *testing.T) {
	removed := filepath.Join(t.TempDir(), "removed")
	noClued := t.TempDir()
	valid := cluedRoot(t, t.TempDir())
	cases := []struct {
		name   string
		record bool
		before *string // nil: no plugin-root file
		repair bool
	}{
		{"a removed folder", true, ptr(removed + "\n"), true},
		{"a folder without scripts/clued", true, ptr(noClued + "\n"), true},
		{"an empty file", true, ptr(""), true},
		{"no file", true, nil, true},
		{"a valid root", true, ptr(valid + "\n"), false},
		{"a valid root with more newlines", true, ptr(valid + "\n\n"), false},
		{"a valid root without a newline", true, ptr(valid), false},
		// The launcher strips trailing newlines only: it cannot run these.
		{"leading spaces", true, ptr("  " + valid + "\n"), true},
		{"a CRLF ending", true, ptr(valid + "\r\n"), true},
		// Relative to the reader's directory, never a plugin-root.
		{"a relative value", true, ptr(".\n"), true},
		{"no install record", false, ptr(removed + "\n"), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			o, file := repairEnv(t, c.record)
			if c.before != nil {
				if err := os.WriteFile(file, []byte(*c.before), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			root := cluedRoot(t, t.TempDir())
			repaired, err := RepairPluginRoot(o, root)
			if err != nil || repaired != c.repair {
				t.Fatalf("RepairPluginRoot = %v, %v; want %v", repaired, err, c.repair)
			}
			got, err := os.ReadFile(file)
			switch {
			case c.repair:
				if err != nil || string(got) != root+"\n" {
					t.Errorf("plugin-root = %q, %v; want %q", got, err, root+"\n")
				}
			case c.before == nil:
				if !os.IsNotExist(err) {
					t.Errorf("plugin-root written: %q", got)
				}
			default:
				if string(got) != *c.before {
					t.Errorf("plugin-root = %q, want it byte-identical %q", got, *c.before)
				}
			}
			left, _ := filepath.Glob(filepath.Join(filepath.Dir(file), ".clued-*"))
			if len(left) > 0 {
				t.Errorf("temporary files left: %v", left)
			}
		})
	}
}

func TestRepairPluginRootRefusesARootWithALineBreak(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows forbids line breaks in file names")
	}
	for _, name := range []string{"a\nb", "a\n", "a\r"} {
		o, file := repairEnv(t, true)
		root := cluedRoot(t, filepath.Join(t.TempDir(), name))
		if repaired, err := RepairPluginRoot(o, root); repaired || err == nil {
			t.Errorf("RepairPluginRoot(%q) = %v, %v; want it refused", root, repaired, err)
		}
		if _, err := os.Stat(file); !os.IsNotExist(err) {
			t.Errorf("plugin-root written for %q", root)
		}
	}
}

// A value another writer renames in while the repair is being written stays.
func TestWriteFileCheckedLeavesTheFileWhenTheCheckFails(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "plugin-root")
	stop := errors.New("superseded")
	err := writeFileChecked(file, []byte("ours\n"), 0o644, func() error {
		if err := os.WriteFile(file, []byte("theirs\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return stop
	})
	if !errors.Is(err, stop) {
		t.Fatalf("writeFileChecked = %v, want the check's error", err)
	}
	if got, _ := os.ReadFile(file); string(got) != "theirs\n" {
		t.Errorf("file = %q, want the other writer's", got)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".clued-*")); len(left) > 0 {
		t.Errorf("temporary files left: %v", left)
	}
}

func TestRepairPluginRootFileModeAndSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX modes and symlinks")
	}
	root := cluedRoot(t, t.TempDir())
	o, file := repairEnv(t, true)
	mode := func(path string) os.FileMode {
		t.Helper()
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return fi.Mode().Perm()
	}
	repair := func() {
		t.Helper()
		if repaired, err := RepairPluginRoot(o, root); !repaired || err != nil {
			t.Fatalf("RepairPluginRoot = %v, %v; want repaired", repaired, err)
		}
	}
	repair()
	if got := mode(file); got != 0o644 {
		t.Errorf("new plugin-root mode = %o, want 644", got)
	}
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(file, 0o600); err != nil {
		t.Fatal(err)
	}
	repair()
	if got := mode(file); got != 0o600 {
		t.Errorf("mode of an existing plugin-root = %o, want 600 kept", got)
	}

	// A symlinked plugin-root stays a link.
	target := filepath.Join(t.TempDir(), "target")
	if err := os.WriteFile(target, []byte("/gone\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, file); err != nil {
		t.Fatal(err)
	}
	repair()
	if fi, err := os.Lstat(file); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("plugin-root is no longer a link: %v", err)
	}
	// A value naming clued through a symlink is valid and stays.
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(link+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if repaired, err := RepairPluginRoot(o, root); repaired || err != nil {
		t.Errorf("RepairPluginRoot over a symlinked root = %v, %v; want it left", repaired, err)
	}
}

func TestNativePath(t *testing.T) {
	cases := []struct{ goos, in, want string }{
		{"windows", "/c/Users/a/clued", "c:/Users/a/clued"},
		{"windows", "/c", "c:/"},
		{"windows", "C:/Users/a", "C:/Users/a"},
		{"windows", "/tmp/clued", "/tmp/clued"},
		{"linux", "/c/Users/a", "/c/Users/a"},
	}
	for _, c := range cases {
		if got := nativePath(c.goos, c.in); got != c.want {
			t.Errorf("nativePath(%q, %q) = %q, want %q", c.goos, c.in, got, c.want)
		}
	}
}

func TestRepairPluginRootIgnoresARootThatIsNotClued(t *testing.T) {
	for _, root := range []string{"", t.TempDir()} {
		o, file := repairEnv(t, true)
		if repaired, err := RepairPluginRoot(o, root); repaired || err != nil {
			t.Errorf("RepairPluginRoot(%q) = %v, %v; want nothing done", root, repaired, err)
		}
		if _, err := os.Stat(file); !os.IsNotExist(err) {
			t.Errorf("plugin-root written for %q", root)
		}
	}
}

func TestRepairPluginRootReportsAnUnreadableValue(t *testing.T) {
	o, file := repairEnv(t, true)
	if err := os.Mkdir(file, 0o755); err != nil {
		t.Fatal(err)
	}
	if repaired, err := RepairPluginRoot(o, cluedRoot(t, t.TempDir())); repaired || err == nil {
		t.Errorf("RepairPluginRoot = %v, %v; want an error", repaired, err)
	}
}

func ptr(s string) *string { return &s }
