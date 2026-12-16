package prime

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/collect/envprobe"
	"github.com/robbiebyrd/clued/mind-palace/collect/fingerprint"
	"github.com/robbiebyrd/clued/mind-palace/collect/fsprobe"
	"github.com/robbiebyrd/clued/mind-palace/collect/ghprobe"
	"github.com/robbiebyrd/clued/mind-palace/collect/gitprobe"
)

// benchFiles is the number of tracked files of the benchmarks' repository.
const benchFiles = 5000

// benchCollector is a collector with a cache over a repository of benchFiles
// committed files, on a feature branch, with a fake gh. The store and
// document sources are in-memory fakes, so their cost is not measured.
func benchCollector(b *testing.B) (*Collector, string) {
	b.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		b.Skip("git not on PATH")
	}
	b.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	b.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	root := b.TempDir()
	write := func(name, content string) {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			b.Fatal(err)
		}
	}
	git := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", root, "-c", "user.name=b", "-c", "user.email=b@example.com"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			b.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write("README.md", "readme\n")
	write("go.mod", "module example.com/bench\n")
	for i := 2; i < benchFiles; i++ {
		write(fmt.Sprintf("src/d%02d/f%04d.txt", i%50, i), fmt.Sprintf("%d\n", i))
	}
	git("init", "-q", "-b", "main")
	git("add", ".")
	git("commit", "-q", "-m", "first")
	git("checkout", "-q", "-b", "feature")
	write("src/d00/new.txt", "new\n")
	git("add", ".")
	git("commit", "-q", "-m", "second")

	c := &Collector{
		Root:      root,
		Git:       &gitprobe.Probe{Root: root},
		GH:        &ghprobe.Probe{Root: root, Runner: ghRunner{out: `[{"number":1,"title":"Bench","url":"https://example.com/pr/1","state":"OPEN"}]`}},
		ConfigDir: b.TempDir(),
	}
	return c, root
}

// benchRender times renders of name after one that fills the cache.
func benchRender(b *testing.B, c *Collector, name string) {
	b.Helper()
	render := func() {
		res, err := c.Render(context.Background(), name, RenderOptions{})
		if err != nil || len(res.Unavailable) > 0 {
			b.Fatalf("render %s: %v, unavailable %v", name, err, res.Unavailable)
		}
	}
	render()
	for b.Loop() {
		render()
	}
}

func BenchmarkRenderGitBriefWarm(b *testing.B) {
	c, _ := benchCollector(b)
	benchRender(b, c, "git-brief")
}

func BenchmarkRenderPrimeWarm(b *testing.B) {
	c, _ := benchCollector(b)
	c.FS = &fsprobe.Probe{Root: c.Root}
	c.Env = &envprobe.Probe{Root: c.Root, Runner: stubRunner{}}
	c.Sessions, c.Memory, c.Docs = &fakeSessions{}, &fakeMemory{}, &fakeDocs{}
	benchRender(b, c, "prime")
}

// BenchmarkRenderGitSource times a template that uses only the git source,
// served from the cache and collected every time because the repository's
// config cannot be fingerprinted.
func BenchmarkRenderGitSource(b *testing.B) {
	for _, tc := range []struct {
		name        string
		config      string
		fingerprint bool
	}{
		{name: "cached", fingerprint: true},
		{name: "noFingerprint", config: "[alias]\n\tx = log \\\n\t--oneline\n"},
	} {
		b.Run(tc.name, func(b *testing.B) {
			c, root := benchCollector(b)
			f, err := os.OpenFile(filepath.Join(root, ".git", "config"), os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				b.Fatal(err)
			}
			if _, err := f.WriteString(tc.config); err != nil {
				b.Fatal(err)
			}
			if err := f.Close(); err != nil {
				b.Fatal(err)
			}
			if _, ok := fingerprint.Git(root); ok != tc.fingerprint {
				b.Fatalf("fingerprint ok = %v, want %v", ok, tc.fingerprint)
			}
			dir := filepath.Join(c.ConfigDir, "context-templates")
			if err := os.MkdirAll(dir, 0o700); err != nil {
				b.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "branch.tmpl"), []byte("{{.Git.Branch}}\n"), 0o600); err != nil {
				b.Fatal(err)
			}
			benchRender(b, c, "branch")
		})
	}
}
