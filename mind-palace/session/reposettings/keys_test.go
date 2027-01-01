package reposettings_test

import (
	"encoding/json"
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

func TestCheckRefuses(t *testing.T) {
	withValue := entries("**/secret")
	withValue.Value = json.RawMessage(`["**/secret"]`)
	withEntries := value(`true`)
	withEntries.Entries = entries("x").Entries
	fromMachine := entries("**/secret")
	fromMachine.Entries[0].From = "machine"
	listFromMachine := entries("**/secret")
	listFromMachine.From = "machine"

	for _, c := range []struct {
		name, key string
		setting   reposettings.Setting
	}{
		{"a key outside the list", "serverUrl", value(`"https://clued.example"`)},
		{"a text for a switch", "redactAtCapture", value(`"yes"`)},
		{"null for a switch", "peerGuard", value(`null`)},
		{"no value", "primeOnStart", value(``)},
		{"zero bytes", "codeSyncMaxFileBytes", value(`0`)},
		{"negative bytes", "codeSyncMaxFileBytes", value(`-1`)},
		{"a fraction of a byte", "codeSyncMaxFileBytes", value(`1.5`)},
		{"zero tokens", "memory.budgetTokens", value(`0`)},
		{"tokens as a text", "memory.budgetTokens", value(`"1500"`)},
		{"an empty template", "primeTemplate", value(`""`)},
		{"a template above the folder", "primeTemplate", value(`"../x"`)},
		{"a template with a slash", "primeTemplate", value(`"a/b"`)},
		{"a template with a backslash", "primeTemplate", value(`"a\\b"`)},
		{"two dots", "primeTemplate", value(`".."`)},
		{"a template of 65 characters", "primeTemplate", value(quoted(t, strings.Repeat("a", 65)))},
		{"one ticket project as a text", "ticketProjects", value(`"ACME"`)},
		{"no list of ticket projects", "ticketProjects", value(`null`)},
		{"a ticket project that is a number", "ticketProjects", value(`[1]`)},
		{"a ticket project that is null", "ticketProjects", value(`[null]`)},
		{"51 ticket projects", "ticketProjects", value(quoted(t, slices.Repeat([]string{"ACME"}, 51)))},
		{"a pattern that does not compile", "redactPatterns", entries("(")},
		{"21 patterns", "redactPatterns", entries(slices.Repeat([]string{"a"}, 21)...)},
		{"a pattern of 201 characters", "redactPatterns", entries(strings.Repeat("a", 201))},
		{"51 paths", "excludePaths", entries(slices.Repeat([]string{"**/x"}, 51)...)},
		{"51 globs of code sync", "codeSyncExclude", entries(slices.Repeat([]string{"**/x"}, 51)...)},
		{"a joined list without entries", "excludePaths", reposettings.Setting{}},
		{"a joined list with a value", "excludePaths", withValue},
		{"a switch with entries", "codeSync", withEntries},
		{"an entry from the machine", "excludePaths", fromMachine},
		{"a joined list from the machine", "excludePaths", listFromMachine},
		{"a value from the machine", "codeSync", reposettings.Setting{Value: json.RawMessage(`true`), From: "machine"}},
		{"a value from nowhere", "codeSync", reposettings.Setting{Value: json.RawMessage(`true`)}},
	} {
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
}

func TestCheckAccepts(t *testing.T) {
	good := map[string]reposettings.Setting{
		"redactAtCapture":      value(`false`),
		"redactPatterns":       entries(slices.Repeat([]string{strings.Repeat("é", 200)}, 20)...),
		"excludePaths":         entries(slices.Repeat([]string{"**/fixtures/customers/**"}, 50)...),
		"captureContent":       value(`true`),
		"captureLinks":         value(`false`),
		"codeSync":             value(`true`),
		"codeSyncMaxFileBytes": value(`2048`),
		"codeSyncExclude":      entries("**/*.pem"),
		"ticketProjects":       value(quoted(t, slices.Repeat([]string{"ACME"}, 50))),
		"primeOnStart":         value(`false`),
		"primeTemplate":        value(quoted(t, strings.Repeat("é", 64))),
		"peerGuard":            value(`true`),
		"memory.budgetTokens":  value(`1500`),
	}
	for _, key := range reposettings.Keys {
		setting, ok := good[key.Name]
		if !ok {
			t.Errorf("no good value for %q", key.Name)
			continue
		}
		for _, from := range []string{reposettings.FromProject, reposettings.FromWorkspace, reposettings.FromPolicy} {
			s := setting
			if key.Joined {
				s.Entries = slices.Clone(s.Entries)
				s.Entries[0].From = from
			} else {
				s.From = from
			}
			if err := reposettings.Check(key.Name, s); err != nil {
				t.Errorf("Check(%q) from %s: %v", key.Name, from, err)
			}
		}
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
		{"excludePaths", []string{"**/a", "**/b"}, reposettings.Setting{Entries: []reposettings.Entry{
			{Value: "**/a", From: reposettings.FromProject},
			{Value: "**/b", From: reposettings.FromProject},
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
		{"excludePaths", "**/a"},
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
