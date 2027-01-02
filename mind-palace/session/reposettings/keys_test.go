package reposettings_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
)

// value is a setting of one value that the project sets.
func value(jsonText string) reposettings.Setting {
	return reposettings.Setting{Value: json.RawMessage(jsonText), From: reposettings.FromProject}
}

// entries is a joined list whose entries the workspace sets.
func entries(values ...string) reposettings.Setting {
	var s reposettings.Setting
	for _, v := range values {
		s.Entries = append(s.Entries, reposettings.Entry{Value: v, From: reposettings.FromWorkspace})
	}
	return s
}

// quoted is the JSON of a text or a list.
func quoted(t *testing.T, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestKeysAreTheThirteenOfTheDesign(t *testing.T) {
	want := []reposettings.Key{
		{Name: "redactAtCapture", Looser: reposettings.LooserFalse, Env: "CLUED_REDACT_AT_CAPTURE"},
		{Name: "redactPatterns", Joined: true},
		{Name: "excludePaths", Joined: true},
		{Name: "captureContent", Looser: reposettings.LooserTrue, Env: "CLUED_CAPTURE_CONTENT"},
		{Name: "captureLinks", Looser: reposettings.LooserTrue, Env: "CLUED_CAPTURE_LINKS"},
		{Name: "codeSync", Looser: reposettings.LooserTrue, Env: "CLUED_CODE_SYNC"},
		{Name: "codeSyncMaxFileBytes", Looser: reposettings.LooserLarger, Env: "CLUED_CODE_SYNC_MAX_FILE_BYTES"},
		{Name: "codeSyncExclude", Joined: true},
		{Name: "ticketProjects", Env: "CLUED_TICKET_PROJECTS"},
		{Name: "primeOnStart", Env: "CLUED_PRIME_ON_START"},
		{Name: "primeTemplate", Env: "CLUED_PRIME_TEMPLATE"},
		{Name: "peerGuard", Env: "CLUED_PEER_GUARD"},
		{Name: "memory.budgetTokens", Env: "CLUED_MEMORY_BUDGET"},
	}
	if !reflect.DeepEqual(reposettings.Keys, want) {
		t.Fatalf("Keys = %+v\nwant %+v", reposettings.Keys, want)
	}
	for _, key := range want {
		if got, ok := reposettings.Lookup(key.Name); !ok || got != key {
			t.Errorf("Lookup(%q) = %+v, %v", key.Name, got, ok)
		}
	}
	if got, ok := reposettings.Lookup("serverUrl"); ok {
		t.Errorf("Lookup(serverUrl) = %+v, want none", got)
	}
}

// climbingPaths are excludePaths entries that name the folder above the
// repository once the matcher has trimmed them.
var climbingPaths = []string{".. /", "..\t/", "..\u00a0/", "./.. /", ".. /."}

// slashedGlobs are codeSyncExclude entries that keep a slash at their start,
// since the matcher takes off only one, and so match no file.
var slashedGlobs = []string{"//x", "//x/y", "///x"}

func TestCheckRefuses(t *testing.T) {
	withValue := entries("secret")
	withValue.Value = json.RawMessage(`["secret"]`)
	withEntries := value(`true`)
	withEntries.Entries = entries("x").Entries
	fromMachine := entries("secret")
	fromMachine.Entries[0].From = "machine"
	listFromMachine := entries("secret")
	listFromMachine.From = "machine"
	backslashes := entries(`fixtures\customers`)
	backslashes.Entries[0].From = reposettings.FromProject
	driveLetter := entries("C:/Users/u/shop/fixtures")
	driveLetter.Entries[0].From = reposettings.FromProject

	type refusal struct {
		name, key string
		setting   reposettings.Setting
	}
	cases := []refusal{
		{"a key outside the list", "serverUrl", value(`"https://clued.example"`)},
		{"a text for a switch", "redactAtCapture", value(`"yes"`)},
		{"null for a switch", "peerGuard", value(`null`)},
		{"no value", "primeOnStart", value(``)},
		{"zero bytes", "codeSyncMaxFileBytes", value(`0`)},
		{"negative bytes", "codeSyncMaxFileBytes", value(`-1`)},
		{"a fraction of a byte", "codeSyncMaxFileBytes", value(`1.5`)},
		{"a byte more than the largest cap", "codeSyncMaxFileBytes", value(`1073741825`)},
		{"zero tokens", "memory.budgetTokens", value(`0`)},
		{"a token more than the largest budget", "memory.budgetTokens", value(`1000001`)},
		{"tokens as a text", "memory.budgetTokens", value(`"1500"`)},
		{"an empty template", "primeTemplate", value(`""`)},
		{"a template above the folder", "primeTemplate", value(`"../x"`)},
		{"a template with a slash", "primeTemplate", value(`"a/b"`)},
		{"a template with a backslash", "primeTemplate", value(`"a\\b"`)},
		{"two dots", "primeTemplate", value(`".."`)},
		{"a template of 65 characters", "primeTemplate", value(quoted(t, strings.Repeat("a", 65)))},
		{"a template with a space", "primeTemplate", value(`"Team Report"`)},
		{"a template with a capital letter", "primeTemplate", value(`"Work"`)},
		{"a template with a dot", "primeTemplate", value(`"my.template"`)},
		{"a template that is not ASCII", "primeTemplate", value(`"é"`)},
		{"one ticket project as a text", "ticketProjects", value(`"ACME"`)},
		{"no list of ticket projects", "ticketProjects", value(`null`)},
		{"a ticket project that is a number", "ticketProjects", value(`[1]`)},
		{"a ticket project that is null", "ticketProjects", value(`[null]`)},
		{"51 ticket projects", "ticketProjects", value(quoted(t, slices.Repeat([]string{"ACME"}, 51)))},
		{"an empty ticket project", "ticketProjects", value(`[""]`)},
		{"a blank ticket project beside a good one", "ticketProjects", value(`["ACME"," \t"]`)},
		{"a ticket project of 65 characters", "ticketProjects", value(quoted(t, []string{strings.Repeat("é", 65)}))},
		{"a pattern that does not compile", "redactPatterns", entries("(")},
		{"21 patterns", "redactPatterns", entries(slices.Repeat([]string{"a"}, 21)...)},
		{"a pattern of 201 characters", "redactPatterns", entries(strings.Repeat("a", 201))},
		{"51 paths", "excludePaths", entries(slices.Repeat([]string{"fixtures/x"}, 51)...)},
		{"51 globs of code sync", "codeSyncExclude", entries(slices.Repeat([]string{"fixtures/x"}, 51)...)},
		{"a blank pattern", "redactPatterns", entries("  ")},
		{"a blank path", "excludePaths", entries("")},
		{"a blank glob of code sync", "codeSyncExclude", entries(" \t")},
		{"a path of 201 characters", "excludePaths", entries(strings.Repeat("a", 201))},
		{"a glob of code sync of 201 characters", "codeSyncExclude", entries(strings.Repeat("a", 201))},
		{"an absolute path of a workspace", "excludePaths", entries("/abs")},
		{"an absolute path after spaces", "excludePaths", entries("  /abs")},
		{"a path in the home folder of a workspace", "excludePaths", entries("~/x")},
		{"a path that climbs", "excludePaths", entries("a/../b")},
		{"a path that climbs with backslashes", "excludePaths", entries(`a\..\b`)},
		{"a path that climbs before a space", "excludePaths", entries("a/.. ")},
		{"two stars in a path of a workspace", "excludePaths", entries("**/x")},
		{"a path that is no glob", "excludePaths", entries("[")},
		{"a path that is half a glob", "excludePaths", entries("fixtures/x*[")},
		{"a glob of code sync that is no glob", "codeSyncExclude", entries("[")},
		{"two stars in a glob of code sync", "codeSyncExclude", entries("a/**/b")},
		{"a path with a backslash", "excludePaths", backslashes},
		{"a glob of code sync with a backslash", "codeSyncExclude", entries(`web\dist`)},
		{"a path with a drive letter", "excludePaths", driveLetter},
		{"a glob of code sync with a drive letter", "codeSyncExclude", entries("C:/Users/u/shop/fixtures")},
		{"a glob of code sync that is only a slash", "codeSyncExclude", entries("/")},
		{"a glob of code sync that is the top folder", "codeSyncExclude", entries(".")},
		{"a glob of code sync that is the top folder with a slash", "codeSyncExclude", entries("./")},
		{"a glob of code sync in the home folder", "codeSyncExclude", entries("~/shop/web")},
		{"a glob of code sync that climbs", "codeSyncExclude", entries("../x")},
		{"a joined list without entries", "excludePaths", reposettings.Setting{}},
		{"a joined list with a value", "excludePaths", withValue},
		{"a switch with entries", "codeSync", withEntries},
		{"an entry from the machine", "excludePaths", fromMachine},
		{"a joined list from the machine", "excludePaths", listFromMachine},
		{"a value from the machine", "codeSync", reposettings.Setting{Value: json.RawMessage(`true`), From: "machine"}},
		{"a value from nowhere", "codeSync", reposettings.Setting{Value: json.RawMessage(`true`)}},
	}
	for _, pattern := range []string{
		`a*`, `x?`, `|`, `\b`, `\B`, `^`, `$`, `\b\d*\b`, `\b[A-Z0-9]*\b`, `\b(?:foo)?\b`, `(a|b*)`, `a{0,3}`, `(?:)`,
	} {
		cases = append(cases, refusal{"the pattern " + pattern + ", which can match without a character", "redactPatterns", entries(pattern)})
	}
	for _, p := range climbingPaths {
		cases = append(cases, refusal{fmt.Sprintf("the path %q, which climbs once it is trimmed", p), "excludePaths", entries(p)})
	}
	for _, glob := range slashedGlobs {
		cases = append(cases, refusal{"the glob of code sync " + glob, "codeSyncExclude", entries(glob)})
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := reposettings.Check(c.key, c.setting)
			if err == nil {
				t.Fatalf("Check(%q, %+v) = nil", c.key, c.setting)
			}
			if !strings.Contains(err.Error(), c.key) {
				t.Errorf("error %q does not name %q", err, c.key)
			}
		})
	}
	// Where it is not obvious what to write instead, the error says it.
	for _, c := range []struct{ key, entry, says string }{
		{"redactPatterns", "a*", "can match without taking a character"},
		{"redactPatterns", "a*", "+ in place of *"},
		{"excludePaths", "a/**", "covers everything below it"},
		{"codeSyncExclude", "a/**", "covers everything below it"},
		{"excludePaths", `a\b`, "with a slash"},
		{"excludePaths", `a\`, "with a slash"},
		{"codeSyncExclude", `a\b`, "with a slash"},
		{"excludePaths", "C:/x", "relative to the repository's top folder"},
		// Said at once: with slashes it would still be no path of the repository.
		{"excludePaths", `C:\x`, "relative to the repository's top folder"},
		{"codeSyncExclude", "/c:/x", "relative to the repository's top folder"},
	} {
		err := reposettings.Check(c.key, entries(c.entry))
		if err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("Check(%q) of %s = %v, want it to say %q", c.key, c.entry, err, c.says)
		}
	}
}

// accepted is by key what Check passes.
func accepted(t *testing.T) map[string][]reposettings.Setting {
	t.Helper()
	// 50 paths: a folder of the repository from the project and, last, two
	// absolute paths of a policy, one as Windows writes it.
	excluded := entries(slices.Repeat([]string{"fixtures/customers"}, 50)...)
	excluded.Entries[0].From = reposettings.FromProject
	excluded.Entries[48] = reposettings.Entry{Value: `C:\Users\u\secret`, From: reposettings.FromPolicy}
	excluded.Entries[49] = reposettings.Entry{Value: "/home/u/secret", From: reposettings.FromPolicy}
	return map[string][]reposettings.Setting{
		"redactAtCapture": {value(`false`)},
		"redactPatterns": {
			entries(slices.Repeat([]string{strings.Repeat("é", 200)}, 20)...),
			entries(`a+`, `\bfoo\b`, `token=.*`, `\d{1,3}`, `(?i)secret`, `^key$`, `(a|b)+`),
		},
		"excludePaths":         {excluded, entries("docs", "fixtures/*", " ./web/dist/ ", "a /b", "..a/b..", ".")},
		"captureContent":       {value(`true`)},
		"captureLinks":         {value(`false`)},
		"codeSync":             {value(`true`)},
		"codeSyncMaxFileBytes": {value(`2048`), value(`1`), value(`1073741824`)},
		"codeSyncExclude":      {entries("*.gen.go", "web/dist", "/build/*.js", " /web/dist/ ", "x//", strings.Repeat("é", 200))},
		"ticketProjects": {
			value(quoted(t, slices.Repeat([]string{"ACME"}, 50))),
			value(quoted(t, []string{strings.Repeat("é", 64)})),
			value(`[]`),
		},
		"primeOnStart":        {value(`false`)},
		"primeTemplate":       {value(quoted(t, strings.Repeat("a", 64))), value(`"work"`), value(`"2-my_report"`)},
		"peerGuard":           {value(`true`)},
		"memory.budgetTokens": {value(`1500`), value(`1`), value(`1000000`)},
	}
}

func TestCheckAccepts(t *testing.T) {
	good := accepted(t)
	for _, key := range reposettings.Keys {
		if len(good[key.Name]) == 0 {
			t.Errorf("no good value for %q", key.Name)
		}
		for _, setting := range good[key.Name] {
			for _, from := range []string{reposettings.FromProject, reposettings.FromWorkspace, reposettings.FromPolicy} {
				s := setting
				if key.Joined {
					s.Entries = slices.Clone(s.Entries)
					s.Entries[0].From = from
				} else {
					s.From = from
				}
				if err := reposettings.Check(key.Name, s); err != nil {
					t.Errorf("Check(%q) of %+v from %s: %v", key.Name, s, from, err)
				}
			}
		}
	}
}

func TestAcceptKeepsWhatIsValidAlone(t *testing.T) {
	// listed is a joined list of entries, each "source value".
	listed := func(entriesOf ...string) reposettings.Setting {
		var s reposettings.Setting
		for _, e := range entriesOf {
			from, v, _ := strings.Cut(e, " ")
			s.Entries = append(s.Entries, reposettings.Entry{Value: v, From: from})
		}
		return s
	}
	// An answer joins the scopes, so the limits of one scope do not count.
	var joined []string
	for i := range 25 {
		from := []string{reposettings.FromProject, reposettings.FromWorkspace, reposettings.FromPolicy}[i%3]
		joined = append(joined, fmt.Sprintf("%s token-%d", from, i))
	}
	joined = append(joined, "policy "+strings.Repeat("a", 201))

	// A value beside the entries costs none of them.
	withNull := listed("project docs", "workspace fixtures")
	withNull.Value = json.RawMessage(`null`)
	withList := listed("project docs")
	withList.Value = json.RawMessage(`["other"]`)
	// Nor does a source beside them, known or not.
	withFrom := listed("project docs")
	withFrom.From = reposettings.FromWorkspace
	withOddFrom := listed("project docs")
	withOddFrom.From = "machine"

	climbing := listed("project docs")
	for _, p := range climbingPaths {
		climbing.Entries = append(climbing.Entries, reposettings.Entry{Value: p, From: reposettings.FromWorkspace})
	}

	// The longest path, in bytes, and one that is a byte longer.
	long := strings.Repeat("é/", reposettings.MaxPathBytes/3) + "x"
	longer := long + "x"

	for _, c := range []struct {
		name, key string
		setting   reposettings.Setting
		want      reposettings.Setting
		ok        bool
	}{
		{"26 patterns of three sources", "redactPatterns", listed(joined...), listed(joined...), true},
		{"bad and blank patterns", "redactPatterns", listed("project a+", "project (", "workspace   "), listed("project a+"), true},
		// Check refuses them, but a client drops no pattern that protects.
		{"patterns that match empty text", "redactPatterns", listed("project a*", `workspace \b\d*\b`), listed("project a*", `workspace \b\d*\b`), true},
		{"backslashes, which only Check refuses", "excludePaths", listed(`project fixtures\customers`), listed(`project fixtures\customers`), true},
		{"nothing valid", "redactPatterns", listed("project (", "workspace ", "machine a+"), reposettings.Setting{}, false},
		{"no entries", "excludePaths", reposettings.Setting{}, reposettings.Setting{}, false},
		{"a joined list with null as its value", "excludePaths", withNull, listed("project docs", "workspace fixtures"), true},
		{"a joined list with a value", "excludePaths", withList, listed("project docs"), true},
		{"a joined list with a source", "excludePaths", withFrom, listed("project docs"), true},
		{"a joined list with an unknown source", "excludePaths", withOddFrom, listed("project docs"), true},
		{"paths that climb once they are trimmed", "excludePaths", climbing, listed("project docs"), true},
		{
			"paths outside the repository", "excludePaths",
			listed("workspace a/../b", "workspace /abs", "project ~/x", "workspace   /abs", "project a/.. ", `workspace a\..\b`,
				"project [", "workspace x*[", "policy /home/u/secret", "project fixtures/customers"),
			listed("policy /home/u/secret", "project fixtures/customers"), true,
		},
		{"bad globs of code sync", "codeSyncExclude", listed("workspace [", "project *.gen.go", "project x*["), listed("project *.gen.go"), true},
		{"a folder that is too long", "excludePaths", listed("project "+longer, "project "+long, "policy /"+long, "workspace docs"), listed("project "+long, "workspace docs"), true},
		{"a path of code sync that is too long", "codeSyncExclude", listed("project "+longer, "workspace "+long), listed("workspace " + long), true},
		{"a pattern has no such limit", "redactPatterns", listed("project " + longer), listed("project " + longer), true},
		{"a switch with a text", "codeSync", value(`"yes"`), reposettings.Setting{}, false},
		{"a switch", "peerGuard", value(`true`), value(`true`), true},
		{"a key outside the list", "serverUrl", value(`"https://clued.example"`), reposettings.Setting{}, false},
		{"a list under a key outside the list", "serverUrls", listed("project a"), reposettings.Setting{}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			before := slices.Clone(c.setting.Entries)
			got, ok := reposettings.Accept(c.key, c.setting)
			if ok != c.ok || !reflect.DeepEqual(got, c.want) {
				t.Errorf("Accept(%q) = %+v, %v; want %+v, %v", c.key, got, ok, c.want, c.ok)
			}
			if !slices.Equal(c.setting.Entries, before) {
				t.Errorf("Accept changed the setting it was given: %+v", c.setting.Entries)
			}
		})
	}
}

func TestPlain(t *testing.T) {
	for _, c := range []struct {
		key  string
		v    any
		want reposettings.Setting
	}{
		{"peerGuard", false, value(`false`)},
		{"memory.budgetTokens", 1500, value(`1500`)},
		{"codeSyncMaxFileBytes", int64(2048), value(`2048`)},
		{"primeTemplate", "work", value(`"work"`)},
		{"ticketProjects", []string{"ACME", "OPS"}, value(`["ACME","OPS"]`)},
		{"excludePaths", []string{"docs/a", "docs/b"}, reposettings.Setting{Entries: []reposettings.Entry{
			{Value: "docs/a", From: reposettings.FromProject},
			{Value: "docs/b", From: reposettings.FromProject},
		}}},
	} {
		got, err := reposettings.Plain(c.key, reposettings.FromProject, c.v)
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("Plain(%q, %v) = %+v, %v; want %+v", c.key, c.v, got, err, c.want)
			continue
		}
		if err := reposettings.Check(c.key, got); err != nil {
			t.Errorf("Check(Plain(%q, %v)): %v", c.key, c.v, err)
		}
	}
	for _, c := range []struct {
		key string
		v   any
	}{
		{"serverUrl", "https://clued.example"},
		{"excludePaths", "docs/a"},
		{"peerGuard", make(chan int)},
	} {
		if got, err := reposettings.Plain(c.key, reposettings.FromProject, c.v); err == nil || !strings.Contains(err.Error(), c.key) {
			t.Errorf("Plain(%q, %T) = %+v, %v; want an error that names the key", c.key, c.v, got, err)
		}
	}
}

func TestCheckTextCountsCharacters(t *testing.T) {
	for _, c := range []struct {
		field  string
		length int
		ok     bool
	}{
		{"notes", 2000, true},
		{"notes", 2001, false},
		{"guidance", 1500, true},
		{"guidance", 1501, false},
		{"readme", 1, false},
	} {
		err := reposettings.CheckText(c.field, strings.Repeat("é", c.length))
		if (err == nil) != c.ok {
			t.Errorf("CheckText(%q) of %d characters = %v", c.field, c.length, err)
		}
		if err != nil && !strings.Contains(err.Error(), c.field) {
			t.Errorf("error %q does not name %q", err, c.field)
		}
	}
}
