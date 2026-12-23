package envprobe

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/collect"
)

// touch creates empty marker files under root.
func touch(t *testing.T, root string, names ...string) {
	t.Helper()
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(root, n), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func write(t *testing.T, root, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// scriptedRunner records every call and answers with canned stdout per
// command name; a command without an entry fails.
type scriptedRunner struct {
	mu    sync.Mutex // the commands run side by side
	out   map[string]string
	calls []string
	dirs  []string
}

func (r *scriptedRunner) Run(_ context.Context, dir, name string, args ...string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, strings.Join(append([]string{name}, args...), " "))
	r.dirs = append(r.dirs, dir)
	if s, ok := r.out[name]; ok {
		return s, nil
	}
	return "", errors.New("not scripted: " + name)
}

type failingRunner struct{}

func (failingRunner) Run(context.Context, string, string, ...string) (string, error) {
	return "", errors.New("boom")
}

func TestDetectStack(t *testing.T) {
	t.Run("go and ts", func(t *testing.T) {
		root := t.TempDir()
		touch(t, root, "go.mod", "package.json")
		if got := (Probe{Root: root}).DetectStack(); got != "Go TS" {
			t.Fatalf("got %q, want %q", got, "Go TS")
		}
	})
	t.Run("rust java csharp python", func(t *testing.T) {
		root := t.TempDir()
		touch(t, root, "Cargo.toml", "pom.xml", "App.sln", "pyproject.toml")
		if got := (Probe{Root: root}).DetectStack(); got != "Rust Java C# Python" {
			t.Fatalf("got %q, want %q", got, "Rust Java C# Python")
		}
	})
	t.Run("empty", func(t *testing.T) {
		if got := (Probe{Root: t.TempDir()}).DetectStack(); got != collect.Unknown {
			t.Fatalf("got %q, want %q", got, collect.Unknown)
		}
	})
}

func TestDetectCoverage(t *testing.T) {
	root := t.TempDir()
	touch(t, root, "coverage.out", "cobertura.xml", "lcov.info")
	if err := os.Mkdir(filepath.Join(root, "coverage"), 0o755); err != nil {
		t.Fatal(err)
	}
	want := "Go:coverage.out JS:coverage/ cobertura.xml lcov.info"
	if got := (Probe{Root: root}).DetectCoverage(); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if got := (Probe{Root: t.TempDir()}).DetectCoverage(); got != "none found" {
		t.Fatalf("got %q, want %q", got, "none found")
	}
}

func TestDetectFrontend(t *testing.T) {
	root := t.TempDir()
	touch(t, root, "tsconfig.json")
	if got := (Probe{Root: root}).DetectFrontend(); got != collect.Yes {
		t.Fatalf("got %q, want %q", got, collect.Yes)
	}
	if got := (Probe{Root: t.TempDir()}).DetectFrontend(); got != collect.No {
		t.Fatalf("got %q, want %q", got, collect.No)
	}
}

func TestDetectCSSFramework(t *testing.T) {
	t.Run("order", func(t *testing.T) {
		root := t.TempDir()
		write(t, root, "package.json", `{"devDependencies":{"sass":"1","tailwindcss":"3"}}`)
		if got := (Probe{Root: root}).DetectCSSFramework(); got != "tailwindcss" {
			t.Fatalf("got %q, want %q", got, "tailwindcss")
		}
	})
	t.Run("less", func(t *testing.T) {
		root := t.TempDir()
		write(t, root, "package.json", `{"dependencies":{"less":"4"}}`)
		if got := (Probe{Root: root}).DetectCSSFramework(); got != "less" {
			t.Fatalf("got %q, want %q", got, "less")
		}
	})
	t.Run("no package.json", func(t *testing.T) {
		if got := (Probe{Root: t.TempDir()}).DetectCSSFramework(); got != collect.Unknown {
			t.Fatalf("got %q, want %q", got, collect.Unknown)
		}
	})
}

func TestDetectBuildTool(t *testing.T) {
	ctx := context.Background()
	t.Run("rust", func(t *testing.T) {
		root := t.TempDir()
		touch(t, root, "Cargo.toml", "package.json", "go.mod")
		r := &scriptedRunner{out: map[string]string{"cargo": "cargo 1.80.0", "rustc": "rustc 1.80.0"}}
		got := (Probe{Root: root, Runner: r}).DetectBuildTool(ctx)
		want := "=== Rust Project ===\ncargo 1.80.0\nrustc 1.80.0"
		if got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
		if want := []string{"cargo --version", "rustc --version"}; !slices.Equal(slices.Sorted(slices.Values(r.calls)), want) {
			t.Fatalf("calls %v, want %v", r.calls, want)
		}
	})
	t.Run("node", func(t *testing.T) {
		root := t.TempDir()
		touch(t, root, "package.json", "go.mod")
		r := &scriptedRunner{out: map[string]string{"node": "v22.0.0", "npm": "10.0.0"}}
		got := (Probe{Root: root, Runner: r}).DetectBuildTool(ctx)
		want := "=== Node Project ===\nv22.0.0\n10.0.0"
		if got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
		if want := []string{"node --version", "npm --version"}; !slices.Equal(slices.Sorted(slices.Values(r.calls)), want) {
			t.Fatalf("calls %v, want %v", r.calls, want)
		}
	})
	t.Run("go", func(t *testing.T) {
		root := t.TempDir()
		touch(t, root, "go.mod")
		r := &scriptedRunner{out: map[string]string{"go": "go version go1.26.0 linux/amd64"}}
		got := (Probe{Root: root, Runner: r}).DetectBuildTool(ctx)
		want := "=== Go Project ===\ngo version go1.26.0 linux/amd64"
		if got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
		if want := []string{"go version"}; !slices.Equal(slices.Sorted(slices.Values(r.calls)), want) {
			t.Fatalf("calls %v, want %v", r.calls, want)
		}
	})
	t.Run("failing runner keeps label", func(t *testing.T) {
		root := t.TempDir()
		touch(t, root, "go.mod")
		got := (Probe{Root: root, Runner: failingRunner{}}).DetectBuildTool(ctx)
		if got != "=== Go Project ===" {
			t.Fatalf("got %q, want %q", got, "=== Go Project ===")
		}
	})
	t.Run("maven", func(t *testing.T) {
		root := t.TempDir()
		touch(t, root, "pom.xml", "build.gradle")
		got := (Probe{Root: root, Runner: failingRunner{}}).DetectBuildTool(ctx)
		if got != "=== Java/Maven Project ===" {
			t.Fatalf("got %q, want %q", got, "=== Java/Maven Project ===")
		}
	})
	t.Run("gradle", func(t *testing.T) {
		root := t.TempDir()
		touch(t, root, "build.gradle")
		got := (Probe{Root: root, Runner: failingRunner{}}).DetectBuildTool(ctx)
		if got != "=== Java/Gradle Project ===" {
			t.Fatalf("got %q, want %q", got, "=== Java/Gradle Project ===")
		}
	})
	t.Run("none", func(t *testing.T) {
		got := (Probe{Root: t.TempDir(), Runner: failingRunner{}}).DetectBuildTool(ctx)
		if got != collect.NoBuildTool {
			t.Fatalf("got %q, want %q", got, collect.NoBuildTool)
		}
	})
}

func TestDetectPort(t *testing.T) {
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedPort := closed.Addr().(*net.TCPAddr).Port
	closed.Close()

	open, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer open.Close()
	openPort := open.Addr().(*net.TCPAddr).Port

	got := Probe{}.DetectPort([]int{closedPort, openPort})
	if got != strconv.Itoa(openPort) {
		t.Fatalf("got %q, want %q", got, strconv.Itoa(openPort))
	}
	if got := (Probe{}).DetectPort([]int{closedPort}); got != collect.NotDetected {
		t.Fatalf("got %q, want %q", got, collect.NotDetected)
	}
	if got := (Probe{}).DetectPort(nil); got != collect.NotDetected {
		t.Fatalf("got %q, want %q", got, collect.NotDetected)
	}
}

func TestCommandExists(t *testing.T) {
	if got := (Probe{}).CommandExists("go"); got == "" {
		t.Fatal("expected go to be found on PATH")
	}
	if got := (Probe{}).CommandExists("definitely-not-a-command-xyz"); got != "" {
		t.Fatalf("got %q, want empty", got)
	}
	if got := (Probe{}).CommandExists(""); got != "" {
		t.Fatalf("got %q, want empty", got)
	}
}

func TestBuildMarkers(t *testing.T) {
	got := strings.Join(BuildMarkers(), " ")
	if want := "Cargo.toml package.json go.mod pom.xml build.gradle"; got != want {
		t.Fatalf("BuildMarkers() = %q, want %q", got, want)
	}
}

// mkfile creates root/rel and its parent directories.
func mkfile(t *testing.T, root, rel string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, nil, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDetectBuildToolFindsSubdirectoryProjects(t *testing.T) {
	root := t.TempDir()
	for _, f := range []string{"mise.toml", "api/go.mod", "web/package.json", "node_modules/x/package.json", ".hidden/go.mod", "vendor/go.mod", "testdata/go.mod"} {
		mkfile(t, root, f)
	}
	r := &scriptedRunner{out: map[string]string{"go": "go version go1.26 linux/amd64", "node": "v22", "npm": "10"}}
	got := (Probe{Root: root, Runner: r}).DetectBuildTool(context.Background())
	want := "=== Go Project (api/) ===\ngo version go1.26 linux/amd64\n=== Node Project (web/) ===\nv22\n10\n=== mise (mise.toml) ===\nno tools pinned"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	// A subdirectory's toolchain pin must not choose the toolchain: every
	// version command runs in the root.
	for i, dir := range r.dirs {
		if dir != root {
			t.Errorf("%s ran in %q, want the root %q", r.calls[i], dir, root)
		}
	}
}

func TestDetectBuildToolRootFirst(t *testing.T) {
	root := t.TempDir()
	mkfile(t, root, "go.mod")
	mkfile(t, root, "web/package.json")
	r := &scriptedRunner{out: map[string]string{"go": "go version go1.26", "node": "v22", "npm": "10"}}
	got := (Probe{Root: root, Runner: r}).DetectBuildTool(context.Background())
	if want := "=== Go Project ===\ngo version go1.26\n=== Node Project (web/) ===\nv22\n10"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestDetectBuildToolCapsProjects(t *testing.T) {
	root := t.TempDir()
	for i := range 10 {
		mkfile(t, root, "p"+strconv.Itoa(i)+"/go.mod")
	}
	got := (Probe{Root: root, Runner: failingRunner{}}).DetectBuildTool(context.Background())
	if n := strings.Count(got, "=== Go Project ("); n != 8 {
		t.Fatalf("%d project labels, want 8:\n%s", n, got)
	}
}

func TestDetectBuildToolMiseOnly(t *testing.T) {
	root := t.TempDir()
	mkfile(t, root, "mise.toml")
	got := (Probe{Root: root, Runner: failingRunner{}}).DetectBuildTool(context.Background())
	if want := "=== mise (mise.toml) ===\nno tools pinned"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestDetectBuildToolListsMiseTools(t *testing.T) {
	root := t.TempDir()
	toml := `# pins
[env]
GO = "not a tool"

[tools]
go = "1.26"   # the module's floor
node = '22'
"npm:prettier" = "latest"
python = ["3.12", "3.11"]
terraform = { version = "1.9", os = ["linux"] }

[tasks.build]
run = "go build"
`
	if err := os.WriteFile(filepath.Join(root, "mise.toml"), []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}
	got := (Probe{Root: root, Runner: failingRunner{}}).DetectBuildTool(context.Background())
	want := "=== mise (mise.toml) ===\n" +
		"go 1.26\n" +
		"node 22\n" +
		"npm:prettier latest\n" +
		"python [\"3.12\", \"3.11\"]\n" +
		"terraform { version = \"1.9\", os = [\"linux\"] }"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestDetectBuildToolCapsMiseTools(t *testing.T) {
	root := t.TempDir()
	var b strings.Builder
	b.WriteString("[tools]\n")
	for i := range 30 {
		b.WriteString("t" + strconv.Itoa(i) + " = \"1\"\n")
	}
	if err := os.WriteFile(filepath.Join(root, "mise.toml"), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	got := (Probe{Root: root, Runner: failingRunner{}}).DetectBuildTool(context.Background())
	lines := strings.Split(got, "\n")
	if len(lines) != 1+20+1 || lines[len(lines)-1] != "… 10 more" {
		t.Fatalf("want the header, 20 tools and \"… 10 more\", got:\n%s", got)
	}
}

func TestDetectBuildToolSkipsSymlinkedDirectories(t *testing.T) {
	root, elsewhere := t.TempDir(), t.TempDir()
	mkfile(t, elsewhere, "go.mod")
	if err := os.Symlink(elsewhere, filepath.Join(root, "linked")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	p := Probe{Root: root, Runner: failingRunner{}}
	if got := p.DetectBuildTool(context.Background()); got != collect.NoBuildTool {
		t.Fatalf("got %q, want %q", got, collect.NoBuildTool)
	}
	if got := p.BuildMarkerPaths(); len(got) != 0 {
		t.Fatalf("BuildMarkerPaths() = %v, want none", got)
	}
}

func TestBuildMarkerPaths(t *testing.T) {
	root := t.TempDir()
	for _, f := range []string{"go.mod", "mise.toml", "api/go.mod", "api/package.json", "web/package.json", "node_modules/x/package.json", ".hidden/go.mod", "vendor/go.mod", "README.md"} {
		mkfile(t, root, f)
	}
	got := (Probe{Root: root}).BuildMarkerPaths()
	var want []string
	for _, f := range []string{"api/go.mod", "api/package.json", "go.mod", "mise.toml", "web/package.json"} {
		want = append(want, filepath.Join(root, filepath.FromSlash(f)))
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("BuildMarkerPaths() = %v, want %v", got, want)
	}
}

// barrierRunner answers a command only once want of them are running.
type barrierRunner struct {
	mu   sync.Mutex
	n    int
	want int
	open chan struct{}
}

func (r *barrierRunner) Run(ctx context.Context, _, name string, _ ...string) (string, error) {
	r.mu.Lock()
	if r.n++; r.n == r.want {
		close(r.open)
	}
	r.mu.Unlock()
	select {
	case <-r.open:
		return name + " version", nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// The version commands run side by side and are listed in detection order.
func TestDetectBuildToolRunsItsCommandsSideBySide(t *testing.T) {
	root := t.TempDir()
	write(t, root, "go.mod", "module x\n")
	mkfile(t, root, "web/package.json")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	got := (Probe{Root: root, Runner: &barrierRunner{want: 3, open: make(chan struct{})}}).DetectBuildTool(ctx)
	want := "=== Go Project ===\ngo version\n=== Node Project (web/) ===\nnode version\nnpm version"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// Projects of one kind share a command's answer: it runs once.
func TestDetectBuildToolRunsACommandOnce(t *testing.T) {
	root := t.TempDir()
	for _, f := range []string{"go.mod", "a/go.mod", "b/go.mod"} {
		mkfile(t, root, f)
	}
	r := &scriptedRunner{out: map[string]string{"go": "go1"}}
	got := (Probe{Root: root, Runner: r}).DetectBuildTool(context.Background())
	if want := "=== Go Project ===\ngo1\n=== Go Project (a/) ===\ngo1\n=== Go Project (b/) ===\ngo1"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if len(r.calls) != 1 {
		t.Errorf("calls %v, want one", r.calls)
	}
}
