package transcriptgolden

import (
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

// covered is one reader of transcript lines and the goldens that hold its
// output. An empty goldens says in note why none does.
type covered struct {
	row     int // in the reader table of design 0041-he5; 0 for a reader of enrichments only
	reader  string
	goldens []string
	note    string
}

const onMongoDB = "runs with MIND_PALACE_TEST_MONGODB_URI set"

// readerTable names every reader of the design's table, then the readers
// of what the enrichers stored.
var readerTable = []covered{
	{1, "modeltrack Lines", []string{"session/model-changes.txt", "session/record.txt"}, "called by backfill"},
	{2, "sidecar Meta, Tracker", []string{"sidecar/meta.txt", "session/record.txt"}, "Meta by line, what Tracker wrote in the session record"},
	{3, "redact excludesLine", []string{"redact/excluded-folders.txt"}, "through the redacting store"},
	{4, "redact Redactor.Value", []string{"redact/value.txt", "export/jsonl.txt"}, ""},
	{5, "sessionevents transcript excerpts", []string{"sessionevents/excerpts.txt"}, ""},
	{6, "daemon transcriptCwd", []string{"daemon/warm-folder.txt"}, "through a running daemon's Warm; skipped where the daemon has no socket (Windows)"},
	{7, "session TranscriptSpan", []string{"transcript-span.txt", "session/record.txt"}, ""},
	{8, "export bundleFromJSONL", []string{"import/jsonl.txt"}, "through export.Import"},
	{9, "enricher activity-kind", []string{"enrichers/activity-kind.txt"}, ""},
	{10, "enricher attachment-extractor", []string{"enrichers/attachment-extractor.txt"}, ""},
	{11, "enricher code-language-detector", []string{"enrichers/code-language-detector.txt"}, ""},
	{12, "enricher embedding", []string{"enrichers/embedding.txt"}, "not registered: built with an embedder, here one that counts characters and words"},
	{13, "enricher error-flag", []string{"enrichers/error-flag.txt"}, ""},
	{14, "enricher file-snapshot-extractor", []string{"enrichers/file-snapshot-extractor.txt"}, ""},
	{15, "enricher hook-linker", []string{"enrichers/hook-linker.txt"}, ""},
	{16, "enricher intent-classifier", []string{"enrichers/intent-classifier.txt"}, ""},
	{17, "enricher line-classifier", []string{"enrichers/line-classifier.txt"}, ""},
	{18, "enricher message-stats", []string{"enrichers/message-stats.txt"}, ""},
	{19, "enricher model", []string{"enrichers/model.txt"}, ""},
	{20, "enricher privacy-redact", []string{"enrichers/privacy-redact.txt"}, ""},
	{21, "enricher search-text", []string{"enrichers/search-text.txt"}, "agentline.LineText"},
	{22, "enricher skill-detector", []string{"enrichers/skill-detector.txt"}, ""},
	{23, "enricher system-record", []string{"enrichers/system-record.txt"}, ""},
	{24, "enricher thinking-stats", []string{"enrichers/thinking-stats.txt"}, ""},
	{25, "enricher tool-result-detail", []string{"enrichers/tool-result-detail.txt"}, ""},
	{26, "enricher tool-use-summary", []string{"enrichers/tool-use-summary.txt"}, ""},
	{27, "enricher usage", []string{"enrichers/usage.txt"}, ""},
	{28, "mongosession LastModelBefore", []string{"store/last-model-before.txt"}, onMongoDB},
	{29, "mongosession hourCounts", []string{"store/hour-counts.txt"}, onMongoDB},
	{30, "mongosession Activities", []string{"store/activities.txt"}, onMongoDB},
	{31, "memsession LastModelBefore", []string{"store/last-model-before.txt"}, ""},
	{32, "memsession hourCounts", []string{"store/hour-counts.txt"}, "through ActivityCounts and ErrorCounts"},
	{33, "memsession Activities", []string{"store/activities.txt"}, ""},
	{34, "query activityOf", []string{"queries/activities.txt"}, "through Service.Activities"},
	{35, "query FindErrors", []string{"queries/errors.txt"}, ""},
	{36, "query Verification", []string{"queries/verification.txt"}, ""},
	{37, "query newestRequest", []string{"queries/budget.txt"}, "through Service.Budget, of the whole session and as if it had ended at a request without a time"},
	{38, "render Build", []string{"export/session.md", "export/session.html"}, "through export.Run, redacted"},
	{39, "otel Build", []string{"otel/trace.txt"}, ""},
	{40, "export WriteJSONL, zip", []string{"export/jsonl.txt", "export/zip.txt"}, "the lines are compared with the file's own"},
	{41, "restore transcript and subagents", []string{"restore/files.txt"}, "the files are compared with the session's own"},

	{0, "usage totals", []string{"queries/usage.txt"}, ""},
	{0, "transcript search", []string{"queries/search.txt"}, "hits by line, without their score, which each store computes its own way"},
	{0, "turn statistics", []string{"queries/turns.txt"}, ""},
	{0, "rejected tool uses", []string{"queries/activities.txt", "queries/verification.txt"}, ""},
	{0, "memory extractor", []string{"memory/note.txt"}, ""},
	{0, "digest", []string{"digest/report.md"}, ""},
}

// designRows is how many readers the design's table has.
const designRows = 41

func TestReaderTable(t *testing.T) {
	produced := map[string]bool{} // by golden: named by a row
	for name := range storeReaders {
		produced[name] = false
	}
	for name := range lineReaders {
		produced[name] = false
	}
	for _, e := range transcriptEnrichers() {
		produced["enrichers/"+e.Name+".txt"] = false
	}

	var numbered []int
	for _, r := range readerTable {
		if r.row > 0 {
			numbered = append(numbered, r.row)
		}
		if len(r.goldens) == 0 && r.note == "" {
			t.Errorf("%s has neither a golden nor a reason", r.reader)
		}
		for _, name := range r.goldens {
			if _, ok := produced[name]; !ok {
				t.Errorf("%s names %s, which no test writes", r.reader, name)
			}
			produced[name] = true
		}
	}
	slices.Sort(numbered)
	for i := range designRows {
		if i >= len(numbered) || numbered[i] != i+1 {
			t.Errorf("the numbered rows are %v, want 1 to %d once each", numbered, designRows)
			break
		}
	}
	for _, name := range sortedKeys(produced) {
		if !produced[name] {
			t.Errorf("no row names %s", name)
		}
	}

	// A file no test writes any more would look like coverage.
	err := filepath.WalkDir(goldenPath(), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		name, err := filepath.Rel(goldenPath(), path)
		if err != nil {
			return err
		}
		name = strings.TrimPrefix(filepath.ToSlash(name), "mongosession/")
		if _, ok := produced[name]; !ok {
			t.Errorf("no test writes %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// A new enricher of transcript lines needs a row, and with it a golden.
func TestReaderTableNamesEveryEnricher(t *testing.T) {
	rows := map[string]bool{}
	for _, r := range readerTable {
		if name, ok := strings.CutPrefix(r.reader, "enricher "); ok {
			rows[name] = true
		}
	}
	for _, e := range session.Registered() {
		switch {
		case e.Collection == "transcript_lines" && !rows[e.Name]:
			t.Errorf("the enricher %s reads transcript lines but is not in readerTable", e.Name)
		case e.Collection != "transcript_lines" && rows[e.Name]:
			t.Errorf("the enricher %s reads %s, not transcript lines", e.Name, e.Collection)
		}
	}
}
