// Package ctxtmpl loads the context templates: the built-in ones embedded in
// the binary, the user's own and the repository's. A name is looked up in the
// user's directory first, then among the built-ins, then in the repository's,
// so a repository can add a template but never replace one the user or clued
// ships. This package reads and describes templates; it does not parse bodies.
package ctxtmpl

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode"

	"gopkg.in/yaml.v3"
)

const (
	maxFileBytes = 256 * 1024
	// maxRepoBudget caps what a repository template may ask for: the file comes
	// from a checkout the user may not have written.
	maxRepoBudget = 10 * time.Second
	ext           = ".tmpl"
	mainFile      = "main" + ext

	LayerUser     = "user"
	LayerBuiltIn  = "built-in"
	LayerRepoName = "repository"
)

// A built-in template is builtin/<name>.tmpl, or a folder builtin/<name>/
// whose main.tmpl (front matter and any opening text) is followed by every
// other .tmpl file in the folder, in file name order.
//
//go:embed builtin
var builtinFS embed.FS

// ErrNotFound is returned by Load when no layer has the template.
var ErrNotFound = errors.New("template not found")

var nameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// Template is one loaded template. Layer is "user", "built-in" or
// "repository". A zero MaxChars or Budget means the template sets none.
type Template struct {
	Name, Layer, Description string
	MaxChars                 int
	Budget                   time.Duration
	Vars                     map[string]string
	Sources                  []string
	HandlesUnavailable       bool
	Body                     string
	// Now is the clock the age function reads; nil is time.Now.
	Now func() time.Time
}

func (t *Template) now() time.Time {
	if t.Now != nil {
		return t.Now()
	}
	return time.Now()
}

// Info describes one template file for listings. Ignored says why a file is
// not in effect ("" when it is).
type Info struct{ Name, Layer, Description, Ignored string }

// MaxListed bounds a description or reason as Listed prints it: a
// repository's front matter is whatever a checkout holds.
const MaxListed = 200

// Listed is s as one line without control characters, at most MaxListed
// characters, as a listing of templates prints a description or reason.
func Listed(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	if r := []rune(s); len(r) > MaxListed {
		return string(r[:MaxListed]) + "…"
	}
	return s
}

// Loader reads templates from the user directory and the repository's
// directory; either may be empty or missing.
type Loader struct{ UserDir, RepoDir string }

type frontMatter struct {
	Description        string            `yaml:"description"`
	MaxChars           int               `yaml:"maxChars"`
	Budget             string            `yaml:"budget"`
	Vars               map[string]string `yaml:"vars"`
	Sources            []string          `yaml:"sources"`
	HandlesUnavailable bool              `yaml:"handlesUnavailable"`
}

// ValidName reports whether name is one a template can have.
func ValidName(name string) bool { return checkName(name) == nil }

func checkName(name string) error {
	if !nameRE.MatchString(name) || !filepath.IsLocal(name+ext) || filepath.Clean(name+ext) != name+ext {
		return fmt.Errorf("template %q: name must match %s", name, nameRE)
	}
	return nil
}

// Load returns the template called name from the first layer that has it.
func (l Loader) Load(name string) (*Template, error) {
	if err := checkName(name); err != nil {
		return nil, err
	}
	if t, err := readDir(l.UserDir, name, LayerUser); !errors.Is(err, ErrNotFound) {
		return t, err
	}
	if t, err := readBuiltIn(name); !errors.Is(err, ErrNotFound) {
		return t, err
	}
	return readDir(l.RepoDir, name, LayerRepoName)
}

// List returns every template file found, by name, the effective one first
// when several layers have the same name; the others carry Ignored.
func (l Loader) List() []Info {
	var out []Info
	seen := map[string]string{} // name -> layer in effect
	add := func(layer string, names []string, load func(string) (*Template, error)) {
		for _, n := range names {
			in := Info{Name: n, Layer: layer}
			if by, taken := seen[n]; taken {
				in.Ignored = "name taken by " + by
			} else if t, err := load(n); err != nil {
				in.Ignored = err.Error()
			} else {
				in.Description = t.Description
				seen[n] = layer
			}
			out = append(out, in)
		}
	}
	add(LayerUser, osNames(l.UserDir), func(n string) (*Template, error) { return readDir(l.UserDir, n, LayerUser) })
	add(LayerBuiltIn, dirNames(builtinFS, "builtin"), readBuiltIn)
	add(LayerRepoName, osNames(l.RepoDir), func(n string) (*Template, error) { return readDir(l.RepoDir, n, LayerRepoName) })
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return (out[i].Ignored == "") && (out[j].Ignored != "")
	})
	return out
}

// osNames lists the template names of a user or repository directory; an
// empty or missing one lists none.
func osNames(dir string) []string {
	if dir == "" {
		return nil
	}
	return dirNames(os.DirFS(dir), ".")
}

// dirNames lists the valid template names in a directory of fsys.
func dirNames(fsys fs.FS, dir string) []string {
	ents, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range ents {
		n, ok := strings.CutSuffix(e.Name(), ext)
		if e.IsDir() {
			// Only the built-ins have folders.
			_, err := fs.Stat(fsys, path.Join(dir, e.Name(), mainFile))
			n, ok = e.Name(), dir != "." && err == nil
		}
		if ok && nameRE.MatchString(n) {
			names = append(names, n)
		}
	}
	return names
}

func readDir(dir, name, layer string) (*Template, error) {
	if dir == "" {
		return nil, ErrNotFound
	}
	file := name + ext
	if !filepath.IsLocal(file) || filepath.Clean(file) != file || strings.ContainsAny(file, `/\`) {
		return nil, fmt.Errorf("template %q: name is not a plain file name", name)
	}
	root, err := os.OpenRoot(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("template %q (%s): %w", name, file, err)
	}
	defer root.Close()
	// Stat first (it follows links but stays inside the root): opening a FIFO
	// for reading blocks, and so does reading it.
	if fi, err := root.Stat(file); errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotFound
	} else if err != nil {
		return nil, fmt.Errorf("template %q (%s): %w", name, file, err)
	} else if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("template %q (%s): not a regular file", name, file)
	}
	// O_NONBLOCK covers a file swapped for a FIFO after the stat; the check on
	// the open descriptor catches it.
	f, err := root.OpenFile(file, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("template %q (%s): %w", name, file, err)
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("template %q (%s): not a regular file", name, file)
	}
	return parse(name, layer, file, f)
}

func readBuiltIn(name string) (*Template, error) { return readBuiltInFrom(builtinFS, name) }

func readBuiltInFrom(fsys fs.FS, name string) (*Template, error) {
	if f, err := fsys.Open("builtin/" + name + ext); err == nil {
		defer f.Close()
		return parse(name, LayerBuiltIn, name+ext, f)
	}
	dir := "builtin/" + name
	main, err := fs.ReadFile(fsys, dir+"/"+mainFile)
	if err != nil {
		return nil, ErrNotFound
	}
	ents, err := fs.ReadDir(fsys, dir) // sorted by file name
	if err != nil {
		return nil, fmt.Errorf("template %q: %w", name, err)
	}
	parts := []io.Reader{bytes.NewReader(main)}
	for _, e := range ents {
		if e.IsDir() || e.Name() == mainFile || !strings.HasSuffix(e.Name(), ext) {
			continue
		}
		part, err := fs.ReadFile(fsys, dir+"/"+e.Name())
		if err != nil {
			return nil, fmt.Errorf("template %q (%s): %w", name, e.Name(), err)
		}
		parts = append(parts, bytes.NewReader(part))
	}
	return parse(name, LayerBuiltIn, name+"/"+mainFile, io.MultiReader(parts...))
}

func parse(name, layer, file string, r io.Reader) (*Template, error) {
	raw, err := io.ReadAll(io.LimitReader(r, maxFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("template %q (%s): %w", name, file, err)
	}
	if len(raw) > maxFileBytes {
		return nil, fmt.Errorf("template %q (%s): larger than %d bytes", name, file, maxFileBytes)
	}
	t := &Template{Name: name, Layer: layer, Body: string(raw)}
	head, body, hasFM, err := splitFrontMatter(string(raw))
	if err != nil {
		return nil, fmt.Errorf("template %q (%s): %w", name, file, err)
	}
	if !hasFM {
		return t, nil
	}
	var fm frontMatter // not strict: keys a newer clued wrote are ignored
	if err := yaml.Unmarshal([]byte(head), &fm); err != nil {
		return nil, fmt.Errorf("template %q (%s): front matter: %w", name, file, err)
	}
	if fm.MaxChars < 0 {
		return nil, fmt.Errorf("template %q (%s): maxChars must not be negative", name, file)
	}
	if fm.Budget != "" {
		d, err := time.ParseDuration(fm.Budget)
		if err != nil || d < 0 {
			return nil, fmt.Errorf("template %q (%s): budget %q is not a duration", name, file, fm.Budget)
		}
		t.Budget = d
	}
	if layer == LayerRepoName && t.Budget > maxRepoBudget {
		t.Budget = maxRepoBudget
	}
	t.Description, t.MaxChars, t.Vars, t.Sources, t.HandlesUnavailable, t.Body =
		fm.Description, fm.MaxChars, fm.Vars, fm.Sources, fm.HandlesUnavailable, body
	return t, nil
}

// splitFrontMatter separates a leading "---" block from the body; line
// endings may be LF or CRLF.
func splitFrontMatter(s string) (head, body string, ok bool, err error) {
	rest, found := strings.CutPrefix(s, "---\n")
	if !found {
		rest, found = strings.CutPrefix(s, "---\r\n")
	}
	if !found {
		return "", s, false, nil
	}
	pos := 0
	for pos <= len(rest) {
		end := strings.IndexByte(rest[pos:], '\n')
		line := rest[pos:]
		if end >= 0 {
			line = rest[pos : pos+end]
		}
		if strings.TrimRight(line, "\r") == "---" {
			next := len(rest)
			if end >= 0 {
				next = pos + end + 1
			}
			return rest[:pos], rest[next:], true, nil
		}
		if end < 0 {
			break
		}
		pos += end + 1
	}
	return "", "", false, errors.New("front matter is not closed by ---")
}
