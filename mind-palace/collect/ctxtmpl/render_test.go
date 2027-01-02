package ctxtmpl

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"text/template"
	"time"
	"unicode/utf8"

	"github.com/robbiebyrd/clued/mind-palace/collect"
	"github.com/robbiebyrd/clued/mind-palace/collect/ctxdata"
	"github.com/robbiebyrd/clued/mind-palace/collect/ctxsource"
)

var fixedNow = time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

func fresh[T any, P interface {
	*T
	ctxdata.Value
}](v T) P {
	p := P(&v)
	p.Info().State = ctxdata.Fresh
	p.Info().CollectedAt = fixedNow
	return p
}

func unavailable(v ctxdata.Value, errText string) ctxdata.Value {
	m := v.Info()
	m.State, m.Error = ctxdata.Unavailable, errText
	return v
}

func populated() map[string]ctxdata.Value {
	var commits []ctxdata.Commit
	for i := 0; i < 9; i++ {
		commits = append(commits, ctxdata.Commit{SHA: fmt.Sprintf("abc%d", i), Subject: fmt.Sprintf("subject %d", i)})
	}
	var changed []string
	for i := 0; i < 30; i++ {
		changed = append(changed, fmt.Sprintf("file%02d.go", i))
	}
	return map[string]ctxdata.Value{
		"Git":      fresh(ctxdata.Git{Branch: "feat/x", HeadLog: commits}),
		"Worktree": fresh(ctxdata.Worktree{Changed: changed}),
		"PR":       fresh(ctxdata.PR{Number: 7, Title: "Add x"}),
		"Stories":  fresh(ctxdata.Stories{Items: []ctxdata.DocSummary{{ID: "s1", Title: "Story one"}}}),
		"Plans":    fresh(ctxdata.Plans{Items: []ctxdata.DocSummary{{ID: "p1", Title: "Plan one"}}}),
		"Links": fresh(ctxdata.Links{Branch: "feat/x", Items: []ctxdata.Link{
			{Kind: "ticket", ID: "ACME-1", Title: "Log in", URL: "https://acme.atlassian.net/browse/ACME-1", Source: "user"},
			{Kind: "document", Title: "Spec", URL: "https://acme.atlassian.net/wiki/x/1", Source: "prompt"},
		}}),
		"Memory": fresh(ctxdata.Memory{Items: []ctxdata.MemoryNote{
			{Kind: "memory-handoff", Text: "newest handoff"},
			{Kind: "memory-recent", Text: "older recent"},
			{Kind: "memory-handoff", Text: "older handoff"},
		}}),
		"Env":     fresh(ctxdata.Env{Cwd: "/w"}),
		"Clued":   fresh(ctxdata.Clued{}),
		"Files":   fresh(ctxdata.Files{}),
		"Session": fresh(ctxdata.Session{}),
		"Build":   fresh(ctxdata.Build{Text: "go"}),
		"Verify":  fresh(ctxdata.Verify{Days: 7, Runs: []ctxdata.CheckRun{{Command: "go test ./...", Status: "passed", At: fixedNow.Add(-time.Hour)}}}),
		"Changes": fresh(ctxdata.Changes{BaseRef: "origin/main", MergeBase: "base1", MergeBaseTime: fixedNow.Add(-3 * time.Hour),
			Commits: commits[:2], Files: []ctxdata.FileChange{{Path: "a.go", Added: 1}}, Added: 1}),
		"Touches": fresh(ctxdata.Touches{Items: []ctxdata.Touch{{SessionID: "session-1", FirstTouch: fixedNow.Add(-2 * time.Hour), LastTouch: fixedNow.Add(-time.Hour), Files: []string{"a.go"}, LinesAdded: 1}}}),
		"Budget":  fresh(fullBudget()),
		"Peers":   fresh(twoPeers()),
		"Impact":  fresh(fullImpact()),
		"Cloud":   fresh(ctxdata.Cloud{}),
	}
}

// twoPeers is a working subagent with seven edits, one of them also
// changed here, and a waiting main thread of a session on another host
// with none.
func twoPeers() ctxdata.Peers {
	return ctxdata.Peers{Within: 30, Items: []ctxdata.Peer{
		{SessionID: "398e2f1b-59a5-4cae", AgentID: "ab12cd34ef56", AgentType: "general-purpose", LiveState: "working",
			Cwd: "/home/u/clued", Dir: "~/clued", StartedOn: "main", LastSeen: fixedNow.Add(-2 * time.Minute),
			Files: []string{"collect/ctxsource/touches.go", "session/query/touches.go", "a.go", "b.go", "c.go", "d.go", "e.go"}, Edited: 7,
			Overlap: []string{"session/query/touches.go"}},
		{SessionID: "77c0d1e2-0000", LiveState: "waiting", Cwd: "/home/u/clued", Dir: "~/clued", StartedOn: "main",
			LastSeen: fixedNow.Add(-12 * time.Minute), Host: "dev", Files: []string{}},
	}}
}

// fullBudget is a budget with every number: the session's sample 2 minutes
// before fixedNow, both windows, and today's cost all priced.
func fullBudget() ctxdata.Budget {
	return ctxdata.Budget{
		Model: "claude-opus-5-5", HasContext: true, ContextPct: 37, ContextSize: 1000000, ContextTokens: 370000, ContextAt: fixedNow.Add(-2 * time.Minute), ContextFrom: "status-line",
		FiveHour:       &ctxdata.LimitWindow{UsedPct: 12, ResetsAt: time.Date(2026, 12, 15, 15, 0, 0, 0, time.UTC)},
		SevenDay:       &ctxdata.LimitWindow{UsedPct: 40, ResetsAt: time.Date(2026, 12, 22, 5, 0, 0, 0, time.UTC)},
		LimitsAt:       fixedNow.Add(-5 * time.Minute),
		HasSessionCost: true, SessionCostUSD: 164.03, SessionCostFrom: "status-line",
		TodayCostUSD: 212.4, TodayPriced: true, TodayTokens: 41_000_000, Unpriced: []string{},
	}
}

// fullImpact is an impact answer with every kind of line: a symbol with
// callers of each relation and more, one with a caller and some in the
// changed files, one with none outside, and an unindexed path.
func fullImpact() ctxdata.Impact {
	return ctxdata.Impact{
		Base: "origin/main", View: "session 398e2f1b on branch feat/x", Status: "ready", Files: 4,
		Items: []ctxdata.ImpactItem{
			{Kind: "method", Name: "Activities", Location: "session/memsession/memsession.go:1014-1046", Exported: true, More: 3,
				Callers: []ctxdata.ImpactCaller{
					{Relation: "callers", Name: "query.(*Service).Verification", Location: "session/query/verify.go:111"},
					{Relation: "references", Name: "query.activitiesOf", Location: "session/query/activities.go:84"},
					{Relation: "implementations", Name: "fake.Store", Location: "session/fake/fake.go:12"},
				}},
			{Kind: "function", Name: "runDir", Location: "session/query/verify.go:266-289", InChanged: 1,
				Callers: []ctxdata.ImpactCaller{{Relation: "callers", Name: "main.run", Location: "cmd/main.go:160"}}},
			{Kind: "function", Name: "helper", Location: "session/query/verify.go:300-310", InChanged: 2},
		},
		Contained: 1,
		Unindexed: []string{"docs/context-templates.md"},
	}
}

func allDown(state ctxdata.State) map[string]ctxdata.Value {
	out := map[string]ctxdata.Value{}
	for k, v := range populated() {
		m := v.Info()
		m.State, m.Error = state, "boom"
		out[k] = v
	}
	return out
}

func doRender(t *testing.T, tp *Template, data map[string]ctxdata.Value, vars map[string]string, max int) Result {
	t.Helper()
	tp.Now = func() time.Time { return fixedNow }
	r, err := tp.Render(context.Background(), data, vars, max)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestBuiltInsRender(t *testing.T) {
	infos := Loader{}.List()
	if len(infos) == 0 {
		t.Fatal("no built-in templates")
	}
	for _, in := range infos {
		tp, err := Loader{}.Load(in.Name)
		if err != nil {
			t.Fatalf("%s: %v", in.Name, err)
		}
		t.Run(in.Name+"/populated", func(t *testing.T) {
			r := doRender(t, tp, populated(), nil, 0)
			if strings.TrimSpace(r.Text) == "" || len(r.Unavailable) != 0 {
				t.Errorf("text %q, unavailable %v", r.Text, r.Unavailable)
			}
			if strings.Contains(r.Text, "<no value>") || strings.Contains(r.Text, "%!") {
				t.Errorf("bad text: %q", r.Text)
			}
		})
		for _, st := range []ctxdata.State{ctxdata.Unavailable, ctxdata.Disabled} {
			t.Run(in.Name+"/"+string(st), func(t *testing.T) {
				r := doRender(t, tp, allDown(st), nil, 0)
				if strings.Contains(r.Text, "<no value>") || strings.Contains(r.Text, "boom") && st == ctxdata.Disabled {
					t.Errorf("bad text: %q", r.Text)
				}
			})
		}
	}
}

func TestBuiltInCaps(t *testing.T) {
	tp, _ := Loader{}.Load("git-brief")
	r := doRender(t, tp, populated(), nil, 0)
	if !strings.Contains(r.Text, "file19.go") || strings.Contains(r.Text, "file20.go") {
		t.Errorf("changed files must stop at 20:\n%s", r.Text)
	}
	if !strings.Contains(r.Text, "abc4 subject 4") || strings.Contains(r.Text, "abc5") {
		t.Errorf("commits must stop at 5:\n%s", r.Text)
	}
	if !strings.Contains(r.Text, "#7 Add x") || !strings.Contains(r.Text, "feat/x") {
		t.Errorf("missing branch or PR:\n%s", r.Text)
	}
	w, _ := Loader{}.Load("work")
	r = doRender(t, w, populated(), nil, 0)
	if !strings.Contains(r.Text, "newest handoff") || strings.Contains(r.Text, "older") {
		t.Errorf("only the newest note:\n%s", r.Text)
	}
	if !strings.Contains(r.Text, "s1 Story one") || !strings.Contains(r.Text, "p1 Plan one") {
		t.Errorf("missing stories or plans:\n%s", r.Text)
	}
}

func TestUnavailableSourceExposesNoData(t *testing.T) {
	data := populated()
	data["Git"].Info().State = ctxdata.Unavailable // still holds Branch: must not show
	data["Git"].Info().Error = "timeout"
	tp := &Template{Name: "t", Body: `[{{.Git.Branch}}][{{len .Git.HeadLog}}][{{.Git.State}}][{{.Git.Error}}]`}
	r := doRender(t, tp, data, nil, 0)
	if !strings.HasPrefix(r.Text, "[][0][unavailable][timeout]") {
		t.Errorf("text = %q", r.Text)
	}
}

func TestUnknownSource(t *testing.T) {
	tp := &Template{Name: "t", Body: `{{range .Records.Items}}x{{end}}`}
	r := doRender(t, tp, populated(), nil, 0)
	if strings.Contains(r.Text, "<no value>") || !strings.HasPrefix(r.Text, "[context unavailable") {
		t.Errorf("text = %q", r.Text)
	}
	if len(r.Unavailable) != 1 || r.Unavailable[0] != "records" {
		t.Errorf("unavailable = %v", r.Unavailable)
	}
	if !strings.Contains(r.Text, "[context unavailable: records") {
		t.Errorf("footer missing: %q", r.Text)
	}
}

func TestUnknownSourceChains(t *testing.T) {
	body := `[{{.Records.Title}}][{{len .Records.Items}}][{{if .Records.Open}}y{{else}}n{{end}}][{{.Records.Meta.X}}][{{with .Records}}{{.Name}}{{end}}][{{.Records.Meta.Deep.Y}}]`
	r := doRender(t, &Template{Name: "t", Body: body}, populated(), nil, 0)
	if !strings.HasPrefix(r.Text, "[][0][n][][][]") || strings.Contains(r.Text, "<no value>") {
		t.Errorf("text = %q", r.Text)
	}
	if len(r.Unavailable) != 1 || r.Unavailable[0] != "records" {
		t.Errorf("unavailable = %v", r.Unavailable)
	}
	// Named only in the front matter.
	r = doRender(t, &Template{Name: "t", Sources: []string{"records"}, Body: `[{{len .Records.Items}}]`}, populated(), nil, 0)
	if !strings.HasPrefix(r.Text, "[0]") {
		t.Errorf("text = %q", r.Text)
	}
}

func TestUnknownFunctionFails(t *testing.T) {
	tp := &Template{Name: "t", Body: `{{frobnicate .Git.Branch}}`}
	if _, err := tp.Render(context.Background(), populated(), nil, 0); err == nil || !strings.Contains(err.Error(), "frobnicate") {
		t.Errorf("err = %v", err)
	}
}

func TestFooter(t *testing.T) {
	data := populated()
	unavailable(data["PR"], "timeout")
	unavailable(data["Session"], "unauthorized")
	data["Build"].Info().State = ctxdata.Disabled
	body := `{{.PR.Title}}{{.Session.Found}}{{.Build.Text}}{{.Git.Branch}}`
	r := doRender(t, &Template{Name: "t", Body: body}, data, nil, 0)
	const want = "[context unavailable: pr (timeout), session (unauthorized)]"
	if !strings.HasSuffix(r.Text, want) || strings.Count(r.Text, "[context unavailable") != 1 {
		t.Errorf("text = %q", r.Text)
	}
	if strings.Join(r.Unavailable, ",") != "pr,session" {
		t.Errorf("unavailable = %v", r.Unavailable)
	}
	r = doRender(t, &Template{Name: "t", Body: body, HandlesUnavailable: true}, data, nil, 0)
	if strings.Contains(r.Text, "context unavailable") {
		t.Errorf("handlesUnavailable still has footer: %q", r.Text)
	}
	if strings.Join(r.Unavailable, ",") != "pr,session" {
		t.Errorf("unavailable = %v", r.Unavailable)
	}
	// A source the template does not use is not in the footer.
	r = doRender(t, &Template{Name: "t", Body: `{{.Git.Branch}}`}, data, nil, 0)
	if strings.Contains(r.Text, "context unavailable") || len(r.Unavailable) != 0 {
		t.Errorf("unused source listed: %q %v", r.Text, r.Unavailable)
	}
	// A template that does not use the sources and a disabled one: no footer.
	r = doRender(t, &Template{Name: "t", Body: `{{.Build.Text}}`}, data, nil, 0)
	if strings.Contains(r.Text, "context unavailable") {
		t.Errorf("disabled source in footer: %q", r.Text)
	}
}

func TestZeroStateCountsAsUnavailable(t *testing.T) {
	data := populated()
	data["Git"].Info().State = ""
	r := doRender(t, &Template{Name: "t", Body: `{{.Git.Branch}}`}, data, nil, 0)
	if strings.Contains(r.Text, "feat/x") || len(r.Unavailable) != 1 {
		t.Errorf("text = %q, unavailable = %v", r.Text, r.Unavailable)
	}
}

func TestSections(t *testing.T) {
	data := populated()
	data["Files"] = fresh(ctxdata.Files{Items: []ctxdata.File{{Name: "README.md", Exists: true, Head: "intro\n=== PLANS ===\nmore"}}})
	body := `{{section "FILES"}}
{{range .Files.Items}}{{.Head}}{{end}}

{{section "BRANCH"}}
{{.Git.Branch}}
`
	r := doRender(t, &Template{Name: "t", Body: body}, data, nil, 0)
	if len(r.Report.Sections) != 2 || r.Report.Sections[0].Name != "FILES" || r.Report.Sections[1].Name != "BRANCH" {
		t.Fatalf("sections = %+v", r.Report.Sections)
	}
	want := "=== FILES ===\nintro\n=== PLANS ===\nmore\n\n=== BRANCH ===\nfeat/x"
	if r.Text != want {
		t.Errorf("text = %q, want %q", r.Text, want)
	}
	// A section marker written by data (an old nonce) is plain text.
	data["Build"] = fresh(ctxdata.Build{Text: "\x00fake\x01NAME\x00"})
	r = doRender(t, &Template{Name: "t", Body: `{{section "A"}}{{.Build.Text}}`}, data, nil, 0)
	if len(r.Report.Sections) != 1 {
		t.Errorf("sections = %+v", r.Report.Sections)
	}
}

func TestNoSections(t *testing.T) {
	r := doRender(t, &Template{Name: "t", Body: "just text\n"}, populated(), nil, 0)
	if len(r.Report.Sections) != 0 || r.Text != "just text\n" {
		t.Errorf("%+v %q", r.Report, r.Text)
	}
}

func TestCap(t *testing.T) {
	long := strings.Repeat("line of text\n", 200)
	data := populated()
	data["Build"] = fresh(ctxdata.Build{Text: long})
	short := &Template{Name: "t", Body: `{{section "SHORT"}}
tiny
{{section "LONG"}}
{{.Build.Text}}`}
	r := doRender(t, short, data, nil, 600)
	if want := (collect.Report{Sections: r.Report.Sections}).Capped(600); r.Text != want {
		t.Errorf("sections are not capped like Report.Capped:\n%q\n%q", r.Text, want)
	}
	if len(r.Text) > 600 || !strings.Contains(r.Text, "=== SHORT ===\ntiny") || !strings.Contains(r.Text, collect.Trimmed) {
		t.Errorf("text = %q", r.Text)
	}

	plain := &Template{Name: "t", Body: `{{.Build.Text}}`}
	r = doRender(t, plain, data, nil, 100)
	if len(r.Text) > 100 || !strings.HasSuffix(r.Text, "\n"+collect.Trimmed) || !strings.Contains(r.Text, "line of text") {
		t.Errorf("text = %q", r.Text)
	}
	for _, l := range strings.Split(strings.TrimSuffix(r.Text, "\n"+collect.Trimmed), "\n") {
		if l != "line of text" {
			t.Errorf("cut inside a line: %q", l)
		}
	}
	// MaxChars from the front matter applies without a caller's.
	plain.MaxChars = 50
	if r = doRender(t, plain, data, nil, 0); len(r.Text) > 50 {
		t.Errorf("len = %d", len(r.Text))
	}
	// Multi-byte text stays valid at every cut.
	data["Build"] = fresh(ctxdata.Build{Text: strings.Repeat("héllo wörld ✓✓✓", 100)})
	for max := 1; max < 120; max++ {
		for _, tp := range []*Template{plain, short} {
			r = doRender(t, tp, data, nil, max)
			if len(r.Text) > max || !utf8.ValidString(r.Text) {
				t.Fatalf("max %d: len %d valid %v: %q", max, len(r.Text), utf8.ValidString(r.Text), r.Text)
			}
		}
	}
}

func TestCapKeepsFooter(t *testing.T) {
	data := populated()
	unavailable(data["PR"], "timeout")
	data["Build"] = fresh(ctxdata.Build{Text: strings.Repeat("line of text\n", 200)})
	const footer = "[context unavailable: pr (timeout)]"
	for _, body := range []string{`{{.PR.Title}}{{.Build.Text}}`, `{{section "A"}}{{.PR.Title}}{{.Build.Text}}`} {
		r := doRender(t, &Template{Name: "t", Body: body}, data, nil, 200)
		if len(r.Text) > 200 || !strings.HasSuffix(r.Text, footer) {
			t.Errorf("body %q: text = %q", body, r.Text)
		}
	}
}

func TestRunaway(t *testing.T) {
	// More than 1 MiB of output through ranges over data.
	tp := &Template{Name: "t", Layer: LayerUser, Body: `{{range $a := .Worktree.Changed}}{{range $b := $.Worktree.Changed}}{{range $c := $.Worktree.Changed}}{{printf "%0900d" 1}}{{end}}{{end}}{{end}}`}
	_, err := tp.Render(context.Background(), populated(), nil, 0)
	if err == nil || !strings.Contains(err.Error(), "1 MiB") {
		t.Errorf("err = %v", err)
	}
}

func TestStringDoublingFails(t *testing.T) {
	for _, body := range []string{
		`{{$s := "xx"}}{{range .Worktree.Changed}}{{$s = printf "%s%s" $s $s}}{{end}}`,
		`{{$s := "xx"}}{{range .Worktree.Changed}}{{$s = print $s $s}}{{end}}`,
		`{{$s := "xx"}}{{range .Worktree.Changed}}{{$s = println $s $s}}{{end}}`,
		`{{$s := "xx"}}{{range .Worktree.Changed}}{{$s = printf "%s%s" $s $s | html}}{{end}}`,
		`{{printf "%1000000000d" 1}}`,
		`{{printf "%.1000000000f" 1.5}}`,
		`{{printf "%*d" 1000000000 1}}`,
		`{{$s := "xx"}}{{range .Worktree.Changed}}{{$s = indent (printf "%s\n%s" $s $s)}}{{end}}`,
	} {
		done := make(chan error, 1)
		go func() {
			_, err := (&Template{Name: "t", Layer: LayerUser, Body: body}).Render(context.Background(), populated(), nil, 0)
			done <- err
		}()
		select {
		case err := <-done:
			if err == nil {
				t.Errorf("%s: no error", body)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: still running", body)
		}
	}
}

func repo(body string) *Template { return &Template{Name: "mine", Layer: LayerRepoName, Body: body} }

func TestRepositoryRefusals(t *testing.T) {
	bad := map[string]string{
		"number literal":       `{{range 1000000000000}}{{end}}`,
		"with number then dot": `{{with 1000000000000}}{{range .}}{{end}}{{end}}`,
		"define dot":           `{{define "x"}}{{range .}}{{end}}{{end}}{{template "x" 1000000000000}}`,
		"define only":          `{{define "x"}}y{{end}}`,
		"template call":        `{{template "x"}}`,
		"block":                `{{block "x" .}}y{{end}}`,
		"define recursion":     `{{define "mine"}}{{template "mine" .}}{{end}}`,
		"loop-carried assign":  `{{$n := .Worktree.Changed}}{{range .Stories.Items}}{{range $n}}x{{end}}{{$n = 1000000000000}}{{end}}`,
		"plain assign":         `{{$x := 1}}{{$x = 2}}`,
		"int field":            `{{range .PR.Number}}x{{end}}`,
		"port field":           `{{range .Clued.DaemonPort}}x{{end}}`,
		"string field":         `{{range .Git.Branch}}x{{end}}`,
		"index variable":       `{{range $i, $c := .Git.HeadLog}}{{range $i}}x{{end}}{{end}}`,
		"root dot":             `{{range .}}x{{end}}`,
		"root dollar":          `{{range $}}x{{end}}`,
		"function result":      `{{range printf "%d" 5}}{{end}}`,
		"variable from number": `{{$n := 1000000000000}}{{range $n}}{{end}}`,
		"too deep":             `{{range .Worktree.Changed}}{{range $.Worktree.Changed}}{{range $.Worktree.Changed}}{{range $.Worktree.Changed}}x{{end}}{{end}}{{end}}{{end}}`,
		"element of a number":  `{{range .Git.HeadLog}}{{range .Time}}x{{end}}{{end}}`,
	}
	for name, body := range bad {
		tp := repo(body)
		start := time.Now()
		_, err := tp.Render(context.Background(), populated(), nil, 0)
		if err == nil || !strings.Contains(err.Error(), `"mine"`) || time.Since(start) > time.Second {
			t.Errorf("%s: err = %v after %v", name, err, time.Since(start))
		}
		if _, err := tp.Uses(allFields); err == nil {
			t.Errorf("%s: Uses accepted it", name)
		}
	}
}

func TestRepositoryAllows(t *testing.T) {
	good := []string{
		`{{range .Worktree.Changed}}{{.}},{{end}}`,
		`{{range .Git.HeadLog}}{{.SHA}}{{end}}{{range .Git.BaseLog}}{{.SHA}}{{end}}`,
		`{{range .Stories.Items}}{{.ID}}{{end}}{{range .Plans.Items}}{{.ID}}{{end}}{{range .Memory.Items}}{{.Text}}{{end}}{{range .Files.Items}}{{.Name}}{{end}}`,
		`{{range .Session.TopCommands}}{{.}}{{end}}{{range .Clued.DisabledEnrichers}}{{.}}{{end}}`,
		`{{$l := .Git.HeadLog}}{{range $l}}{{.SHA}}{{end}}`,
		`{{range $i, $c := .Git.HeadLog}}{{$i}}{{$c.SHA}}{{end}}`,
		`{{range .Stories.Items}}{{range $.Plans.Items}}{{range $.Git.HeadLog}}x{{end}}{{end}}{{end}}`,
		`{{with .Plans}}{{range .Items}}{{.ID}}{{end}}{{end}}`,
		`{{range .Records.Items}}x{{end}}{{range .Records.Meta.List}}x{{end}}`,
		`{{$r := .Records}}{{range $r.Items}}x{{end}}`,
		`{{if .PR.Number}}#{{.PR.Number}}{{end}}{{$x := .Git.Branch}}{{$x}}`,
	}
	for _, body := range good {
		if _, err := repo(body).Render(context.Background(), populated(), nil, 0); err != nil {
			t.Errorf("%s: %v", body, err)
		}
	}
	r := doRender(t, repo(`{{range .Stories.Items}}{{.ID}}{{end}}`), populated(), nil, 0)
	if r.Text != "s1" {
		t.Errorf("text = %q", r.Text)
	}
}

func TestTrustedLayersKeepOnlyOutputBounds(t *testing.T) {
	for _, layer := range []string{LayerBuiltIn, LayerUser} {
		tp := &Template{Name: "t", Layer: layer, Body: `{{define "x"}}[{{.}}]{{end}}{{$n := 1}}{{$n = 2}}{{template "x" $n}}{{range 3}}.{{end}}`}
		r, err := tp.Render(context.Background(), populated(), nil, 0)
		if err != nil || r.Text != "[2]..." {
			t.Errorf("%s: %q %v", layer, r.Text, err)
		}
	}
}

func TestListsAreCapped(t *testing.T) {
	var items []ctxdata.DocSummary
	for i := 0; i < 5000; i++ {
		items = append(items, ctxdata.DocSummary{ID: fmt.Sprint(i)})
	}
	data := populated()
	stories := fresh(ctxdata.Stories{Items: items})
	data["Stories"] = stories
	r := doRender(t, repo(`{{len .Stories.Items}}`), data, nil, 0)
	if r.Text != "200" {
		t.Errorf("exposed %q entries", r.Text)
	}
	if len(stories.Items) != 5000 {
		t.Error("the caller's value was changed")
	}
}

func TestGuardsBeforeAllocation(t *testing.T) {
	var big strings.Builder
	big.WriteString(`{{$a := "xx"}}`)
	prev := "$a"
	for i := 0; i < 16; i++ {
		v := fmt.Sprintf("$b%d", i)
		fmt.Fprintf(&big, `{{%s := printf "%%s%%s" %s %s}}`, v, prev, prev)
		prev = v
	}
	for name, body := range map[string]string{
		"join":    big.String() + `{{join .Worktree.Changed ` + prev + `}}`,
		"heading": `{{heading 1000000000000}}`,
	} {
		done := make(chan error, 1)
		go func() {
			_, err := repo(body).Render(context.Background(), populated(), nil, 0)
			done <- err
		}()
		select {
		case err := <-done:
			if err == nil {
				t.Errorf("%s: no error", name)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: still running", name)
		}
	}
}

func TestUnknownSourceAliasAndRange(t *testing.T) {
	r := doRender(t, repo(`{{$r := .Records}}[{{len $r.Items}}][{{$r.Title}}]{{range .Records.Meta.List}}x{{end}}[{{len .Records.Meta.List}}]`), populated(), nil, 0)
	if !strings.HasPrefix(r.Text, "[0][][0]") || strings.Contains(r.Text, "<no value>") {
		t.Errorf("text = %q", r.Text)
	}
}

func TestWorkNoteIsNewestOfHandoffAndPinned(t *testing.T) {
	w, _ := Loader{}.Load("work")
	old, newer := fixedNow.Add(-48*time.Hour), fixedNow.Add(-time.Hour)
	for _, c := range []struct {
		name  string
		items []ctxdata.MemoryNote
		want  string
	}{
		{"handoff newer, pinned first", []ctxdata.MemoryNote{
			{Kind: "memory-pinned", Text: "pinned note", CreatedAt: old},
			{Kind: "memory-handoff", Text: "handoff note", CreatedAt: newer},
		}, "handoff note"},
		{"pinned newer, handoff first", []ctxdata.MemoryNote{
			{Kind: "memory-handoff", Text: "handoff note", CreatedAt: old},
			{Kind: "memory-pinned", Text: "pinned note", CreatedAt: newer},
		}, "pinned note"},
		{"pinned newer, pinned first", []ctxdata.MemoryNote{
			{Kind: "memory-pinned", Text: "pinned note", CreatedAt: newer},
			{Kind: "memory-recent", Text: "recent note", CreatedAt: fixedNow},
			{Kind: "memory-handoff", Text: "handoff note", CreatedAt: old},
		}, "pinned note"},
		{"unknown times keep bundle order", []ctxdata.MemoryNote{
			{Kind: "memory-pinned", Text: "pinned note"},
			{Kind: "memory-handoff", Text: "handoff note"},
		}, "pinned note"},
	} {
		data := populated()
		data["Memory"] = fresh(ctxdata.Memory{Items: c.items})
		r := doRender(t, w, data, nil, 0)
		other := "handoff note"
		if c.want == other {
			other = "pinned note"
		}
		if !strings.Contains(r.Text, c.want) || strings.Contains(r.Text, other) || strings.Contains(r.Text, "recent note") {
			t.Errorf("%s:\n%s", c.name, r.Text)
		}
	}
}

func TestMissingVarIsEmpty(t *testing.T) {
	tp := &Template{Name: "t", Body: `[{{.Vars.nope}}][{{.Vars.who}}][{{.Vars.dflt}}]`, Vars: map[string]string{"dflt": "d"}}
	r := doRender(t, tp, populated(), map[string]string{"who": "me"}, 0)
	if r.Text != "[][me][d]" {
		t.Errorf("text = %q", r.Text)
	}
}

func TestFunctions(t *testing.T) {
	data := populated()
	data["Build"] = fresh(ctxdata.Build{Text: "a\nb\nc\nd"})
	tm := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	data["Session"] = fresh(ctxdata.Session{SessionSnapshot: ctxdata.SessionSnapshot{StartedAt: tm}})
	cases := []struct{ body, want string }{
		{`{{head 2 .Build.Text}}`, "a\nb"},
		{`{{head 0 .Build.Text}}|`, "|"},
		{`{{head 2 "a\n\n\nb"}}|`, "a\n|"},
		{`{{head 5 "a\nb\n\n"}}|`, "a\nb|"},
		{`{{head 2 "a\nb\n"}}|`, "a\nb|"},
		{`{{lineCount "a\nb\n\n"}}|{{lineCount ""}}|{{lineCount "\n"}}|{{lineCount "a\n\nb"}}`, "2|0|0|3"},
		{`{{sub 5 2}}|{{sub 1 3}}`, "3|-2"},
		{`{{trunc 3 "héllo"}}`, "hél"},
		{`{{trunc 30 "hi"}}`, "hi"},
		{`{{default "none" ""}}|{{default "none" "x"}}|{{default 5 0}}`, "none|x|5"},
		{`{{age .Session.StartedAt}}`, "3h"},
		{`{{age .Session.LastSeen}}|`, "|"},
		{`{{rfc3339 .Session.StartedAt}}`, "2026-12-15T09:00:00Z"},
		{`{{indent "a\nb\n\nc"}}`, "  a\n  b\n\n  c"},
		{`{{inc 1}}`, "2"},
		{`{{clock .Session.StartedAt}}`, "09:00"},
		{`{{clock .Session.LastSeen}}|`, "|"},
	}
	for _, c := range cases {
		r := doRender(t, &Template{Name: "t", Body: c.body, HandlesUnavailable: true}, data, nil, 0)
		if r.Text != c.want {
			t.Errorf("%s = %q, want %q", c.body, r.Text, c.want)
		}
	}
}

func TestPureFunctions(t *testing.T) {
	for _, name := range []string{"exec", "env", "readFile", "include", "getenv", "http", "shell"} {
		if _, err := (&Template{Name: "t", Body: `{{` + name + ` "x"}}`}).Uses(allFields); err == nil {
			t.Errorf("function %q must not exist", name)
		}
	}
}

func TestRepositoryVarsAreCapped(t *testing.T) {
	vars := map[string]string{}
	for i := 0; i < 5000; i++ {
		vars[fmt.Sprintf("k%05d", i)] = "v"
	}
	tp := repo(`{{len .Vars}}`)
	tp.Vars = vars
	done := make(chan Result, 1)
	go func() { done <- doRender(t, tp, populated(), nil, 0) }()
	select {
	case r := <-done:
		if r.Text != "200" {
			t.Errorf("exposed %q vars", r.Text)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("still running")
	}
	// The caller's variables count too.
	tp = repo(`{{len .Vars}}`)
	if r := doRender(t, tp, populated(), vars, 0); r.Text != "200" {
		t.Errorf("exposed %q caller vars", r.Text)
	}
	// A trusted template sees them all.
	u := &Template{Name: "t", Layer: LayerUser, Body: `{{len .Vars}}`, Vars: vars}
	if r := doRender(t, u, populated(), nil, 0); r.Text != "5000" {
		t.Errorf("user layer sees %q vars", r.Text)
	}
}

// unknownReads is a body that reads many fields beneath chain of an unknown
// source without printing them.
func unknownReads(chain string) string {
	var b strings.Builder
	b.WriteString(`{{if false}}`)
	for i := 0; i < 3000; i++ {
		fmt.Fprintf(&b, `{{%s.k%d}}`, chain, i)
	}
	b.WriteString(`{{end}}`)
	return b.String()
}

func TestUnknownSourceRangedChainIsAlwaysAList(t *testing.T) {
	for name, body := range map[string]string{
		"nested":   `{{range .R.M}}{{range $.R.M}}{{range $.R.M}}Q{{end}}{{end}}{{end}}`,
		"with dot": `{{with .R.M}}{{range .}}{{range $.R.M}}Q{{end}}{{end}}{{end}}`,
		"variable": `{{$m := .R.M}}{{range $m}}{{range $m}}Q{{end}}{{end}}`,
	} {
		done := make(chan Result, 1)
		go func() {
			r, err := repo(unknownReads(".R.M")+body).Render(context.Background(), populated(), nil, 0)
			if err != nil {
				t.Errorf("%s: err = %v", name, err)
			}
			done <- r
		}()
		select {
		case r := <-done:
			if strings.Contains(r.Text, "Q") {
				t.Errorf("%s: the range ran: %q", name, r.Text)
			}
		case <-time.After(5 * time.Second):
			t.Errorf("%s: still running", name)
		}
	}
}

func TestRepositoryRefusesRangeOverUnknownSourceRoot(t *testing.T) {
	for name, body := range map[string]string{
		"nested":   `{{range .R}}{{range $.R}}{{range $.R}}x{{end}}{{end}}{{end}}`,
		"with dot": `{{with .R}}{{range .}}{{range $.R}}x{{end}}{{end}}{{end}}`,
		"variable": `{{$r := .R}}{{range $r}}x{{end}}`,
		"dollar":   `{{range $.R}}x{{end}}`,
	} {
		tp := repo(unknownReads(".R") + body)
		done := make(chan error, 1)
		start := time.Now()
		go func() {
			_, err := tp.Render(context.Background(), populated(), nil, 0)
			done <- err
		}()
		select {
		case err := <-done:
			if err == nil || !strings.Contains(err.Error(), `"mine"`) || time.Since(start) > time.Second {
				t.Errorf("%s: err = %v after %v", name, err, time.Since(start))
			}
		case <-time.After(5 * time.Second):
			t.Errorf("%s: still running", name)
			continue
		}
		if _, err := tp.Uses(allFields); err == nil {
			t.Errorf("%s: Uses accepted it", name)
		}
	}
}

// allocated is how many bytes f allocated.
func allocated(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

func TestStringFunctionsFailBeforeAllocating(t *testing.T) {
	// $b is a string of 1,000,000 bytes, under the 1 MiB a string may hold.
	var b strings.Builder
	b.WriteString(`{{$a := printf "%1000s" ""}}{{$b := print`)
	for i := 0; i < 1000; i++ {
		b.WriteString(` $a`)
	}
	b.WriteString(`}}`)
	setup := b.String()
	many := strings.Repeat(` $b`, 300)
	var hoard strings.Builder
	for i := 0; i < 100; i++ {
		fmt.Fprintf(&hoard, `{{$c%d := print $b "x"}}`, i)
	}
	for name, body := range map[string]string{
		"print":    `{{print` + many + `}}`,
		"println":  `{{println` + many + `}}`,
		"printf":   `{{printf "` + strings.Repeat("%s", 300) + `"` + many + `}}`,
		"html":     `{{html` + many + `}}`,
		"js":       `{{js` + many + `}}`,
		"urlquery": `{{urlquery` + many + `}}`,
		"hoarded":  hoard.String(),
	} {
		for _, layer := range []string{LayerRepoName, LayerUser} {
			tp := &Template{Name: "t", Layer: layer, Body: setup + body}
			var err error
			start := time.Now()
			n := allocated(func() { _, err = tp.Render(context.Background(), populated(), nil, 0) })
			if err == nil || n > 64<<20 || time.Since(start) > 2*time.Second {
				t.Errorf("%s (%s): err = %.200v after %v and %d MiB", name, layer, err, time.Since(start), n>>20)
			}
		}
	}
}

func TestStringFunctionsMatchTheBuiltins(t *testing.T) {
	data := map[string]any{
		"L": []int{1, 2, 3},
		"P": &struct {
			A int
			S string
		}{1, "<x>"},
		"N": nil,
		"T": fixedNow,
		"E": errors.New("e<'>"),
	}
	for _, expr := range []string{
		`printf "%d %s" 1 "a"`,
		`printf "%5.2f|%-4d|%x|%q|%%|%v|%+v|%#v" 3.14159 7 "hi" "q\"" .L .P .L`,
		`printf "%d %d" 1`,
		`printf "%d" 1 2 "x" .N .P`,
		`printf "abc%"`,
		`printf "abc%-" 1`,
		`printf "%5." 1`,
		`printf "%5.d|%.3s" 1 "abcdef"`,
		`printf "%z" 1`,
		`printf "%é|%d" 1 2`,
		`printf "%5%|%d" 3`,
		`printf "% x|%#x|% #x|%+q|%08.3f|%-8s|" "hé" "hi" "ab" "é" 2.5 "s"`,
		`printf "%v %s %d" .N .T .E`,
		`printf "%w" .E`,
		`printf ""`,
		`printf "plain"`,
		`print 1 2 "a" 3 "b" "c" .N .L`,
		`print`,
		`print "x"`,
		`print .P .E .T`,
		`println 1 "a" .N`,
		`println`,
		`html "<a href='x'>&</a>\x00"`,
		`html 1 "<" .P .N .E`,
		`html .N`,
		`html .P`,
		`html "plain"`,
		`js "<'>\"\u2028é="`,
		`js 1 .L .P`,
		`urlquery "a b&c=é"`,
		`urlquery 1 .P`,
	} {
		var want, got strings.Builder
		if err := template.Must(template.New("x").Parse(`{{`+expr+`}}`)).Execute(&want, data); err != nil {
			t.Fatalf("%s: %v", expr, err)
		}
		ours := template.Must(template.New("x").Funcs(funcMap(time.Now, func(string) string { return "" }, true)).Parse(`{{` + expr + `}}`))
		if err := ours.Execute(&got, data); err != nil {
			t.Errorf("%s: %v", expr, err)
			continue
		}
		if got.String() != want.String() {
			t.Errorf("%s = %q, want %q", expr, got.String(), want.String())
		}
	}
}

func TestRepositoryRefusesMethodCallsWithArguments(t *testing.T) {
	nested := `{{.Git.CollectedAt.Format (.Git.CollectedAt.Format (.Git.CollectedAt.Format "2006"))}}`
	for name, body := range map[string]string{
		"nested":   nested,
		"variable": `{{$t := .Git.CollectedAt}}{{$t.Format "2006"}}`,
		"piped":    `{{"2006" | .Git.CollectedAt.Format}}`,
		"with":     `{{with .Git.CollectedAt}}{{.Format "2006"}}{{end}}`,
	} {
		_, err := repo(body).Render(context.Background(), populated(), nil, 0)
		if err == nil || !strings.Contains(err.Error(), `"mine"`) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	for _, layer := range []string{LayerBuiltIn, LayerUser} {
		tp := &Template{Name: "t", Layer: layer, Body: `{{.Git.CollectedAt.Format "2006"}}`}
		if r, err := tp.Render(context.Background(), populated(), nil, 0); err != nil || r.Text != "2026" {
			t.Errorf("%s: %q %v", layer, r.Text, err)
		}
	}
	// Methods without arguments, and functions, stay.
	if _, err := repo(`{{.Git.CollectedAt.IsZero}}{{.Git.Branch | trunc 3}}{{age .Git.CollectedAt}}`).Render(context.Background(), populated(), nil, 0); err != nil {
		t.Error(err)
	}
}

func TestTrustedLayersSeeWholeLists(t *testing.T) {
	var items []ctxdata.DocSummary
	for i := 0; i < 5000; i++ {
		items = append(items, ctxdata.DocSummary{ID: fmt.Sprint(i)})
	}
	data := populated()
	data["Stories"] = fresh(ctxdata.Stories{Items: items})
	for _, layer := range []string{LayerBuiltIn, LayerUser} {
		r := doRender(t, &Template{Name: "t", Layer: layer, Body: `{{len .Stories.Items}}`}, data, nil, 0)
		if r.Text != "5000" {
			t.Errorf("%s sees %q", layer, r.Text)
		}
	}
}

func TestRootTypesCoverTheRegistry(t *testing.T) {
	reg := ctxsource.New(ctxsource.Deps{}, ctxsource.Options{})
	for _, s := range reg {
		if _, ok := rootTypes[s.Field]; !ok {
			t.Errorf("source %q (field %q) has no entry in rootTypes", s.Name, s.Field)
		}
		if v := s.New(); reflect.TypeOf(v).Elem() != rootTypes[s.Field] {
			t.Errorf("field %q: rootTypes has %v, the source returns %T", s.Field, rootTypes[s.Field], v)
		}
	}
	if len(rootTypes) != len(reg)+1 { // Vars
		t.Errorf("rootTypes has %d entries for %d sources", len(rootTypes), len(reg))
	}
}

func TestPrimeFormatters(t *testing.T) {
	snap := ctxdata.SessionSnapshot{SessionID: "s1", Model: "m", TopCommands: []string{"ls"}}
	data := populated()
	data["Session"] = fresh(ctxdata.Session{Found: true, SessionSnapshot: snap})
	data["Memory"] = fresh(ctxdata.Memory{Items: []ctxdata.MemoryNote{{Kind: "memory-pinned", Text: "pin\n"}}})
	r := doRender(t, &Template{Name: "t", Layer: LayerBuiltIn, Body: `{{sessionBody .Session}}|{{memoryBody .Memory.Items}}`}, data, nil, 0)
	want := SessionBody(&snap) + "|" + MemoryHeader + "\nmemory-pinned\n  pin"
	if r.Text != want {
		t.Errorf("text = %q, want %q", r.Text, want)
	}
	data["Session"] = fresh(ctxdata.Session{})
	data["Memory"] = fresh(ctxdata.Memory{})
	r = doRender(t, &Template{Name: "t", Layer: LayerBuiltIn, Body: `{{sessionBody .Session}}|{{memoryBody .Memory.Items}}`}, data, nil, 0)
	if r.Text != "none|none" {
		t.Errorf("empty: text = %q", r.Text)
	}
}

// TestOnlyBuiltInsPrintPastTheOutputBound: a built-in template prints what
// its sources hold however large (its callers cap the text); user and
// repository templates stay within maxOutput.
func TestOnlyBuiltInsPrintPastTheOutputBound(t *testing.T) {
	data := populated()
	big := strings.Repeat("x", 2*maxOutput)
	data["Build"] = fresh(ctxdata.Build{Text: big + "\nend"})
	body := `{{.Build.Text}}|{{head 1 .Build.Text}}`
	r, err := (&Template{Name: "t", Layer: LayerBuiltIn, Body: body}).Render(context.Background(), data, nil, 0)
	if err != nil || r.Text != big+"\nend|"+big {
		t.Errorf("built-in: %d bytes, %v", len(r.Text), err)
	}
	for _, layer := range []string{LayerUser, LayerRepoName} {
		if _, err := (&Template{Name: "t", Layer: layer, Body: body}).Render(context.Background(), data, nil, 0); err == nil {
			t.Errorf("%s: printed past the output bound", layer)
		}
	}
}

// work says so when memory holds no handoff or pinned note, and says
// nothing about a note when memory could not be read.
func TestWorkSaysWhenThereIsNoNote(t *testing.T) {
	w, _ := Loader{}.Load("work")
	data := populated()
	data["Memory"] = fresh(ctxdata.Memory{Items: []ctxdata.MemoryNote{{Kind: "memory-recent", Text: "recent note"}}})
	if r := doRender(t, w, data, nil, 0); !strings.HasSuffix(strings.TrimRight(r.Text, "\n"), "note: none") {
		t.Errorf("no note:\n%s", r.Text)
	}
	data["Memory"] = fresh(ctxdata.Memory{Items: []ctxdata.MemoryNote{{Kind: "memory-handoff", Text: "handoff note"}}})
	if r := doRender(t, w, data, nil, 0); !strings.Contains(r.Text, "note:\n") || !strings.Contains(r.Text, "handoff note") || strings.Contains(r.Text, "note: none") {
		t.Errorf("a note:\n%s", r.Text)
	}
	data["Memory"].Info().State = ctxdata.Unavailable
	if r := doRender(t, w, data, nil, 0); strings.Contains(r.Text, "note:") {
		t.Errorf("unavailable memory:\n%s", r.Text)
	}
}

// clock is the time of day in the render's time zone, with the date when
// it is not the render's day.
func TestClock(t *testing.T) {
	east := time.FixedZone("UTC+3", 3*3600)
	tp := &Template{Name: "t", Body: `{{clock .Session.StartedAt}}`, HandlesUnavailable: true}
	for _, c := range []struct {
		now, at time.Time
		want    string
	}{
		{fixedNow, fixedNow.Add(-2 * time.Hour), "10:00"},
		{fixedNow, fixedNow.Add(-13 * time.Hour), "Dec 14 23:00"},
		{fixedNow.In(east), fixedNow.Add(-13 * time.Hour), "02:00"},
		{fixedNow.In(east), fixedNow.Add(-16 * time.Hour), "Dec 14 23:00"},
	} {
		data := populated()
		data["Session"] = fresh(ctxdata.Session{SessionSnapshot: ctxdata.SessionSnapshot{StartedAt: c.at}})
		tp.Now = func() time.Time { return c.now }
		r, err := tp.Render(context.Background(), data, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		if r.Text != c.want {
			t.Errorf("clock %v at %v = %q, want %q", c.at, c.now, r.Text, c.want)
		}
	}
}

// verifyData is a verify report of one run of each status, at fixedNow's
// day and the day before.
func verifyData() map[string]ctxdata.Value {
	data := populated()
	day := func(h, m int) time.Time { return time.Date(2026, 12, 15, h, m, 0, 0, time.UTC) }
	data["Verify"] = fresh(ctxdata.Verify{Days: 7, Runs: []ctxdata.CheckRun{
		{Command: "go test -race ./...", Status: "passed", HasExitCode: true, At: day(11, 2), Cd: "mind-palace",
			Stale: true, StaleReason: "7 files edited since", EditsSince: 7, EditedSince: []string{"sources.go", "verify.go", "a.go", "b.go", "c.go"}},
		{Command: "go vet ./...", Status: "failed", ExitCode: 1, HasExitCode: true, At: day(10, 55)},
		{Command: "go build ./...", Status: "failed", At: day(10, 50), Stale: true, StaleReason: "HEAD moved (checkout)"},
		{Command: "npm run typecheck", Status: "masked", HasExitCode: true, At: day(10, 10)},
		{Command: "npm test", Status: "interrupted", At: day(9, 30), Stale: true, StaleReason: "HEAD moved (pull); 1 file edited since", EditsSince: 1, EditedSince: []string{"x.ts"}},
		{Command: "go test ./...", Status: "unknown", At: time.Date(2026, 12, 14, 9, 1, 0, 0, time.UTC)},
	}})
	return data
}

func TestVerifyRenders(t *testing.T) {
	tp, err := Loader{}.Load("verify")
	if err != nil {
		t.Fatal(err)
	}
	const want = `checks (last 7 days, this directory):
  passed  11:02  go test -race ./... (in mind-palace) — stale: 7 files edited since (sources.go, verify.go, a.go, …)
  failed  10:55  go vet ./... (exit 1)
  failed  10:50  go build ./... — stale: HEAD moved (checkout)
  masked  10:10  npm run typecheck — output piped, exit status not its own
  interrupted 09:30  npm test — stale: HEAD moved (pull); 1 file edited since (x.ts)
  unknown Dec 14 09:01  go test ./... — no result captured
`
	if r := doRender(t, tp, verifyData(), nil, 0); r.Text != want {
		t.Errorf("verify =\n%s\nwant\n%s", r.Text, want)
	}

	data := populated()
	data["Verify"] = fresh(ctxdata.Verify{Days: 7})
	if r := doRender(t, tp, data, nil, 0); r.Text != "checks: none in the last 7 days\n" {
		t.Errorf("no runs = %q", r.Text)
	}

	data["Verify"] = &ctxdata.Verify{Meta: ctxdata.Meta{State: ctxdata.Disabled, Sentinel: "store disabled"}, Days: 7}
	if r := doRender(t, tp, data, nil, 0); r.Text != "checks: store disabled\n" {
		t.Errorf("disabled = %q", r.Text)
	}

	data["Verify"] = &ctxdata.Verify{Meta: ctxdata.Meta{State: ctxdata.Unavailable, Error: "timeout", Sentinel: "store unavailable (timeout)"}}
	r := doRender(t, tp, data, nil, 0)
	if r.Text != "checks: store unavailable (timeout)\n[context unavailable: verify (timeout)]" || strings.Join(r.Unavailable, ",") != "verify" {
		t.Errorf("unavailable = %q (%v)", r.Text, r.Unavailable)
	}
}

// reviewDay is a time of fixedNow's day.
func reviewDay(h, m int) time.Time { return time.Date(2026, 12, 15, h, m, 0, 0, time.UTC) }

// reviewData is a review brief with every source fresh: a rename and a
// binary file among the files, stories with and without a status, sessions
// that touched ten files or more, one file, and once.
func reviewData() map[string]ctxdata.Value {
	data := populated()
	data["Git"] = fresh(ctxdata.Git{Branch: "fix/context-report-accuracy", BaseRef: "origin/main"})
	data["Changes"] = fresh(ctxdata.Changes{
		BaseRef: "origin/main", MergeBase: "7e0d214", MergeBaseTime: time.Date(2026, 12, 14, 14, 58, 0, 0, time.UTC),
		Commits: []ctxdata.Commit{
			{SHA: "ee4c976", Subject: "ghprobe: a pull request from another owner's fork never fills pr"},
			{SHA: "a1b2c3d", Subject: "context: stories the branch touched"},
		},
		Files: []ctxdata.FileChange{
			{Path: "collect/ghprobe/ghprobe.go", Added: 88, Removed: 21},
			{Path: "b.go", OldPath: "a.go", Added: 1, Removed: 1},
			{Path: "logo.png", Binary: true},
		},
		Added: 89, Removed: 22,
		Stories: []ctxdata.DocSummary{
			{ID: "0181-abc", Title: "Fork pull requests", Status: "complete"},
			{ID: "0182-def", Title: "a story the store could not read"},
		},
		Plans: []ctxdata.DocSummary{{ID: "0025-tb2", Title: "Implement context report accuracy fixes", Status: "complete"}},
	})
	var ten []string
	for i := 0; i < 10; i++ {
		ten = append(ten, fmt.Sprintf("f%d.go", i))
	}
	data["Touches"] = fresh(ctxdata.Touches{Items: []ctxdata.Touch{
		{SessionID: "398e2f1b-59a5-4cae-bfe7-7a5bab963ba4", FirstTouch: reviewDay(9, 55), LastTouch: reviewDay(11, 40), Files: ten, LinesAdded: 590, LinesRemoved: 140},
		{SessionID: "aaaabbbbcccc", FirstTouch: time.Date(2026, 12, 14, 16, 0, 0, 0, time.UTC), LastTouch: reviewDay(8, 10), Files: []string{"b.go"}, LinesAdded: 1, LinesRemoved: 1},
		{SessionID: "cccccccc-dddd", FirstTouch: reviewDay(7, 0), LastTouch: reviewDay(7, 0), Files: []string{"a.go", "b.go"}, LinesAdded: 3},
	}})
	data["Verify"] = fresh(ctxdata.Verify{Days: 7, Runs: []ctxdata.CheckRun{
		{Command: "go test -race ./...", Status: "passed", HasExitCode: true, At: reviewDay(11, 31)},
		{Command: "go vet ./...", Status: "failed", ExitCode: 1, HasExitCode: true, At: reviewDay(10, 55), Cd: "mind-palace",
			Stale: true, StaleReason: "1 file edited since", EditsSince: 1, EditedSince: []string{"ghprobe.go"}},
	}})
	data["Worktree"] = fresh(ctxdata.Worktree{Changed: []string{"x.go", "y.go"}})
	data["PR"] = fresh(ctxdata.PR{Number: 87, Title: "Context report accuracy"})
	return data
}

const reviewChecks = `checks:
  passed  11:31  go test -race ./...
  failed  10:55  go vet ./... (in mind-palace) (exit 1) — stale: 1 file edited since
`

// reviewImpact is fullImpact's block in the review brief.
const reviewImpact = `impact: callers outside the changed files
  method Activities  session/memsession/memsession.go:1014-1046
    caller  query.(*Service).Verification  session/query/verify.go:111
    ref     query.activitiesOf  session/query/activities.go:84
    impl    fake.Store  session/fake/fake.go:12
    +3 more
  function runDir  session/query/verify.go:266-289
    caller  main.run  cmd/main.go:160
  1 other changed symbol with no caller outside
  not in the code graph: docs/context-templates.md
`

func loadReview(t *testing.T) *Template {
	t.Helper()
	tp, err := Loader{}.Load("review-brief")
	if err != nil {
		t.Fatal(err)
	}
	return tp
}

func TestReviewBriefRenders(t *testing.T) {
	tp := loadReview(t)
	want := `branch: fix/context-report-accuracy → origin/main (merge base 7e0d214, Dec 14 14:58)
commits (2):
  ee4c976 ghprobe: a pull request from another owner's fork never fills pr
  a1b2c3d context: stories the branch touched
files (3, +89 −22):
  collect/ghprobe/ghprobe.go  +88 −21
  b.go ← a.go  +1 −1
  logo.png  binary
stories: 0181-abc Fork pull requests [complete], 0182-def a story the store could not read
plans: 0025-tb2 Implement context report accuracy fixes [complete]
sessions that edited these files:
  398e2f1b  09:55–11:40  10+ files  +590 −140
  aaaabbbb  Dec 14 16:00–today 08:10  1 file  +1 −1
  cccccccc  07:00  2 files  +3 −0
` + reviewChecks + reviewImpact + `uncommitted: 2 files
pr: #87 Context report accuracy
`
	r := doRender(t, tp, reviewData(), nil, 0)
	if r.Text != want || len(r.Unavailable) != 0 {
		t.Errorf("review-brief =\n%s\nwant\n%s\nunavailable %v", r.Text, want, r.Unavailable)
	}

	// Nothing against the base: no commits, no files, so no sessions line.
	data := reviewData()
	data["Changes"] = fresh(ctxdata.Changes{BaseRef: "origin/main", MergeBase: "7e0d214", MergeBaseTime: reviewDay(10, 0)})
	data["Touches"] = fresh(ctxdata.Touches{})
	data["Verify"] = fresh(ctxdata.Verify{Days: 7})
	data["Impact"] = fresh(ctxdata.Impact{Base: "origin/main"})
	data["Worktree"] = fresh(ctxdata.Worktree{Clean: true})
	data["PR"] = fresh(ctxdata.PR{ClosedNumber: 86, ClosedState: "MERGED", ClosedTitle: "Earlier work"})
	want = `branch: fix/context-report-accuracy → origin/main (merge base 7e0d214, 10:00)
commits: none against origin/main
checks: none in the last 7 days
impact: no code or document changed
uncommitted: none
pr: none (#86 merged: Earlier work)
`
	if r := doRender(t, tp, data, nil, 0); r.Text != want {
		t.Errorf("no changes =\n%s\nwant\n%s", r.Text, want)
	}

	// Files changed and no session captured editing them.
	data = reviewData()
	data["Touches"] = fresh(ctxdata.Touches{})
	if r := doRender(t, tp, data, nil, 0); !strings.Contains(r.Text, "\nsessions that edited these files: none captured\n") {
		t.Errorf("no sessions:\n%s", r.Text)
	}
}

// A source that is not fresh drops its block, the others still print, and
// the footer names the unavailable one.
func TestReviewBriefTouchesUnavailable(t *testing.T) {
	tp := loadReview(t)
	data := reviewData()
	data["Touches"] = unavailable(&ctxdata.Touches{Meta: ctxdata.Meta{Sentinel: "[FALLBACK: TOUCHES]"}}, "timeout")
	r := doRender(t, tp, data, nil, 0)
	if strings.Contains(r.Text, "sessions") || strings.Contains(r.Text, "FALLBACK") {
		t.Errorf("touches block printed:\n%s", r.Text)
	}
	for _, s := range []string{"commits (2):", "logo.png  binary", "plans: 0025-tb2", reviewChecks + reviewImpact, "uncommitted: 2 files\npr: #87"} {
		if !strings.Contains(r.Text, s) {
			t.Errorf("missing %q:\n%s", s, r.Text)
		}
	}
	if !strings.HasSuffix(r.Text, "pr: #87 Context report accuracy\n[context unavailable: touches (timeout)]") || strings.Join(r.Unavailable, ",") != "touches" {
		t.Errorf("footer:\n%s\n%v", r.Text, r.Unavailable)
	}

	// Disabled sources drop their blocks without a footer.
	data = reviewData()
	for _, f := range []string{"Touches", "Verify", "Impact", "PR"} {
		m := data[f].Info()
		m.State, m.Sentinel = ctxdata.Disabled, "store disabled"
	}
	r = doRender(t, tp, data, nil, 0)
	if strings.Contains(r.Text, "sessions") || strings.Contains(r.Text, "checks") || strings.Contains(r.Text, "impact") || strings.Contains(r.Text, "pr:") ||
		strings.Contains(r.Text, "store disabled") || strings.Contains(r.Text, "context unavailable") {
		t.Errorf("disabled:\n%s", r.Text)
	}
}

// On a detached HEAD the changes source is disabled: the branch line says
// so with the sentinel and the change blocks are skipped.
func TestReviewBriefDetachedHead(t *testing.T) {
	tp := loadReview(t)
	data := reviewData()
	data["Git"] = fresh(ctxdata.Git{})
	data["Changes"] = &ctxdata.Changes{Meta: ctxdata.Meta{State: ctxdata.Disabled, Sentinel: "[FALLBACK: BRANCH]"}}
	data["Touches"] = fresh(ctxdata.Touches{})
	data["Impact"] = &ctxdata.Impact{Meta: ctxdata.Meta{State: ctxdata.Disabled, Sentinel: "no base branch to compare with"}}
	data["Worktree"] = fresh(ctxdata.Worktree{Clean: true})
	data["PR"] = &ctxdata.PR{Meta: ctxdata.Meta{State: ctxdata.Disabled, Sentinel: "[FALLBACK: PR]"}}
	want := "branch: (detached HEAD) [FALLBACK: BRANCH]\n" + reviewChecks + "uncommitted: none\n"
	r := doRender(t, tp, data, nil, 0)
	if r.Text != want || len(r.Unavailable) != 0 {
		t.Errorf("detached =\n%s\nwant\n%s\n%v", r.Text, want, r.Unavailable)
	}

	// The changes source failing names it in the footer.
	data["Git"] = fresh(ctxdata.Git{Branch: "feat/x"})
	data["Changes"] = unavailable(&ctxdata.Changes{Meta: ctxdata.Meta{Sentinel: "[FALLBACK: BRANCH]"}}, "timeout")
	r = doRender(t, tp, data, nil, 0)
	if !strings.HasPrefix(r.Text, "branch: feat/x [FALLBACK: BRANCH]\nchecks:") || !strings.HasSuffix(r.Text, "[context unavailable: changes (timeout)]") {
		t.Errorf("changes unavailable:\n%s", r.Text)
	}
}

// Long lists stop at 20 commits and 30 files with "…"; the headers give the
// totals: exact while the source kept every one, else what it kept and "+".
func TestReviewBriefCutsLongLists(t *testing.T) {
	tp := loadReview(t)
	build := func(nCommits, nFiles int, more bool) map[string]ctxdata.Value {
		var commits []ctxdata.Commit
		for i := 0; i < nCommits; i++ {
			commits = append(commits, ctxdata.Commit{SHA: fmt.Sprintf("c%03d", i), Subject: fmt.Sprintf("commit %d", i)})
		}
		var files []ctxdata.FileChange
		for i := 0; i < nFiles; i++ {
			files = append(files, ctxdata.FileChange{Path: fmt.Sprintf("dir/file%03d.go", i), Added: 2, Removed: 1})
		}
		data := reviewData()
		data["Changes"] = fresh(ctxdata.Changes{BaseRef: "origin/main", MergeBase: "7e0d214", MergeBaseTime: reviewDay(10, 0),
			Commits: commits, MoreCommits: more, Files: files, MoreFiles: more, Added: 240, Removed: 120})
		return data
	}
	check := func(r Result, commitsHeader, filesHeader string) {
		t.Helper()
		lines := strings.Split(r.Text, "\n")
		idx := func(prefix string) int {
			for i, l := range lines {
				if strings.HasPrefix(l, prefix) {
					return i
				}
			}
			t.Fatalf("no %q line:\n%s", prefix, r.Text)
			return -1
		}
		c := idx("commits (")
		if lines[c] != commitsHeader || lines[c+20] != "  c019 commit 19" || lines[c+21] != "  …" || !strings.HasPrefix(lines[c+22], "files (") {
			t.Errorf("commits:\n%s", r.Text)
		}
		f := idx("files (")
		if lines[f] != filesHeader || lines[f+30] != "  dir/file029.go  +2 −1" || lines[f+31] != "  …" || !strings.HasPrefix(lines[f+32], "sessions ") {
			t.Errorf("files:\n%s", r.Text)
		}
		if strings.Contains(r.Text, "c020") || strings.Contains(r.Text, "file030") || strings.Contains(r.Text, "(trimmed)") || len(r.Text) > tp.MaxChars {
			t.Errorf("cut:\n%s", r.Text)
		}
	}
	// 60 commits and 120 files: the source keeps 50 and 100 and says there
	// are more.
	check(doRender(t, tp, build(50, 100, true), nil, 0), "commits (50+):", "files (100+, +240 −120):")
	check(doRender(t, tp, build(30, 40, false), nil, 0), "commits (30):", "files (40, +240 −120):")
}

// wideImpact is an impact answer past the review brief's limits: ten
// symbols with callers outside the change, the first with each relation,
// most with the source's five callers and more, one with a single caller;
// an exported symbol with none outside among them and another at the end;
// an index catching up, five paths outside the graph, more files than were
// sent and a cut answer.
func wideImpact() ctxdata.Impact {
	imp := ctxdata.Impact{Base: "origin/main", Status: "indexing", Files: 100, MoreFiles: true, Truncated: true, Contained: 2,
		Unindexed: []string{"a.md", "b.md", "c.md", "d.md", "e.md"}}
	rel := []string{"callers", "references", "implementations", "callers", "callers"}
	for i := range 10 {
		item := ctxdata.ImpactItem{Kind: "function", Name: fmt.Sprintf("Sym%d", i), Location: fmt.Sprintf("p/s%d.go:%d-%d", i, 10*i+1, 10*i+9),
			InChanged: i % 2, More: i}
		for j := range 5 {
			r := "callers"
			if i == 0 {
				r = rel[j]
			}
			item.Callers = append(item.Callers, ctxdata.ImpactCaller{Relation: r, Name: fmt.Sprintf("c%d.%c", i, 'a'+j), Location: fmt.Sprintf("p/c%d.go:%d", i, j+1)})
		}
		if i == 7 {
			item.Callers, item.More = item.Callers[:1], 0
		}
		imp.Items = append(imp.Items, item)
		if i == 1 {
			imp.Items = append(imp.Items, ctxdata.ImpactItem{Kind: "type", Name: "Plain", Location: "p/plain.go:1-4", Exported: true, InChanged: 1})
		}
	}
	imp.Items = append(imp.Items, ctxdata.ImpactItem{Kind: "function", Name: "helper", Location: "p/h.go:1-3"})
	return imp
}

// The impact block follows checks: at most 8 symbols with callers outside
// the change, 3 callers each, "+N more" for the callers and symbols left
// out, and the notes kept to a line each.
func TestReviewBriefImpact(t *testing.T) {
	tp := loadReview(t)
	block := func(v ctxdata.Value) string {
		t.Helper()
		data := reviewData()
		data["Impact"] = v
		r := doRender(t, tp, data, nil, 0)
		start := strings.Index(r.Text, reviewChecks)
		end := strings.Index(r.Text, "uncommitted: ")
		if start < 0 || end < start {
			t.Fatalf("no checks or uncommitted line:\n%s", r.Text)
		}
		return r.Text[start+len(reviewChecks) : end]
	}

	const wide = `impact: callers outside the changed files
  (the code index is catching up: recent code may be missing)
  function Sym0  p/s0.go:1-9
    caller  c0.a  p/c0.go:1
    ref     c0.b  p/c0.go:2
    impl    c0.c  p/c0.go:3
    +2 more
  function Sym1  p/s1.go:11-19
    caller  c1.a  p/c1.go:1
    caller  c1.b  p/c1.go:2
    caller  c1.c  p/c1.go:3
    +3 more
  function Sym2  p/s2.go:21-29
    caller  c2.a  p/c2.go:1
    caller  c2.b  p/c2.go:2
    caller  c2.c  p/c2.go:3
    +4 more
  function Sym3  p/s3.go:31-39
    caller  c3.a  p/c3.go:1
    caller  c3.b  p/c3.go:2
    caller  c3.c  p/c3.go:3
    +5 more
  function Sym4  p/s4.go:41-49
    caller  c4.a  p/c4.go:1
    caller  c4.b  p/c4.go:2
    caller  c4.c  p/c4.go:3
    +6 more
  function Sym5  p/s5.go:51-59
    caller  c5.a  p/c5.go:1
    caller  c5.b  p/c5.go:2
    caller  c5.c  p/c5.go:3
    +7 more
  function Sym6  p/s6.go:61-69
    caller  c6.a  p/c6.go:1
    caller  c6.b  p/c6.go:2
    caller  c6.c  p/c6.go:3
    +8 more
  function Sym7  p/s7.go:71-79
    caller  c7.a  p/c7.go:1
  +2 more changed symbols with callers outside
  2 other changed symbols with no caller outside
  not in the code graph: a.md, b.md, c.md (+2 more)
  (only the first 100 changed files were checked)
  (cut: the branch changed more symbols than one answer holds)
`
	if got := block(fresh(wideImpact())); got != wide {
		t.Errorf("wide =\n%s\nwant\n%s", got, wide)
	}

	// Nine with callers: one symbol left out, said in the singular; a
	// fallback view; a symbol whose callers are all past the cap.
	nine := wideImpact()
	nine.Items = nine.Items[:10]
	nine.Items[0].Callers, nine.Items[0].More = nil, 4
	nine.Status, nine.MoreFiles, nine.Truncated, nine.Contained, nine.Unindexed = "ready", false, false, 1, []string{"a.md"}
	nine.Note = "the code graph does not know session 398e2f1b (code sync off for this worktree?): branch feat/x without its local edits"
	got := block(fresh(nine))
	for _, s := range []string{
		"impact: callers outside the changed files\n  (the code graph does not know session 398e2f1b (code sync off for this worktree?): branch feat/x without its local edits)\n  function Sym0  p/s0.go:1-9\n    +4 more\n  function Sym1",
		"\n  +1 more changed symbol with callers outside\n  1 other changed symbol with no caller outside\n  not in the code graph: a.md\n",
	} {
		if !strings.Contains(got, s) {
			t.Errorf("nine: missing %q:\n%s", s, got)
		}
	}
	if strings.Contains(got, "Sym8") || strings.Contains(got, "catching up") || strings.Contains(got, "(only") || strings.Contains(got, "(cut") {
		t.Errorf("nine:\n%s", got)
	}

	for _, c := range []struct {
		name string
		v    ctxdata.Impact
		want string
	}{
		{"contained", ctxdata.Impact{Base: "origin/main", Status: "ready", Files: 2, Contained: 2,
			Items: []ctxdata.ImpactItem{{Kind: "function", Name: "a", InChanged: 1}, {Kind: "function", Name: "b"}}},
			"impact: no caller outside the changed files (2 changed symbols)\n"},
		{"one contained", ctxdata.Impact{Base: "origin/main", Status: "ready", Files: 1, Contained: 1,
			Items: []ctxdata.ImpactItem{{Kind: "function", Name: "a"}}},
			"impact: no caller outside the changed files (1 changed symbol)\n"},
		{"no symbol", ctxdata.Impact{Base: "origin/main", Status: "empty", Files: 1, Unindexed: []string{"a.go"}},
			"impact: no changed symbol the code graph knows\n  (the code graph holds no code for this project yet)\n  not in the code graph: a.go\n"},
		{"no change", ctxdata.Impact{Base: "origin/main"}, "impact: no code or document changed\n"},
		// A symbol the branch deleted is marked as in the impact report.
		{"deleted", ctxdata.Impact{Base: "origin/main", Status: "ready", Files: 1,
			Items: []ctxdata.ImpactItem{{Kind: "function", Name: "Alloc", Location: "pkg/alloc.go:3-5", Exported: true, Deleted: true,
				Callers: []ctxdata.ImpactCaller{{Relation: "callers", Name: "pkg.Use", Location: "pkg/use.go:7"}}}}},
			"impact: callers outside the changed files\n  deleted function Alloc  pkg/alloc.go:3-5\n    caller  pkg.Use  pkg/use.go:7\n"},
	} {
		if got := block(fresh(c.v)); got != c.want {
			t.Errorf("%s =\n%s\nwant\n%s", c.name, got, c.want)
		}
	}

	// Disabled, in local mode or on a server without the code graph: no
	// block and no footer, the rest exactly as without the source.
	data := reviewData()
	data["Impact"] = fresh(ctxdata.Impact{Base: "origin/main", Status: "ready", Files: 1, Contained: 1, Items: []ctxdata.ImpactItem{{Kind: "function", Name: "a"}}})
	without := strings.Replace(doRender(t, tp, data, nil, 0).Text, "impact: no caller outside the changed files (1 changed symbol)\n", "", 1)
	for _, sentinel := range []string{"needs a clued server with the code graph", "code graph not available", "no base branch to compare with"} {
		data["Impact"] = &ctxdata.Impact{Meta: ctxdata.Meta{State: ctxdata.Disabled, Sentinel: sentinel}}
		r := doRender(t, tp, data, nil, 0)
		if r.Text != without || len(r.Unavailable) != 0 || strings.Contains(r.Text, "impact") || strings.Contains(r.Text, "context unavailable") {
			t.Errorf("disabled (%s) =\n%s\nwant\n%s\n%v", sentinel, r.Text, without, r.Unavailable)
		}
	}

	// Unavailable: no block, named in the footer.
	data["Impact"] = &ctxdata.Impact{Meta: ctxdata.Meta{State: ctxdata.Unavailable, Error: "unreachable", Sentinel: "code graph unavailable (unreachable)"}}
	r := doRender(t, tp, data, nil, 0)
	if r.Text != without+"[context unavailable: impact (unreachable)]" || strings.Join(r.Unavailable, ",") != "impact" {
		t.Errorf("unavailable =\n%s\n%v", r.Text, r.Unavailable)
	}
}

// realisticBrief is a review brief the size of a real one on this
// repository: the 17 commits, 65 files (30 printed), 12 stories and 2
// plans of the branch that built the peers, budget and impact reports,
// with subjects, paths and titles of their lengths (its real render
// without impact is 4302 bytes), two sessions and two checks; and an
// impact answer of 10 exported methods with 5 callers each, qualified
// names and module paths as long as this repository's, two contained and
// three paths outside the graph.
func realisticBrief() map[string]ctxdata.Value {
	data := reviewData()
	var commits []ctxdata.Commit
	for i := range 17 {
		commits = append(commits, ctxdata.Commit{SHA: fmt.Sprintf("%07x", 0x9eda5a2+i), Subject: fmt.Sprintf("context: budget: context and session cost without a status line %02d", i)})
	}
	var files []ctxdata.FileChange
	for i := range 65 {
		path := fmt.Sprintf("mind-palace/collect/ctxsource/impact_%02d.go", i)
		if i%2 == 0 {
			path = fmt.Sprintf("docs/stories/%04d-qlr-feat-peers-query-and-the-agent-id.md", 193+i)
		}
		files = append(files, ctxdata.FileChange{Path: path, Added: 91, Removed: 4})
	}
	var stories []ctxdata.DocSummary
	for i := range 12 {
		stories = append(stories, ctxdata.DocSummary{ID: fmt.Sprintf("%04d-qlr", 193+i), Title: "peers source and template, if fast enough", Status: "in_progress"})
	}
	data["Changes"] = fresh(ctxdata.Changes{BaseRef: "origin/main", MergeBase: "bb21bbc", MergeBaseTime: reviewDay(0, 20),
		Commits: commits, Files: files, Added: 7205, Removed: 31, Stories: stories,
		Plans: []ctxdata.DocSummary{
			{ID: "0028-yf9", Title: "peers, budget and impact context reports", Status: "in_progress"},
			{ID: "0029-8t0", Title: "Implement the peers, budget and impact context reports", Status: "in_progress"},
		}})
	data["Touches"] = fresh(ctxdata.Touches{Items: data["Touches"].(*ctxdata.Touches).Items[:2]})

	imp := ctxdata.Impact{Base: "origin/main", Status: "ready", Files: 40, Contained: 2,
		Unindexed: []string{"docs/context-templates.md", "PROTOCOL.md", "mind-palace/collect/ctxtmpl/builtin/review-brief.tmpl"}}
	for i := range 10 {
		item := ctxdata.ImpactItem{Kind: "method", Name: fmt.Sprintf("ImpactSymbol%02d", i),
			Location: fmt.Sprintf("mind-palace/session/query/impact_%02d.go:%d-%d", i, 1014+i, 1046+i), Exported: true, InChanged: 1, More: 12}
		for j := range 5 {
			item.Callers = append(item.Callers, ctxdata.ImpactCaller{Relation: "callers",
				Name:     fmt.Sprintf("sessionsource.(*Adapter).Caller%02d%d", i, j),
				Location: fmt.Sprintf("mind-palace/collect/sources/sessionsource/c%02d.go:%d", i, 100+j)})
		}
		imp.Items = append(imp.Items, item)
	}
	imp.Items = append(imp.Items, ctxdata.ImpactItem{Kind: "function", Name: "a"}, ctxdata.ImpactItem{Kind: "function", Name: "b"})
	data["Impact"] = fresh(imp)
	return data
}

// A brief the size of a real one, with a full impact block, fits the cap
// whole: nothing is trimmed and the pull request line still ends it.
func TestReviewBriefFitsWithImpact(t *testing.T) {
	tp := loadReview(t)
	r := doRender(t, tp, realisticBrief(), nil, 0)
	if strings.Contains(r.Text, "(trimmed)") || !strings.HasSuffix(r.Text, "pr: #87 Context report accuracy\n") || len(r.Text) > tp.MaxChars {
		t.Errorf("%d of %d characters:\n%s", len(r.Text), tp.MaxChars, r.Text)
	}
	if n := strings.Count(r.Text, "\n  method ImpactSymbol"); n != 8 {
		t.Errorf("%d symbols:\n%s", n, r.Text)
	}
	if a, b := strings.Index(r.Text, "\nimpact:"), strings.Index(r.Text, "\nuncommitted:"); a > 0 && b > a {
		t.Logf("realistic brief: %d characters, the impact block %d", len(r.Text), b-a)
	}
}

func TestBudgetRenders(t *testing.T) {
	tp, err := Loader{}.Load("budget")
	if err != nil {
		t.Fatal(err)
	}
	render := func(b ctxdata.Value) string {
		t.Helper()
		data := populated()
		data["Budget"] = b
		return doRender(t, tp, data, nil, 0).Text
	}

	const full = `budget (claude-opus-5-5, sampled 2m ago):
  context   37% of 1M
  limits    5h 12% (resets 15:00) · 7d 40% (resets Dec 22)
  cost      this session $164.03 · today ~$212.40 (estimated)
`
	if got := render(fresh(fullBudget())); got != full {
		t.Errorf("full =\n%s\nwant\n%s", got, full)
	}

	sevenDay := fullBudget()
	sevenDay.FiveHour, sevenDay.ContextSize = nil, 200000
	sevenDay.TodayPriced, sevenDay.Unpriced = false, []string{"claude-future-9", "claude-next-1"}
	const sevenDayOnly = `budget (claude-opus-5-5, sampled 2m ago):
  context   37% of 200k
  limits    7d 40% (resets Dec 22)
  cost      this session $164.03 · today ~$212.40 (estimated, 2 unpriced models)
`
	if got := render(fresh(sevenDay)); got != sevenDayOnly {
		t.Errorf("7d only =\n%s\nwant\n%s", got, sevenDayOnly)
	}

	const noSamples = `budget:
  limits    no status-line samples (statusLine off, or a client without one)
  cost      today ~$12.50 (estimated, 1 unpriced model)
`
	if got := render(fresh(ctxdata.Budget{TodayCostUSD: 12.5, TodayTokens: 900, Unpriced: []string{"claude-future-9"}})); got != noSamples {
		t.Errorf("no samples =\n%s\nwant\n%s", got, noSamples)
	}
	const nothing = `budget:
  limits    no status-line samples (statusLine off, or a client without one)
  cost      today none captured
`
	if got := render(fresh(ctxdata.Budget{TodayPriced: true})); got != nothing {
		t.Errorf("nothing at all =\n%s\nwant\n%s", got, nothing)
	}

	// The limits of the account without a sample of this session.
	limitsOnly := fullBudget()
	limitsOnly.Model, limitsOnly.HasContext, limitsOnly.HasSessionCost = "", false, false
	const accountOnly = `budget:
  limits    5h 12% (resets 15:00) · 7d 40% (resets Dec 22)
  cost      today ~$212.40 (estimated)
`
	if got := render(fresh(limitsOnly)); got != accountOnly {
		t.Errorf("account only =\n%s\nwant\n%s", got, accountOnly)
	}

	// A client without a status line: the context of the transcript, with
	// the size another session's sample gave and that session's limits,
	// and the session's cost estimated from its usage.
	transcript := fullBudget()
	transcript.ContextFrom, transcript.ContextPct, transcript.ContextTokens = "transcript", 41, 410000
	transcript.ContextAt = fixedNow.Add(-time.Hour)
	transcript.SessionCostFrom, transcript.SessionCostUSD = "usage", 3.2
	const fromTranscript = `budget (claude-opus-5-5):
  context   41% of 1M (from the transcript)
  limits    5h 12% (resets 15:00) · 7d 40% (resets Dec 22)
  cost      this session ~$3.20 (estimated) · today ~$212.40 (estimated)
`
	if got := render(fresh(transcript)); got != fromTranscript {
		t.Errorf("from the transcript =\n%s\nwant\n%s", got, fromTranscript)
	}
	// No size known and no sample of the last six hours: tokens only, and
	// the limits line speaks of the limits alone.
	noSize := transcript
	noSize.ContextPct, noSize.ContextSize, noSize.ContextTokens = 0, 0, 412000
	noSize.FiveHour, noSize.SevenDay = nil, nil
	const tokensOnly = `budget (claude-opus-5-5):
  context   412k tokens (from the transcript)
  limits    5h and 7d unknown (no status-line sample in the last 6h)
  cost      this session ~$3.20 (estimated) · today ~$212.40 (estimated)
`
	if got := render(fresh(noSize)); got != tokensOnly {
		t.Errorf("tokens only =\n%s\nwant\n%s", got, tokensOnly)
	}
	// A sample without a size (status line) shows its tokens.
	sampledNoSize := fullBudget()
	sampledNoSize.ContextSize = 0
	if got := render(fresh(sampledNoSize)); !strings.Contains(got, "\n  context   370k tokens\n") {
		t.Errorf("sample without a size =\n%s", got)
	}
	// The longest model id and three unpriced models still fit maxChars.
	for name, b := range map[string]ctxdata.Budget{"full": fullBudget(), "transcript": transcript, "tokens only": noSize} {
		b.Model = "claude-opus-5-5-20261201[1m]"
		b.Unpriced, b.TodayPriced = []string{"claude-future-9", "claude-next-1", "claude-later-2"}, false
		data := populated()
		data["Budget"] = fresh(b)
		if got := doRender(t, tp, data, nil, 1<<20).Text; len(got) > tp.MaxChars {
			t.Errorf("%s is %d characters, over %d:\n%s", name, len(got), tp.MaxChars, got)
		}
	}

	if got := render(&ctxdata.Budget{Meta: ctxdata.Meta{State: ctxdata.Disabled, Sentinel: "store disabled"}}); got != "budget: store disabled\n" {
		t.Errorf("disabled = %q", got)
	}
	data := populated()
	data["Budget"] = &ctxdata.Budget{Meta: ctxdata.Meta{State: ctxdata.Unavailable, Error: "timeout", Sentinel: "store unavailable (timeout)"}}
	r := doRender(t, tp, data, nil, 0)
	if r.Text != "budget: store unavailable (timeout)\n[context unavailable: budget (timeout)]" || strings.Join(r.Unavailable, ",") != "budget" {
		t.Errorf("unavailable = %q (%v)", r.Text, r.Unavailable)
	}
}

func TestPeersRenders(t *testing.T) {
	tp, err := Loader{}.Load("peers")
	if err != nil {
		t.Fatal(err)
	}
	render := func(p ctxdata.Value) string {
		t.Helper()
		data := populated()
		data["Peers"] = p
		return doRender(t, tp, data, nil, 0).Text
	}

	const two = `other agents in this repository (active in the last 30 minutes):
  working  398e2f1b/ab12cd34 general-purpose  ~/clued  last seen 2m ago
    edited: collect/ctxsource/touches.go, session/query/touches.go, a.go, b.go, c.go (+2)
    also changed here: session/query/touches.go
  waiting  77c0d1e2  ~/clued (started on main)  last seen 12m ago, host dev
`
	if got := render(fresh(twoPeers())); got != two {
		t.Errorf("peers =\n%s\nwant\n%s", got, two)
	}

	// Without the current session its own main thread may be listed; a
	// peer that edited more than it lists says so even under five files.
	unknown := twoPeers()
	unknown.SelfUnknown = true
	unknown.Items = unknown.Items[:1]
	unknown.Items[0].Files, unknown.Items[0].Edited, unknown.Items[0].Overlap = []string{"a.go"}, 12, nil
	unknown.Items[0].AgentType = ""
	const selfUnknown = `other agents in this repository (active in the last 30 minutes) (current session unknown):
  working  398e2f1b/ab12cd34  ~/clued  last seen 2m ago
    edited: a.go (+11)
`
	if got := render(fresh(unknown)); got != selfUnknown {
		t.Errorf("self unknown =\n%s\nwant\n%s", got, selfUnknown)
	}

	// A peer of another agent names it; Claude Code's peers print as before.
	codex := twoPeers()
	codex.Items = codex.Items[1:]
	codex.Items[0].Agent = "codex"
	const withCodex = `other agents in this repository (active in the last 30 minutes):
  waiting  77c0d1e2 [codex]  ~/clued (started on main)  last seen 12m ago, host dev
`
	if got := render(fresh(codex)); got != withCodex {
		t.Errorf("codex peer =\n%s\nwant\n%s", got, withCodex)
	}
	codex.Items[0].Agent = "claude-code"
	const asBefore = `other agents in this repository (active in the last 30 minutes):
  waiting  77c0d1e2  ~/clued (started on main)  last seen 12m ago, host dev
`
	if got := render(fresh(codex)); got != asBefore {
		t.Errorf("claude-code peer =\n%s\nwant\n%s", got, asBefore)
	}

	const none = "other agents: none active in the last 30 minutes\n"
	if got := render(fresh(ctxdata.Peers{Within: 30, Items: []ctxdata.Peer{}})); got != none {
		t.Errorf("none = %q", got)
	}
	if got := render(fresh(ctxdata.Peers{Within: 30, SelfUnknown: true})); got != none {
		t.Errorf("none, self unknown = %q", got)
	}
	// A store that cannot list peers (a server without agent events) says why.
	const noted = "other agents: unavailable (peers need a newer server)\n"
	if got := render(fresh(ctxdata.Peers{Within: 30, Items: []ctxdata.Peer{}, Note: "peers need a newer server"})); got != noted {
		t.Errorf("noted = %q, want %q", got, noted)
	}

	if got := render(&ctxdata.Peers{Meta: ctxdata.Meta{State: ctxdata.Disabled, Sentinel: "store disabled"}}); got != "peers: store disabled\n" {
		t.Errorf("disabled = %q", got)
	}
	data := populated()
	data["Peers"] = &ctxdata.Peers{Meta: ctxdata.Meta{State: ctxdata.Unavailable, Error: "timeout", Sentinel: "store unavailable (timeout)"}}
	r := doRender(t, tp, data, nil, 0)
	if r.Text != "peers: store unavailable (timeout)\n[context unavailable: peers (timeout)]" || strings.Join(r.Unavailable, ",") != "peers" {
		t.Errorf("unavailable = %q (%v)", r.Text, r.Unavailable)
	}
}

func TestImpactRenders(t *testing.T) {
	tp, err := Loader{}.Load("impact")
	if err != nil {
		t.Fatal(err)
	}
	render := func(v ctxdata.Value) string {
		t.Helper()
		data := populated()
		data["Impact"] = v
		return doRender(t, tp, data, nil, 0).Text
	}

	const items = `changed symbols with callers outside the branch's files (base origin/main):
  method Activities  session/memsession/memsession.go:1014-1046
    caller  query.(*Service).Verification  session/query/verify.go:111
    ref     query.activitiesOf  session/query/activities.go:84
    impl    fake.Store  session/fake/fake.go:12
    … 3 more
  function runDir  session/query/verify.go:266-289  (in changed files: 1)
    caller  main.run  cmd/main.go:160
  1 other changed symbol with no caller outside the changed files
not in the code graph: docs/context-templates.md
`
	if got := render(fresh(fullImpact())); got != items {
		t.Errorf("items =\n%s\nwant\n%s", got, items)
	}

	// A fallback view, an index catching up, many unindexed paths, more
	// files than were sent and a cut answer.
	busy := fullImpact()
	busy.Items, busy.Contained = busy.Items[1:2], 0
	busy.Note = "the code graph does not know session 398e2f1b (code sync off for this worktree?): branch feat/x without its local edits"
	busy.Status, busy.Files, busy.MoreFiles, busy.Truncated = "indexing", 100, true, true
	busy.Unindexed = nil
	for i := range 12 {
		busy.Unindexed = append(busy.Unindexed, fmt.Sprintf("docs/d%02d.md", i))
	}
	const busyText = `changed symbols with callers outside the branch's files (base origin/main):
  (the code graph does not know session 398e2f1b (code sync off for this worktree?): branch feat/x without its local edits)
  (the code index is catching up: recent code may be missing)
  function runDir  session/query/verify.go:266-289  (in changed files: 1)
    caller  main.run  cmd/main.go:160
not in the code graph: docs/d00.md, docs/d01.md, docs/d02.md, docs/d03.md, docs/d04.md, docs/d05.md, docs/d06.md, docs/d07.md, docs/d08.md, docs/d09.md (+2 more)
(only the first 100 changed files were checked)
(cut: the branch changed more symbols than one answer holds)
`
	if got := render(fresh(busy)); got != busyText {
		t.Errorf("busy =\n%s\nwant\n%s", got, busyText)
	}

	// A symbol the branch deleted, at its place on the default branch,
	// with the callers that still call it.
	gone := fullImpact()
	gone.Items = []ctxdata.ImpactItem{
		{Kind: "function", Name: "Alloc", Location: "pkg/alloc.go:3-5", Exported: true, Deleted: true, InChanged: 1, More: 1,
			Callers: []ctxdata.ImpactCaller{{Relation: "callers", Name: "main.run", Location: "cmd/main.go:12"}}},
		{Kind: "function", Name: "runDir", Location: "session/query/verify.go:266-289",
			Callers: []ctxdata.ImpactCaller{{Relation: "callers", Name: "main.run", Location: "cmd/main.go:160"}}},
		{Kind: "method", Name: "free", Location: "pkg/alloc.go:7-9", Deleted: true},
	}
	gone.Contained, gone.Unindexed = 1, nil
	const goneText = `changed symbols with callers outside the branch's files (base origin/main):
  deleted function Alloc  pkg/alloc.go:3-5  (in changed files: 1)
    caller  main.run  cmd/main.go:12
    … 1 more
  function runDir  session/query/verify.go:266-289
    caller  main.run  cmd/main.go:160
  1 other changed symbol with no caller outside the changed files
`
	if got := render(fresh(gone)); got != goneText {
		t.Errorf("deleted =\n%s\nwant\n%s", got, goneText)
	}

	const contained = `changed symbols with callers outside the branch's files (base origin/main):
  none: no changed symbol has a caller outside the changed files (2 changed)
`
	if got := render(fresh(ctxdata.Impact{Base: "origin/main", Status: "ready", Files: 2, Contained: 2,
		Items: []ctxdata.ImpactItem{{Kind: "function", Name: "a", InChanged: 1}, {Kind: "function", Name: "b"}}})); got != contained {
		t.Errorf("contained =\n%s\nwant\n%s", got, contained)
	}
	const noSymbol = `changed symbols with callers outside the branch's files (base origin/main):
  (the code graph holds no code for this project yet)
  none: the changes touch no symbol the code graph knows
not in the code graph: a.go
`
	if got := render(fresh(ctxdata.Impact{Base: "origin/main", Status: "empty", Files: 1, Unindexed: []string{"a.go"}})); got != noSymbol {
		t.Errorf("no symbol =\n%s\nwant\n%s", got, noSymbol)
	}
	if got := render(fresh(ctxdata.Impact{Base: "origin/main"})); got != "impact: no code or document changed against origin/main\n" {
		t.Errorf("no change = %q", got)
	}

	if got := render(&ctxdata.Impact{Meta: ctxdata.Meta{State: ctxdata.Disabled, Sentinel: "needs a clued server with the code graph"}}); got != "impact: needs a clued server with the code graph\n" {
		t.Errorf("disabled = %q", got)
	}
	data := populated()
	data["Impact"] = &ctxdata.Impact{Meta: ctxdata.Meta{State: ctxdata.Unavailable, Error: "unreachable", Sentinel: "code graph unavailable (unreachable)"}}
	r := doRender(t, tp, data, nil, 0)
	if r.Text != "impact: code graph unavailable (unreachable)\n[context unavailable: impact (unreachable)]" || strings.Join(r.Unavailable, ",") != "impact" {
		t.Errorf("unavailable = %q (%v)", r.Text, r.Unavailable)
	}
}

func TestHumanCount(t *testing.T) {
	for in, want := range map[any]string{0: "0", 950: "950", 1000: "1k", 1500: "1.5k", 200000: "200k", 1000000: "1M", int64(1_500_000): "1.5M", int32(-2000): "-2k", int64(3_000_000_000): "3B"} {
		if got, err := humanCount(in); err != nil || got != want {
			t.Errorf("human %v = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := humanCount("x"); err == nil {
		t.Error("human of a string must fail")
	}
}
