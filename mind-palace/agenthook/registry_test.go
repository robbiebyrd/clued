package agenthook

import (
	"context"
	"testing"
	"time"
)

func sync_(name string) Listener {
	return Listener{Name: name, Timeout: time.Second,
		Handle: func(context.Context, *Event) (Response, error) { return Response{}, nil }}
}

func names(ls []Listener) []string {
	var o []string
	for _, l := range ls {
		o = append(o, l.Name)
	}
	return o
}

func TestAddRejects(t *testing.T) {
	var r Registry
	if err := r.Add(sync_("a")); err != nil {
		t.Fatal(err)
	}
	if r.Add(sync_("a")) == nil {
		t.Error("duplicate accepted")
	}
	if r.Add(Listener{Name: "b", Timeout: time.Second}) == nil {
		t.Error("sync without Handle accepted")
	}
	if r.Add(Listener{Name: "c", Mode: Background, Timeout: time.Second}) == nil {
		t.Error("background without Observe accepted")
	}
	l := sync_("d")
	l.Timeout = 0
	if r.Add(l) == nil {
		t.Error("zero timeout accepted")
	}
	if len(r.All()) != 1 {
		t.Errorf("All = %d", len(r.All()))
	}
}

func TestSelect(t *testing.T) {
	var r Registry
	add := func(l Listener) {
		t.Helper()
		if err := r.Add(l); err != nil {
			t.Fatal(err)
		}
	}
	l := sync_("late")
	l.Priority = 5
	add(l)
	l = sync_("first")
	add(l)
	l = sync_("second")
	add(l)
	l = sync_("prompt-only")
	l.Kinds = []Kind{KindPromptSubmitted}
	add(l)
	l = sync_("shell")
	l.ToolKinds = []ToolKind{ToolShell}
	add(l)
	l = sync_("codex-patch")
	l.NativeTools = map[string][]string{"codex": {"apply_patch"}}
	add(l)
	l = sync_("claude-only")
	l.Agents = []string{"claude"}
	add(l)
	l = sync_("nocap")
	l.SkipNoCapture = true
	add(l)
	bg := Listener{Name: "bg", Mode: Background, Timeout: time.Second,
		Observe: func(context.Context, *Event) error { return nil }}
	add(bg)

	ev := &Event{Agent: "codex", Kind: KindToolPre, Tool: &Tool{Name: "apply_patch", Kind: ToolFileEdit}}
	got := names(r.Select(ev, Sync, false))
	want := []string{"first", "second", "codex-patch", "nocap", "late"}
	if !equal(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
	if got := names(r.Select(ev, Sync, true)); !equal(got, []string{"first", "second", "codex-patch", "late"}) {
		t.Fatalf("noCapture: %v", got)
	}
	ev2 := &Event{Agent: "claude", Kind: KindPromptSubmitted}
	if got := names(r.Select(ev2, Sync, false)); !equal(got, []string{"first", "second", "prompt-only", "claude-only", "nocap", "late"}) {
		t.Fatalf("prompt: %v", got)
	}
	ev3 := &Event{Agent: "claude", Kind: KindToolPre, Tool: &Tool{Name: "Bash", Kind: ToolShell}}
	if got := names(r.Select(ev3, Sync, false)); !equal(got, []string{"first", "second", "shell", "claude-only", "nocap", "late"}) {
		t.Fatalf("shell: %v", got)
	}
	if got := names(r.Select(ev, Background, false)); !equal(got, []string{"bg"}) {
		t.Fatalf("bg: %v", got)
	}
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
