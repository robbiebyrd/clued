// Package agenthooktest is the conformance suite every agenthook.Adapter
// must pass: golden events for recorded payloads and golden replies.
package agenthooktest

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
)

// Suite names an adapter and the folder of its goldens: payloads/*.json
// (recorded input), events/<name>.json (the decoded event, Raw omitted) and
// replies/<case>.json ({"payload": name, "response": {...}, "want": "<bytes>"}).
type Suite struct {
	Adapter agenthook.Adapter
	Dir     string
	Update  bool // rewrite the goldens instead of comparing
}

type replyCase struct {
	Payload  string             `json:"payload"`
	Response agenthook.Response `json:"response"`
	Want     string             `json:"want"`
}

// Now is the fixed time every payload is decoded at.
var Now = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

// Check runs the suite.
func Check(t *testing.T, s Suite) {
	t.Helper()
	payloads, err := filepath.Glob(filepath.Join(s.Dir, "payloads", "*.json"))
	if err != nil || len(payloads) == 0 {
		t.Fatalf("no payloads under %s (%v)", s.Dir, err)
	}
	events := map[string]*agenthook.Event{}
	for _, p := range payloads {
		name := strings.TrimSuffix(filepath.Base(p), ".json")
		t.Run("decode/"+name, func(t *testing.T) {
			raw, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			ev, err := s.Adapter.Decode(raw, Now)
			if err != nil {
				t.Fatalf("Decode: %v", err)
			}
			events[name] = ev
			got := golden(t, ev)
			gp := filepath.Join(s.Dir, "events", name+".json")
			if s.Update {
				if err := os.MkdirAll(filepath.Dir(gp), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(gp, got, 0o644); err != nil {
					t.Fatal(err)
				}
			} else {
				want, err := os.ReadFile(gp)
				if err != nil {
					t.Fatalf("golden: %v (run with -update)", err)
				}
				if !bytes.Equal(want, got) {
					t.Fatalf("event differs from %s:\n got %s\nwant %s", gp, got, want)
				}
			}
			again, err := s.Adapter.Decode(ev.Raw, Now)
			if err != nil || !reflect.DeepEqual(ev, again) {
				t.Fatalf("re-decoding Raw gave a different event (err %v)", err)
			}
		})
	}
	replies, _ := filepath.Glob(filepath.Join(s.Dir, "replies", "*.json"))
	for _, rp := range replies {
		name := strings.TrimSuffix(filepath.Base(rp), ".json")
		t.Run("encode/"+name, func(t *testing.T) {
			b, err := os.ReadFile(rp)
			if err != nil {
				t.Fatal(err)
			}
			var c replyCase
			if err := json.Unmarshal(b, &c); err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(filepath.Join(s.Dir, "payloads", c.Payload+".json"))
			if err != nil {
				t.Fatal(err)
			}
			ev, err := s.Adapter.Decode(raw, Now)
			if err != nil {
				t.Fatal(err)
			}
			got, err := s.Adapter.Encode(ev, c.Response)
			if err != nil {
				t.Fatalf("Encode: %v", err)
			}
			if s.Update {
				c.Want = string(got)
				out, _ := json.MarshalIndent(c, "", "  ")
				if err := os.WriteFile(rp, append(out, '\n'), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			if string(got) != c.Want {
				t.Fatalf("reply = %q, want %q", got, c.Want)
			}
		})
	}
}

func golden(t *testing.T, ev *agenthook.Event) []byte {
	t.Helper()
	cp := *ev
	cp.Raw = nil
	b, err := json.MarshalIndent(cp, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return append(b, '\n')
}
