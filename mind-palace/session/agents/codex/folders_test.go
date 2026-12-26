package codex_test

import (
	"slices"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session/agentline/record"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
)

// A folder that is no whole path is below the one the session is in, as Codex
// joins them. Where that cannot be said, LineFolders says so.
func TestLineFolders(t *testing.T) {
	t.Setenv("HOME", "/home/me")
	t.Setenv("USERPROFILE", "/home/me") // on Windows
	for _, c := range []struct {
		base, dir string
		want      []string
	}{
		{"/work", "/secret", []string{"/secret"}},
		{"", "/secret", []string{"/secret"}},
		{"", "file:///secret", []string{"file:///secret"}},
		{"/work", "secret/sub", []string{"/work/secret/sub"}},
		{"/work", ".", []string{"/work"}},
		{"/work/a", "../secret", []string{"/work/secret", "/work/a/../secret"}},
		{"/", "../../secret", []string{"/secret", "//../../secret"}},
		{"/work", "~/secret", []string{"/work/~/secret", "/home/me/secret"}}, // an older Codex expands it
		{"/work", "~", []string{"/work/~", "/home/me"}},
		{"/work", "~other/secret", []string{"/work/~other/secret"}},
		{"/work", "..secret", []string{"/work/..secret"}},
		{"/work", "50%25", []string{"/work/50%25"}}, // no address
		{"file:///a%20b/c", "secret", []string{"/a b/c/secret"}},
		{"file://localhost/work", "secret", []string{"/work/secret"}},
		{"file://host/share", "secret", []string{"//host/share/secret"}},
		{`C:\work`, `sub\secret`, []string{"C:/work/sub/secret"}},
		{"file:///C:/work", `..\secret`, []string{"C:/secret", "C:/work/../secret"}},
		{`C:\work`, `\secret`, []string{"/secret", "C:/secret"}},
		{`C:\work`, `D:\secret`, []string{`D:\secret`}},
		{`\\host\share`, "secret", []string{"//host/share/secret"}},
		{"/work", `C:/secret`, []string{"C:/secret"}},
		{"/work", "", nil},
		{"", "", nil},
	} {
		line := map[string]any{"payload": map[string]any{"cwd": c.dir}}
		if got, known := codex.LineFolders(line, record.Record{}, c.base); !known || !slices.Equal(got, c.want) {
			t.Errorf("%q in %q = %q, %v; want %q", c.dir, c.base, got, known, c.want)
		}
	}
	for _, c := range [][2]string{{"", "secret"}, {"", "."}, {"work", "secret"}, {"file:///%zz", "secret"}, {"file:work", "x"}, {`C:\work`, "D:secret"}, {"~/work", "secret"}} {
		line := map[string]any{"payload": map[string]any{"cwd": c[1]}}
		if got, known := codex.LineFolders(line, record.Record{}, c[0]); known {
			t.Errorf("%q in %q = %q, want that it cannot be told", c[1], c[0], got)
		}
	}
}
