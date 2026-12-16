package ctxtmpl

import (
	"reflect"
	"sort"
	"testing"
)

var allFields = []string{"Env", "Clued", "Files", "Git", "Worktree", "PR", "Stories", "Plans", "Session", "Memory", "Build"}

func TestUses(t *testing.T) {
	cases := []struct {
		name, body string
		sources    []string
		want       []string
	}{
		{"field", `{{.Git.Branch}}`, nil, []string{"Git"}},
		{"with", `{{with .Git}}{{.Branch}}{{end}}`, nil, []string{"Git"}},
		{"range and root", `{{range .Plans.Items}}{{$.PR.Title}}{{end}}`, nil, []string{"PR", "Plans"}},
		{"if", `{{if .Worktree.Clean}}x{{end}}`, nil, []string{"Worktree"}},
		{"pipeline argument", `{{printf "%s" .Git.Branch | trunc 3}}{{len .Stories.Items}}`, nil, []string{"Git", "Stories"}},
		{"variable declaration", `{{$b := .Git.Branch}}{{$b}}`, nil, []string{"Git"}},
		{"variable field", `{{$g := .Git}}{{$g.Branch}}`, nil, []string{"Git"}},
		{"else branch keeps root", `{{with .Git}}{{else}}{{.Build.Text}}{{end}}`, nil, []string{"Build", "Git"}},
		{"vars are not a source", `{{.Vars.x}}{{.Env.Cwd}}`, nil, []string{"Env"}},
		{"template call", `{{template "x" .}}{{define "x"}}y{{end}}`, nil, allFields},
		{"dot to a function", `{{printf "%v" .}}`, nil, allFields},
		{"dot assigned", `{{$x := .}}`, nil, allFields},
		{"dollar alone", `{{template "x" $}}{{define "x"}}y{{end}}`, nil, allFields},
		{"sources win", `{{.Git.Branch}}`, []string{"pr", "plans"}, []string{"PR", "Plans"}},
		{"unknown root", `{{.Git.Branch}}{{range .Records.Items}}x{{end}}`, nil, []string{"Git", "Records"}},
		{"unknown in sources", `x`, []string{"git", "records"}, []string{"Git", "records"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tp := &Template{Name: "t", Layer: LayerUser, Body: c.body, Sources: c.sources}
			got, err := tp.Uses(allFields)
			if err != nil {
				t.Fatal(err)
			}
			g, w := append([]string(nil), got...), append([]string(nil), c.want...)
			sort.Strings(g)
			sort.Strings(w)
			if !reflect.DeepEqual(g, w) {
				t.Errorf("Uses = %v, want %v", got, c.want)
			}
		})
	}
}

func TestUsesParseError(t *testing.T) {
	if _, err := (&Template{Name: "t", Body: `{{.Git.Branch`}).Uses(allFields); err == nil {
		t.Error("a template that does not parse must fail")
	}
	if _, err := (&Template{Name: "t", Body: `{{shellout "ls"}}`}).Uses(allFields); err == nil {
		t.Error("an unknown function must fail")
	}
}
