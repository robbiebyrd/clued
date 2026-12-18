package events

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func buildMap(t *testing.T, s Spec) map[string]any {
	t.Helper()
	ev, err := Build(s)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	raw, err := json.Marshal(ev)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	return m
}

func TestBuildFullEvent(t *testing.T) {
	m := buildMap(t, Spec{
		Type:    "cloud.clued.session.state_changed",
		Route:   Route{Account: "a", Project: "github.com__o__r", Session: "s1"},
		Subject: "s1",
		At:      time.Date(2026, 12, 17, 15, 43, 4, 120400000, time.UTC),
		Data:    map[string]any{"from": "working", "to": "waiting"},
	})
	want := map[string]any{
		"specversion":     "1.0",
		"type":            "cloud.clued.session.state_changed",
		"cluedtopic":      "session",
		"dataschema":      "https://clued.cloud/schemas/events/v1/session.state_changed.json",
		"datacontenttype": "application/json",
		"source":          "/projects/github.com__o__r",
		"subject":         "s1",
		"cluedproject":    "github.com__o__r",
		"cluedsession":    "s1",
		"cluedpayload":    "full",
		"time":            "2026-12-17T15:43:04.120Z",
	}
	for k, v := range want {
		if m[k] != v {
			t.Errorf("%s = %v, want %v", k, m[k], v)
		}
	}
	for _, k := range []string{"Account", "Route", "account", "route"} {
		if _, ok := m[k]; ok {
			t.Errorf("unexpected key %q", k)
		}
	}
	data := m["data"].(map[string]any)
	if data["to"] != "waiting" {
		t.Errorf("data = %v", data)
	}
}

func TestBuildAccountSource(t *testing.T) {
	m := buildMap(t, Spec{
		Type:  "cloud.clued.session.started",
		Route: Route{Account: "a"},
		At:    time.Now(),
		Data:  map[string]any{},
	})
	if m["source"] != "/accounts/self" {
		t.Errorf("source = %v", m["source"])
	}
	if _, ok := m["cluedproject"]; ok {
		t.Error("cluedproject must be absent")
	}
}

func TestBuildDowngradesOversizeToPreview(t *testing.T) {
	big := map[string]any{"body": strings.Repeat("x", 17<<10)}
	m := buildMap(t, Spec{
		Type:    "cloud.clued.plan.updated",
		Route:   Route{Namespace: "n", Project: "p"},
		Subject: "0001",
		At:      time.Now(),
		Data:    big,
		Preview: map[string]any{"excerpt": "x"},
		Fetch:   &Fetch{REST: "/api/v1/projects/p/store/0001"},
	})
	if m["cluedpayload"] != "preview" {
		t.Fatalf("cluedpayload = %v", m["cluedpayload"])
	}
	data := m["data"].(map[string]any)
	if data["excerpt"] != "x" {
		t.Errorf("data = %v", data)
	}
	fetch, ok := data["fetch"].(map[string]any)
	if !ok || fetch["rest"] != "/api/v1/projects/p/store/0001" {
		t.Errorf("fetch = %v", data["fetch"])
	}
}

func TestBuildNoticeWithoutPreview(t *testing.T) {
	m := buildMap(t, Spec{
		Type:    "cloud.clued.plan.updated",
		Route:   Route{Namespace: "n", Project: "p"},
		Subject: "0001",
		At:      time.Now(),
		Data:    map[string]any{"body": strings.Repeat("x", 17<<10)},
		Fetch:   &Fetch{MCP: &FetchMCP{Tool: "plan_get", Args: map[string]any{"id": "0001"}}},
	})
	if m["cluedpayload"] != "notice" {
		t.Fatalf("cluedpayload = %v", m["cluedpayload"])
	}
	data := m["data"].(map[string]any)
	if len(data) != 2 || data["subject"] != "0001" || data["fetch"] == nil {
		t.Errorf("data = %v", data)
	}
}

func TestBuildPreviewMustBeObject(t *testing.T) {
	_, err := Build(Spec{
		Type:    "cloud.clued.plan.updated",
		At:      time.Now(),
		Data:    map[string]any{"body": strings.Repeat("x", 17<<10)},
		Preview: []string{"a"},
	})
	if err == nil {
		t.Fatal("want an error for a non-object preview")
	}
}

func TestBuildUnknownType(t *testing.T) {
	_, err := Build(Spec{Type: "cloud.clued.nope.nothing", At: time.Now()})
	if !errors.Is(err, ErrUnknownType) {
		t.Fatalf("err = %v", err)
	}
}

func TestOversizePreviewBecomesNotice(t *testing.T) {
	huge := strings.Repeat("x", MaxFullBytes+10)
	ev, err := Build(Spec{
		Type: "cloud.clued.hook.pre_tool_use", Subject: "s1", At: time.Now(),
		Data: map[string]any{"a": huge}, Preview: map[string]any{"tool_name": huge},
		Fetch: &Fetch{REST: "/x"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if ev.Payload != TierNotice || len(ev.Data) > MaxFullBytes {
		t.Fatalf("tier %s, %d bytes", ev.Payload, len(ev.Data))
	}
	var m map[string]any
	_ = json.Unmarshal(ev.Data, &m)
	if m["subject"] != "s1" || m["fetch"] == nil {
		t.Errorf("notice %v", m)
	}
}
