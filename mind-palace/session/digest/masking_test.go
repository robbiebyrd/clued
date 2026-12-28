package digest

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
)

// A made-up key that a built-in rule matches, put together here so that no
// scanner takes it for a real one, and a name that a pattern of the user does.
var (
	madeUpKey = "sk-" + "TESTFAKE" + strings.Repeat("0a", 10)
	codeName  = "project-heron"
)

// quoting is an engine that repeats a secret, as one can that was given it.
type quoting struct{ prompts []string }

func (*quoting) Name() string { return "quoting" }
func (e *quoting) Run(_ context.Context, prompt, _ string) (string, float64, error) {
	e.prompts = append(e.prompts, prompt)
	return "Used " + madeUpKey + " for " + codeName + ".", 0, nil
}

// seedSecrets stores a session of 2026-10-13 with the key and the name in every
// text of the report, as they are without capture masking.
func seedSecrets(t *testing.T) session.Store {
	t.Helper()
	ctx := context.Background()
	st := seed(t)
	secret := madeUpKey + " " + codeName
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(st.UpsertSession(ctx, session.Session{SessionID: "s4", AccountID: account, ProjectPath: "/work/" + codeName, GitOrigin: "https://me:made-up-word@example.com/" + codeName + ".git", LastSeen: day1.Add(time.Hour)}))
	must(st.SetSessionMeta(ctx, account, "s4", session.Doc{"title": "The title " + secret}))
	for seq, a := range []session.Doc{
		{"kind": "user", "label": "user", "detail": "A prompt " + secret},
		{"kind": "response", "label": "response", "detail": "A reply " + secret},
		{"kind": "bash", "label": "Bash", "detail": "A command " + secret, "tool_name": "Bash", "tool_use_id": "u1"},
		{"kind": "task", "label": "Task", "detail": "A task " + secret, "tool_name": "Task", "tool_use_id": "u2"},
		{"kind": "result", "label": "result", "detail": "An answer " + secret, "tool_use_id": "u2"},
		// The report cuts a detail after 120 characters: here within the key, and
		// within the name, which stands on two lines.
		{"kind": "user", "label": "user", "detail": strings.Repeat("x", 108) + " " + madeUpKey},
		{"kind": "user", "label": "user", "detail": strings.Repeat("x", 108) + " project\nheron"},
	} {
		at := day1.Add(time.Duration(seq) * time.Minute)
		must(st.UpsertTranscriptLines(ctx, []session.TranscriptLine{{SessionID: "s4", Seq: seq, AccountID: account, Line: map[string]any{"type": "x", "timestamp": at.Format(time.RFC3339Nano)}}}))
		pending, err := st.Unenriched(ctx, "transcript_lines", "activity-kind", 0)
		must(err)
		for _, d := range pending {
			if d["session_id"] == "s4" && d["seq"] == seq {
				must(st.SetEnrichment(ctx, "transcript_lines", d["_id"], "activity-kind", a))
			}
		}
	}
	return st
}

// leaks are the lines of a text that show a secret or the start of one.
func leaks(text string, secrets ...string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		for _, s := range secrets {
			if strings.Contains(line, s) {
				out = append(out, line)
				break
			}
		}
	}
	return out
}

// TestDigestMasksSecrets: without capture masking, neither a credential nor a
// match of the user's patterns gets to the engine or into the stored digest,
// be it from an activity, a title, the session's project or a digest stored
// before digests were masked. Without a redactor the built-in rules apply. The
// report that a person asks for shows what was captured.
func TestDigestMasksSecrets(t *testing.T) {
	ctx := context.Background()
	own, errs := redact.New([]string{`project[- ]heron`})
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	builtin := []string{"sk-", "made-up-word"}
	for name, c := range map[string]struct {
		redactor *redact.Redactor
		secrets  []string
		marks    []string
	}{
		"built-in rules":  {nil, builtin, []string{"[REDACTED:api-key]"}},
		"the user's also": {own, append([]string{"heron", "project her"}, builtin...), []string{"[REDACTED:api-key]", "[REDACTED:pattern-1]"}},
	} {
		t.Run(name, func(t *testing.T) {
			st := seedSecrets(t)
			svc := newService(st, day1.AddDate(0, 0, 3))
			svc.Redact = c.redactor
			check := func(what, text string) {
				t.Helper()
				if lines := leaks(text, c.secrets...); len(lines) > 0 {
					t.Errorf("%s shows:\n%s", what, strings.Join(lines, "\n"))
				}
				for _, mark := range c.marks {
					if !strings.Contains(text, mark) {
						t.Errorf("%s has no %s", what, mark)
					}
				}
			}
			if err := svc.store(ctx, Digest{Scope: ScopeDay, From: "2026-10-13", To: "2026-10-13", Text: "Old " + madeUpKey + " " + codeName, CreatedAt: day1}); err != nil {
				t.Fatal(err)
			}
			engine := &quoting{}
			for _, days := range [][2]string{{"2026-10-13", "2026-10-14"}, {"2026-10-13", "2026-10-13"}} {
				p, _ := Range(days[0], days[1])
				engine.prompts = nil
				d, err := svc.Generate(ctx, p, Options{}, engine, "", true)
				if err != nil {
					t.Fatal(err)
				}
				check("the prompt of "+p.String(), engine.prompts[len(engine.prompts)-1])
				check("the digest of "+p.String(), d.Text)
				stored, err := svc.Cached(ctx, p)
				if err != nil || stored == nil {
					t.Fatalf("%v, %v", stored, err)
				}
				check("the stored digest of "+p.String(), stored.Text)
			}
			p, _ := Day("2026-10-13")
			_, rep, err := svc.Prompt(ctx, p, Options{})
			if err != nil {
				t.Fatal(err)
			}
			check("the report beside the prompt", rep.Markdown())
			if rep, err = Build(ctx, svc.Query, p, Options{}); err != nil || !strings.Contains(rep.Markdown(), "A prompt "+madeUpKey+" "+codeName) {
				t.Errorf("the report for a person: %v\n%s", err, rep.Markdown())
			}
		})
	}
}
