package plugin_test

import (
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

// The repository's documentation is two trees (design 0039-u8z): README.md
// and docs/*.md for people, AGENTS.md and docs/agents/ for agents. These
// tests keep the pages honest: every relative link and anchor resolves, the
// agent entry file stays small and free of tool usage, the Claude Code file
// imports it, and the agents' tool guide names every tool and skill.

// skippedDirs are directory names markdownFiles never descends into.
var skippedDirs = map[string]bool{
	".git": true, "node_modules": true, "testdata": true, ".history": true,
	"__MACOSX": true, ".worktrees": true, "worktrees": true, ".remember": true,
	".superpowers": true, ".vscode": true, ".vscode-test": true,
	".playwright-mcp": true, "dist": true, "out": true,
}

// skippedPaths are repository-relative prefixes markdownFiles leaves out:
// documents mind-palace manages and the historical plans and specs.
var skippedPaths = []string{"docs/plans", "docs/stories", "docs/superpowers"}

// markdownFiles returns every *.md under root that the docs tests check.
func markdownFiles(t *testing.T, root string) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if skippedDirs[d.Name()] || strings.HasPrefix(d.Name(), "wiz") {
				return filepath.SkipDir
			}
			for _, p := range skippedPaths {
				if rel == p {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if strings.HasSuffix(d.Name(), ".md") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(files)
	return files
}

var fenceLine = regexp.MustCompile("^\\s*(```|~~~)")

// stripFences returns md with every fenced code block removed, so a heading
// or link inside an example is not taken for a real one.
func stripFences(md string) string {
	var out []string
	inFence := false
	for _, line := range strings.Split(md, "\n") {
		if fenceLine.MatchString(line) {
			inFence = !inFence
			continue
		}
		if !inFence {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}

var (
	headingLine = regexp.MustCompile(`^#{1,6}\s+(.*?)\s*#*\s*$`)
	inlineCode  = regexp.MustCompile("`[^`]*`")
	mdLink      = regexp.MustCompile(`\]\(([^)\s]+)(?:\s+"[^"]*")?\)`)
)

// headingSlugs returns the GitHub anchor of every heading outside fenced code
// blocks: lowercased, with everything but letters, digits, spaces, hyphens
// and underscores removed, spaces turned to hyphens, and a repeated slug
// suffixed -1, -2, ….
func headingSlugs(md string) map[string]bool {
	slugs := map[string]bool{}
	seen := map[string]int{}
	for _, line := range strings.Split(stripFences(md), "\n") {
		m := headingLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		slug := githubSlug(m[1])
		if n, dup := seen[slug]; dup {
			seen[slug] = n + 1
			slug = slug + "-" + strconv.Itoa(n+1)
		} else {
			seen[slug] = 0
		}
		slugs[slug] = true
	}
	return slugs
}

func githubSlug(heading string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(heading) {
		switch {
		case r == ' ':
			b.WriteRune('-')
		case r == '-' || r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
		}
	}
	return b.String()
}

// markdownLinks returns the target of every `](target)` outside fenced code
// blocks and inline code, images included.
func markdownLinks(md string) []string {
	text := inlineCode.ReplaceAllString(stripFences(md), "``")
	var targets []string
	for _, m := range mdLink.FindAllStringSubmatch(text, -1) {
		targets = append(targets, m[1])
	}
	return targets
}

var toolNameLine = regexp.MustCompile(`^\s*name:\s+"([a-z_]+)",$`)

// sessionToolNames returns the names of every tool the session MCP server
// (mind-palace/session/sessionmcp) declares, in any mode, sorted.
func sessionToolNames(t *testing.T, root string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(root, "mind-palace", "session", "sessionmcp", "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	set := map[string]bool{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(b), "\n") {
			if m := toolNameLine.FindStringSubmatch(line); m != nil {
				set[m[1]] = true
			}
		}
	}
	names := make([]string, 0, len(set))
	for n := range set {
		names = append(names, n)
	}
	sort.Strings(names)
	if len(names) < 20 {
		t.Fatalf("found only %d session tool names in session/sessionmcp (%v): the name: pattern has gone stale", len(names), names)
	}
	return names
}

func TestHeadingSlugs(t *testing.T) {
	md := "## Where the hooks are registered\n\n### How `scripts/clued` finds the binary\n\n### 2.1 Registrations\n\n## Install\n\ntext\n\n## Install\n\n```\n## not a heading\n```\n\n## search_memory\n"
	got := headingSlugs(md)
	for _, want := range []string{"where-the-hooks-are-registered", "how-scriptsclued-finds-the-binary", "21-registrations", "install", "install-1", "search_memory"} {
		if !got[want] {
			t.Errorf("missing slug %q in %v", want, got)
		}
	}
	if got["not-a-heading"] {
		t.Error("a heading inside a fence counted")
	}
}

func TestDocsLinksResolve(t *testing.T) {
	root := repoRoot(t)
	files := markdownFiles(t, root)
	checked := 0
	defer func() { t.Logf("%d relative links checked in %d Markdown files", checked, len(files)) }()
	for _, file := range files {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		rel, _ := filepath.Rel(root, file)
		for _, target := range markdownLinks(string(b)) {
			if strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") || strings.HasPrefix(target, "mailto:") || strings.HasPrefix(target, "<") {
				continue
			}
			checked++
			path, anchor, _ := strings.Cut(target, "#")
			if p, err := url.PathUnescape(path); err == nil {
				path = p
			}
			var abs string
			switch {
			case path == "":
				abs = file
			case strings.HasPrefix(path, "/"):
				abs = filepath.Join(root, path)
			default:
				abs = filepath.Join(filepath.Dir(file), path)
			}
			if _, err := os.Stat(abs); err != nil {
				t.Errorf("%s: link %q: no such file", rel, target)
				continue
			}
			if anchor == "" || !strings.HasSuffix(abs, ".md") {
				continue
			}
			tb, err := os.ReadFile(abs)
			if err != nil {
				t.Fatal(err)
			}
			if !headingSlugs(string(tb))[anchor] {
				trel, _ := filepath.Rel(root, abs)
				t.Errorf("%s: link %q: no heading %q in %s", rel, target, anchor, trel)
			}
		}
	}
}
