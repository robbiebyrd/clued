package transcriptgolden

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/daemon"
	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock"
	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock/socktest"
	"github.com/robbiebyrd/clued/mind-palace/session/digest"
	"github.com/robbiebyrd/clued/mind-palace/session/export"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/otel"
	"github.com/robbiebyrd/clued/mind-palace/session/query"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
	"github.com/robbiebyrd/clued/mind-palace/session/restore"
	"github.com/robbiebyrd/clued/mind-palace/session/sessionevents"
	"github.com/robbiebyrd/clued/mind-palace/session/sessiontest"
	"github.com/robbiebyrd/clued/mind-palace/session/sidecar"
	"github.com/robbiebyrd/clued/mind-palace/session/summary"
	"github.com/robbiebyrd/clued/mind-palace/session/tail"
)

// everything is a limit above the size of the session.
const everything = 1000

// storeReaders are the readers of a stored session, by golden. They run on
// each store; the enrichers' goldens are added by TestStoreReaders.
var storeReaders = map[string]func(*testing.T, *seeded) string{
	"session/record.txt":          sessionRecord,
	"session/model-changes.txt":   modelChanges,
	"store/activities.txt":        storeActivities,
	"store/last-model-before.txt": lastModelBefore,
	"store/hour-counts.txt":       hourCounts,
	"queries/activities.txt":      queryActivities,
	"queries/errors.txt":          queryErrors,
	"queries/verification.txt":    queryVerification,
	"queries/budget.txt":          queryBudget,
	"queries/usage.txt":           queryUsage,
	"queries/turns.txt":           queryTurns,
	"queries/search.txt":          querySearch,
	"memory/note.txt":             memoryNote,
	"digest/report.md":            digestReport,
	"otel/trace.txt":              otelTrace,
	"export/session.md":           func(t *testing.T, s *seeded) string { return shortLines(exported(t, s, export.Markdown)) },
	"export/session.html":         exportHTML,
	"export/jsonl.txt":            exportJSONL,
	"export/zip.txt":              exportZip,
	"restore/files.txt":           restoredFiles,
}

// lineReaders are the readers that need no stored session, by golden.
var lineReaders = map[string]func(*testing.T) string{
	"transcript-span.txt":         transcriptSpan,
	"sidecar/meta.txt":            sidecarMeta,
	"redact/value.txt":            redactValue,
	"redact/excluded-folders.txt": excludedFolders,
	"sessionevents/excerpts.txt":  eventExcerpts,
	"daemon/warm-folder.txt":      warmFolder,
	"import/jsonl.txt":            importJSONL,
}

func TestStoreReaders(t *testing.T) {
	sessiontest.EachStore(t, func(t *testing.T, st session.Store) {
		store := filepath.Base(t.Name())
		s := seed(t, st)
		for _, e := range transcriptEnrichers() {
			t.Run(e.Name, func(t *testing.T) {
				checkGolden(t, store, "enrichers/"+e.Name+".txt", enrichment(t, s, e.Name))
			})
		}
		for _, name := range sortedKeys(storeReaders) {
			t.Run(name, func(t *testing.T) { checkGolden(t, store, name, storeReaders[name](t, s)) })
		}
	})
}

func TestLineReaders(t *testing.T) {
	for _, name := range sortedKeys(lineReaders) {
		t.Run(name, func(t *testing.T) { checkGolden(t, memory, name, lineReaders[name](t)) })
	}
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// --- enrichments and the stored session ---

// enrichment is what one enricher stored on each line.
func enrichment(t *testing.T, s *seeded, name string) string {
	docs, err := s.store.TranscriptLines(t.Context(), session.LineQuery{AccountID: accountID, SessionID: sessionID, Limit: everything})
	check(t, err)
	if len(docs) != len(s.names) {
		t.Fatalf("read %d lines, want %d", len(docs), len(s.names))
	}
	var g groups
	for i, d := range docs {
		stored := d.Map("enrichments")
		result, found := stored[name]
		text := show(result)
		if raw, ok := stored.Map(name).String("redacted_line"); ok {
			// The whole line as JSON text.
			masked := jsonLines(t, raw)[0]
			text = "redacted_line: " + show(masked)
			if same(masked, d["line"]) {
				text = "redacted_line: the line as it is"
			}
		}
		if !found {
			text = "(no result)"
			for _, mark := range []string{"_skipped", "_failed"} {
				if _, ok := stored[name+mark]; ok {
					text = "(" + mark[1:] + ")"
				}
			}
		}
		g.add(text, s.names[i])
	}
	return g.String()
}

// same reports whether a and b are the same JSON.
func same(a, b any) bool { return jsonText(session.JSONTimes(a)) == jsonText(session.JSONTimes(b)) }

// fields prints a document one field per line, without the named ones.
func fields(d session.Doc, without ...string) string {
	var b strings.Builder
	for _, k := range sortedKeys(d) {
		if !slices.Contains(without, k) {
			fmt.Fprintf(&b, "%s: %s\n", k, show(d[k]))
		}
	}
	return b.String()
}

func sessionRecord(t *testing.T, s *seeded) string {
	d, err := s.store.GetSession(t.Context(), accountID, sessionID)
	check(t, err)
	return fields(d, "_id")
}

func modelChanges(t *testing.T, s *seeded) string {
	full, err := s.store.FullSession(t.Context(), accountID, sessionID)
	check(t, err)
	var out []string
	for _, ev := range full.Docs("hook_events") {
		if ev["hook_event_name"] == session.ModelChangedEventName {
			delete(ev, "_id")
			delete(ev, "enrichments")
			out = append(out, show(ev))
		}
	}
	sort.Strings(out)
	return strings.Join(out, "\n")
}

// --- store queries ---

func storeActivities(t *testing.T, s *seeded) string {
	docs, err := s.store.Activities(t.Context(), session.ActivityQuery{AccountID: accountID, SessionIDs: []string{sessionID}, Limit: everything})
	check(t, err)
	var g groups
	for _, d := range docs {
		line := session.Doc{}
		for k, v := range d.Map("line") {
			line[k] = v
		}
		name := s.name(number(d["seq"]))
		if at, ok := line["timestamp"]; ok {
			name += " " + show(at)
			delete(line, "timestamp")
		}
		g.add(show(line)+" with "+strings.Join(sortedKeys(d.Map("enrichments")), ", "), name)
	}
	return g.String()
}

func number(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int32:
		return int(n)
	case int64:
		return int(n)
	case float64:
		return int(n)
	}
	return -1
}

// lastModelBefore lists the lines from which the answer changes.
func lastModelBefore(t *testing.T, s *seeded) string {
	var b strings.Builder
	last := "-"
	for seq := 0; seq <= len(s.names); seq++ {
		model, err := s.store.LastModelBefore(t.Context(), accountID, sessionID, seq, time.Time{})
		check(t, err)
		if model != last {
			fmt.Fprintf(&b, "before %s: %q\n", s.name(seq), model)
			last = model
		}
	}
	for _, at := range []struct {
		name string
		time time.Time
	}{{"stored by an hour from now", time.Now().Add(time.Hour)}, {"stored by 2026-01-01", time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}} {
		model, err := s.store.LastModelBefore(t.Context(), accountID, sessionID, -1, at.time)
		check(t, err)
		fmt.Fprintf(&b, "%s: %q\n", at.name, model)
	}
	return b.String()
}

// hourCounts prints the counts per hour. A line without a time of its own
// counts in the hour it was stored in, which is the test's.
func hourCounts(t *testing.T, s *seeded) string {
	q := session.CountQuery{AccountID: accountID, Since: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), Until: time.Now().Add(time.Hour)}
	activity, err := s.store.ActivityCounts(t.Context(), q)
	check(t, err)
	failed, err := s.store.ErrorCounts(t.Context(), q)
	check(t, err)
	var b strings.Builder
	for _, part := range []struct {
		name   string
		counts []session.HourCount
	}{{"activities", activity}, {"errors", failed}} {
		counts := map[string]int64{}
		for _, c := range part.counts {
			hour := c.Hour.UTC().Format("2006-01-02 15h")
			if c.Hour.After(storedAt) {
				hour = "when stored"
			}
			counts[hour+" "+c.Kind] += c.Count
		}
		b.WriteString(part.name + "\n")
		for _, k := range sortedKeys(counts) {
			fmt.Fprintf(&b, "    %s: %d\n", k, counts[k])
		}
	}
	return b.String()
}

// --- the query service ---

// entry prints a result of the query service: the line it is about, then
// its fields without those every line of the session shares.
func entry(t *testing.T, s *seeded, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	check(t, err)
	var d session.Doc
	check(t, json.Unmarshal(raw, &d))
	name := s.name(number(d["seq"]))
	if number(d["seq"]) < 0 {
		name = "(no line)"
	}
	for k, common := range map[string]any{"seq": d["seq"], "score": d["score"], "session_id": sessionID, "git_origin": gitOrigin,
		"project_path": project, "created_at": storedAt.Format(time.RFC3339)} {
		if reflect.DeepEqual(d[k], common) {
			delete(d, k)
		}
	}
	return name + " " + show(d) + "\n"
}

func queryActivities(t *testing.T, s *seeded) string {
	args := query.ActivitiesArgs{SessionID: sessionID, IncludeRejected: true, Limit: everything}
	all, err := s.svc.Activities(t.Context(), args)
	check(t, err)
	args.IncludeRejected = false
	kept, err := s.svc.Activities(t.Context(), args)
	check(t, err)
	shown := map[int]bool{}
	for _, a := range kept {
		shown[a.Seq] = true
	}
	var b strings.Builder
	var rejected []string
	for _, a := range all {
		b.WriteString(entry(t, s, a))
		if !shown[a.Seq] {
			rejected = append(rejected, s.name(a.Seq))
		}
	}
	return b.String() + "\nleft out unless rejected calls are included\n" + wrapped(rejected)
}

func queryErrors(t *testing.T, s *seeded) string {
	hits, err := s.svc.FindErrors(t.Context(), query.FindErrorsArgs{SessionID: sessionID, Limit: everything})
	check(t, err)
	var b strings.Builder
	for _, h := range hits {
		b.WriteString(entry(t, s, h))
	}
	return b.String()
}

func queryVerification(t *testing.T, s *seeded) string {
	var b strings.Builder
	v, err := s.svc.Verification(t.Context(), query.VerificationArgs{Dirs: []string{project}})
	check(t, err)
	b.WriteString("checks\n")
	for _, r := range v.Runs {
		fmt.Fprintf(&b, "    %s\n", show(asDoc(t, r)))
	}
	b.WriteString("edits since\n")
	for _, e := range v.Edits {
		fmt.Fprintf(&b, "    %s\n", show(asDoc(t, e)))
	}
	return b.String()
}

// asDoc is v as the document its JSON encodes.
func asDoc(t *testing.T, v any) session.Doc {
	t.Helper()
	raw, err := json.Marshal(v)
	check(t, err)
	var d session.Doc
	check(t, json.Unmarshal(raw, &d))
	return d
}

func queryBudget(t *testing.T, s *seeded) string {
	var b strings.Builder
	for _, day := range []time.Time{time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC), time.Date(2026, 1, 16, 0, 0, 0, 0, time.UTC)} {
		report, err := s.svc.Budget(t.Context(), query.BudgetArgs{SessionID: sessionID, DayStart: day})
		check(t, err)
		fmt.Fprintf(&b, "usage since %s\n%s\n", day.Format(time.DateOnly), fields(asDoc(t, report)))
	}

	// The newest request has a time; one without counts as of when it was
	// stored.
	const untimed = "assistant-without-id-or-time"
	svc := *s.svc
	svc.Store = &endsAt{Store: s.store, seq: slices.Index(s.names, untimed)}
	report, err := svc.Budget(t.Context(), query.BudgetArgs{SessionID: sessionID})
	check(t, err)
	fmt.Fprintf(&b, "had the session ended at %s\ncontext_at: %s\ncontext_from: %s\ncontext_tokens: %d\nmodel: %s\n",
		untimed, show(report.ContextAt), report.ContextFrom, report.ContextTokens, report.Model)
	return b.String()
}

// endsAt answers TranscriptLines as if the session's last line were seq.
type endsAt struct {
	session.Store
	seq int
}

func (s *endsAt) TranscriptLines(ctx context.Context, q session.LineQuery) ([]session.Doc, error) {
	limit := q.Limit
	q.Limit = everything
	docs, err := s.Store.TranscriptLines(ctx, q)
	docs = slices.DeleteFunc(docs, func(d session.Doc) bool { return number(d["seq"]) > s.seq })
	return docs[:min(limit, len(docs))], err
}

func queryUsage(t *testing.T, s *seeded) string {
	var b strings.Builder
	for _, by := range []string{session.UsageBySession, session.UsageByModel, session.UsageByDay} {
		report, err := s.svc.Usage(t.Context(), query.UsageArgs{SessionID: sessionID, GroupBy: by})
		check(t, err)
		fmt.Fprintf(&b, "by %s\n", by)
		for _, g := range report.Groups {
			models := g.Models
			g.Models = nil
			fmt.Fprintf(&b, "    %s\n", show(asDoc(t, g)))
			for _, m := range models {
				fmt.Fprintf(&b, "        %s\n", show(asDoc(t, m)))
			}
		}
		fmt.Fprintf(&b, "    total %s\n    unpriced %s\n", show(asDoc(t, report.Total)), strings.Join(report.UnpricedModels, ", "))
	}
	return b.String()
}

func queryTurns(t *testing.T, s *seeded) string {
	c, err := s.svc.SessionContext(t.Context(), sessionID)
	check(t, err)
	return fields(asDoc(t, c.Turns))
}

// querySearch lists the hits of each query by line: the order by score is
// the store's own.
func querySearch(t *testing.T, s *seeded) string {
	var b strings.Builder
	for _, q := range []string{"coupon", "\"go test\"", "total.go", "reviewer", "permission", "tests -passed"} {
		hits, err := s.svc.SearchTranscripts(t.Context(), query.SearchTranscriptsArgs{Query: q, SessionID: sessionID, Limit: everything})
		check(t, err)
		sort.Slice(hits, func(i, j int) bool { return hits[i].Seq < hits[j].Seq })
		fmt.Fprintf(&b, "%s\n", q)
		for _, h := range hits {
			b.WriteString("    " + entry(t, s, h))
		}
	}
	return b.String()
}

// --- memory, digest and traces ---

func memoryNote(t *testing.T, s *seeded) string {
	acts, err := s.svc.Activities(t.Context(), query.ActivitiesArgs{SessionID: sessionID, Limit: everything})
	check(t, err)
	material := summary.Material(sessionID, acts)
	note, _, err := summary.ExtractEngine{}.Run(t.Context(), material, "")
	check(t, err)
	return "=== material ===\n" + shortLines(material) + "\n\n=== the note the extract engine makes of it ===\n" + note
}

func digestReport(t *testing.T, s *seeded) string {
	day, err := digest.Day("2026-01-15")
	check(t, err)
	r, err := digest.Build(t.Context(), s.svc, day, digest.Options{})
	check(t, err)
	return r.Markdown()
}

// otelTrace prints the spans in order of start. The model of a span whose
// messages name several is whichever a map yields last, so the golden
// lists them all.
func otelTrace(t *testing.T, s *seeded) string {
	full, err := s.store.FullSession(t.Context(), accountID, sessionID)
	check(t, err)
	models := map[string][]string{} // by span id
	for _, model := range usageModels(full) {
		only := session.Doc{}
		for k, v := range full {
			only[k] = v
		}
		var kept []session.Doc
		for _, l := range full.Docs("transcript_lines") {
			if m, _ := l.Map("enrichments").Map("usage").String("model"); m == model {
				kept = append(kept, l)
			}
		}
		only["transcript_lines"] = kept
		for _, span := range otel.Build(accountID, only).Spans {
			if m, ok := span.Attrs[responseModel].(string); ok {
				models[span.ID] = append(models[span.ID], m)
			}
		}
	}
	trace := otel.Build(accountID, full)
	var out []string
	for _, span := range trace.Spans {
		if got, ok := span.Attrs[responseModel].(string); ok {
			want := models[span.ID]
			if !slices.Contains(want, got) {
				t.Errorf("span %s has the model %q, want one of %q", span.ID, got, want)
			}
			if len(want) > 1 {
				span.Attrs[responseModel] = "one of " + strings.Join(want, ", ")
			}
		}
		text := fmt.Sprintf("%s to %s %s, span %s in %s", span.Start.UTC().Format(time.RFC3339), span.End.UTC().Format(time.RFC3339), span.Name, span.ID, cmpOr(span.ParentID, "none"))
		if span.Error != "" {
			text += "\n    error: " + span.Error
		}
		for _, k := range sortedKeys(span.Attrs) {
			text += fmt.Sprintf("\n    %s: %s", k, show(span.Attrs[k]))
		}
		out = append(out, text)
	}
	sort.Strings(out)
	return "trace " + trace.ID + "\n" + strings.Join(out, "\n")
}

const responseModel = "gen_ai.response.model"

func cmpOr(s, other string) string {
	if s == "" {
		return other
	}
	return s
}

// usageModels are the models of the lines' usage, sorted.
func usageModels(full session.Doc) []string {
	seen := map[string]bool{}
	for _, l := range full.Docs("transcript_lines") {
		if m, _ := l.Map("enrichments").Map("usage").String("model"); m != "" {
			seen[m] = true
		}
	}
	return sortedKeys(seen)
}

// --- export and restore ---

func exportFile(t *testing.T, s *seeded, format string, raw bool) []byte {
	t.Helper()
	out := filepath.Join(t.TempDir(), "session."+format)
	_, err := export.Run(t.Context(), s.store, accountID, export.Options{SessionIDs: []string{sessionID}, Format: format, Out: out, Raw: raw})
	check(t, err)
	data, err := os.ReadFile(out)
	check(t, err)
	return data
}

func exported(t *testing.T, s *seeded, format string) string {
	return string(exportFile(t, s, format, false))
}

// exportHTML leaves out the style sheet.
func exportHTML(t *testing.T, s *seeded) string {
	page := exported(t, s, export.HTML)
	if head, rest, ok := strings.Cut(page, "<style>"); ok {
		_, body, _ := strings.Cut(rest, "</style>")
		page = head + "<style>…</style>" + body
	}
	return shortLines(page)
}

// jsonLines decodes a JSONL text.
func jsonLines(t *testing.T, text string) []any {
	t.Helper()
	var out []any
	for _, l := range strings.Split(strings.TrimSpace(text), "\n") {
		var v any
		if err := json.Unmarshal([]byte(l), &v); err != nil {
			v = l
		}
		out = append(out, v)
	}
	return out
}

// compareLines says which of the written lines differ from the file's own.
func compareLines(t *testing.T, own, written []any) string {
	t.Helper()
	var b strings.Builder
	changed := 0
	for i, l := range written {
		if i < len(own) && !same(own[i], l) {
			changed++
			fmt.Fprintf(&b, "    %s: %s\n", label(own[i]), show(l))
		}
	}
	return fmt.Sprintf("%d lines of %d, %d changed\n%s", len(written), len(own), changed, b.String())
}

// ownLines are the session's lines as the file has them: what is not JSON
// is its text.
func ownLines(t *testing.T) []any {
	return jsonLines(t, strings.Join(rows(t, fixturePath("main.jsonl")), "\n"))
}

func exportJSONL(t *testing.T, s *seeded) string {
	own := ownLines(t)
	return "raw: " + compareLines(t, own, jsonLines(t, string(exportFile(t, s, export.JSONL, true)))) +
		"redacted: " + compareLines(t, own, jsonLines(t, exported(t, s, export.JSONL)))
}

func exportZip(t *testing.T, s *seeded) string {
	data := exportFile(t, s, export.Zip, true)
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	check(t, err)
	files := map[string]string{}
	for _, f := range zr.File {
		r, err := f.Open()
		check(t, err)
		var content bytes.Buffer
		_, err = content.ReadFrom(r)
		check(t, err)
		check(t, r.Close())
		text := ""
		switch filepath.Ext(f.Name) {
		case ".jsonl":
			text = compareLines(t, ownLines(t), jsonLines(t, content.String()))
		case ".json":
			text = bundleText(t, content.Bytes())
		case ".md":
			if content.String() == string(exportFile(t, s, export.Markdown, true)) {
				text = "the Markdown export\n"
			}
		case ".html":
			if content.String() == string(exportFile(t, s, export.HTML, true)) {
				text = "the HTML export\n"
			}
		}
		files[f.Name] = text
	}
	var b strings.Builder
	for _, name := range sortedKeys(files) {
		fmt.Fprintf(&b, "=== %s ===\n%s", name, files[name])
	}
	return b.String()
}

// bundleText prints each part of a session.json: the session itself, and
// how many documents with which fields the other parts hold.
func bundleText(t *testing.T, raw []byte) string {
	var parts session.Doc
	check(t, json.Unmarshal(raw, &parts))
	var b strings.Builder
	for _, name := range sortedKeys(parts) {
		docs := parts.Docs(name)
		if docs == nil {
			if m := parts.Map(name); m != nil {
				fmt.Fprintf(&b, "%s: %s\n", name, strings.Join(sortedKeys(m), ", "))
			} else if name != "exported_at" {
				fmt.Fprintf(&b, "%s: %s\n", name, show(parts[name]))
			}
			continue
		}
		keys := map[string]bool{}
		for _, d := range docs {
			for k := range d {
				keys[k] = true
			}
		}
		fmt.Fprintf(&b, "%s: %d with %s\n", name, len(docs), strings.Join(sortedKeys(keys), ", "))
	}
	return b.String()
}

// restoredFiles restores the session and compares each file with the
// session's own.
func restoredFiles(t *testing.T, s *seeded) string {
	projects, history := t.TempDir(), t.TempDir()
	res, err := restore.Session(t.Context(), s.store, accountID, restore.Args{SessionID: sessionID, ProjectsDir: projects}, history)
	check(t, err)
	var b strings.Builder
	fmt.Fprintf(&b, "%d files, missing: %s\n", res.FilesWritten, strings.Join(res.Missing, ", "))
	check(t, filepath.WalkDir(projects, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		name, err := filepath.Rel(projects, path)
		if err != nil {
			return err
		}
		name = filepath.ToSlash(name)
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		own := fixturePath("main.jsonl")
		if _, in, ok := strings.Cut(name, sessionID+"/"); ok {
			own = fixturePath(filepath.FromSlash(in))
		}
		want, err := os.ReadFile(own)
		if err != nil {
			return err
		}
		if strings.HasSuffix(name, ".jsonl") {
			fmt.Fprintf(&b, "%s: %s", name, compareLines(t, jsonLines(t, string(want)), jsonLines(t, string(content))))
			return nil
		}
		fmt.Fprintf(&b, "%s: %d bytes, the same: %t\n", name, len(content), bytes.Equal(content, want))
		return nil
	}))
	return b.String()
}

// --- readers of lines that are not stored ---

func transcriptSpan(t *testing.T) string {
	first, last := session.TranscriptSpan(lines(t))
	return fmt.Sprintf("%s to %s", first.Format(time.RFC3339Nano), last.Format(time.RFC3339Nano))
}

func sidecarMeta(t *testing.T) string {
	var g groups
	for _, l := range lines(t) {
		if meta := sidecar.Meta(session.Doc{"line": l.Line}); meta != nil {
			g.add(show(meta), label(l.Line))
		} else {
			g.add("(nothing)", label(l.Line))
		}
	}
	return g.String()
}

func redactValue(t *testing.T) string {
	r, errs := redact.New(nil)
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	var g groups
	for _, l := range lines(t) {
		if masked, _ := r.Value(l.Line); !same(masked, l.Line) {
			g.add(show(masked), label(l.Line))
		} else {
			g.add("(as it is)", label(l.Line))
		}
	}
	return g.String()
}

// excludedFolders sends each line as a session of its own, which is
// dropped when the line's folder is excluded.
func excludedFolders(t *testing.T) string {
	var b strings.Builder
	for _, pattern := range []string{project, project + "/*", otherDir} {
		paths, errs := redact.NewPaths([]string{pattern})
		if len(errs) > 0 {
			t.Fatal(errs)
		}
		inner := memsession.New()
		st := redact.Wrap(inner, nil, paths)
		var dropped []string
		for _, l := range lines(t) {
			l.SessionID = "session of " + label(l.Line)
			check(t, st.UpsertTranscriptLines(t.Context(), []session.TranscriptLine{l}))
			n, err := inner.CountTranscriptLines(t.Context(), accountID, l.SessionID)
			check(t, err)
			if n == 0 {
				dropped = append(dropped, label(l.Line))
			}
		}
		fmt.Fprintf(&b, "excluding %s drops %d lines\n%s", pattern, len(dropped), wrapped(dropped))
	}
	return b.String()
}

type published struct{ events []events.CloudEvent }

func (p *published) Publish(e events.CloudEvent) { p.events = append(p.events, e) }

// eventExcerpts sends the lines one by one, each in an event of its own, so
// none is dropped for the size of an event.
func eventExcerpts(t *testing.T) string {
	var g groups
	for _, l := range lines(t) {
		pub := &published{}
		st := sessionevents.Wrap(memsession.New(), pub, sessionevents.Options{
			Now:       func() time.Time { return now },
			AfterFunc: func(time.Duration, func()) func() bool { return func() bool { return true } },
			Logger:    discard,
		})
		check(t, st.UpsertSession(t.Context(), session.Session{SessionID: sessionID, AccountID: accountID, GitOrigin: gitOrigin}))
		check(t, st.UpsertTranscriptLines(t.Context(), []session.TranscriptLine{l}))
		check(t, st.Close(t.Context())) // sends what waits
		text := "(no event)"
		for _, e := range pub.events {
			if !strings.HasSuffix(e.Type, "transcript.lines_appended") {
				continue
			}
			var data session.Doc
			check(t, json.Unmarshal(e.Data, &data))
			for _, excerpt := range data.Docs("lines") {
				delete(excerpt, "seq")
				text = show(excerpt)
			}
		}
		g.add(text, label(l.Line))
	}
	return g.String()
}

// warmFolder starts the daemon and sends it an event of a session whose
// transcript is a copy of the file up to a line, for each line that names
// another folder than the one before and for the last: the daemon warms the
// folder the copy names last. The folders exist below a temporary root.
func warmFolder(t *testing.T) string {
	root := t.TempDir()
	projects := filepath.Join(root, "projects")
	check(t, os.MkdirAll(filepath.Join(projects, projectDir), 0o700))
	warmed := make(chan string, 1)
	socket := filepath.Join(socktest.Dir(t), daemonsock.FileName)
	d := daemon.New(daemon.Options{
		Config:    session.Config{WalPath: filepath.Join(root, "events.wal"), ProjectsDir: projects, FileHistoryDir: filepath.Join(root, "file-history")},
		Store:     memsession.New(),
		AccountID: accountID,
		Host:      *host,
		Git:       func(context.Context, string) (string, string) { return "", "" },
		Logger:    discard,
		Warm:      func(_ context.Context, dir string) { warmed <- dir },
		// One warming per event only.
		WarmInterval: time.Hour,
		Socket:       socket,
	})
	ctx, stop := context.WithCancel(t.Context())
	stopped := make(chan error, 1)
	go func() { stopped <- d.Run(ctx, "127.0.0.1:0") }()
	defer func() {
		stop()
		if err := <-stopped; err != nil {
			t.Error(err)
		}
	}()
	client, base, err := daemonsock.Endpoint{Socket: socket}.Client(5 * time.Second)
	check(t, err)

	var b strings.Builder
	var file strings.Builder
	folder := ""
	own := rows(t, fixturePath("main.jsonl"))
	for i, text := range own {
		file.WriteString(strings.ReplaceAll(text, `"cwd": "/`, `"cwd": "`+filepath.ToSlash(root)+"/") + "\n")
		line, _ := tail.DecodeLine(text).(map[string]any)
		cwd, _ := line["cwd"].(string)
		if i < len(own)-1 && (cwd == "" || cwd == folder) {
			continue
		}
		if cwd != "" {
			folder = cwd
			check(t, os.MkdirAll(filepath.Join(root, filepath.FromSlash(cwd)), 0o700))
		}
		id := fmt.Sprintf("copy-%d", i)
		path := filepath.Join(projects, projectDir, id+".jsonl")
		check(t, os.WriteFile(path, []byte(file.String()), 0o600))
		event, err := json.Marshal(map[string]any{"hook_event_name": "UserPromptSubmit", "session_id": id, "transcript_path": path, "cwd": "/not/this/one"})
		check(t, err)
		check(t, post(client, base+"/event", event))
		select {
		case dir := <-warmed:
			fmt.Fprintf(&b, "up to %s: %s\n", label(tail.DecodeLine(text)), strings.TrimPrefix(filepath.ToSlash(dir), filepath.ToSlash(root)))
		case <-time.After(10 * time.Second):
			t.Fatalf("no folder was warmed for the copy up to %s", label(line))
		}
	}
	return b.String()
}

// post sends an event, waiting for the daemon to listen.
func post(client *http.Client, url string, event []byte) error {
	var err error
	for range 200 {
		var res *http.Response
		if res, err = client.Post(url, "application/json", bytes.NewReader(event)); err == nil {
			res.Body.Close()
			if res.StatusCode != http.StatusOK {
				return fmt.Errorf("the daemon answered %s", res.Status)
			}
			return nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	return err
}

// importJSONL imports the transcript file and says where the stored lines
// differ from those capture stores.
func importJSONL(t *testing.T) string {
	st := memsession.New()
	res, err := export.Import(t.Context(), st, accountID, fixturePath("main.jsonl"))
	check(t, err)
	docs, err := st.TranscriptLines(t.Context(), session.LineQuery{AccountID: accountID, SessionID: sessionID, Limit: everything})
	check(t, err)
	var own, stored []any
	for _, l := range lines(t) {
		own = append(own, l.Line)
	}
	for _, d := range docs {
		stored = append(stored, d["line"])
	}
	record, err := st.GetSession(t.Context(), accountID, sessionID)
	check(t, err)
	return show(asDoc(t, res)) + "\n" + fields(record, "_id") + "lines unlike those the daemon stores: " + compareLines(t, own, stored)
}
