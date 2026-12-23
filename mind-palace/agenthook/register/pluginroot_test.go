package register

import (
	"os"
	"path/filepath"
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
		{"a valid root written otherwise", true, ptr("  " + valid), false},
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
