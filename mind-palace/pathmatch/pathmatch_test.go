package pathmatch

import "testing"

func TestSame(t *testing.T) {
	cases := []struct {
		name string
		a, b string
		want bool
	}{
		{"a relative path pairs with a longer one", "a/b.go", "x/a/b.go", true},
		{"either side may be the longer", "x/a/b.go", "a/b.go", true},
		{"an absolute worktree path pairs with a relative one", "/home/u/clued-wt-1/collect/a.go", "collect/a.go", true},
		{"b.go does not match ab.go", "ab.go", "b.go", false},
		{"a suffix covers whole segments", "xa/b.go", "a/b.go", false},
		{"equal paths", "b.go", "b.go", true},
		{"case is ignored", "Collect/A.go", "collect/a.go", true},
		{"git status names a directory with a slash", "newdir", "newdir/", true},
		{"two absolute paths in other trees do not pair", "/w/one/a.go", "/w/two/a.go", false},
		{"paths are cleaned", "/w/one/./x/../a.go", "one/a.go", true},
		{"empty paths never match", "", "", false},
		{"one empty path never matches", "a.go", "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Same(c.a, c.b); got != c.want {
				t.Errorf("Same(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
			}
		})
	}
}

func TestAny(t *testing.T) {
	if !Any("a/b.go", []string{"c.go", "/w/x/a/b.go"}) {
		t.Error("Any missed /w/x/a/b.go")
	}
	if Any("a/b.go", nil) || Any("a/b.go", []string{"xa/b.go", "b.gox"}) {
		t.Error("Any matched what Same does not")
	}
}
