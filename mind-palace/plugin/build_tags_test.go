package plugin_test

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/timescale"
)

// goTagsAllowed are the lines, by file, that may give build tags to Go. The
// text is the whole line, without the space around it. timescale.Tag is
// never allowed.
var goTagsAllowed = map[string][]string{}

// buildFolders hold only what builds, releases or runs the product.
var buildFolders = []string{".github", "scripts", "hooks", ".claude-plugin", ".agents"}

// buildFiles are the names, in any folder, of files that build or ship it.
var buildFiles = regexp.MustCompile(`(?i)^(.*dockerfile.*|.*compose.*\.ya?ml(\.tmpl)?|\.?mise.*\.toml|(gnu)?makefile|.*\.mk|\.goreleaser.*|.*\.sh|go\.env|(plugin|\.?mcp|package)\.json|.*\.[cm]js)$`)

var (
	goTags     = regexp.MustCompile(`(^|[^\w-])-tags\b`)
	dashedTags = regexp.MustCompile(`(^|[^\w-])--tags\b`)
	goCommand  = regexp.MustCompile(`\bgo\s+(build|install|run|test|generate|vet|list)\b|GOFLAGS`)
	gitCommand = regexp.MustCompile(`\b(git|gh)\b`)
	lineGoesOn = regexp.MustCompile(`\\\r?\n\s*`)
)

// taggedBuilds walks the repository at root for what builds or ships the
// product, and returns the files it read and one line per use of
// timescale.Tag, or of build tags that goTagsAllowed does not list. Product
// Go code outside the package timescale may not name the tag either: it could
// be a go:generate line or start a build.
func taggedBuilds(t *testing.T, root string) (read, found []string) {
	t.Helper()
	err := filepath.WalkDir(root, func(file string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, file)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if slices.Contains([]string{".git", "node_modules", "dist", "testdata"}, d.Name()) {
				return fs.SkipDir
			}
			// Another checkout below this one, such as a worktree.
			if _, err := os.Lstat(filepath.Join(file, ".git")); err == nil && rel != "." {
				return fs.SkipDir
			}
			return nil
		}
		top, _, _ := strings.Cut(rel, "/")
		builds := slices.Contains(buildFolders, top) || buildFiles.MatchString(d.Name())
		product := path.Ext(rel) == ".go" && !strings.HasSuffix(rel, "_test.go") && path.Dir(rel) != "mind-palace/timescale"
		if !d.Type().IsRegular() || path.Ext(rel) == ".md" || !builds && !product {
			return nil
		}
		text, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		if strings.Contains(string(text), timescale.Tag) {
			found = append(found, rel+" names "+timescale.Tag)
		}
		if !builds {
			return nil
		}
		read = append(read, rel)
		for _, line := range strings.Split(lineGoesOn.ReplaceAllString(string(text), " "), "\n") {
			line = strings.TrimSpace(line)
			// Go takes --tags too, but so do git and gh.
			tags := goTags.MatchString(line) ||
				dashedTags.MatchString(line) && (goCommand.MatchString(line) || !gitCommand.MatchString(line))
			if tags && !slices.Contains(goTagsAllowed[rel], line) {
				found = append(found, rel+" gives build tags: "+line)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return read, found
}

// Only the plugin tests build with timescale.Tag, so an installed clued always
// has its real time budgets.
func TestNothingThatShipsIsBuiltWithTheTestTag(t *testing.T) {
	read, found := taggedBuilds(t, repoRoot(t))
	for _, f := range found {
		t.Errorf("%s; only tests may build with %s, and other tags need a line in goTagsAllowed", f, timescale.Tag)
	}
	// A file that moves must not leave the walk unnoticed.
	for _, want := range []string{
		".github/workflows/mind-palace.yml", "scripts/build-binaries.sh", "scripts/clued", "hooks/check-setup", "hooks/hooks.json",
		"Dockerfile.server", "docker-compose.transcripts.yml", "docker-compose.webhook.yml", "mise.toml",
		".claude-plugin/plugin.json", "plugin.json", "mcp.json", ".mcp.json", "vscode-extension/package.json",
	} {
		if !slices.Contains(read, want) {
			t.Errorf("the walk did not read %s", want)
		}
	}
}

func TestTaggedBuildsAreFound(t *testing.T) {
	for name, c := range map[string]struct {
		file, text string
		found      bool
	}{
		"the tag in a script":       {"scripts/build-binaries.sh", "TAGS=" + timescale.Tag, true},
		"the tag in a workflow":     {".github/workflows/x.yml", "  FLAGS: " + timescale.Tag, true},
		"the tag in product code":   {"mind-palace/cli/x.go", "//go:generate go build -tags " + timescale.Tag, true},
		"another tag":               {"Dockerfile.server", "RUN go build -tags netgo ./cmd/mind-palace", true},
		"with an equals sign":       {"hooks/x", "go install -tags=netgo ./...", true},
		"with two dashes":           {"scripts/x", "git fetch --tags && go build --tags netgo", true},
		"over two lines":            {"deploy/Dockerfile", "RUN go build \\\n  --tags netgo", true},
		"in GOFLAGS":                {"mise.toml", `GOFLAGS = "-tags=netgo"`, true},
		"in the extension's build":  {"vscode-extension/esbuild.mjs", `spawn("go", ["build", "-tags", "x"])`, true},
		"the tags of git":           {"scripts/x", "git fetch --tags origin", false},
		"a build without tags":      {"scripts/x", "go build ./cmd/mind-palace", false},
		"the documentation":         {"docs/development.md", timescale.Tag, false},
		"a Go test":                 {"mind-palace/plugin/x_test.go", timescale.Tag, false},
		"the package timescale":     {"mind-palace/timescale/test.go", "//go:build " + timescale.Tag, false},
		"a word that ends the same": {"scripts/x", "mind-palace plan set-tags 1 a", false},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			file := filepath.Join(root, filepath.FromSlash(c.file))
			if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, []byte(c.text+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, found := taggedBuilds(t, root); len(found) > 0 != c.found {
				t.Errorf("found %q, want something: %v", found, c.found)
			}
		})
	}
}
