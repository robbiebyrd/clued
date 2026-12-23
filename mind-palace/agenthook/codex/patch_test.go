package codex_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/codex"
)

func wrap(body ...string) string {
	return "*** Begin Patch\n" + strings.Join(body, "\n") + "\n*** End Patch"
}

func TestParsePatch(t *testing.T) {
	cases := []struct {
		name  string
		patch string
		want  []agenthook.FileOp
	}{
		{"add", wrap("*** Add File: a.txt", "+one", "+two"),
			[]agenthook.FileOp{{Path: "a.txt", Op: agenthook.OpWrite, New: "one\ntwo\n"}}},
		{"two hunks", wrap("*** Update File: a.go", "@@ f", " b1", "-r1", "+a1", " af1", "@@", " b2", "-r2", "+a2", "+a3", " af2"),
			[]agenthook.FileOp{{Path: "a.go", Op: agenthook.OpEdit, Hunks: []agenthook.Hunk{
				{Before: []string{"b1"}, Removed: []string{"r1"}, Added: []string{"a1"}, After: []string{"af1"}},
				{Before: []string{"b2"}, Removed: []string{"r2"}, Added: []string{"a2", "a3"}, After: []string{"af2"}},
			}}}},
		{"delete", wrap("*** Delete File: d.txt"),
			[]agenthook.FileOp{{Path: "d.txt", Op: agenthook.OpDelete}}},
		{"move", wrap("*** Update File: p.go", "*** Move to: q.go", "@@", "-a", "+b"),
			[]agenthook.FileOp{{Path: "q.go", From: "p.go", Op: agenthook.OpMove, Hunks: []agenthook.Hunk{{Removed: []string{"a"}, Added: []string{"b"}}}}}},
		{"traversal as written", wrap("*** Delete File: ../x"),
			[]agenthook.FileOp{{Path: "../x", Op: agenthook.OpDelete}}},
	}
	for _, c := range cases {
		got, err := codex.ParsePatch(c.patch)
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %+v (%v)\nwant %+v", c.name, got, err, c.want)
		}
	}
	three, err := codex.ParsePatch(wrap("*** Add File: a", "+x", "*** Update File: b", "-y", "+z", "*** Delete File: c"))
	if err != nil || len(three) != 3 || three[0].Op != agenthook.OpWrite || three[1].Op != agenthook.OpEdit || three[2].Op != agenthook.OpDelete {
		t.Errorf("three files: %+v (%v)", three, err)
	}
}

func TestParsePatchMalformed(t *testing.T) {
	for _, p := range []string{"", "no patch", "*** Add File: a\n+x", "*** Begin Patch\n*** Move to: x\n*** End Patch", "*** Begin Patch\n+orphan\n*** End Patch"} {
		if _, err := codex.ParsePatch(p); err == nil && !strings.HasPrefix(p, "*** Add") {
			t.Errorf("%q: no error", p)
		}
	}
}

func TestParsePatchTrimsHeaders(t *testing.T) {
	got, err := codex.ParsePatch("*** Begin Patch\n  *** Update File:   ../x.go  \n-a\n+b\n*** End Patch")
	if err != nil || len(got) != 1 || got[0].Path != "../x.go" {
		t.Errorf("got %+v (%v)", got, err)
	}
}

func TestParsePatchPartialOnError(t *testing.T) {
	got, err := codex.ParsePatch(wrap("*** Delete File: a", "*** Update File: b", "-x", "+y", "*** Delete File: c", "junk"))
	if err == nil || len(got) != 3 {
		t.Errorf("got %+v (%v)", got, err)
	}
}

func TestParsePatchHeaderInsideHunkIsContext(t *testing.T) {
	got, err := codex.ParsePatch("*** Begin Patch\n*** Update File: x\n@@\n-a\n *** Update File: y\n+b\n*** End Patch")
	if err != nil || len(got) != 1 || got[0].Path != "x" {
		t.Fatalf("got %+v (%v)", got, err)
	}
	if h := got[0].Hunks; len(h) != 2 || len(h[1].Before) != 1 || h[1].Before[0] != "*** Update File: y" {
		t.Errorf("hunks = %+v", h)
	}
	// An indented End Patch inside a hunk is context too: the patch is unterminated.
	if _, err := codex.ParsePatch("*** Begin Patch\n*** Update File: x\n@@\n-a\n+b\n  *** End Patch"); err == nil {
		t.Error("indented End Patch inside a hunk accepted")
	}
}

func TestParsePatchRequiresEndAndNothingAfter(t *testing.T) {
	got, err := codex.ParsePatch("*** Begin Patch\n*** Delete File: a")
	if err == nil || len(got) != 1 {
		t.Errorf("missing End Patch: %+v (%v)", got, err)
	}
	got, err = codex.ParsePatch("*** Begin Patch\n*** Delete File: a\n*** End Patch\n*** Delete File: b\n")
	if err == nil || len(got) != 1 {
		t.Errorf("content after End Patch: %+v (%v)", got, err)
	}
	if _, err := codex.ParsePatch("*** Begin Patch\n*** Delete File: a\n*** End Patch\n\n  \n"); err != nil {
		t.Errorf("trailing blank lines: %v", err)
	}
}

func TestParsePatchOddWhitespaceBeforeHeaderFailsClosed(t *testing.T) {
	for _, prefix := range []string{"\t", "\v", "\f", "\t "} {
		got, err := codex.ParsePatch("*** Begin Patch\n*** Update File: a\n@@\n-x\n+y\n" + prefix + "*** Delete File: docs/plans/p.md\n*** End Patch")
		if err == nil {
			t.Errorf("%q: no error: %+v", prefix, got)
		}
		if len(got) != 1 || got[0].Path != "a" {
			t.Errorf("%q: ops so far = %+v", prefix, got)
		}
	}
	// One space is still context, and a context line that is empty too.
	got, err := codex.ParsePatch("*** Begin Patch\n*** Update File: a\n@@\n-x\n+y\n *** foo\n\n*** End Patch")
	if err != nil || len(got) != 1 || len(got[0].Hunks) != 1 || got[0].Hunks[0].After[0] != "*** foo" {
		t.Errorf("single-space context: %+v (%v)", got, err)
	}
}

func TestParsePatchEnvironmentID(t *testing.T) {
	got, err := codex.ParsePatch(wrap("*** Environment ID: remote", "*** Add File: a.go", "+x"))
	if err != nil || len(got) != 1 || got[0].Path != "a.go" || got[0].New != "x\n" {
		t.Errorf("got %+v (%v)", got, err)
	}
	// Codex takes one line with a name, right after the first.
	for _, body := range [][]string{
		{"*** Environment ID:  ", "*** Delete File: a"},
		{"*** Environment ID: a", "*** Environment ID: b", "*** Delete File: a"},
		{"*** Delete File: a", "*** Environment ID: b"},
	} {
		if got, err := codex.ParsePatch(wrap(body...)); err == nil {
			t.Errorf("%q: no error: %+v", body, got)
		}
	}
}
