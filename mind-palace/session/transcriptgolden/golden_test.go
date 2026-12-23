// Package transcriptgolden holds the output of every reader of a transcript
// line, kept as golden files over one synthetic Claude Code session, so a
// change to how lines are read cannot alter a feature unnoticed (story
// 0290-spf, step 0 of design 0041-he5). It has tests only.
//
// The session is in testdata/session: main.jsonl holds one line per shape a
// reader tells apart, each named by its uuid, beside its subagent's file,
// two side files and the hook events some readers join. testdata/golden
// holds the output; readerTable (table_test.go) says which file covers
// which reader.
//
//	go test ./session/transcriptgolden/            # compare
//	go test ./session/transcriptgolden/ -update    # accept the new output
//
// The goldens say what the readers do, not what they should do. With
// MIND_PALACE_TEST_MONGODB_URI set the store readers run on MongoDB too and
// must give the same files; where the two stores differ, MongoDB's answer
// is kept in testdata/golden/mongosession.
//
// testdata/codex holds the same of whole Codex sessions (codex_test.go), one
// file each: the recordings of session/agents/codex/testdata/rollouts, and
// the made-up session of testdata/rollouts for what none of them shows. They
// say what the readers should do, and both stores give the same.
package transcriptgolden

import (
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

var update = flag.Bool("update", false, "rewrite testdata/golden and testdata/codex from the readers' output")

// memory names the store whose output is the golden; another store's is
// compared with it.
const memory = "memsession"

func TestMain(m *testing.M) {
	time.Local = time.UTC // no reader's output may depend on where the test runs
	os.Exit(m.Run())
}

func goldenPath(elem ...string) string {
	return filepath.Join(append([]string{"testdata", "golden"}, elem...)...)
}

// checkGolden compares got with the golden file of that name. A store other
// than the memory store has a file of its own only where its output
// differs.
func checkGolden(t *testing.T, store, name, got string) {
	t.Helper()
	checkGoldenIn(t, goldenPath(), store, name, got)
}

// checkGoldenIn is checkGolden for the goldens in dir.
func checkGoldenIn(t *testing.T, dir, store, name, got string) {
	t.Helper()
	got = strings.TrimRight(got, "\n") + "\n"
	path := filepath.Join(dir, filepath.FromSlash(name))
	if store != memory {
		own := filepath.Join(dir, store, filepath.FromSlash(name))
		if *update {
			base, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(base) == got {
				if err := os.Remove(own); err != nil && !errors.Is(err, fs.ErrNotExist) {
					t.Fatal(err)
				}
				return
			}
			path = own
		} else if _, err := os.Stat(own); err == nil {
			path = own
		}
	}
	if *update {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run with -update to create it)", err)
	}
	if got != string(want) {
		t.Errorf("the output differs from %s (run with -update to accept it):\n%s", path, diff(string(want), got))
	}
}

// diff lists the lines only one of the texts has, at most twenty.
func diff(want, got string) string {
	count := map[string]int{}
	for _, l := range strings.Split(want, "\n") {
		count[l]--
	}
	for _, l := range strings.Split(got, "\n") {
		count[l]++
	}
	var out []string
	add := func(mark, text string, sign int) {
		for _, l := range strings.Split(text, "\n") {
			if count[l]*sign > 0 {
				count[l] -= sign
				out = append(out, mark+l)
			}
		}
	}
	add("- ", want, -1)
	add("+ ", got, 1)
	if len(out) == 0 {
		return "the same lines in another order"
	}
	if len(out) > 20 {
		out = append(out[:20], fmt.Sprintf("… and %d more lines", len(out)-20))
	}
	return strings.Join(out, "\n")
}

// maxText is the longest string a golden holds in full.
const maxText = 340

// short is s, or the start of a long s with its size and hash.
func short(s string) string {
	if len(s) <= maxText {
		return s
	}
	cut := 60
	for !utf8.RuneStart(s[cut]) {
		cut--
	}
	sum := sha256.Sum256([]byte(s))
	return fmt.Sprintf("%s… (%d bytes, sha256 %x)", s[:cut], len(s), sum[:6])
}

// shortLines shortens each line of a text and spells out terminal escapes.
func shortLines(text string) string {
	out := strings.Split(strings.ReplaceAll(text, "\x1b", `\x1b`), "\n")
	for i, l := range out {
		out[i] = short(l)
	}
	return strings.Join(out, "\n")
}

// show is v as one line of JSON: times as the tools print them, vectors as
// numbers, long strings shortened.
func show(v any) string { return jsonText(plain(session.JSONTimes(vectors(v)))) }

func plain(v any) any {
	switch x := v.(type) {
	case string:
		return short(x)
	case map[string]any:
		for k, e := range x {
			x[k] = plain(e)
		}
	case []any:
		for i, e := range x {
			x[i] = plain(e)
		}
	}
	return v
}

// vectors replaces the BSON vector MongoDB keeps an embedding in.
func vectors(v any) any {
	d := session.Doc{"result": v}.Map("result")
	bin, ok := d["v"].(bson.Binary)
	if !ok {
		return v
	}
	out := session.Doc{}
	for k, e := range d {
		out[k] = e
	}
	if vec, err := bson.NewVectorFromBinary(bin); err == nil {
		out["v"], _ = vec.Int8OK()
	}
	return out
}

// groups collects the lines with the same result: a golden lists each
// result once, in order of first appearance, with the lines that gave it
// indented below.
type groups struct {
	order []string
	lines map[string][]string
}

func (g *groups) add(result, line string) {
	if g.lines == nil {
		g.lines = map[string][]string{}
	}
	if _, seen := g.lines[result]; !seen {
		g.order = append(g.order, result)
	}
	g.lines[result] = append(g.lines[result], line)
}

func (g *groups) String() string {
	var b strings.Builder
	for _, result := range g.order {
		fmt.Fprintf(&b, "%s\n%s", result, wrapped(g.lines[result]))
	}
	return b.String()
}

// wrapped lists names, indented, in rows of about 110 characters.
func wrapped(names []string) string {
	var b strings.Builder
	width := 0
	for i, n := range names {
		switch {
		case i == 0:
			b.WriteString("    ")
		case width+len(n) > 106:
			b.WriteString(",\n    ")
			width = 0
		default:
			b.WriteString(", ")
			width += 2
		}
		b.WriteString(n)
		width += len(n)
	}
	b.WriteString("\n")
	return b.String()
}

// sortedKeys are the keys of m in order.
func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
