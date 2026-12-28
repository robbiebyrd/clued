package query

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/enrichers"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
)

// BenchmarkActivitiesWithoutPrivate reads the 500 activities of a prompt: half
// are calls that write a file, half are results of commands, with source code of
// the given size in each line.
func BenchmarkActivitiesWithoutPrivate(b *testing.B) {
	ctx := context.Background()
	const code = "\tfor_each_task(ctx, desk_id, max_body_size) // through task-list and https://example.com/a_b\n"
	for _, size := range []int{4 << 10, 200 << 10} {
		st := memsession.New()
		text := strings.Repeat(code, size/len(code))
		var batch []session.TranscriptLine
		for i := range 500 {
			line := map[string]any{"type": "assistant", "message": map[string]any{"role": "assistant", "content": []any{map[string]any{
				"type": "tool_use", "id": fmt.Sprint(i), "name": "Write", "input": map[string]any{"file_path": fmt.Sprintf("/r/%d.go", i), "content": text}}}}}
			if i%2 == 1 {
				line = map[string]any{"type": "user", "toolUseResult": map[string]any{"stdout": text, "stderr": ""}, "message": map[string]any{"role": "user", "content": []any{map[string]any{
					"type": "tool_result", "tool_use_id": fmt.Sprint(i), "content": "ok"}}}}
			}
			batch = append(batch, session.TranscriptLine{SessionID: "s1", AccountID: "acc", Seq: i, Line: line})
		}
		if err := st.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: "acc"}); err != nil {
			b.Fatal(err)
		}
		if err := st.UpsertTranscriptLines(ctx, batch); err != nil {
			b.Fatal(err)
		}
		for _, e := range []session.Enricher{enrichers.ActivityKind, enrichers.ToolResultDetailEnricher} {
			docs, err := st.Unenriched(ctx, "transcript_lines", e.Name, 0)
			if err != nil {
				b.Fatal(err)
			}
			for _, d := range docs {
				if !e.Matches(d) {
					continue
				}
				a, err := e.Enrich(ctx, d, nil)
				if err == nil {
					err = st.SetEnrichment(ctx, "transcript_lines", d["_id"], e.Name, a)
				}
				if err != nil {
					b.Fatal(err)
				}
			}
		}
		for name, args := range benchArgs() {
			b.Run(fmt.Sprintf("%dKiB/%s", size>>10, name), func(b *testing.B) {
				svc := &Service{Store: st, AccountID: "acc"}
				b.ReportAllocs()
				for b.Loop() {
					if as, err := svc.Activities(ctx, args); err != nil || len(as) < 400 {
						b.Fatal(len(as), err)
					}
				}
			})
		}
	}
}
func benchArgs() map[string]ActivitiesArgs {
	own, _ := redact.New([]string{`[\w.+-]+@[\w-]+\.[a-z]{2,}`, `\b10\.\d+\.\d+\.\d+\b`, `(?i)acme[- ]corp`})
	return map[string]ActivitiesArgs{"built-in rules": {SessionID: "s1", Limit: 500, WithoutPrivate: true}, "and three patterns": {SessionID: "s1", Limit: 500, WithoutPrivate: true, Redact: own}}
}
