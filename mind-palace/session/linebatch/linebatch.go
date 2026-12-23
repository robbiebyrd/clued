// Package linebatch cuts the lines of a transcript into the batches that a
// store or a server takes, and says what to leave out of a line for that.
package linebatch

import (
	"encoding/json"
	"errors"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

const (
	// MaxLines is the most lines of one batch, as many as a server takes.
	MaxLines = 500
	// MaxBytes is the most bytes of one batch as the JSON of a request. Only
	// a line that is longer by itself makes a larger one.
	MaxBytes = 4 << 20
	// MaxOriginalRequest is the largest request, in bytes of JSON, that a
	// line is sent in together with its original text.
	MaxOriginalRequest = 12 << 20
	// MaxRequest is the largest request a server takes, in bytes: its
	// sessionapi.DefaultMaxBody.
	MaxRequest = 16 << 20
)

// Split cuts lines into batches of at most MaxLines and MaxBytes, in order. A
// line above MaxBytes goes alone, and so does one that has no JSON, so that
// only it fails.
func Split[T session.TranscriptLine | session.SubagentLine](lines []T) [][]T {
	var out [][]T
	start, size := 0, 1 // the bracket that opens the array
	for i, l := range lines {
		n := MaxBytes
		if raw, err := json.Marshal(l); err == nil {
			n = len(raw) + 1 // the comma, or the closing bracket
		}
		if i > start && (i-start == MaxLines || size+n > MaxBytes) {
			out = append(out, lines[start:i:i])
			start, size = i, 1
		}
		size += n
	}
	if start < len(lines) {
		out = append(out, lines[start:])
	}
	return out
}

// Halve cuts lines, at least two, into two parts of about the same number of
// bytes as the JSON of a request, in order. A part has at least one line, so
// one that is longer than all others together stands alone after two cuts.
func Halve[T session.TranscriptLine | session.SubagentLine](lines []T) (first, second []T) {
	sizes, total := make([]int, len(lines)), 0
	for i, l := range lines {
		raw, _ := json.Marshal(l) // one that has no JSON counts as empty
		sizes[i] = len(raw)
		total += len(raw)
	}
	cut, size := 1, sizes[0]
	for cut < len(lines)-1 && 2*(size+sizes[cut]) <= total {
		size += sizes[cut]
		cut++
	}
	return lines[:cut:cut], lines[cut:]
}

// Trim is line without its original text when the request for it alone would
// pass MaxOriginalRequest.
func Trim[T session.TranscriptLine | session.SubagentLine](line T) T {
	original, length := originalOf(&line)
	if *original == "" {
		return line
	}
	if raw, err := json.Marshal(line); err == nil && len(raw)+len("[]") > MaxOriginalRequest {
		*original, *length = "", 0
	}
	return line
}

// TooLong reports whether no server takes the line, because the request for it
// alone would pass MaxRequest.
func TooLong[T session.TranscriptLine | session.SubagentLine](line T) bool {
	raw, err := json.Marshal(line)
	return err == nil && len(raw)+len("[]") > MaxRequest
}

func originalOf[T session.TranscriptLine | session.SubagentLine](line *T) (original *string, length *int) {
	switch l := any(line).(type) {
	case *session.TranscriptLine:
		return &l.Original, &l.OriginalBytes
	case *session.SubagentLine:
		return &l.Original, &l.OriginalBytes
	}
	panic("unreachable: a line is one of the two")
}

// Refused separates the lines a write names as too large from a failure:
// seqs are their numbers, and rest is nil, when err is a
// session.LinesTooLarge; rest is err otherwise.
func Refused(err error) (seqs []int, rest error) {
	var named session.LinesTooLarge
	if errors.As(err, &named) {
		return named.Seqs, nil
	}
	return nil, err
}
