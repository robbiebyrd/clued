package render_test

import (
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/render"
)

var update = flag.Bool("update", false, "rewrite the golden files")

func line(seq int, l map[string]any) session.Doc { return session.Doc{"seq": seq, "line": l} }

func fixture() render.Input {
	cost := 0.0123
	return render.Input{
		Session: session.Doc{
			"session_id": "11111111-2222-3333-4444-555555555555", "project_path": "/home/me/shop",
			"git_origin": "git@github.com:me/shop.git", "git_branch": "fix/checkout",
			"started_at": time.Date(2026, 10, 14, 9, 0, 0, 0, time.UTC), "last_seen": "2026-10-14T09:42:00Z",
		},
		Usage: &render.Usage{Messages: 3, InputTokens: 1200, OutputTokens: 900, CacheTokens: 40000, CostUSD: &cost},
		Lines: []session.Doc{
			line(0, map[string]any{"type": "file-history-snapshot", "snapshot": map[string]any{}}),
			line(1, map[string]any{"type": "user", "timestamp": "2026-10-14T09:00:05Z", "message": map[string]any{"role": "user", "content": "The checkout total is <wrong> when a coupon & tax apply."}}),
			line(2, map[string]any{"type": "assistant", "timestamp": "2026-10-14T09:00:09Z", "message": map[string]any{"role": "assistant", "content": []any{
				map[string]any{"type": "thinking", "thinking": "private reasoning that is left out"},
				map[string]any{"type": "text", "text": "I'll look at the **totals** code."},
				map[string]any{"type": "tool_use", "id": "t1", "name": "Bash", "input": map[string]any{"command": "go test ./checkout/...\necho done"}},
			}}}),
			line(3, map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": []any{
				map[string]any{"type": "tool_result", "tool_use_id": "t1", "is_error": true, "content": "--- FAIL: TestTotal\n```\nwant 10, got 12"},
			}}}),
			line(4, map[string]any{"type": "assistant", "message": map[string]any{"role": "assistant", "content": []any{
				map[string]any{"type": "tool_use", "id": "t2", "name": "Edit", "input": map[string]any{"file_path": "/home/me/shop/checkout/total.go", "old_string": "a", "new_string": "b"}},
			}}}),
			line(5, map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": []any{
				map[string]any{"type": "tool_result", "tool_use_id": "t2", "content": []any{map[string]any{"type": "text", "text": "The file was updated."}}},
			}}}),
			line(6, map[string]any{"type": "user", "isMeta": true, "message": map[string]any{"role": "user", "content": "<command-name>/clear</command-name>"}}),
			line(7, map[string]any{"type": "assistant", "message": map[string]any{"role": "assistant", "content": []any{
				map[string]any{"type": "text", "text": "Fixed: the coupon is applied before tax now."},
			}}, "redacted_by_test": true}),
		},
	}
}

func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run go test ./session/render/ -update)", err)
	}
	if string(got) != string(want) {
		t.Errorf("%s differs from the golden file:\n%s", name, got)
	}
}

func TestMarkdownGolden(t *testing.T) {
	golden(t, "session.md", render.Markdown(render.Build(fixture())))
}

func TestHTMLGolden(t *testing.T) { golden(t, "session.html", render.HTML(render.Build(fixture()))) }

func TestModelGroupsTurnsAndLeavesOutBookkeeping(t *testing.T) {
	m := render.Build(fixture())
	if len(m.Turns) != 2 {
		t.Fatalf("turns = %d, want 2 (the user, the assistant with its tool results)", len(m.Turns))
	}
	if m.Turns[1].Role != "assistant" || len(m.Turns[1].Entries) != 6 {
		t.Errorf("the tool results did not join the assistant's turn: %+v", m.Turns[1])
	}
	all := string(render.Markdown(m))
	for _, gone := range []string{"private reasoning", "/clear", "snapshot"} {
		if strings.Contains(all, gone) {
			t.Errorf("the Markdown holds %q", gone)
		}
	}
	html := string(render.HTML(m))
	if strings.Contains(html, "<wrong>") || !strings.Contains(html, "&lt;wrong&gt;") || strings.Contains(html, "<script") {
		t.Error("the HTML does not escape the conversation or holds a script")
	}
}

// TestResultsOfMetaLinesAreNotShown: neither a text nor a result on a line
// the harness wrote for itself is part of the page.
func TestResultsOfMetaLinesAreNotShown(t *testing.T) {
	meta := func(blocks ...any) session.Doc {
		return line(0, map[string]any{"type": "user", "isMeta": true, "message": map[string]any{"role": "user", "content": blocks}})
	}
	result := map[string]any{"type": "tool_result", "tool_use_id": "t1", "content": "A result nobody is shown."}
	text := map[string]any{"type": "text", "text": "Not shown either."}
	if turns := render.Build(render.Input{Session: session.Doc{}, Lines: []session.Doc{meta(result), meta(text, result)}}).Turns; len(turns) != 0 {
		t.Errorf("turns = %+v, want none", turns)
	}
}

// TestInputThatIsNoObject: Claude Code keeps an input it could not read as the
// text it was, and a page shows it.
func TestInputThatIsNoObject(t *testing.T) {
	var blocks []any
	for _, input := range []any{`{"command": "go test ./...`, []any{"a", 1.0}, []any{}, "", nil, map[string]any{}} {
		blocks = append(blocks, map[string]any{"type": "tool_use", "id": "t1", "name": "Bash", "input": input})
	}
	m := render.Build(render.Input{Session: session.Doc{}, Lines: []session.Doc{
		line(0, map[string]any{"type": "assistant", "message": map[string]any{"role": "assistant", "content": blocks}})}})
	var got []string
	for _, e := range m.Turns[0].Entries {
		got = append(got, e.Summary)
	}
	if want := []string{`"{\"command\": \"go test ./..."`, `["a",1]`, `[]`, `""`, "", ""}; !slices.Equal(got, want) {
		t.Errorf("the calls read %q, want %q", got, want)
	}
}

func TestRedactedLinesAreNoted(t *testing.T) {
	in := fixture()
	in.Lines[7]["redacted"] = []any{"api-key"}
	if m := render.Build(in); !m.Redacted || !strings.Contains(string(render.Markdown(m)), "masked") {
		t.Error("a redacted line is not noted")
	}
}

// The lines after a truncation take the place of those dropped.
func TestABuilderDropsLines(t *testing.T) {
	said := func(text string) session.Doc {
		return session.Doc{"line": map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": text}}}
	}
	var b render.Builder
	for _, text := range []string{"one", "two", "three"} {
		b.Add(said(text))
	}
	b.Truncate(1)
	b.Add(said("four"))
	want := render.Build(render.Input{Session: session.Doc{"session_id": "s"}, Lines: []session.Doc{said("one"), said("four")}})
	if got := b.Model(session.Doc{"session_id": "s"}, nil); !reflect.DeepEqual(got, want) {
		t.Errorf("the model is %+v, want %+v", got, want)
	}
}
