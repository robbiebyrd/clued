package ctxtmpl

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func write(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestBuiltIns(t *testing.T) {
	for name, max := range map[string]int{"budget": 800, "git-brief": 1500, "impact": 3000, "peers": 2000, "review-brief": 6000, "verify": 3000, "work": 2500} {
		tp, err := Loader{}.Load(name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if tp.Layer != "built-in" || tp.MaxChars != max || tp.Body == "" || tp.Description == "" {
			t.Errorf("%s: %+v", name, tp)
		}
	}
}

func TestUserReplacesBuiltIn(t *testing.T) {
	u := t.TempDir()
	write(t, u, "git-brief.tmpl", "mine")
	tp, err := Loader{UserDir: u}.Load("git-brief")
	if err != nil {
		t.Fatal(err)
	}
	if tp.Layer != "user" || tp.Body != "mine" {
		t.Errorf("%+v", tp)
	}
}

func TestRepoCannotReplace(t *testing.T) {
	u, r := t.TempDir(), t.TempDir()
	write(t, u, "mine.tmpl", "user body")
	write(t, r, "git-brief.tmpl", "repo body")
	write(t, r, "mine.tmpl", "repo body")
	l := Loader{UserDir: u, RepoDir: r}
	for name, layer := range map[string]string{"git-brief": "built-in", "mine": "user"} {
		tp, err := l.Load(name)
		if err != nil || tp.Layer != layer || strings.Contains(tp.Body, "repo body") {
			t.Fatalf("%s: %+v %v", name, tp, err)
		}
	}
	want := map[string]string{"git-brief": "name taken by built-in", "mine": "name taken by user"}
	got := map[string]string{}
	for _, in := range l.List() {
		if in.Layer == "repository" {
			got[in.Name] = in.Ignored
		}
	}
	for n, w := range want {
		if got[n] != w {
			t.Errorf("%s: Ignored %q, want %q", n, got[n], w)
		}
	}
}

func TestRepoAdds(t *testing.T) {
	r := t.TempDir()
	write(t, r, "team.tmpl", "---\ndescription: team view\n---\nbody")
	l := Loader{RepoDir: r}
	tp, err := l.Load("team")
	if err != nil || tp.Layer != "repository" || tp.Description != "team view" || tp.Body != "body" {
		t.Fatalf("%+v %v", tp, err)
	}
	var names []string
	for _, in := range l.List() {
		names = append(names, in.Name)
		if in.Name == "team" && in.Ignored != "" {
			t.Errorf("ignored: %q", in.Ignored)
		}
	}
	if strings.Join(names, ",") != "budget,git-brief,impact,peers,prime,review-brief,team,verify,work" {
		t.Errorf("names %v", names)
	}
	if _, err := l.Load("absent"); !errors.Is(err, ErrNotFound) {
		t.Errorf("err %v", err)
	}
}

func TestNameIsValidated(t *testing.T) {
	r := t.TempDir()
	write(t, filepath.Dir(r), "x.tmpl", "outside")
	for _, name := range []string{"../x", "a/b", "A", "", ".x", "a.b"} {
		_, err := Loader{RepoDir: r, UserDir: r}.Load(name)
		if err == nil || errors.Is(err, ErrNotFound) || !strings.Contains(err.Error(), "template") {
			t.Errorf("%q: %v", name, err)
		}
	}
}

func TestRepoSymlinkOutsideIsRefused(t *testing.T) {
	r, out := t.TempDir(), t.TempDir()
	write(t, out, "secret.tmpl", "secret")
	if err := os.Symlink(filepath.Join(out, "secret.tmpl"), filepath.Join(r, "leak.tmpl")); err != nil {
		t.Skip(err)
	}
	l := Loader{RepoDir: r}
	if tp, err := l.Load("leak"); err == nil {
		t.Fatalf("loaded %+v", tp)
	}
	for _, in := range l.List() {
		if in.Name == "leak" && in.Ignored == "" {
			t.Error("listed as usable")
		}
	}
}

func TestFrontMatter(t *testing.T) {
	u := t.TempDir()
	full := "---\ndescription: d\nmaxChars: 700\nbudget: 3s\nvars:\n  a: b\nsources: [git, pr]\nhandlesUnavailable: true\nfuture: yes\n---\nline1\nline2\n"
	write(t, u, "full.tmpl", full)
	write(t, u, "crlf.tmpl", strings.ReplaceAll(full, "\n", "\r\n"))
	write(t, u, "plain.tmpl", "no front matter\n")
	write(t, u, "bad.tmpl", "---\nmaxChars: lots\n---\nx")
	write(t, u, "unclosed.tmpl", "---\ndescription: d\nbody")
	l := Loader{UserDir: u}
	for _, n := range []string{"full", "crlf"} {
		tp, err := l.Load(n)
		if err != nil {
			t.Fatalf("%s: %v", n, err)
		}
		if tp.Description != "d" || tp.MaxChars != 700 || tp.Budget != 3*time.Second ||
			tp.Vars["a"] != "b" || strings.Join(tp.Sources, ",") != "git,pr" || !tp.HandlesUnavailable ||
			strings.TrimSpace(strings.ReplaceAll(tp.Body, "\r", "")) != "line1\nline2" {
			t.Errorf("%s: %+v", n, tp)
		}
	}
	tp, err := l.Load("plain")
	if err != nil || tp.Body != "no front matter\n" || tp.MaxChars != 0 {
		t.Errorf("%+v %v", tp, err)
	}
	for _, n := range []string{"bad", "unclosed"} {
		if _, err := l.Load(n); err == nil || !strings.Contains(err.Error(), n+".tmpl") {
			t.Errorf("%s: %v", n, err)
		}
	}
}

// A repository template written for a newer clued may carry keys this one
// does not know: they are ignored and the known ones still apply.
func TestNewerRepoTemplateKeepsKnownKeys(t *testing.T) {
	r := t.TempDir()
	write(t, r, "new.tmpl", "---\nschema: 9\ndescription: n\nlayout: {cols: 2}\nmaxChars: 50\n---\nbody")
	tp, err := Loader{RepoDir: r}.Load("new")
	if err != nil || tp.Description != "n" || tp.MaxChars != 50 || tp.Body != "body" {
		t.Fatalf("%+v %v", tp, err)
	}
}

func TestLimits(t *testing.T) {
	u, r := t.TempDir(), t.TempDir()
	write(t, u, "big.tmpl", strings.Repeat("x", 256*1024+1))
	write(t, r, "big2.tmpl", strings.Repeat("x", 256*1024+1))
	write(t, u, "ok.tmpl", strings.Repeat("x", 256*1024))
	write(t, r, "slow.tmpl", "---\nbudget: 1m\n---\nx")
	write(t, u, "uslow.tmpl", "---\nbudget: 1m\n---\nx")
	l := Loader{UserDir: u, RepoDir: r}
	for _, n := range []string{"big", "big2"} {
		if _, err := l.Load(n); err == nil || !strings.Contains(err.Error(), n+".tmpl") {
			t.Errorf("%s: %v", n, err)
		}
	}
	if _, err := l.Load("ok"); err != nil {
		t.Errorf("ok: %v", err)
	}
	if tp, err := l.Load("slow"); err != nil || tp.Budget != 10*time.Second {
		t.Errorf("slow: %+v %v", tp, err)
	}
	if tp, err := l.Load("uslow"); err != nil || tp.Budget != time.Minute {
		t.Errorf("uslow: %+v %v", tp, err)
	}
}

func TestListed(t *testing.T) {
	if got := Listed("  a\n\tb \x1b[31mc\u0085d "); got != "a b [31mc d" {
		t.Errorf("Listed = %q", got)
	}
	long := strings.Repeat("é", MaxListed+10)
	if got := Listed(long); got != strings.Repeat("é", MaxListed)+"…" {
		t.Errorf("Listed(long) = %d runes", len([]rune(got)))
	}
}

func TestBuiltInFolderJoinsMainAndSectionsInNameOrder(t *testing.T) {
	fsys := fstest.MapFS{
		"builtin/big/main.tmpl":      {Data: []byte("---\ndescription: a folder\n---\nhead\n")},
		"builtin/big/20-second.tmpl": {Data: []byte("second\n")},
		"builtin/big/10-first.tmpl":  {Data: []byte("first\n")},
		"builtin/big/notes.md":       {Data: []byte("not included")},
		"builtin/nomain/10-a.tmpl":   {Data: []byte("a")},
		"builtin/flat.tmpl":          {Data: []byte("flat")},
	}
	tmpl, err := readBuiltInFrom(fsys, "big")
	if err != nil {
		t.Fatal(err)
	}
	if tmpl.Description != "a folder" || tmpl.Body != "head\nfirst\nsecond\n" {
		t.Errorf("got %q %q", tmpl.Description, tmpl.Body)
	}
	if _, err := readBuiltInFrom(fsys, "nomain"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a folder without main.tmpl is no template: %v", err)
	}
	if got := dirNames(fsys, "builtin"); !slices.Equal(got, []string{"big", "flat"}) {
		t.Errorf("names = %v", got)
	}
}
