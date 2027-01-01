package reposettings_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
)

// nothing is how an answer that holds nothing is read back.
var nothing = reposettings.Answer{
	Settings: map[string]reposettings.Setting{}, Notes: []reposettings.Text{}, Guidance: []reposettings.Text{},
}

// full is an answer with something in every field but Revision.
func full() reposettings.Answer {
	when := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	return reposettings.Answer{
		Project:     "github.com__acme__shop",
		Workspace:   "Acme",
		WorkspaceID: "w1a2b3",
		Settings: map[string]reposettings.Setting{
			"codeSync": {Value: json.RawMessage(`true`), From: reposettings.FromProject},
		},
		Notes: []reposettings.Text{
			{From: reposettings.FromWorkspace, Name: "Acme", Text: "Run the tests.", UpdatedAt: when},
		},
		Guidance: []reposettings.Text{
			{From: reposettings.FromWorkspace, Name: "Acme", Text: "Be brief.", UpdatedAt: when, UpdatedBy: "Dana"},
		},
	}
}

func TestAnswerHasTheNamesOfTheRoute(t *testing.T) {
	const route = `{
		"project": "github.com__acme__shop",
		"workspace": "Acme",
		"workspace_id": "w1a2b3",
		"revision": "9f2c",
		"settings": {
			"redactAtCapture": {"value": true, "from": "policy"},
			"excludePaths": {"entries": [{"value": "fixtures/customers", "from": "workspace"}]}
		},
		"notes": [{"from": "project", "name": "github.com/acme/shop", "text": "n", "updated_at": "2027-01-01T12:00:00Z"}],
		"guidance": [{"from": "workspace", "name": "Acme", "text": "g", "updated_at": "2027-01-01T12:00:00Z", "updated_by": "Dana"}]
	}`
	var answer reposettings.Answer
	if err := json.Unmarshal([]byte(route), &answer); err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(answer)
	if err != nil {
		t.Fatal(err)
	}
	var want, got any
	if err := json.Unmarshal([]byte(route), &want); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(encoded, &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("encoded again: %s", encoded)
	}

	personal, err := json.Marshal(reposettings.Answer{Project: "p"})
	if err != nil {
		t.Fatal(err)
	}
	const empty = `{"project":"p","revision":"","settings":{},"notes":[],"guidance":[]}`
	if string(personal) != empty {
		t.Errorf("a personal project with nothing set: %s, want %s", personal, empty)
	}
}

func TestAnAnswerDecodesPastAMalformedSetting(t *testing.T) {
	// What a newer Clued Cloud might send under keys that this client knows or not.
	const newer = `{"project":"p","settings":{
		"newKey":{"entries":[{"value":5,"from":"workspace"}]},
		"other":"text",
		"aList":[1],
		"nothing":null,
		"oddFrom":{"value":true,"from":5},
		"codeSyncExclude":{"entries":"all"},
		"redactPatterns":{"entries":[{"value":"a+","from":"workspace"},{"value":7,"from":"project"},"x"]},
		"excludePaths":{"entries":[null,{"value":"a"},{"from":"project"},{"value":"docs","from":"project","note":"new"}]},
		"peerGuard":{"value":true,"from":"workspace"}
	},"revision":"9f2c"}`
	var answer reposettings.Answer
	if err := json.Unmarshal([]byte(newer), &answer); err != nil {
		t.Fatal(err)
	}
	want := map[string]reposettings.Setting{
		"newKey":          {},
		"other":           {},
		"aList":           {},
		"nothing":         {},
		"oddFrom":         {},
		"codeSyncExclude": {},
		"redactPatterns":  {Entries: []reposettings.Entry{{Value: "a+", From: reposettings.FromWorkspace}}},
		"excludePaths":    {Entries: []reposettings.Entry{{Value: "docs", From: reposettings.FromProject}}},
		"peerGuard":       {Value: json.RawMessage(`true`), From: reposettings.FromWorkspace},
	}
	if !reflect.DeepEqual(answer.Settings, want) {
		t.Errorf("settings = %+v\nwant %+v", answer.Settings, want)
	}
	if answer.Project != "p" || answer.Revision != "9f2c" {
		t.Errorf("around the settings: %+v", answer)
	}
	for _, key := range []string{"newKey", "other"} {
		if got, ok := reposettings.Accept(key, answer.Settings[key]); ok {
			t.Errorf("Accept(%q) = %+v, true", key, got)
		}
	}

	for _, broken := range []string{`{"settings":"x"}`, `{"settings":[]}`} {
		if err := json.Unmarshal([]byte(broken), &answer); err == nil {
			t.Errorf("%s decoded", broken)
		}
	}
}

func TestAnAnswerDecodesPastAMalformedText(t *testing.T) {
	const notes = `[
		{"from":"workspace","name":"Acme","text":"a","updated_at":""},
		{"from":"project","name":"shop","text":5,"updated_at":"2027-01-01T12:00:00Z"},
		{"from":"project","name":"shop","text":"c","updated_at":"2027-01-01T12:00:00Z"}
	]`
	third := reposettings.Text{
		From: reposettings.FromProject, Name: "shop", Text: "c", UpdatedAt: time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC),
	}
	settings := map[string]reposettings.Setting{
		"redactPatterns": {Entries: []reposettings.Entry{{Value: "a+", From: reposettings.FromWorkspace}}},
		"peerGuard":      {Value: json.RawMessage(`true`), From: reposettings.FromWorkspace},
	}
	for _, c := range []struct {
		name, notes, guidance string
		wantNotes             []reposettings.Text
		wantGuidance          []reposettings.Text
	}{
		{"two of three notes", notes, `[]`, []reposettings.Text{third}, nil},
		{"two of three guidance texts", `[]`, notes, nil, []reposettings.Text{third}},
		{"items that are no objects", `[null,"x",[1]]`, `[7]`, nil, nil},
		{"no lists", `"x"`, `{"text":"g"}`, nil, nil},
		{"null", `null`, `null`, nil, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			body := `{"project":"p","revision":"9f2c","settings":{
				"redactPatterns":{"entries":[{"value":"a+","from":"workspace"}]},
				"peerGuard":{"value":true,"from":"workspace"}
			},"notes":` + c.notes + `,"guidance":` + c.guidance + `}`
			var answer reposettings.Answer
			if err := json.Unmarshal([]byte(body), &answer); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(answer.Notes, c.wantNotes) || !slices.Equal(answer.Guidance, c.wantGuidance) {
				t.Errorf("notes = %+v, guidance = %+v; want %+v and %+v", answer.Notes, answer.Guidance, c.wantNotes, c.wantGuidance)
			}
			if !reflect.DeepEqual(answer.Settings, settings) {
				t.Errorf("settings = %+v\nwant %+v", answer.Settings, settings)
			}
			if answer.Project != "p" || answer.Revision != "9f2c" {
				t.Errorf("around the texts: %+v", answer)
			}
		})
	}

	for _, broken := range []string{`null`, `[]`, `"x"`, `5`, `{"settings":5,"notes":[]}`} {
		var answer reposettings.Answer
		if err := json.Unmarshal([]byte(broken), &answer); err == nil {
			t.Errorf("%s decoded", broken)
		}
	}
}

// An answer replaces a client's copy, so a broken body must not read as one that
// sets nothing.
func TestAnAnswerNeedsItsSettings(t *testing.T) {
	for _, broken := range []string{
		`{"project":"p","revision":"r","settings":null,"notes":[],"guidance":[]}`,
		`{"project":"p","revision":"r","notes":[],"guidance":[]}`,
		`{"project":"p","revision":"r","settings":[],"notes":[],"guidance":[]}`,
		`{"project":"p","revision":"r","settings":"x","notes":[],"guidance":[]}`,
		`{"project":"p","revision":"r","settings":5,"notes":[],"guidance":[]}`,
		`{}`, `null`, " null \n", "\r\n\tnull", ` [] `, ` "x" `, ` 5 `, ``,
	} {
		copied := full()
		if err := json.Unmarshal([]byte(broken), &copied); err == nil {
			t.Errorf("json.Unmarshal of %q = nil", broken)
		}
		if err := copied.UnmarshalJSON([]byte(broken)); err == nil {
			t.Errorf("UnmarshalJSON of %q = nil", broken)
		}
		if !reflect.DeepEqual(copied, full()) {
			t.Errorf("%q changed the answer it was read into: %+v", broken, copied)
		}
	}

	var empty reposettings.Answer
	if err := json.Unmarshal([]byte(" {\"project\":\"p\",\"settings\":{}}\n"), &empty); err != nil {
		t.Errorf("an answer that sets nothing: %v", err)
	}
	if empty.Project != "p" || len(empty.Settings) != 0 {
		t.Errorf("an answer that sets nothing = %+v", empty)
	}

	for _, sent := range []reposettings.Answer{reposettings.Answer{Project: "p"}.WithRevision(), full().WithRevision()} {
		encoded, err := json.Marshal(sent)
		if err != nil {
			t.Fatal(err)
		}
		var got reposettings.Answer
		if err := json.Unmarshal(encoded, &got); err != nil {
			t.Errorf("%s does not decode again: %v", encoded, err)
		}
		if !reflect.DeepEqual(got, sent) {
			t.Errorf("decoded again = %+v\nwant %+v", got, sent)
		}
	}
}

// A client's copy holds an answer also when it was cleared, and has to read it again.
func TestEveryAnswerEncodesToWhatDecodes(t *testing.T) {
	bare := full()
	bare.Notes, bare.Guidance = nil, nil
	for name, tc := range map[string]struct{ answer, want reposettings.Answer }{
		"the zero Answer": {reposettings.Answer{}, nothing},
		"without texts": {bare, reposettings.Answer{
			Project: bare.Project, Workspace: bare.Workspace, WorkspaceID: bare.WorkspaceID,
			Settings: bare.Settings, Notes: []reposettings.Text{}, Guidance: []reposettings.Text{},
		}},
		"with a revision": {full().WithRevision(), full().WithRevision()},
	} {
		// Encoded by itself, through a pointer and as the field of a struct.
		for _, v := range []any{tc.answer, &tc.answer, struct{ A reposettings.Answer }{tc.answer}} {
			encoded, err := json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			var got reposettings.Answer
			var into any = &got
			if _, field := v.(struct{ A reposettings.Answer }); field {
				into = &struct{ A *reposettings.Answer }{&got}
			}
			if err := json.Unmarshal(encoded, into); err != nil {
				t.Errorf("%s: %s does not decode: %v", name, encoded, err)
			} else if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("%s: decoded %+v\nwant %+v", name, got, tc.want)
			}
		}
	}
}

func TestOneAnswerHasOneRevision(t *testing.T) {
	none := reposettings.Answer{Project: "p"}.WithRevision()
	empty := reposettings.Answer{
		Project: "p", Settings: map[string]reposettings.Setting{}, Notes: []reposettings.Text{}, Guidance: []reposettings.Text{},
	}.WithRevision()
	if none.Revision == "" || none.Revision != empty.Revision {
		t.Errorf("revision of nil %q, of empty %q; want one", none.Revision, empty.Revision)
	}
	encoded, err := json.Marshal(none)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"settings":{}`, `"notes":[]`, `"guidance":[]`} {
		if !strings.Contains(string(encoded), want) {
			t.Errorf("%s does not hold %s", encoded, want)
		}
	}

	want := full().WithRevision()
	moved := full()
	when := moved.Notes[0].UpdatedAt.Add(999 * time.Nanosecond).In(time.FixedZone("east", 2*60*60))
	moved.Notes[0].UpdatedAt, moved.Guidance[0].UpdatedAt = when, when
	got := moved.WithRevision()
	if got.Revision != want.Revision {
		t.Errorf("revision of the same instant in another zone with more digits = %q, want %q", got.Revision, want.Revision)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("normal form = %+v\nwant %+v", got, want)
	}
	if moved.Notes[0].UpdatedAt != when || moved.Guidance[0].UpdatedAt != when {
		t.Errorf("WithRevision changed the answer it was given: %+v", moved)
	}
}

func TestRevisionFollowsEveryFieldButItself(t *testing.T) {
	revision := full().WithRevision().Revision
	data, err := json.Marshal(full())
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	if want := hex.EncodeToString(sum[:])[:16]; revision != want {
		t.Fatalf("revision = %q, want %q", revision, want)
	}

	stale := full()
	stale.Revision = "0000000000000000"
	if got := stale.WithRevision().Revision; got != revision {
		t.Errorf("a revision set beforehand changed it: %q, want %q", got, revision)
	}

	for name, change := range map[string]func(*reposettings.Answer){
		"project":      func(a *reposettings.Answer) { a.Project = "other" },
		"workspace":    func(a *reposettings.Answer) { a.Workspace = "Other" },
		"workspace id": func(a *reposettings.Answer) { a.WorkspaceID = "w9" },
		"setting": func(a *reposettings.Answer) {
			a.Settings["codeSync"] = reposettings.Setting{Value: json.RawMessage(`false`), From: reposettings.FromProject}
		},
		"note text":  func(a *reposettings.Answer) { a.Notes[0].Text = "Run the linter." },
		"updated_by": func(a *reposettings.Answer) { a.Guidance[0].UpdatedBy = "Sam" },
		"updated_at": func(a *reposettings.Answer) { a.Guidance[0].UpdatedAt = a.Guidance[0].UpdatedAt.Add(time.Second) },
	} {
		changed := full()
		change(&changed)
		if got := changed.WithRevision().Revision; got == revision || len(got) != 16 {
			t.Errorf("another %s: revision %q", name, got)
		}
	}
}

func TestRevisionOfAnAnswerThatCannotBeEncodedIsEmpty(t *testing.T) {
	broken := full()
	broken.Revision = "0000000000000000"
	broken.Settings["codeSync"] = reposettings.Setting{Value: json.RawMessage(`tru`), From: reposettings.FromProject}
	if got := broken.WithRevision().Revision; got != "" {
		t.Errorf("revision = %q, want none, so that a client asks again", got)
	}
}

func TestPath(t *testing.T) {
	for project, want := range map[string]string{
		"github.com__acme__shop": "/api/v1/projects/github.com__acme__shop/client-settings",
		"acme/shop":              "/api/v1/projects/acme%2Fshop/client-settings",
	} {
		if got := reposettings.Path(project); got != want {
			t.Errorf("Path(%q) = %q, want %q", project, got, want)
		}
	}
}

func TestAuthority(t *testing.T) {
	if got := (reposettings.Answer{Workspace: "Acme", WorkspaceID: "w1a2b3"}).Authority(); got != "workspace:w1a2b3" {
		t.Errorf("of a workspace: %q", got)
	}
	if got := (reposettings.Answer{Project: "p"}).Authority(); got != "personal" {
		t.Errorf("of a personal project: %q", got)
	}
}
