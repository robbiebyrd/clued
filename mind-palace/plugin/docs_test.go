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

	"github.com/robbiebyrd/clued/mind-palace/agentguide"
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

// TestDocsAgentsFile keeps the agents' entry file what the design makes it:
// short, about working on this repository only, imported by Claude Code's
// own file rather than duplicated by a root CLAUDE.md (which strict plugin
// validation refuses).
func TestDocsAgentsFile(t *testing.T) {
	root := repoRoot(t)
	b, err := os.ReadFile(filepath.Join(root, "AGENTS.md"))
	if err != nil {
		t.Fatalf("AGENTS.md: %v", err)
	}
	agents := string(b)
	if n := strings.Count(strings.TrimRight(agents, "\n"), "\n") + 1; n > 150 {
		t.Errorf("AGENTS.md has %d lines; the cap is 150 (it is loaded into every session)", n)
	}
	for _, name := range sessionToolNames(t, root) {
		if strings.Contains(agents, "`"+name+"`") {
			t.Errorf("AGENTS.md names the session tool %q: tool usage belongs in docs/agents/using-clued.md", name)
		}
	}
	if !strings.Contains(agents, "docs/agents/using-clued.md") {
		t.Error("AGENTS.md does not point at docs/agents/using-clued.md")
	}

	cb, err := os.ReadFile(filepath.Join(root, ".claude", "CLAUDE.md"))
	if err != nil {
		t.Fatalf(".claude/CLAUDE.md: %v", err)
	}
	claude := string(cb)
	first := ""
	for _, line := range strings.Split(claude, "\n") {
		if strings.TrimSpace(line) != "" {
			first = line
			break
		}
	}
	if first != "@../AGENTS.md" {
		t.Errorf(".claude/CLAUDE.md: first non-blank line is %q, want %q (imports resolve relative to the importing file)", first, "@../AGENTS.md")
	}
	if n := strings.Count(strings.TrimRight(claude, "\n"), "\n") + 1; n > 30 {
		t.Errorf(".claude/CLAUDE.md has %d lines; the cap is 30 (AGENTS.md carries the content)", n)
	}
	if _, err := os.Stat(filepath.Join(root, "CLAUDE.md")); err == nil {
		t.Error("a root CLAUDE.md exists: `claude plugin validate . --strict` fails on it, and it would shadow AGENTS.md")
	}
}

// TestDocsUsingCluedCoversToolsAndSkills keeps the agents' tool guide whole:
// every session MCP tool the binary serves and every skill the plugin ships
// is named in it, so a tool added without a line in the guide fails here.
func TestDocsUsingCluedCoversToolsAndSkills(t *testing.T) {
	root := repoRoot(t)
	page := filepath.Join("docs", "agents", "using-clued.md")
	b, err := os.ReadFile(filepath.Join(root, page))
	if err != nil {
		t.Fatalf("%s: %v", page, err)
	}
	guide := string(b)
	names := sessionToolNames(t, root)
	entries, err := os.ReadDir(filepath.Join(root, "skills"))
	if err != nil {
		t.Fatalf("skills: %v", err)
	}
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	for _, name := range names {
		if !strings.Contains(guide, "`"+name+"`") {
			t.Errorf("%s does not mention %q", page, name)
		}
	}
}

// TestDocsReadmeGuidesLinksEveryPage checks that README.md, the front door
// for people, links every page under docs/ and docs/agents/: a page nothing
// in README reaches is a page a person never finds.
func TestDocsReadmeGuidesLinksEveryPage(t *testing.T) {
	root := repoRoot(t)
	b, err := os.ReadFile(filepath.Join(root, "README.md"))
	if err != nil {
		t.Fatalf("README.md: %v", err)
	}
	readme := string(b)
	for _, dir := range []string{"docs", filepath.Join("docs", "agents")} {
		entries, err := os.ReadDir(filepath.Join(root, dir))
		if err != nil {
			t.Fatalf("%s: %v", dir, err)
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
				continue
			}
			page := filepath.ToSlash(filepath.Join(dir, e.Name()))
			if !strings.Contains(readme, "]("+page+")") {
				t.Errorf("README.md does not link %s", page)
			}
		}
	}
}

// TestDocsAgentGuideBlock checks the block `mind-palace agent-guide add`
// puts into a user's file against this repository: the page it links is
// here and the session tools it names exist.
func TestDocsAgentGuideBlock(t *testing.T) {
	root := repoRoot(t)
	_, link, ok := strings.Cut(agentguide.Block, "https://github.com/robbiebyrd/clued/blob/main/")
	if !ok {
		t.Fatal("the block links no page of this repository")
	}
	page, _, _ := strings.Cut(link, "\n")
	if _, err := os.Stat(filepath.Join(root, page)); err != nil {
		t.Errorf("the block links %s: %v", page, err)
	}
	known := map[string]bool{"handoff": true} // a kind of `remember`
	for _, name := range sessionToolNames(t, root) {
		known[name] = true
	}
	for _, m := range regexp.MustCompile("`([a-z_]+)`").FindAllStringSubmatch(agentguide.Block, -1) {
		if !known[m[1]] {
			t.Errorf("the block names %q, which is no session tool", m[1])
		}
	}
}
