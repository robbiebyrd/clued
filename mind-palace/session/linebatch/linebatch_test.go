package linebatch

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

// request is the size of the body that carries the lines.
func request(t *testing.T, lines any) int {
	t.Helper()
	raw, err := json.Marshal(lines)
	if err != nil {
		t.Fatal(err)
	}
	return len(raw)
}

func text(seq, size int) session.TranscriptLine {
	return session.TranscriptLine{SessionID: "s1", Seq: seq, Line: map[string]any{"text": strings.Repeat("x", size)}}
}

// sized is a line of which n lines make a request of exactly size bytes.
func sized(t *testing.T, seq, size, n int) session.TranscriptLine {
	t.Helper()
	empty := request(t, []session.TranscriptLine{text(seq, 0)}) - 1
	return text(seq, (size-1)/n-empty)
}

func sizes[T any](batches [][]T) []int {
	out := []int{}
	for _, b := range batches {
		out = append(out, len(b))
	}
	return out
}

func TestSplit(t *testing.T) {
	small := func(n int) (out []session.TranscriptLine) {
		for i := range n {
			out = append(out, text(i, 1))
		}
		return out
	}
	third := sized(t, 0, MaxBytes, 3) // 3 divides MaxBytes-1
	more := third
	more.Line = map[string]any{"text": strings.Repeat("x", len(third.Line.(map[string]any)["text"].(string))+1)}
	above := text(1, MaxBytes)
	for _, c := range []struct {
		name  string
		lines []session.TranscriptLine
		want  []int
	}{
		{"nothing", nil, []int{}},
		{"the most lines", small(MaxLines), []int{MaxLines}},
		{"more lines", small(2*MaxLines + 1), []int{MaxLines, MaxLines, 1}},
		{"exactly the most bytes", []session.TranscriptLine{third, third, third}, []int{3}},
		{"one byte more", []session.TranscriptLine{third, third, more}, []int{2, 1}},
		{"a line above the limit", []session.TranscriptLine{text(0, 1), above, text(2, 1), text(3, 1)}, []int{1, 1, 2}},
		{"only a line above the limit", []session.TranscriptLine{above}, []int{1}},
		{"a line that is no JSON", []session.TranscriptLine{text(0, 1), {Line: func() {}}, text(2, 1)}, []int{1, 1, 1}},
	} {
		got := Split(c.lines)
		if !reflect.DeepEqual(sizes(got), c.want) {
			t.Errorf("%s: batches of %v lines, want %v", c.name, sizes(got), c.want)
		}
		n := 0
		for _, b := range got {
			for i := range b {
				if b[i].Seq != c.lines[n].Seq {
					t.Errorf("%s: line %d has moved", c.name, n)
				}
				n++
			}
		}
		if n != len(c.lines) {
			t.Errorf("%s: %d of %d lines", c.name, n, len(c.lines))
		}
	}
	if got := request(t, []session.TranscriptLine{third, third, third}); got != MaxBytes {
		t.Errorf("the request of exactly the most bytes has %d, want %d", got, MaxBytes)
	}

	// The original text counts, and subagent lines are cut the same way.
	sub := session.SubagentLine{SessionID: "s1", SubagentID: "a", Line: "x", Original: strings.Repeat("x", MaxBytes/2)}
	if got := sizes(Split([]session.SubagentLine{sub, sub, sub})); !reflect.DeepEqual(got, []int{1, 1, 1}) {
		t.Errorf("subagent lines with originals: batches of %v", got)
	}
}

// HTML grows when it is encoded: each angle bracket and ampersand takes six
// bytes, once in the line and once in its original.
func TestTrimOfHTML(t *testing.T) {
	const tag = "<b>&amp;</b>  " // 14 bytes, 39 encoded
	line := func(n int) session.TranscriptLine {
		html := strings.Repeat(tag, n)
		return session.TranscriptLine{SessionID: "s1", Agent: session.AgentCodex, Cwd: "/work", Line: html, Original: `"` + html + `"`, OriginalBytes: 7}
	}
	size := func(n int) int { return request(t, []session.TranscriptLine{line(n)}) }
	n := (MaxOriginalRequest - size(0)) / (size(1) - size(0))
	if raw := len(tag) * n; raw > MaxOriginalRequest/5 || size(n) > MaxOriginalRequest || size(n+1) <= MaxOriginalRequest {
		t.Fatalf("%d tags are %d bytes, %d as a request and %d with one more: not at the limit", n, raw, size(n), size(n+1))
	}
	if got := Trim(line(n)); !reflect.DeepEqual(got, line(n)) {
		t.Error("a line below the limit was changed")
	}
	above := line(n + 1)
	want := above
	want.Original, want.OriginalBytes = "", 0
	if got := Trim(above); !reflect.DeepEqual(got, want) {
		t.Errorf("a line above the limit keeps %d bytes of original, want the line alone", len(got.Original))
	}
	if above.Original == "" {
		t.Error("the caller's line was changed")
	}

	sub := session.SubagentLine{SessionID: "s1", SubagentID: "a", Line: above.Line, Original: above.Original, OriginalBytes: 7}
	if got := Trim(sub); got.Original != "" || got.OriginalBytes != 0 || got.Line != sub.Line {
		t.Error("a subagent line above the limit keeps its original")
	}

	// Without an original there is nothing to leave out.
	if huge := (session.TranscriptLine{Line: strings.Repeat("x", MaxOriginalRequest)}); !reflect.DeepEqual(Trim(huge), huge) {
		t.Error("a line without an original was changed")
	}
}

func TestTooLong(t *testing.T) {
	fits := sized(t, 0, MaxRequest, 1)
	if got := request(t, []session.TranscriptLine{fits}); got != MaxRequest {
		t.Fatalf("the request has %d bytes, want %d", got, MaxRequest)
	}
	if TooLong(fits) {
		t.Error("a line of exactly the longest request is too long")
	}
	if !TooLong(sized(t, 0, MaxRequest+1, 1)) {
		t.Error("a line one byte above it is not")
	}
	if !TooLong(session.SubagentLine{Line: strings.Repeat("x", MaxRequest)}) {
		t.Error("a long subagent line is not")
	}
	if TooLong(session.SubagentLine{Line: func() {}}) {
		t.Error("a line that is no JSON is too long")
	}
}

func TestHalve(t *testing.T) {
	same := []session.TranscriptLine{text(0, 9), text(1, 9), text(2, 9), text(3, 9), text(4, 9)}
	long := text(9, 1000)
	none := session.TranscriptLine{Line: func() {}}
	for _, c := range []struct {
		name  string
		lines []session.TranscriptLine
		first int
	}{
		{"two lines", same[:2], 1},
		{"an even number of the same size", same[:4], 2},
		{"an odd number of the same size", same, 2},
		{"a long line first", []session.TranscriptLine{long, same[0], same[1]}, 1},
		{"a long line in the middle", []session.TranscriptLine{same[0], same[1], long, same[2]}, 2},
		{"a long line last", []session.TranscriptLine{same[0], same[1], same[2], long}, 3},
		{"lines that are no JSON", []session.TranscriptLine{none, none, none}, 2},
	} {
		first, second := Halve(c.lines)
		if len(first) != c.first || !reflect.DeepEqual(sizes([][]session.TranscriptLine{first, second}), []int{c.first, len(c.lines) - c.first}) {
			t.Errorf("%s: parts of %d and %d lines, want %d in the first", c.name, len(first), len(second), c.first)
		}
	}
}
