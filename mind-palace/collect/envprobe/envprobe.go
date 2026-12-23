// Package envprobe answers questions about the development environment of a
// project: which languages it uses, what coverage artifacts and frontend
// markers it carries, which build tool serves it, which local port answers,
// and whether a command is on PATH.
//
// Every probe returns exactly one plain-text answer and never an error; a
// failure maps to one of the collect sentinels.
package envprobe

import (
	"context"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/collect"
)

// Probe inspects one project directory.
type Probe struct {
	Root   string         // project directory; "" means the working directory
	Runner collect.Runner // nil means collect.ExecRunner{Timeout: 5 * time.Second}
}

// runner returns the configured Runner or the default one.
func (p Probe) runner() collect.Runner {
	if p.Runner != nil {
		return p.Runner
	}
	return collect.ExecRunner{Timeout: 5 * time.Second}
}

// exists reports whether name (a file or directory) is present in Root.
func (p Probe) exists(name string) bool {
	_, err := os.Stat(collect.Resolve(p.Root, name))
	return err == nil
}

// anyExists reports whether at least one of names is present in Root.
func (p Probe) anyExists(names ...string) bool {
	for _, n := range names {
		if p.exists(n) {
			return true
		}
	}
	return false
}

// hasSuffix reports whether an entry directly in Root ends with one of exts.
func (p Probe) hasSuffix(exts ...string) bool {
	entries, err := os.ReadDir(collect.Resolve(p.Root, "."))
	if err != nil {
		return false
	}
	for _, e := range entries {
		for _, ext := range exts {
			if strings.HasSuffix(e.Name(), ext) {
				return true
			}
		}
	}
	return false
}

// CommandExists returns the resolved path of name on PATH, or "" when it is
// absent or name is empty.
func (p Probe) CommandExists(name string) string {
	if name == "" {
		return ""
	}
	path, err := exec.LookPath(name)
	if err != nil {
		return ""
	}
	return path
}

// DetectStack lists the languages whose marker files are in Root, separated
// by spaces, or collect.Unknown when none is found.
func (p Probe) DetectStack() string {
	var stack []string
	if p.exists("go.mod") {
		stack = append(stack, "Go")
	}
	if p.exists("package.json") {
		stack = append(stack, "TS")
	}
	if p.exists("Cargo.toml") {
		stack = append(stack, "Rust")
	}
	if p.anyExists("pom.xml", "build.gradle") {
		stack = append(stack, "Java")
	}
	if p.hasSuffix(".csproj", ".sln") {
		stack = append(stack, "C#")
	}
	if p.anyExists("requirements.txt", "pyproject.toml") {
		stack = append(stack, "Python")
	}
	if len(stack) == 0 {
		return collect.Unknown
	}
	return strings.Join(stack, " ")
}

// DetectCoverage lists the coverage artifacts present in Root, separated by
// spaces, or "none found".
func (p Probe) DetectCoverage() string {
	var found []string
	if p.exists("coverage.out") {
		found = append(found, "Go:coverage.out")
	}
	if p.exists("coverage") {
		found = append(found, "JS:coverage/")
	}
	if p.exists("cobertura.xml") {
		found = append(found, "cobertura.xml")
	}
	if p.exists("lcov.info") {
		found = append(found, "lcov.info")
	}
	if len(found) == 0 {
		return "none found"
	}
	return strings.Join(found, " ")
}

// DetectFrontend answers collect.Yes when package.json or tsconfig.json is in
// Root, collect.No otherwise.
func (p Probe) DetectFrontend() string {
	if p.anyExists("package.json", "tsconfig.json") {
		return collect.Yes
	}
	return collect.No
}

// cssFrameworks is the detection order of DetectCSSFramework.
var cssFrameworks = []string{"tailwindcss", "styled-components", "@emotion/", "sass", "less"}

// DetectCSSFramework names the first known CSS framework mentioned in
// package.json, or collect.Unknown when none is or the file is unreadable.
func (p Probe) DetectCSSFramework() string {
	data, err := os.ReadFile(collect.Resolve(p.Root, "package.json"))
	if err != nil {
		return collect.Unknown
	}
	text := string(data)
	for _, fw := range cssFrameworks {
		if strings.Contains(text, fw) {
			return fw
		}
	}
	return collect.Unknown
}

// buildTool is one project kind DetectBuildTool recognises: its marker file,
// its label line and the version commands to run.
type buildTool struct {
	marker   string
	label    string
	commands [][]string
}

// buildTools is the detection order of DetectBuildTool.
var buildTools = []buildTool{
	{"Cargo.toml", "=== Rust Project ===", [][]string{{"cargo", "--version"}, {"rustc", "--version"}}},
	{"package.json", "=== Node Project ===", [][]string{{"node", "--version"}, {"npm", "--version"}}},
	{"go.mod", "=== Go Project ===", [][]string{{"go", "version"}}},
	{"pom.xml", "=== Java/Maven Project ===", nil},
	{"build.gradle", "=== Java/Gradle Project ===", nil},
}

// BuildMarkers lists the marker files DetectBuildTool looks for, in its
// detection order.
func BuildMarkers() []string {
	markers := make([]string, 0, len(buildTools))
	for _, t := range buildTools {
		markers = append(markers, t.marker)
	}
	return markers
}

// maxBuildProjects caps how many projects DetectBuildTool lists, the root
// included.
const maxBuildProjects = 8

// miseMarker is the mise config DetectBuildTool notes at the root.
const miseMarker = "mise.toml"

// maxMiseTools caps how many of mise.toml's tools DetectBuildTool lists;
// maxMiseBytes caps how much of the file it reads.
const (
	maxMiseTools = 20
	maxMiseBytes = 64 << 10
)

// skippedBuildDirs are the subdirectories DetectBuildTool never looks in,
// besides symlinks and names starting with a dot.
var skippedBuildDirs = map[string]bool{"node_modules": true, "vendor": true, "testdata": true}

// buildProject is one project DetectBuildTool lists: its directory relative
// to Root ("" for Root itself) and the first project kind whose marker it has.
type buildProject struct {
	dir  string
	tool buildTool
}

// buildDirs lists Root's immediate subdirectories DetectBuildTool looks in,
// sorted by name: no symlinks, no hidden names, none of skippedBuildDirs.
func (p Probe) buildDirs() []string {
	entries, err := os.ReadDir(collect.Resolve(p.Root, "."))
	if err != nil {
		return nil
	}
	var dirs []string
	for _, e := range entries { // os.ReadDir sorts by name
		name := e.Name()
		if e.Type()&fs.ModeSymlink != 0 || !e.IsDir() || strings.HasPrefix(name, ".") || skippedBuildDirs[name] {
			continue
		}
		dirs = append(dirs, name)
	}
	return dirs
}

// buildProjects finds the projects DetectBuildTool lists: Root first, then
// its subdirectories, each with the first marker in buildTools order, at
// most maxBuildProjects.
func (p Probe) buildProjects() []buildProject {
	var projects []buildProject
	for _, dir := range append([]string{""}, p.buildDirs()...) {
		if len(projects) == maxBuildProjects {
			break
		}
		for _, tool := range buildTools {
			if p.exists(filepath.Join(dir, tool.marker)) {
				projects = append(projects, buildProject{dir: dir, tool: tool})
				break
			}
		}
	}
	return projects
}

// BuildMarkerPaths lists, absolute and sorted, every marker file present
// that DetectBuildTool's answer depends on: the build markers in Root and in
// the subdirectories it looks in, and Root's mise.toml.
func (p Probe) BuildMarkerPaths() []string {
	var paths []string
	add := func(rel string) {
		if !p.exists(rel) {
			return
		}
		path := collect.Resolve(p.Root, rel)
		if abs, err := filepath.Abs(path); err == nil {
			path = abs
		}
		paths = append(paths, path)
	}
	for _, dir := range append([]string{""}, p.buildDirs()...) {
		for _, m := range BuildMarkers() {
			add(filepath.Join(dir, m))
		}
	}
	add(miseMarker)
	sort.Strings(paths)
	return paths
}

// DetectBuildTool lists the projects of Root: Root first, then its
// immediate subdirectories by name (no symlinks, hidden names,
// node_modules, vendor or testdata), at most maxBuildProjects, each the
// first project kind whose marker file it has, as a label line followed by
// the output of its version commands; a command that fails or prints
// nothing is skipped. A subdirectory's label names it ("=== Go Project
// (api/) ==="). A mise.toml in Root adds a last line "=== mise (mise.toml)
// ===" followed by the tools its [tools] table pins, one "name version"
// line each (at most maxMiseTools, then "… N more"), or "no tools pinned".
// It answers collect.NoBuildTool when there is neither.
func (p Probe) DetectBuildTool(ctx context.Context) string {
	var lines []string
	projects := p.buildProjects()
	versions := p.versions(ctx, projects)
	for _, proj := range projects {
		label := proj.tool.label
		if proj.dir != "" {
			label = strings.TrimSuffix(label, " ===") + " (" + proj.dir + "/) ==="
		}
		lines = append(lines, label)
		for _, cmd := range proj.tool.commands {
			if out := versions[strings.Join(cmd, " ")]; out != "" {
				lines = append(lines, out)
			}
		}
	}
	if p.exists(miseMarker) {
		lines = append(lines, "=== mise ("+miseMarker+") ===")
		tools := p.miseTools()
		switch {
		case len(tools) == 0:
			lines = append(lines, "no tools pinned")
		case len(tools) > maxMiseTools:
			lines = append(lines, tools[:maxMiseTools]...)
			lines = append(lines, "… "+strconv.Itoa(len(tools)-maxMiseTools)+" more")
		default:
			lines = append(lines, tools...)
		}
	}
	if len(lines) == 0 {
		return collect.NoBuildTool
	}
	return strings.Join(lines, "\n")
}

// versions runs the version commands of projects side by side, each once
// however many projects name it, and returns what each printed, keyed by its
// words; one that failed is left out. Every command runs in the root, as
// before subdirectories were scanned: a subdirectory's own toolchain pin
// (go.mod's toolchain line, rust-toolchain.toml) must not make the probe
// fetch or run another toolchain.
func (p Probe) versions(ctx context.Context, projects []buildProject) map[string]string {
	out := map[string]string{}
	seen := map[string]bool{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, proj := range projects {
		for _, cmd := range proj.tool.commands {
			key := strings.Join(cmd, " ")
			if seen[key] {
				continue
			}
			seen[key] = true
			wg.Go(func() {
				v, err := p.runner().Run(ctx, p.Root, cmd[0], cmd[1:]...)
				if err != nil {
					return
				}
				mu.Lock()
				defer mu.Unlock()
				out[key] = v
			})
		}
	}
	wg.Wait()
	return out
}

// miseTools lists, in file order, the tools Root's mise.toml pins in its
// [tools] table as "name version": a quoted key or string value loses its
// quotes, an array or inline table is kept as written, comments are
// dropped. It reads the file and runs nothing (mise itself may refuse an
// untrusted config or install tools); it answers nil when the file cannot
// be read. Only single-line values are understood, which is how mise
// writes them.
func (p Probe) miseTools() []string {
	f, err := os.Open(collect.Resolve(p.Root, miseMarker))
	if err != nil {
		return nil
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxMiseBytes))
	if err != nil {
		return nil
	}
	var tools []string
	inTools := false
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(stripTOMLComment(line))
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "[") {
			inTools = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(line, "["), "]")) == "tools"
			continue
		}
		if !inTools {
			continue
		}
		key, rest, ok := cutTOMLKey(line)
		if !ok {
			continue
		}
		value, ok := strings.CutPrefix(strings.TrimSpace(rest), "=")
		if !ok {
			continue
		}
		value = unquoteTOML(strings.TrimSpace(value))
		if key == "" || value == "" {
			continue
		}
		tools = append(tools, key+" "+value)
	}
	return tools
}

// stripTOMLComment drops a "#" comment from line, leaving a "#" inside a
// quoted string alone.
func stripTOMLComment(line string) string {
	var quote byte
	for i := 0; i < len(line); i++ {
		switch c := line[i]; {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '#':
			return line[:i]
		}
	}
	return line
}

// cutTOMLKey splits a "key = value" line after its key: a bare key ends at
// the "=", a quoted key at its closing quote, which it loses.
func cutTOMLKey(line string) (key, rest string, ok bool) {
	if q := line[0]; q == '"' || q == '\'' {
		end := strings.IndexByte(line[1:], q)
		if end < 0 {
			return "", "", false
		}
		return line[1 : end+1], line[end+2:], true
	}
	i := strings.IndexByte(line, '=')
	if i < 0 {
		return "", "", false
	}
	return strings.TrimSpace(line[:i]), line[i:], true
}

// unquoteTOML returns a quoted string value without its quotes and any
// other value as it is.
func unquoteTOML(v string) string {
	if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
		return v[1 : len(v)-1]
	}
	return v
}

// DetectPort returns the first of ports that accepts a TCP connection on
// 127.0.0.1, in decimal, or collect.NotDetected when none does.
func (p Probe) DetectPort(ports []int) string {
	for _, port := range ports {
		conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), time.Second)
		if err != nil {
			continue
		}
		conn.Close()
		return strconv.Itoa(port)
	}
	return collect.NotDetected
}
