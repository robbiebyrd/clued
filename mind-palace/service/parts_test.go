package service

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/config"
	"github.com/robbiebyrd/clued/mind-palace/kind"
	"github.com/robbiebyrd/clued/mind-palace/markdown"
)

// designParts are the parts a dsgn plan requires and the headings that hold them.
var designParts = map[string]string{
	"decisions": "Decisions", "components": "Design", "testing": "Testing", "scope": "Scope",
}

// createDraft creates the design of create-dsgn.json as a draft, without the
// named parts.
func createDraft(t *testing.T, s *Service, without ...string) string {
	t.Helper()
	var in map[string]any
	if err := json.Unmarshal(input(t, "create-dsgn.json"), &in); err != nil {
		t.Fatal(err)
	}
	in["frontMatter"].(map[string]any)["type"] = "drft"
	for _, part := range without {
		delete(in["body"].(map[string]any)["design"].(map[string]any), part)
	}
	raw, _ := json.Marshal(in)
	d, err := s.Create(ctx, raw, "")
	if err != nil {
		t.Fatal(err)
	}
	return d.ID()
}

// withoutSection drops an H2 section, heading and text.
func withoutSection(t *testing.T, content, heading string) string {
	t.Helper()
	sec, ok := markdown.FindSection(content, heading)
	if !ok {
		t.Fatalf("no %q section in %q", heading, content)
	}
	lines := strings.Split(content, "\n")
	return strings.Join(slices.Delete(lines, sec.Start, sec.End), "\n")
}

// TestRequiredPartsHaveHeadings: what the creation schema requires of a
// design is what validation looks for, under the headings the template writes.
func TestRequiredPartsHaveHeadings(t *testing.T) {
	s, _, _ := newService(t)
	required := s.validator.RequiredParts("dsgn")
	if len(required) != len(designParts) {
		t.Errorf("required parts of a dsgn plan = %v", required)
	}
	for _, part := range required {
		if h := s.kind.PartHeadings[part]; h == "" || h != designParts[part] {
			t.Errorf("part %q has the heading %q, want %q", part, h, designParts[part])
		}
	}
	d := create(t, s, "create-dsgn.json")
	if rep, err := s.Validate(ctx, d.ID()); err != nil || !rep.Valid {
		t.Errorf("a created design does not validate: %+v %v", rep, err)
	}
}

func TestDesignWithoutARequiredPart(t *testing.T) {
	for part, heading := range designParts {
		t.Run(part, func(t *testing.T) {
			s, _, _ := newService(t)
			named := func(problems []string) bool {
				return len(problems) == 1 && strings.Contains(problems[0], part) && strings.Contains(problems[0], `"## `+heading+`"`)
			}

			// The draft is valid as a draft, and cannot become a design.
			id := createDraft(t, s, part)
			if rep, err := s.Validate(ctx, id); err != nil || !rep.Valid {
				t.Errorf("a draft requires no part: %+v %v", rep, err)
			}
			_, set := s.SetType(ctx, id, "Design")
			_, patched := s.PatchFrontMatter(ctx, id, map[string]any{"type": "dsgn"}, true)
			for name, err := range map[string]error{"setType": set, "patchFrontMatter": patched} {
				if !IsKind(err, KindValidation) || !named(AsError(err).Problems) || !strings.Contains(AsError(err).Message, part) {
					t.Errorf("%s of a draft without %s: %v", name, part, err)
				}
			}
			if d, _ := s.Get(ctx, id); d.FrontMatter.Type != "drft" || !strings.Contains(d.Path, "-drft-") {
				t.Errorf("a refused type changed the plan: %s %s", d.FrontMatter.Type, d.Path)
			}

			// A design that loses the part through update is saved and does not validate.
			d := create(t, s, "create-dsgn.json")
			if _, err := s.Update(ctx, d.ID(), withoutSection(t, d.Content, heading)); err != nil {
				t.Fatal(err)
			}
			if rep, err := s.Validate(ctx, d.ID()); err != nil || rep.Valid || !named(rep.Problems) {
				t.Errorf("a design without %s: %+v %v", part, rep, err)
			}
			// It stays editable, and keeps its type.
			if _, err := s.SetPriority(ctx, d.ID(), "3"); err != nil {
				t.Errorf("setPriority: %v", err)
			}
			if _, err := s.PatchFrontMatter(ctx, d.ID(), map[string]any{"type": "dsgn", "milestone": "m"}, false); err != nil {
				t.Errorf("a patch that repeats the type: %v", err)
			}
		})
	}
}

func TestWholeDraftBecomesADesign(t *testing.T) {
	s, _, _ := newService(t)
	d, err := s.SetType(ctx, createDraft(t, s), "dsgn")
	if err != nil || d.FrontMatter.Type != "dsgn" {
		t.Fatalf("setType: %+v %v", d, err)
	}
	if _, err := s.PatchFrontMatter(ctx, createDraft(t, s), map[string]any{"type": "dsgn"}, false); err != nil {
		t.Errorf("patchFrontMatter: %v", err)
	}
	// Every missing part is named at once.
	_, err = s.SetType(ctx, createDraft(t, s, "decisions", "components", "testing", "scope"), "dsgn")
	if e := AsError(err); e == nil || len(e.Problems) != len(designParts) {
		t.Errorf("an empty draft: %v", err)
	}
}

// TestPartNeedsText: a heading alone is not a part.
func TestPartNeedsText(t *testing.T) {
	s, _, _ := newService(t)
	d := create(t, s, "create-dsgn.json")
	for name, c := range map[string]struct {
		section string
		has     bool
	}{
		"text":             {"## Testing\n\nUnit tests.\n", true},
		"other case":       {"## TESTING ##\n\nUnit tests.\n", true},
		"text below an H3": {"## Testing\n\n### Unit\n\nEach package.\n", true},
		"a code block":     {"## Testing\n\n```bash\n# all\n```\n", true},
		"CRLF":             {"## Testing\r\n\r\nUnit tests.\r\n", true},
		"nothing":          {"## Testing\n\n", false},
		"only headings":    {"## Testing\n\n### Unit\n", false},
		"only a rule":      {"## Testing\n\n---\n", false},
		"only a comment":   {"## Testing\n\n<!-- what is tested\nat which level -->\n", false},
		"an H3":            {"### Testing\n\nUnit tests.\n", false},
		"in a code block":  {"```\n## Testing\n\nUnit tests.\n```\n", false},
	} {
		content := strings.TrimRight(withoutSection(t, d.Content, "Testing"), "\n") + "\n\n" + c.section
		if _, err := s.Update(ctx, d.ID(), content); err != nil {
			t.Fatal(err)
		}
		if rep, err := s.Validate(ctx, d.ID()); err != nil || rep.Valid != c.has {
			t.Errorf("%s: %+v %v, want valid %v", name, rep, err, c.has)
		}
	}
}

// TestStoriesAndOtherPlansHaveNoRequiredParts: the rule is the design's.
func TestStoriesAndOtherPlansHaveNoRequiredParts(t *testing.T) {
	s, _, _ := newService(t)
	impl := create(t, s, "create-impl.json")
	if rep, err := s.Validate(ctx, impl.ID()); err != nil || !rep.Valid {
		t.Errorf("impl: %+v %v", rep, err)
	}
	if n := len(kind.Must(kind.Story).PartHeadings); n != 0 {
		t.Errorf("stories have %d part headings", n)
	}
	for _, typ := range config.Default().Stories.TypeNames() {
		if parts := s.palace.Stories().validator.RequiredParts(typ); len(parts) != 0 {
			t.Errorf("a %s story requires %v", typ, parts)
		}
	}
}
