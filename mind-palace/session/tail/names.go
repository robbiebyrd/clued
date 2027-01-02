package tail

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	runes "unicode/utf8"
)

// Names is what the transcripts of a session say of its files, by the names that
// namesIn visits. It is kept between the passes, so that one reads only what was written
// since. It has no text of a line, only where that is; the line is read again for a file.
// The zero value has nothing read.
//
// Each name that is found is kept, since the file can come later. Of those that no file
// of the pass has, only the newest stay (maxNamed). A file whose name was let go is one that no
// line names: where the session has moved it goes to the store for what no folder can be
// told for.
type Names struct {
	Read  map[string]readTo     `json:"read,omitempty"` // by the transcript: "" for the session's own, else its key
	Found map[string]*foundName `json:"found,omitempty"`
	// Lost says that a call was let go of which the result can still come.
	Lost bool `json:"lost,omitempty"`
	next int64
}

// readTo is how far a transcript was read, to the end of a line.
type readTo struct {
	To int64 `json:"to"`
	// Mark is of what is before To (markOf): it tells a transcript that was replaced.
	Mark string `json:"mark"`
}

// foundName is the lines that have a name.
type foundName struct {
	Lines []foundLine `json:"lines"`
	// Last grows with each line that is found, over all names.
	Last int64 `json:"last"`
	// Part says that an earlier line can have been let go (Names.Lost).
	Part bool `json:"part,omitempty"`
}

// foundLine is the line at the offset At of a transcript: the first there that has the
// name, or the first with the result of the call.
type foundLine struct {
	In     string `json:"in,omitempty"`
	At     int64  `json:"at"`
	Result bool   `json:"result,omitempty"`
}

// maxNamed is how many names without a file are kept of each kind: calls without a
// result, whose file can still come, and the others, whose file is written before the line.
const maxNamed = 500

// maxFileName is the longest name that a file can have.
const maxFileName = 255

// UnmarshalJSON takes what cannot be read for nothing read, so that it costs one look from
// the start and not the rest of the state.
func (n *Names) UnmarshalJSON(data []byte) error {
	type plain Names
	var p plain
	if json.Unmarshal(data, &p) != nil {
		p = plain{}
	}
	*n = Names(p)
	maps.DeleteFunc(n.Found, func(_ string, f *foundName) bool { return f == nil })
	for _, f := range n.Found {
		n.next = max(n.next, f.Last)
	}
	return nil
}

// forget drops what was read of a transcript.
func (n *Names) forget(key string) {
	delete(n.Read, key)
	for name, f := range n.Found {
		f.Lines = slices.DeleteFunc(f.Lines, func(l foundLine) bool { return l.In == key })
		if len(f.Lines) == 0 {
			delete(n.Found, name)
		}
	}
}

// readOn reads what was written to the transcript t since the last time, and what is kept
// of it is told to kept after each block. wanted is the names of this pass. The last line
// goes to rest when it is not complete: it is read again the next time.
func (n *Names) readOn(ctx context.Context, key string, t transcript, wanted func(name string) bool, rest func(name string, l lineAt), kept func()) error {
	from := n.Read[key]
	if from != (readTo{}) {
		if mark, err := markOf(t.path, from.To); err != nil || mark != from.Mark {
			n.forget(key)
			from = readTo{}
		}
	}
	return eachBlock(ctx, t.path, from.To, func(block []byte, offset int64, whole bool) {
		lines := linesWithNames(block)
		if !whole {
			for _, l := range lines {
				if wanted(l.name) && !n.Found[l.name].has(key, l.result) {
					rest(l.name, lineAt{path: t.path, line: DecodeLine(string(l.text)), result: l.result})
				}
			}
			return
		}
		for _, l := range lines {
			if len(l.name) <= maxFileName && runes.ValidString(l.name) && !strings.ContainsAny(l.name, "/\\\n") {
				n.add(l.name, foundLine{In: key, At: offset + int64(l.at), Result: l.result})
			}
		}
		if n.Read == nil {
			n.Read = map[string]readTo{}
		}
		to := offset + int64(len(block))
		mark, err := markOf(t.path, to)
		if err != nil { // it is read from the start the next time
			mark = ""
		}
		n.Read[key] = readTo{To: to, Mark: mark}
		n.trim(wanted)
		kept()
	})
}

// add keeps l when it is the first line of its transcript with the name, or the first
// there with the result.
func (n *Names) add(name string, l foundLine) {
	f := n.Found[name]
	if f == nil {
		_, call := callID(name)
		f = &foundName{Part: n.Lost && call && l.Result}
		if n.Found == nil {
			n.Found = map[string]*foundName{}
		}
		n.Found[name] = f
	}
	if f.has(l.In, l.Result) {
		return
	}
	n.next++
	f.Lines, f.Last = append(f.Lines, l), n.next
}

// has reports whether f needs no other line of the transcript in: it has one, and with
// result one that has the result.
func (f *foundName) has(in string, result bool) bool {
	return f != nil && slices.ContainsFunc(f.Lines, func(l foundLine) bool { return l.In == in && (l.Result || !result) })
}

// hasResult reports whether a line with the result of the call was found.
func (f *foundName) hasResult() bool {
	return slices.ContainsFunc(f.Lines, func(l foundLine) bool { return l.Result })
}

// trim lets go of the oldest names that no file of this pass has.
func (n *Names) trim(wanted func(name string) bool) {
	if len(n.Found) < 4*maxNamed {
		return
	}
	var open, done []string
	for name, f := range n.Found {
		if _, call := callID(name); wanted(name) {
			continue
		} else if call && !f.hasResult() {
			open = append(open, name)
		} else {
			done = append(done, name)
		}
	}
	for _, names := range [][]string{open, done} {
		slices.SortFunc(names, func(a, b string) int { return cmp.Compare(n.Found[b].Last, n.Found[a].Last) })
		for _, name := range names[min(len(names), maxNamed):] {
			delete(n.Found, name)
		}
	}
	n.Lost = n.Lost || len(open) > maxNamed
}

// markOf is a hash of the first and of the last KiB before the offset to in the file at path.
func markOf(path string, to int64) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	sum, size := sha256.New(), min(to, 1<<10)
	for _, from := range []int64{0, to - size} {
		if n, err := io.Copy(sum, io.NewSectionReader(f, from, size)); err != nil || n != size {
			return "", cmp.Or(err, io.ErrUnexpectedEOF)
		}
	}
	return hex.EncodeToString(sum.Sum(nil)[:8]), nil
}

// errNoSuchLine means that a transcript is not the one that Names is of.
var errNoSuchLine = errors.New("the line with the name is not there")

// lineWith is the line at the offset at of the file at path, when it has name.
func lineWith(path string, at int64, name string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if _, err := f.Seek(at, io.SeekStart); err != nil {
		return "", errNoSuchLine
	}
	text, err := bufio.NewReaderSize(f, 64<<10).ReadBytes('\n')
	if err != nil && err != io.EOF {
		return "", err
	}
	if err == io.EOF || !bytes.Contains(text, []byte(name)) {
		return "", errNoSuchLine
	}
	return string(text[:len(text)-1]), nil
}

// namedLine is a line of a block that has a name.
type namedLine struct {
	at     int // where the line begins
	text   []byte
	name   string
	result bool // it is the line of the user with the result of the call
}

// linesWithNames is the lines of block, which ends with one, that have names, in their
// order: the first with each name, and the first with the result of each call.
func linesWithNames(block []byte) []namedLine {
	type hit struct {
		at     int
		name   []byte
		result bool
	}
	var hits []hit
	namesIn(block, func(at int, name []byte) {
		end := at + len(name)
		hits = append(hits, hit{at, name, bytes.HasPrefix(name, []byte(callMark)) && bytes.HasSuffix(block[:at], []byte(`"tool_use_id":"`)) && end < len(block) && block[end] == '"'})
	})
	slices.SortStableFunc(hits, func(a, b hit) int { return cmp.Compare(a.at, b.at) })
	type seen struct{ first, result bool }
	var out []namedLine
	known := map[string]seen{}
	begin, end := 0, -1
	typed, user := -1, false // the line of which user says whether it is the user's
	for _, h := range hits {
		for h.at > end {
			begin = end + 1
			end = begin + bytes.IndexByte(block[begin:], '\n')
		}
		was := known[string(h.name)]
		result := h.result && !was.result
		if result {
			if typed != begin {
				typed, user = begin, topType(block[begin:end]) == "user"
			}
			result = user
		}
		if was.first && !result {
			continue
		}
		known[string(h.name)] = seen{true, was.result || result}
		out = append(out, namedLine{at: begin, text: block[begin:end], name: string(h.name), result: result})
	}
	return out
}

// topType is the first field "type" of the JSON object in line, and "" when that is no
// string. It reads no more than it has to, as a line can be long.
func topType(line []byte) string {
	depth, isKey, isType := 0, false, false
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case '{', '[':
			if isType && depth == 1 {
				return ""
			}
			depth++
			isKey = depth == 1
		case '}', ']':
			depth--
		case ',':
			if isType && depth == 1 {
				return ""
			}
			isKey = depth == 1
		case ':':
			isKey = false
		case '"':
			begin := i + 1
			for i = begin; ; i++ {
				next := bytes.IndexByte(line[i:], '"')
				if next < 0 {
					return ""
				}
				i += next
				slashes := i
				for slashes > begin && line[slashes-1] == '\\' {
					slashes--
				}
				if (i-slashes)%2 == 0 {
					break
				}
			}
			switch text := line[begin:i]; {
			case depth != 1:
			case isKey:
				isType = string(text) == "type"
			case isType:
				return string(text)
			}
		}
	}
	return ""
}
