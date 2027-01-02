package tail

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

// sessionOfNames is a session with a transcript and one of a subagent, and the files of a pass.
type sessionOfNames struct {
	t     *testing.T
	dir   string
	names *Names
	files []string // the keys
}

func newSessionOfNames(t *testing.T) *sessionOfNames {
	s := &sessionOfNames{t: t, dir: t.TempDir(), names: &Names{}}
	s.write("main.jsonl", "")
	s.write("subagents/agent-a1.jsonl", "")
	return s
}

func (s *sessionOfNames) path(name string) string {
	return filepath.Join(s.dir, filepath.FromSlash(name))
}

func (s *sessionOfNames) write(name, text string) {
	s.t.Helper()
	if err := os.MkdirAll(filepath.Dir(s.path(name)), 0o755); err != nil {
		s.t.Fatal(err)
	}
	if err := os.WriteFile(s.path(name), []byte(text), 0o600); err != nil {
		s.t.Fatal(err)
	}
}

func (s *sessionOfNames) add(name, text string) {
	s.t.Helper()
	f, err := os.OpenFile(s.path(name), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		s.t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(text); err != nil {
		s.t.Fatal(err)
	}
}

// pass is a mirror that looks with names.
func (s *sessionOfNames) pass(ctx context.Context, names *Names) *mirror {
	s.t.Helper()
	own := session.Store(memsession.New())
	stores := func(context.Context, string) (session.Store, error) { return own, nil }
	folders := &Folders{Main: NewRouter(own, stores, s.path("main.jsonl"), 0), Sent: 1 << 40, Moved: new(bool), Stores: stores, Names: names}
	m := &mirror{ctx: ctx, store: own, folders: folders, sessionDir: s.dir, next: map[string]FileStamp{"subagents/agent-a1.jsonl": {Offset: 1 << 40}}}
	for _, key := range s.files {
		m.changed = append(m.changed, changedFile{key: key, path: s.path(key)})
	}
	return m
}

// lines is the offsets of the lines for each file, with the path and the line.
func (s *sessionOfNames) lines(names *Names) map[string]string {
	s.t.Helper()
	m, out := s.pass(s.t.Context(), names), map[string]string{}
	for _, key := range s.files {
		of, err := m.linesOf(key, "")
		if err != nil {
			s.t.Fatalf("%s: %v", key, err)
		}
		var lines []string // their order says nothing
		for _, l := range of.lines {
			raw, _ := json.Marshal(l.line)
			lines = append(lines, fmt.Sprintf("%s %d %v %s\n", filepath.Base(l.path), l.offset, l.stored, raw))
		}
		slices.Sort(lines)
		out[key] = fmt.Sprintf("%sdue %v unread %v", strings.Join(lines, ""), of.due, of.unread)
	}
	return out
}

// reread is names as the next hook reads it from the state.
func reread(t *testing.T, names *Names) *Names {
	t.Helper()
	raw, err := json.Marshal(names)
	if err != nil {
		t.Fatal(err)
	}
	var next Names
	if err := json.Unmarshal(raw, &next); err != nil {
		t.Fatal(err)
	}
	return &next
}

// Whatever was read before, and with which files, a pass finds what one from the start does.
func TestTheLinesOfAFileAreThoseOfALookFromTheStart(t *testing.T) {
	for seed := range uint64(30) {
		r := rand.New(rand.NewPCG(seed, 1))
		s := newSessionOfNames(t)
		call := func() string { return fmt.Sprint("toolu_", r.IntN(12)) }
		some := []func() string{
			func() string { return `{"type":"assistant","id":"` + call() + `"}` },
			func() string { return `{"type":"user","message":{"tool_use_id":"` + call() + `"}}` },
			func() string { return `{"type":"progress","tool_use_id":"` + call() + `"}` },
			func() string { return `{"at":"/p/tool-results/` + fmt.Sprint("r", r.IntN(6)) + `.txt"}` },
			func() string { return `{"backupFileName":"` + fmt.Sprint("f", r.IntN(6)) + `@v1"}` },
			func() string { return `{"text":"` + strings.Repeat("x", r.IntN(3000)) + `"}` },
		}
		open := map[string]string{}
		for step := range 12 {
			for range r.IntN(6) {
				name := []string{"main.jsonl", "subagents/agent-a1.jsonl"}[r.IntN(2)]
				line := some[r.IntN(len(some))]() + "\n"
				text := open[name] + line
				if open[name] = ""; r.IntN(4) == 0 { // the end of the line comes later
					cut := r.IntN(len(line))
					text, open[name] = text[:len(text)-len(line)+cut], line[cut:]
				}
				s.add(name, text)
			}
			if r.IntN(10) == 0 {
				s.write("main.jsonl", `{"type":"user","tool_use_id":"`+call()+`"}`+"\n")
				delete(open, "main.jsonl")
			}
			s.files = nil
			for i := range 12 {
				if r.IntN(3) == 0 {
					s.files = append(s.files, fmt.Sprintf("tool-results/toolu_%d.txt", i), fmt.Sprintf("tool-results/r%d.txt", i), fmt.Sprintf("file-history/f%d@v1", i))
				}
			}
			s.names = reread(t, s.names)
			if got, want := s.lines(s.names), s.lines(&Names{}); !reflect.DeepEqual(got, want) {
				t.Fatalf("seed %d, step %d:\n%v\nwant\n%v", seed, step, got, want)
			}
		}
	}
}

func TestAPassReadsOnlyWhatIsNew(t *testing.T) {
	filler := strings.Repeat(`{"type":"user","text":"`+strings.Repeat("x", 1000)+`"}`+"\n", 5)
	decoy := `{"cwd":"/b","at":"/p/tool-results/late.txt"}` + "\n"
	blank := `{"at":"` + strings.Repeat(" ", len(decoy)-len(`{"at":""}`+"\n")) + `"}` + "\n"
	s := newSessionOfNames(t)
	s.write("main.jsonl", filler+blank+filler)
	s.files = []string{"tool-results/first.txt"}
	s.lines(s.names)
	// Nobody rewrites a transcript like this. It shows what is read.
	s.write("main.jsonl", filler+decoy+filler)
	s.add("main.jsonl", `{"cwd":"/own","at":"/p/tool-results/late.txt"}`+"\n")
	s.files = []string{"tool-results/late.txt"}
	if got := s.lines(reread(t, s.names))[s.files[0]]; strings.Contains(got, "/b") || !strings.Contains(got, "/own") {
		t.Errorf("lines = %s, want only the new one", got)
	}
}

// What does not fit the transcripts costs one look from the start.
func TestNamesOfOtherTranscriptsStartAgain(t *testing.T) {
	line := `{"at":"/p/tool-results/a.txt"}` + "\n"
	filler := strings.Repeat(`{"type":"user"}`+"\n", 300)
	before := func(t *testing.T) *sessionOfNames {
		s := newSessionOfNames(t)
		s.write("main.jsonl", filler+line)
		s.files = []string{"tool-results/a.txt"}
		s.lines(s.names)
		return s
	}
	for name, change := range map[string]func(s *sessionOfNames){
		"it shrank":                      func(s *sessionOfNames) { s.write("main.jsonl", line) },
		"it was replaced":                func(s *sessionOfNames) { s.write("main.jsonl", strings.ReplaceAll(filler, "user", "none")+line+filler) },
		"another line is at the offset":  func(s *sessionOfNames) { s.names.Found["a.txt"].Lines[0].At = 0 },
		"the offset is none":             func(s *sessionOfNames) { s.names.Found["a.txt"].Lines[0].At = -7 },
		"the offset is beyond the end":   func(s *sessionOfNames) { s.names.Found["a.txt"].Lines[0].At = 1 << 40 },
		"it is read to before the start": func(s *sessionOfNames) { s.names.Read[""] = readTo{To: -5, Mark: "x"} },
		"a subagent's is gone": func(s *sessionOfNames) {
			s.names.Read["subagents/gone.jsonl"] = readTo{To: 5}
			s.names.Found["a.txt"].Lines = append(s.names.Found["a.txt"].Lines, foundLine{In: "subagents/gone.jsonl", At: 3})
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := before(t)
			change(s)
			if got, want := s.lines(s.names), s.lines(&Names{}); !reflect.DeepEqual(got, want) || strings.Count(want[s.files[0]], "main.jsonl") != 1 {
				t.Errorf("lines = %v, want %v", got, want)
			}
		})
	}
	for _, raw := range []string{`7`, `{"read":7}`, `{"found":{"a.txt":null}}`, `{"read":{"":{"to":"x"}},"found":{"a.txt":{}}}`} {
		s := before(t)
		var names Names
		if err := json.Unmarshal([]byte(raw), &names); err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		if got, want := s.lines(&names), s.lines(&Names{}); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: lines = %v, want %v", raw, got, want)
		}
	}
}

// A hook that runs out of time leaves the next one less to read.
func TestALookThatIsCutOffGoesOn(t *testing.T) {
	s := newSessionOfNames(t)
	s.write("main.jsonl", strings.Repeat(`{"text":"`+strings.Repeat("x", 100_000)+`"}`+"\n", 50)+`{"at":"/p/tool-results/a.txt"}`+"\n")
	s.files = []string{"tool-results/a.txt"}
	runs := 0
	for at := int64(0); ; runs++ {
		ctx, cancel := context.WithCancel(t.Context())
		m := s.pass(ctx, s.names)
		m.folders.Kept = cancel // after one block
		_, err := m.linesOf(s.files[0], "")
		cancel()
		to := s.names.Read[""].To
		if to <= at && runs < 4 {
			t.Fatalf("run %d got from %d to %d", runs, at, to)
		}
		if at = to; runs >= 4 {
			break
		}
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("run %d: %v", runs, err)
		}
		s.names = reread(t, s.names)
	}
	if got := s.lines(s.names)[s.files[0]]; !strings.Contains(got, "a.txt") {
		t.Errorf("lines = %s", got)
	}
}

func TestTheNamesThatAreKeptAreBounded(t *testing.T) {
	var calls, results strings.Builder
	for i := range 9 * maxNamed {
		fmt.Fprintf(&calls, `{"type":"assistant","id":"toolu_%d"}`+"\n", i)
		fmt.Fprintf(&results, `{"type":"user","tool_use_id":"toolu_%d"}`+"\n", i)
	}
	first, last := "tool-results/toolu_0.txt", fmt.Sprintf("tool-results/toolu_%d.txt", 9*maxNamed-1)
	t.Run("calls that ended", func(t *testing.T) {
		s := newSessionOfNames(t)
		s.write("main.jsonl", calls.String())
		s.add("main.jsonl", results.String())
		s.files = []string{first}
		if got := s.lines(s.names)[first]; strings.Count(got, "\n") != 2 {
			t.Errorf("a file of this pass has the lines %q", got)
		}
	})
	t.Run("calls that did not", func(t *testing.T) {
		s := newSessionOfNames(t)
		s.write("main.jsonl", calls.String())
		s.files = []string{"tool-results/other.txt"}
		s.lines(s.names)
		s.add("main.jsonl", `{"type":"user","text":"`+strings.Repeat("x", 2<<20)+`"}`+"\n")
		s.lines(s.names)
		if n := len(s.names.Found); n >= 4*maxNamed {
			t.Errorf("%d names are kept", n)
		}
		s.add("main.jsonl", results.String())
		s.files = []string{first, last}
		got := s.lines(reread(t, s.names))
		if !strings.HasSuffix(got[first], "due false unread true") {
			t.Errorf("a call that was let go has the lines %q, want it told that one can be missing", got[first])
		}
		if !strings.HasSuffix(got[last], "due false unread false") || strings.Count(got[last], "\n") != 2 {
			t.Errorf("a call that was kept has the lines %q", got[last])
		}
	})
}

func TestTopTypeIsThatOfTheDecodedLine(t *testing.T) {
	for _, line := range []string{
		`{"type":"user"}`, `{"message":{"type":"other"},"type":"user","x":[{"type":"no"}]}`, `{"a":"type","type":"user"}`,
		`{"a":"\"type\":\"x\"","type" : "user"}`, `{"a":["type","b"],"type":"user","c":"\\"}`, `{"message":{"type":"user"}}`,
		`{"type":["user"]}`, `{"type":{"type":"user"}}`, `{"type":null}`, `{}`, `{"b":1,"type":"assistant","c":[1,2,{"d":"e"}]}`,
		`{"typewriter":"user"}`, `["type","user"]`, `{"x":1.5,"type":"user"}`, `{"a":{"b":[]},"c":{},"type":"progress"}`,
	} {
		want := ""
		if fields, is := DecodeLine(line).(map[string]any); is {
			want, _ = fields["type"].(string)
		}
		if got := topType([]byte(line)); got != want {
			t.Errorf("topType(%s) = %q, want %q", line, got, want)
		}
	}
	for _, line := range []string{``, `{`, `{"`, `{"type`, `{"type":"`, `{"type":"user\`, `}`, `"`} {
		_ = topType([]byte(line)) // it does not fail
	}
}
