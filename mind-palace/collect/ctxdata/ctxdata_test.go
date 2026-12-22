package ctxdata

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

func TestMetaIsReachableFromEveryValue(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	meta := Meta{State: Unavailable, Error: "timeout", Sentinel: "pr: unavailable", CollectedAt: at}
	cases := []struct {
		name string
		v    Value
		zero func() Value
		meta func(Value) Meta
	}{
		{"Env", &Env{Meta: meta, Cwd: "/w", ProjectPath: "/p", AccountID: "a", Host: "h", HasAccount: true, HasHost: true}, func() Value { return &Env{} }, func(v Value) Meta { return v.(*Env).Meta }},
		{"Clued", &Clued{Meta: meta, ConfigPath: "/c", Mode: "daemon", Health: "ok", ServerURL: "https://s", DaemonPort: 7, DisabledEnrichers: []string{"a"}, EnabledEnrichers: []string{"b"}, CodexHooks: "untrusted", CodexNext: "n"}, func() Value { return &Clued{} }, func(v Value) Meta { return v.(*Clued).Meta }},
		{"File", &File{Meta: meta, Name: "README.md", Exists: true, Head: "x", Lines: 3, More: 1}, func() Value { return &File{} }, func(v Value) Meta { return v.(*File).Meta }},
		{"Files", &Files{Meta: meta, Items: []File{{Name: "a", Exists: true}}, PlanFiles: 1, StoryFiles: 2}, func() Value { return &Files{} }, func(v Value) Meta { return v.(*Files).Meta }},
		{"Commit", &Commit{Meta: meta, SHA: "abc1234", Subject: "s", Author: "me", Time: at}, func() Value { return &Commit{} }, func(v Value) Meta { return v.(*Commit).Meta }},
		{"Git", &Git{Meta: meta, Branch: "b", DefaultBranch: "main", Origin: "o", BaseLog: []Commit{{SHA: "1"}}, HeadLog: []Commit{{SHA: "2"}}, DiffStat: "d"}, func() Value { return &Git{} }, func(v Value) Meta { return v.(*Git).Meta }},
		{"Worktree", &Worktree{Meta: meta, Clean: false, Changed: []string{"f"}}, func() Value { return &Worktree{} }, func(v Value) Meta { return v.(*Worktree).Meta }},
		{"PR", &PR{Meta: meta, Number: 4, Title: "t", URL: "u", PRState: "OPEN", Draft: true}, func() Value { return &PR{} }, func(v Value) Meta { return v.(*PR).Meta }},
		{"Stories", &Stories{Meta: meta, Items: []DocSummary{{ID: "1", Type: "bug", Status: "ready", Title: "t"}}}, func() Value { return &Stories{} }, func(v Value) Meta { return v.(*Stories).Meta }},
		{"Plans", &Plans{Meta: meta, Items: []DocSummary{{ID: "1"}}, TopID: "1", TopContent: "# c"}, func() Value { return &Plans{} }, func(v Value) Meta { return v.(*Plans).Meta }},
		{"Session", &Session{Meta: meta, Found: true, SessionSnapshot: SessionSnapshot{SessionID: "s", StartedAt: at, TopCommands: []string{"ls"}}}, func() Value { return &Session{} }, func(v Value) Meta { return v.(*Session).Meta }},
		{"Memory", &Memory{Meta: meta, Items: []MemoryNote{{ID: "m", CreatedAt: at}}}, func() Value { return &Memory{} }, func(v Value) Meta { return v.(*Memory).Meta }},
		{"Build", &Build{Meta: meta, Text: "go"}, func() Value { return &Build{} }, func(v Value) Meta { return v.(*Build).Meta }},
		{"Changes", &Changes{Meta: meta, BaseRef: "origin/main", MergeBase: "abc1234", MergeBaseTime: at, Commits: []Commit{{SHA: "1", Time: at}}, MoreCommits: true, Files: []FileChange{{Path: "b.go", OldPath: "a.go", Added: 1, Removed: 2}, {Path: "x.png", Binary: true}}, MoreFiles: true, Added: 3, Removed: 4, Stories: []DocSummary{{ID: "0001-abc", Status: "deleted"}}, Plans: []DocSummary{{ID: "0002-def"}}}, func() Value { return &Changes{} }, func(v Value) Meta { return v.(*Changes).Meta }},
		{"Touches", &Touches{Meta: meta, Items: []Touch{{SessionID: "s", FirstTouch: at, LastTouch: at.Add(time.Hour), Files: []string{"a.go"}, LinesAdded: 3, LinesRemoved: 1}}}, func() Value { return &Touches{} }, func(v Value) Meta { return v.(*Touches).Meta }},
		{"Budget", &Budget{Meta: meta, Model: "claude-opus-5-5", ContextPct: 37, ContextSize: 1000000, ContextTokens: 370000, HasContext: true, ContextAt: at, ContextFrom: "transcript", FiveHour: &LimitWindow{UsedPct: 12, ResetsAt: at}, SevenDay: &LimitWindow{UsedPct: 40}, LimitsAt: at, SessionCostUSD: 164.03, HasSessionCost: true, SessionCostFrom: "usage", TodayCostUSD: 212.4, TodayTokens: 9, Unpriced: []string{"m"}}, func() Value { return &Budget{} }, func(v Value) Meta { return v.(*Budget).Meta }},
		{"Impact", &Impact{Meta: meta, Base: "origin/main", View: "session 398e2f1b", Note: "n", Status: "ready", Files: 3, MoreFiles: true, Items: []ImpactItem{{Kind: "function", Name: "runDir", Location: "a.go:1-9", Exported: true, Callers: []ImpactCaller{{Relation: "callers", Name: "pkg.Run", Location: "b.go:4"}}, InChanged: 1, More: 2}}, Contained: 1, Unindexed: []string{"README.md"}, Truncated: true}, func() Value { return &Impact{} }, func(v Value) Meta { return v.(*Impact).Meta }},
		{"Verify", &Verify{Meta: meta, Days: 7, Runs: []CheckRun{{Command: "go test ./...", Status: "failed", Cd: "mind-palace", ExitCode: 1, HasExitCode: true, At: at, SessionID: "s", Stale: true, StaleReason: "1 file edited since", EditsSince: 1, EditedSince: []string{"a.go"}}}}, func() Value { return &Verify{} }, func(v Value) Meta { return v.(*Verify).Meta }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.v.Info().State = Fresh
			if got := c.meta(c.v).State; got != Fresh {
				t.Fatalf("embedded State = %q, want %q", got, Fresh)
			}
			b, err := json.Marshal(c.v)
			if err != nil {
				t.Fatal(err)
			}
			back := c.zero()
			if err := json.Unmarshal(b, back); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(c.v, back) {
				t.Fatalf("round trip differs:\n got %#v\nwant %#v", back, c.v)
			}
		})
	}
}

func TestStateValues(t *testing.T) {
	if Fresh != "fresh" || Unavailable != "unavailable" || Disabled != "disabled" {
		t.Fatalf("states = %q %q %q", Fresh, Unavailable, Disabled)
	}
}

func TestFileRangesRemoved(t *testing.T) {
	f := FileRanges{RemovedLines: []string{"func (s *Store) Put(k string) {", "\treturn helper_2(x)", "// déjàPut", "naïve()"}}
	for name, want := range map[string]bool{
		"Put":      true,  // between ") " and "("
		"Store":    true,  // after "*"
		"helper_2": true,  // the underscore and digit are part of the word
		"helper":   false, // inside helper_2
		"Pu":       false,
		"utPut":    false,
		"return":   true,
		"naïve":    true,  // a word of non-ASCII letters
		"ïve":      false, // inside naïve
		"func":     true,  // at the start
		"{":        true,
		"":         false,
	} {
		if got := f.Removed(name); got != want {
			t.Errorf("Removed(%q) = %v, want %v", name, got, want)
		}
	}
	// "déjàPut": Put follows a letter, so it is not a word there; the
	// first line still has it.
	if (FileRanges{RemovedLines: []string{"// déjàPut"}}).Removed("Put") {
		t.Error("Put found inside déjàPut")
	}
	// Lines left out: a name not on the kept ones may be on them.
	if !(FileRanges{RemovedLines: []string{"x"}, RemovedCut: true}).Removed("Gone") {
		t.Error("a cut file did not keep an unknown name")
	}
	if (FileRanges{}).Removed("Gone") || (FileRanges{RemovedCut: true}).Removed("") {
		t.Error("no removed lines, or an empty name, reported removed")
	}
}
