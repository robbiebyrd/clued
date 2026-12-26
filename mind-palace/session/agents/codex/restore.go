package codex

import (
	"errors"
	"math"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

// Base is where a file goes on from another one (history_base): a fork from
// its parent's, and a thread after a revert from its own earlier file. Codex
// reads the first EndByte bytes of that file before this one.
type Base struct {
	ThreadID string
	EndByte  int64
	// EndOrdinal is the ordinal after that of the last line before EndByte, -1
	// when the file does not say it.
	EndOrdinal int64
}

// FirstLine is what the first line of a rollout says of it. base is nil for a
// file that holds its whole history.
func FirstLine(text string) (m Meta, base *Base, err error) {
	line, _ := decodeLine(text).(map[string]any)
	m, ok := metaOf(line)
	if !ok {
		return m, nil, errors.New("its first line is no session_meta with a usable id and a folder")
	}
	v := session.Doc(line).Map("payload")["history_base"]
	if v == nil {
		return m, nil, nil
	}
	of, _ := v.(map[string]any)
	base = &Base{EndOrdinal: -1}
	base.ThreadID, _ = of["thread_id"].(string)
	end, ok := whole(of["end_byte_offset"])
	if !ok || !plainName(base.ThreadID) {
		return m, nil, errors.New("its history_base does not name a thread and an offset")
	}
	base.EndByte = end
	if n, ok := whole(of["end_ordinal_exclusive"]); ok {
		base.EndOrdinal = n
	}
	return m, base, nil
}

// EndsBase reports whether the line that ends at the byte end of a file is the
// last one that a file with this base goes on from. sure is false when no
// ordinal confirms it.
func (b *Base) EndsBase(end int64, text string) (ends, sure bool) {
	if end != b.EndByte {
		return false, false
	}
	line, _ := decodeLine(text).(map[string]any)
	n, has := whole(line["ordinal"])
	if !has || b.EndOrdinal < 0 {
		return true, false
	}
	return n == b.EndOrdinal-1, true
}

// whole is a whole number of decoded JSON, from 0.
func whole(v any) (int64, bool) {
	n, ok := v.(float64)
	return int64(n), ok && n >= 0 && n < 1<<53 && n == math.Trunc(n)
}

// Begins reports whether a line of a file is the first one of another file of
// the same thread, m being what the first line of the file says.
func (m Meta) Begins(text string) bool {
	line, _ := decodeLine(text).(map[string]any)
	other, ok := metaOf(line)
	return ok && other.ThreadID == m.ThreadID && other.Created != m.Created
}

// Masked reports whether a stored text has a mark of package redact.
func Masked(text string) bool { return mask.MatchString(text) }

// IsHead reports whether head, of a session's list of files, is the hash of
// this first line; comparable is false for a head that is masked.
func IsHead(head, text string) (same, comparable bool) {
	return head == hash([]byte(text)), isHash(head)
}

// LineTime is when Codex wrote a line, zero when it does not say so.
func LineTime(text string) time.Time { return Line{Value: decodeLine(text)}.Time() }
