package events

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// protocolPath is the protocol reference, relative to this package.
var protocolPath = filepath.Join("..", "..", "PROTOCOL.md")

// Markers around the catalogue table of PROTOCOL.md section 7.15.
const (
	catalogueBegin = "<!-- events-catalogue:begin -->"
	catalogueEnd   = "<!-- events-catalogue:end -->"
)

// The catalogue table of PROTOCOL.md lists exactly the registered types, in
// Types order, each with its topic (marked high volume when it is), a
// subject, a payload tier and the link to its schema.
func TestProtocolCatalogueListsEveryType(t *testing.T) {
	raw, err := os.ReadFile(protocolPath)
	if err != nil {
		t.Fatal(err)
	}
	doc := string(raw)
	b, e := strings.Index(doc, catalogueBegin), strings.Index(doc, catalogueEnd)
	if b < 0 || e < b {
		t.Fatalf("PROTOCOL.md has no %s … %s block", catalogueBegin, catalogueEnd)
	}
	var rows [][]string
	for _, line := range strings.Split(doc[b+len(catalogueBegin):e], "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "| `") {
			continue
		}
		cells := strings.Split(strings.Trim(line, "|"), " | ")
		for i := range cells {
			cells[i] = strings.TrimSpace(cells[i])
		}
		rows = append(rows, cells)
	}
	types := Types()
	if len(rows) != len(types) {
		t.Fatalf("the table has %d rows, the catalogue %d types", len(rows), len(types))
	}
	for i, ti := range types {
		r := rows[i]
		if len(r) != 5 {
			t.Errorf("row %d has %d cells: %q", i, len(r), r)
			continue
		}
		short := Short(ti.Type)
		topic := "`" + ti.Topic + "`"
		if ti.HighVolume {
			topic += " (high volume)"
		}
		schema := "[schema](mind-palace/events/schemas/v1/" + short + ".json)"
		switch {
		case r[0] != "`"+short+"`":
			t.Errorf("row %d: type %s, want `%s`", i, r[0], short)
		case r[1] != topic:
			t.Errorf("%s: topic %q, want %q", short, r[1], topic)
		case r[2] == "":
			t.Errorf("%s: no subject", short)
		case !strings.HasPrefix(r[3], "full") && !strings.HasPrefix(r[3], "notice"):
			t.Errorf("%s: payload %q", short, r[3])
		case r[4] != schema:
			t.Errorf("%s: schema %q, want %q", short, r[4], schema)
		}
		if _, err := os.Stat(filepath.Join("..", "..", strings.TrimSuffix(strings.TrimPrefix(r[4], "[schema]("), ")"))); err != nil {
			t.Errorf("%s: schema link: %v", short, err)
		}
	}
}
