package agentguide

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// guideEnv is a folder for instruction files and a record in another one.
type guideEnv struct{ dir, record string }

func newEnv(t *testing.T) guideEnv {
	t.Helper()
	return guideEnv{t.TempDir(), filepath.Join(t.TempDir(), "data", RecordName)}
}

func (e guideEnv) file(name string) string { return filepath.Join(e.dir, name) }

func (e guideEnv) write(t *testing.T, name, content string) string {
	t.Helper()
	p := e.file(name)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func (e guideEnv) add(t *testing.T, file string) Change {
	t.Helper()
	c, err := Add(file, e.record, false)
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	return c
}

func (e guideEnv) remove(t *testing.T) []Change {
	t.Helper()
	c, err := Remove(e.record, false)
	if err != nil {
		t.Fatalf("Remove: %v", err)
	}
	return c
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func gone(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("%s is still there (%v)", path, err)
	}
}

func TestAddThenRemoveGivesTheFileBack(t *testing.T) {
	for name, content := range map[string]string{
		"newline at the end":    "# Rules\n\nBe kind.\n",
		"no newline at the end": "# Rules\n\nBe kind.",
		"blank line at the end": "# Rules\n\n",
		"CRLF":                  "# Rules\r\n\r\nBe kind.\r\n",
		"CRLF, no newline":      "# Rules\r\n\r\nBe kind.",
		"mixed line ends":       "# Rules\r\nBe\nkind.\r\n",
		"empty":                 "",
		"not UTF-8":             "caf\xe9\n",
		"lone CR at the end":    "# Rules\nBe kind.\r",
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			p := e.write(t, "AGENTS.md", content)
			if c := e.add(t, p); c.Action != Appended || c.File != p {
				t.Fatalf("Add = %+v", c)
			}
			got := read(t, p)
			want := Block
			if strings.Contains(content, "\r\n") {
				want = strings.ReplaceAll(Block, "\n", "\r\n")
			}
			if !strings.HasPrefix(got, content) || !strings.Contains(got, want) {
				t.Fatalf("after Add: %q", got)
			}
			if c := e.remove(t); len(c) != 1 || c[0].Action != Removed {
				t.Fatalf("Remove = %+v", c)
			}
			if got := read(t, p); got != content {
				t.Errorf("after Remove: %q, want %q", got, content)
			}
			gone(t, e.record)
		})
	}
}

func TestAddTwiceChangesNothing(t *testing.T) {
	e := newEnv(t)
	p := e.write(t, "AGENTS.md", "# Rules\r\n")
	e.add(t, p)
	file, record := read(t, p), read(t, e.record)
	if c := e.add(t, p); c.Action != Unchanged {
		t.Errorf("second Add = %+v", c)
	}
	if read(t, p) != file || read(t, e.record) != record {
		t.Error("the second Add wrote something")
	}
}

// A current block setup did not add (a teammate's, through git) is not
// setup's to remove.
func TestAddDoesNotRecordABlockItDidNotWrite(t *testing.T) {
	e := newEnv(t)
	p := e.write(t, "AGENTS.md", "# Rules\n\n"+Block+"\n")
	if c := e.add(t, p); c.Action != Unchanged {
		t.Errorf("Add = %+v", c)
	}
	gone(t, e.record)
}

func TestAddReplacesAnOlderBlockInPlace(t *testing.T) {
	e := newEnv(t)
	old := startMarker + "\r\nold text\r\n" + endMarker
	p := e.write(t, "AGENTS.md", "above\r\n\r\n"+old+"\r\nbelow")
	if c := e.add(t, p); c.Action != Replaced {
		t.Fatalf("Add = %+v", c)
	}
	want := "above\r\n\r\n" + strings.ReplaceAll(Block, "\n", "\r\n") + "\r\nbelow"
	if got := read(t, p); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	e.remove(t)
	if got := read(t, p); got != "above\r\n\r\nbelow" {
		t.Errorf("after Remove: %q", got)
	}
}

// What the user wrote around the block after setup stays, apart from it.
func TestRemoveKeepsLaterEdits(t *testing.T) {
	e := newEnv(t)
	p := e.write(t, "AGENTS.md", "above")
	e.add(t, p)
	e.write(t, "AGENTS.md", "top\n"+read(t, p)+"below\n")
	e.remove(t)
	if got := read(t, p); got != "top\nabove\n\nbelow\n" {
		t.Errorf("got %q", got)
	}
}

// A checkout or an editor may change the line ends or the blank line above
// the block after setup: only a whole line end that is still that blank line
// goes with the block.
func TestRemoveAfterTheLineEndsChanged(t *testing.T) {
	toCRLF := func(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") }
	toLF := func(s string) string { return strings.ReplaceAll(s, "\r\n", "\n") }
	noBlankLine := func(s string) string {
		s = strings.Replace(s, "\r\n\r\n"+startMarker, "\r\n"+startMarker, 1)
		return strings.Replace(s, "\n\n"+startMarker, "\n"+startMarker, 1)
	}
	for name, tc := range map[string]struct {
		content string
		change  func(string) string
		want    string
	}{
		"LF to CRLF":                      {"# Rules\nBe kind.\n", toCRLF, "# Rules\r\nBe kind.\r\n"},
		"LF to CRLF, no final newline":    {"# Rules\nBe kind.", toCRLF, "# Rules\r\nBe kind."},
		"CRLF to LF":                      {"# Rules\r\nBe kind.\r\n", toLF, "# Rules\nBe kind.\n"},
		"CRLF to LF, no final newline":    {"# Rules\r\nBe kind.", toLF, "# Rules\nBe kind."},
		"blank line deleted":              {"# Rules\nBe kind.\n", noBlankLine, "# Rules\nBe kind.\n"},
		"blank line deleted, CRLF":        {"# Rules\r\nBe kind.\r\n", noBlankLine, "# Rules\r\nBe kind.\r\n"},
		"blank line deleted, none before": {"# Rules\nBe kind.", noBlankLine, "# Rules\nBe kind.\n"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			p := e.write(t, "AGENTS.md", tc.content)
			e.add(t, p)
			e.write(t, "AGENTS.md", tc.change(read(t, p)))
			e.remove(t)
			if got := read(t, p); got != tc.want {
				t.Errorf("after Remove: %q, want %q", got, tc.want)
			}
		})
	}
}

func TestCreatedFileIsDeletedOnlyWhenNothingElseIsInIt(t *testing.T) {
	e := newEnv(t)
	p := e.file("AGENTS.md")
	if c := e.add(t, p); c.Action != Created || read(t, p) != Block+"\n" {
		t.Fatalf("Add = %+v, file %q", c, read(t, p))
	}
	if c := e.remove(t); c[0].Action != Deleted {
		t.Errorf("Remove = %+v", c)
	}
	gone(t, p)

	e.add(t, p)
	e.write(t, "AGENTS.md", read(t, p)+"mine\n")
	if c := e.remove(t); c[0].Action != Removed || read(t, p) != "mine\n" {
		t.Errorf("Remove = %+v, file %q", c, read(t, p))
	}

	// A file setup did not create stays, even empty.
	e.write(t, "AGENTS.md", "")
	e.add(t, p)
	e.remove(t)
	if got := read(t, p); got != "" {
		t.Errorf("got %q", got)
	}
}

func TestSymlinkStaysASymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need a privilege on Windows")
	}
	e := newEnv(t)
	target := e.write(t, "shared.md", "shared\n")
	link := e.file("AGENTS.md")
	if err := os.Symlink("shared.md", link); err != nil {
		t.Fatal(err)
	}
	c := e.add(t, link)
	if want, _ := filepath.EvalSymlinks(target); c.Target != want {
		t.Errorf("Target = %q, want %q", c.Target, want)
	}
	if !strings.Contains(read(t, target), Block) {
		t.Error("the target has no block")
	}
	e.remove(t)
	if read(t, target) != "shared\n" {
		t.Errorf("target: %q", read(t, target))
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the link was replaced (%v)", err)
	}

	os.Remove(target)
	if _, err := Add(link, e.record, true); err == nil || !strings.Contains(err.Error(), "dangling") {
		t.Errorf("a dangling link: %v", err)
	}
}

func TestDamagedMarkersAreRefused(t *testing.T) {
	for name, tc := range map[string]struct{ content, want string }{
		"no end":        {"a\n" + startMarker + "\nb\n", "end marker"},
		"no start":      {"a\n" + endMarker + "\nb\n", "start marker"},
		"end first":     {endMarker + "\n" + startMarker + "\n", "before"},
		"two blocks":    {Block + "\n" + Block + "\n", "more than one"},
		"text beside":   {startMarker + " note\nb\n" + endMarker + "\n", "line of its own"},
		"UTF-16 file":   {"\xff\xfea\x00", "UTF-16"},
		"text after it": {startMarker + "\nb\n" + endMarker + " mine\n", "line of its own"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			p := e.write(t, "AGENTS.md", tc.content)
			_, err := Add(p, e.record, false)
			if !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), p) {
				t.Errorf("Add: %v, want a refusal naming the file and %q", err, tc.want)
			}
			if read(t, p) != tc.content {
				t.Error("the file changed")
			}
			gone(t, e.record)
		})
	}
}

// One damaged file does not stop the others, and stays recorded.
func TestRemoveGoesOnPastAFileItRefuses(t *testing.T) {
	e := newEnv(t)
	bad, good, lost, clean := e.file("a.md"), e.write(t, "b.md", "b\n"), e.file("c.md"), e.file("d.md")
	for _, p := range []string{bad, good, lost, clean} {
		e.add(t, p)
	}
	e.write(t, "a.md", startMarker+"\nhalf\n")
	os.Remove(lost)
	e.write(t, "d.md", "no block\n")

	c, err := Remove(e.record, false)
	if !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), bad) {
		t.Fatalf("Remove error: %v", err)
	}
	var got []string
	for _, x := range c {
		got = append(got, x.Action)
	}
	if want := "failed removed missing absent"; strings.Join(got, " ") != want {
		t.Errorf("actions %v, want %s", got, want)
	}
	if read(t, good) != "b\n" || read(t, clean) != "no block\n" || read(t, bad) != startMarker+"\nhalf\n" {
		t.Error("a file is not as expected")
	}
	if r := read(t, e.record); !strings.Contains(r, bad) || strings.Contains(r, good) {
		t.Errorf("record: %s", r)
	}
}

func TestDryRunWritesNothing(t *testing.T) {
	e := newEnv(t)
	p := e.file("AGENTS.md")
	if c, err := Add(p, e.record, true); err != nil || c.Action != Created {
		t.Fatalf("Add = %+v, %v", c, err)
	}
	gone(t, p)
	gone(t, e.record)
	e.add(t, p)
	record := read(t, e.record)
	if c, err := Remove(e.record, true); err != nil || c[0].Action != Deleted {
		t.Fatalf("Remove = %+v, %v", c, err)
	}
	if read(t, p) != Block+"\n" || read(t, e.record) != record {
		t.Error("the dry run wrote something")
	}
}

func TestAddThatCannotWriteLeavesNoRecord(t *testing.T) {
	e := newEnv(t)
	if _, err := Add(e.file("no/such/folder/AGENTS.md"), e.record, false); err == nil {
		t.Fatal("no error")
	}
	gone(t, e.record)
}

func TestRemoveWithoutARecord(t *testing.T) {
	e := newEnv(t)
	if c := e.remove(t); len(c) != 0 {
		t.Errorf("got %+v", c)
	}
}

func TestRecordWithARelativePathIsRefused(t *testing.T) {
	e := newEnv(t)
	os.MkdirAll(filepath.Dir(e.record), 0o700)
	os.WriteFile(e.record, []byte(`{"files":[{"path":"AGENTS.md"}]}`), 0o600)
	if _, err := Remove(e.record, false); err == nil {
		t.Error("no error")
	}
}

func TestChooseFile(t *testing.T) {
	e := newEnv(t)
	check := func(want string) {
		t.Helper()
		if got := ChooseFile(e.dir); got != e.file(want) {
			t.Errorf("ChooseFile = %s, want %s", got, want)
		}
	}
	check("AGENTS.md") // neither exists: what would be created
	os.Mkdir(e.file(".claude"), 0o755)
	e.write(t, ".claude/CLAUDE.md", "x")
	check(filepath.Join(".claude", "CLAUDE.md"))
	e.write(t, "CLAUDE.md", "x")
	check("CLAUDE.md")
	e.write(t, "AGENTS.md", "x")
	check("AGENTS.md")
}

func TestBlock(t *testing.T) {
	lines := strings.Split(Block, "\n")
	if lines[0] != startMarker || lines[len(lines)-1] != endMarker || len(lines) > 18 {
		t.Errorf("the block is not a short text between its markers (%d lines)", len(lines))
	}
	if bytes.ContainsAny([]byte(Block), "@\r") {
		t.Error("the block has an import or a carriage return")
	}
}
