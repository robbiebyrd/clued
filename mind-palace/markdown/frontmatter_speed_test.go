package markdown

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/robbiebyrd/clued/mind-palace/model"
)

// migratingParse is ParseFrontMatter's general path on its own: read the
// YAML into a node, move a legacy top-level plans list aside, encode what
// is left and decode that strictly.
func migratingParse(raw string) (model.FrontMatter, error) {
	var fm model.FrontMatter
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(raw), &doc); err != nil {
		return fm, fmt.Errorf("front matter: %w", err)
	}
	var legacy []model.Link
	if len(doc.Content) > 0 && doc.Content[0].Kind == yaml.MappingNode {
		m := doc.Content[0]
		for i := 0; i+1 < len(m.Content); i += 2 {
			if m.Content[i].Value == "plans" {
				if err := m.Content[i+1].Decode(&legacy); err != nil {
					return fm, fmt.Errorf("front matter: plans: %w", err)
				}
				m.Content = append(m.Content[:i], m.Content[i+2:]...)
				break
			}
		}
		if len(m.Content) > 0 {
			out, err := yaml.Marshal(&doc)
			if err != nil {
				return fm, fmt.Errorf("front matter: %w", err)
			}
			raw = string(out)
		} else {
			raw = ""
		}
	}
	dec := yaml.NewDecoder(strings.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(&fm); err != nil && !errors.Is(err, io.EOF) {
		return fm, fmt.Errorf("front matter: %w", err)
	}
	if len(legacy) > 0 {
		fm.SetPlanLinks(append(legacy, fm.PlanLinks()...))
	}
	return fm, nil
}

// repositoryFrontMatter is the front matter of every plan and story this
// repository holds.
func repositoryFrontMatter(t testing.TB) []string {
	t.Helper()
	var out []string
	for _, dir := range []string{"../../docs/plans", "../../docs/stories"} {
		paths, _ := filepath.Glob(filepath.Join(dir, "*.md"))
		for _, p := range paths {
			data, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			if raw, _, err := Split(string(data)); err == nil {
				out = append(out, raw)
			}
		}
	}
	if len(out) == 0 {
		t.Skip("no plan or story files")
	}
	return out
}

// TestParseFrontMatterAgreesWithTheMigratingParse pins that every front
// matter, with or without a legacy plans list, valid or not, parses to the
// same value and the same error as the general path gives.
func TestParseFrontMatterAgreesWithTheMigratingParse(t *testing.T) {
	cases := append(repositoryFrontMatter(t),
		"",
		"\n",
		"# only a comment\n",
		"id: 0001-abc\n",
		"just a scalar\n",
		"- a\n- b\n",
		"id: 0001-abc\nplans:\n  - [\"0002-bbb\", \"blocks\"]\n",
		"plans:\n  - [\"0002-bbb\", \"parent\"]\n",
		"plans: []\n",
		"plans:\n  - [\"\", \"parent\"]\n",
		"id: 0001-abc\nplanz: []\n",
		"id: 0001-abc\nid: 0002-abc\n",
		"id: &a 0001-abc\ntitle: *a\n",
		"id: 0001-abc\n---\nid: 0002-abc\n",
		"id: [unclosed\n",
		"order: nope\n",
		"tags: x\n",
		"progress:\n  \"1\":\n    status: complete\n",
		"links:\n  stories:\n    - [\"0055-xeo\", \"depends\"]\n",
		"links:\n  stories:\n    - [\"0055-xeo\"]\n",
		"title: !!str 12\n",
		"title: 12\n",
		"<<: {id: 0001-abc}\n",
	)
	for _, raw := range cases {
		got, gotErr := ParseFrontMatter(raw)
		want, wantErr := migratingParse(raw)
		if fmt.Sprint(gotErr) != fmt.Sprint(wantErr) || !reflect.DeepEqual(got, want) {
			t.Errorf("%q:\n got %+v, %v\nwant %+v, %v", raw, got, gotErr, want, wantErr)
		}
	}
}

func BenchmarkParseFrontMatter(b *testing.B) {
	raws := repositoryFrontMatter(b)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, raw := range raws {
			if _, err := ParseFrontMatter(raw); err != nil {
				b.Fatal(err)
			}
		}
	}
}

// TestParseFrontMatterWhereReEncodingChangedTheValue pins the two shapes
// where decoding front matter as written differs from the migrating path,
// whose yaml.v3 re-encoding changed the value: the value read is the one
// the YAML says.
func TestParseFrontMatterWhereReEncodingChangedTheValue(t *testing.T) {
	// A folded scalar keeps the line break before a more-indented line
	// (YAML 1.2, example 8.10); re-encoded it gained an empty line.
	folded := "title: >\n  a\n    b\n"
	if fm, err := ParseFrontMatter(folded); err != nil || fm.Title != "a\n  b\n" {
		t.Errorf("folded title = %q, %v; want %q", fm.Title, err, "a\n  b\n")
	}
	if fm, _ := migratingParse(folded); fm.Title != "a\n\n  b\n" {
		t.Errorf("the re-encoded folded title is now %q", fm.Title)
	}
	// An empty explicit key is a null key, which is ignored as "~:" is;
	// re-encoded it became the unknown string key "".
	for _, raw := range []string{"? \nid: 0001-abc\n", "~: \nid: 0001-abc\n"} {
		if fm, err := ParseFrontMatter(raw); err != nil || fm.ID != "0001-abc" {
			t.Errorf("%q: id %q, %v", raw, fm.ID, err)
		}
	}
	if _, err := migratingParse("? \nid: 0001-abc\n"); err == nil {
		t.Error("the re-encoded null key now decodes")
	}
}
