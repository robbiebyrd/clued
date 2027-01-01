package reposettings_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
)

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
			"excludePaths": {"entries": [{"value": "**/fixtures/customers/**", "from": "workspace"}]}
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
	const empty = `{"project":"p","revision":"","settings":null,"notes":null,"guidance":null}`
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
