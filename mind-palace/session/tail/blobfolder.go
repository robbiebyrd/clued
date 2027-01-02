package tail

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/timescale"
)

// Folders has each side artifact of a session go to the store of its folder.
type Folders struct {
	// Stores gives, for the folder "", the store for what no folder can be told for.
	Stores StoreFor
	// Main is the router that the lines of the session's transcript went by, and Sent
	// the offset up to which they are stored.
	Main *Router
	Sent int64
	// Moved says that lines of the session, in this pass or in one before, were of folders
	// with more than one store. A pass sets it before it reports what it stored (Progress).
	Moved *bool
	// Last says that no later pass comes for the session, so that no line is waited for any
	// more. A line that is there and not stored still holds its file back.
	Last bool
	// Names is what the passes before found of the names of files, and this one adds to; nil
	// for none. Kept is called, when it is set, each time there is more to keep of it: a
	// long transcript can take more than one pass.
	Names *Names
	Kept  func()
}

// errLineFirst is why a blob waits for a line that is not stored. It is no failure: a
// later pass has the line, and what holds that back has been said.
var errLineFirst = errors.New("the line that names it is not stored")

// blobLines is what the transcripts say of a blob, which names no folder itself. It goes
// with the line that refers to it:
//
//   - a tool result named after a call (toolu_….txt) with the first line that has the id
//     of the call, and that of the user with the result: a command can change the folder,
//   - another tool result with the first line that has its path (tool-results/<name>),
//   - a file of the file history with the first line that has its name, which is of the
//     folder of the line before it,
//   - the meta file of a subagent with the first line of its transcript.
//
// They are looked for in the whole transcripts (lookForNames), and not only in what this
// pass stores: a blob can have waited, or failed, since its line was.
type blobLines struct {
	lines []lineAt
	// due says that the line with the result of the call can still come, and name another
	// folder than the others.
	due bool
	// unread says that there can be one more: not all transcripts could be read in time, or
	// it was found and let go (Names).
	unread bool
}

// lineAt is a line of the transcript at path that starts at offset.
type lineAt struct {
	path   string
	offset int64
	line   any
	stored bool
	result bool // it has the result of the call; only told of a line that is not complete
}

// blobStore is the store for the blob in the file at path, which was written at mtime. The
// error says why it has to wait.
func (m *mirror) blobStore(key, path string, mtime int64) (session.Store, error) {
	if m.folders == nil {
		return m.store, nil
	}
	strictest := func() (session.Store, error) { return m.folders.Stores(m.ctx, "") }
	// At the end what cannot be told now never will be, but when the time is over.
	over := m.folders.Last && m.ctx.Err() == nil
	of, err := m.linesOf(key, path)
	if err != nil && over {
		return strictest()
	}
	if err != nil {
		return nil, err
	}
	var store session.Store
	for _, l := range of.lines {
		if !l.stored {
			return nil, errLineFirst
		}
		_, to, err := NewRouter(m.store, m.folders.Stores, l.path, l.offset).of(m.ctx, l.line)
		if err != nil {
			return nil, err
		}
		if store != nil && to != store {
			return strictest() // nothing says whose it is
		}
		store = to
	}
	if store != nil && !of.due && !of.unread {
		return store, nil
	}
	// The line that is missing can be the one with which the session moves, so that it
	// stayed until now decides nothing yet. So can those that were not read (cutOff).
	wait := settleFor
	if of.due || of.unread {
		wait = dueFor
	}
	switch {
	case over && m.cutOff:
		return strictest()
	case !over && (m.cutOff || time.Since(time.Unix(0, mtime)) < wait):
		return nil, errLineFirst
	}
	stayed, err := m.stayed(mtime)
	switch {
	case err != nil && !over:
		return nil, err
	case err == nil && stayed && !of.unread && (store == nil || store == m.store):
		return m.store, nil
	}
	return strictest()
}

// How long after a file was written a line that names it can come: one that no line names
// has settled after settleFor, as the line follows the file within seconds. dueFor is for
// the result of a call, which never comes when the call was broken off, and for a look
// that did not get through the transcripts.
const (
	settleFor = 30 * time.Second
	dueFor    = 10 * time.Minute
)

func (m *mirror) linesOf(key, path string) (blobLines, error) {
	if id, is := strings.CutSuffix(key, session.SubagentMetaExt); is && strings.HasPrefix(key, subagentsDir+"/") {
		return firstLine(m.ctx, strings.TrimSuffix(path, session.SubagentMetaExt)+".jsonl", m.next[id+".jsonl"].Offset)
	}
	if !m.looked {
		m.looked = true
		m.named, m.namedErr = m.lookForNames()
	}
	if m.namedErr != nil {
		return blobLines{}, m.namedErr
	}
	of, err := m.named.of(m, key)
	if errors.Is(err, errNoSuchLine) && m.folders.Names != nil && !m.again {
		*m.folders.Names, m.again = Names{}, true
		if m.named, m.namedErr = m.lookForNames(); m.namedErr != nil {
			return blobLines{}, m.namedErr
		}
		of, err = m.named.of(m, key)
	}
	return of, err
}

// atWork is how long before a file was written the last line of the subagent that wrote
// it can be: a command runs for so long.
const atWork = int64(time.Hour)

// stayed reports whether all that is known of the session is of the folder, or of ones with
// the store, of the hook's own event: no pass before found it moved, and neither do the
// lines of this one, nor the folder that was in force before them in the session and in
// each subagent that was at work when a file was written at mtime. The error means that
// this cannot be told.
func (m *mirror) stayed(mtime int64) (bool, error) {
	if *m.folders.Moved {
		return false, nil
	}
	if moved, err := m.folders.Main.Moved(m.ctx); moved || err != nil {
		return false, err
	}
	for key, t := range m.transcripts() {
		r := m.routers[key]
		if r == nil {
			if t.mtime < mtime-atWork {
				continue
			}
			r = NewRouter(m.store, m.folders.Stores, t.path, t.sent)
			m.routers[key] = r
		}
		if moved, err := r.Moved(m.ctx); err != nil {
			return false, err
		} else if moved {
			*m.folders.Moved = true // the session's own lines are of another store
			return false, nil
		}
	}
	return true, nil
}

// noteMoved keeps in Folders.Moved what the lines of a subagent say, before they count as
// stored. No later pass looks at them again, so what cannot be told now is a move.
func (m *mirror) noteMoved(r *Router) {
	if m.folders == nil || *m.folders.Moved {
		return
	}
	for _, r := range []*Router{r, m.folders.Main} {
		if moved, err := r.Moved(m.ctx); moved || err != nil {
			*m.folders.Moved = true
		}
	}
}

// transcript is a file with lines, which are stored up to the offset sent.
type transcript struct {
	path  string
	sent  int64
	mtime int64
}

// transcripts is those of the subagents, by their keys.
func (m *mirror) transcripts() map[string]transcript {
	if m.subagents == nil {
		m.subagents = map[string]transcript{}
		for key, st := range m.next {
			if strings.HasPrefix(key, subagentsDir+"/") && strings.HasSuffix(key, ".jsonl") {
				t := transcript{path: filepath.Join(m.sessionDir, filepath.FromSlash(key)), sent: st.Offset, mtime: math.MaxInt64}
				if info, err := os.Stat(t.path); err == nil {
					t.mtime = info.ModTime().UnixNano()
				}
				m.subagents[key] = t
			}
		}
	}
	return m.subagents
}

// clockSlack is how much older than a file the transcript with its line can seem. The line
// is written after the file.
const clockSlack = int64(2 * time.Second)

// olderLook is the time for the transcripts that were not written since.
var olderLook = time.Second * timescale.Factor

// lookForNames finds the lines for the blobs of this pass, by what a line says of them. It
// reads what is new in the session's transcript, and in those of the subagents that were
// written since the oldest of the files: a session can have a thousand more. Those it reads
// only for a file that no line named, for as long as olderLook, since a copied file has
// another time. One that is not found in that time is unread.
func (m *mirror) lookForNames() (*nameLook, error) {
	for _, dir := range m.keep {
		if strings.HasPrefix(dir, subagentsDir+"/") {
			return nil, errors.New("a folder of subagents cannot be listed")
		}
	}
	l := &nameLook{names: m.folders.Names, main: m.folders.Main.path, rest: map[string][]lineAt{}}
	if l.names == nil {
		l.names = &Names{}
	}
	wanted, oldest := map[string]bool{}, int64(math.MaxInt64)
	for _, f := range m.changed {
		if strings.HasPrefix(f.key, toolResultsDir+"/") || strings.HasPrefix(f.key, fileHistoryKey+"/") {
			wanted[nameOf(f.key)] = true
			oldest = min(oldest, f.st.MTime)
		}
	}
	for key := range l.names.Read {
		if _, there := m.transcripts()[key]; !there && key != "" {
			l.names.forget(key)
		}
	}
	in := func(ctx context.Context, key string, t transcript) error {
		kept := m.folders.Kept
		if kept == nil {
			kept = func() {}
		}
		return l.names.readOn(ctx, key, t, func(name string) bool { return wanted[name] },
			func(name string, line lineAt) { l.rest[name] = append(l.rest[name], line) }, kept)
	}
	if err := in(m.ctx, "", transcript{path: l.main}); err != nil {
		return nil, err
	}
	older := map[string]transcript{}
	for key, t := range m.transcripts() {
		if t.mtime < oldest-clockSlack {
			older[key] = t
		} else if err := in(m.ctx, key, t); err != nil {
			return nil, err
		}
	}
	found := func(name string) bool { return l.names.Found[name] != nil || l.rest[name] != nil }
	for name := range wanted {
		if found(name) {
			continue
		}
		ctx, cancel := context.WithTimeout(m.ctx, olderLook)
		defer cancel()
		for key, t := range older {
			if err := in(ctx, key, t); err != nil {
				l.unread = true
				break
			}
		}
		break
	}
	return l, m.ctx.Err()
}

// nameOf is what a line says of the blob with the key.
func nameOf(key string) string {
	name := key[strings.LastIndexByte(key, '/')+1:]
	if id, is := callID(name); is {
		return id
	}
	return name
}

// nameLook is what a pass found of the names of its blobs.
type nameLook struct {
	names *Names
	main  string              // the session's transcript
	rest  map[string][]lineAt // in lines that are not complete
	// unread says that not all transcripts were read, for a name that none has.
	unread bool
}

// of is the lines for the blob with the key. The error is errNoSuchLine when Names is not
// of these transcripts.
func (l *nameLook) of(m *mirror, key string) (blobLines, error) {
	name := nameOf(key)
	found, rest := l.names.Found[name], l.rest[name]
	if found == nil {
		found = &foundName{}
	}
	of := blobLines{unread: found.Part || l.unread && len(found.Lines)+len(rest) == 0}
	_, call := callID(name)
	of.due = call && !found.hasResult() && !slices.ContainsFunc(rest, func(l lineAt) bool { return l.result })
	for _, at := range found.Lines {
		t := transcript{path: l.main, sent: m.folders.Sent}
		if at.In != "" {
			t = m.transcripts()[at.In]
		}
		text, err := lineWith(t.path, at.At, name)
		if err != nil {
			return blobLines{}, err
		}
		of.lines = append(of.lines, lineAt{path: t.path, offset: at.At, line: DecodeLine(text), stored: at.At+int64(len(text)) < t.sent})
	}
	of.lines = append(of.lines, rest...)
	return of, m.ctx.Err()
}

// eachBlock reads the file at path from the offset from on in blocks of whole lines. The
// last line comes alone, as not whole and with an end, when it is not complete. A file that is
// not there has none.
func eachBlock(ctx context.Context, path string, from int64, visit func(block []byte, offset int64, whole bool)) error {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Seek(from, io.SeekStart); err != nil {
		return err
	}
	buf, have, offset := make([]byte, 1<<20), 0, from
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if have+1 >= len(buf) {
			buf = append(buf, make([]byte, len(buf))...) // a long line
		}
		n, err := f.Read(buf[have : len(buf)-1])
		have += n
		if err == io.EOF {
			if have > 0 {
				buf[have] = '\n'
				visit(buf[:have+1], offset, false)
			}
			return nil
		}
		if err != nil {
			return err
		}
		if end := bytes.LastIndexByte(buf[have-n:have], '\n') + 1; end > 0 {
			end += have - n
			visit(buf[:end], offset, true)
			offset += int64(end)
			have = copy(buf, buf[end:have])
		}
	}
}

// firstLine is the line for the meta file of the subagent with the transcript at path.
func firstLine(ctx context.Context, path string, sent int64) (blobLines, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return blobLines{}, nil
	}
	if err != nil {
		return blobLines{}, err
	}
	defer f.Close()
	of, errFound := blobLines{}, errors.New("found")
	_, err = EachLine(io.MultiReader(f, strings.NewReader("\n")), 0, func(l Line) error {
		of = blobLines{lines: []lineAt{{path: path, line: DecodeLine(l.Text), stored: l.End <= sent}}}
		return errFound
	})
	if errors.Is(err, errFound) {
		err = nil
	}
	return of, cmp.Or(err, ctx.Err())
}

// callMark begins the id of a call.
const callMark = "toolu_"

// callID is the id of the call that the name of a tool result has.
func callID(name string) (id string, is bool) {
	if !strings.HasPrefix(name, callMark) {
		return "", false
	}
	end := len(callMark)
	for end < len(name) && inCallID(name[end]) {
		end++
	}
	return name[:end], true
}

func inCallID(c byte) bool {
	return c == '_' || '0' <= c && c <= '9' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
}

// namesIn visits what text has that can name a blob, and where: ids of calls, names after
// tool-results/, and strings that are the name of a file of the file history.
func namesIn(text []byte, visit func(at int, name []byte)) {
	each := func(mark string, name func(at, after int) []byte) {
		for from := 0; ; {
			at := bytes.Index(text[from:], []byte(mark))
			if at < 0 {
				return
			}
			at += from
			from = at + len(mark)
			if n := name(at, from); len(n) > 0 {
				visit(at, n)
			}
		}
	}
	each(callMark, func(at, after int) []byte {
		for after < len(text) && inCallID(text[after]) {
			after++
		}
		return text[at:after]
	})
	each(toolResultsDir, func(_, after int) []byte {
		name := bytes.TrimLeft(text[after:min(len(text), after+maxName)], `/\`)
		if end := bytes.IndexAny(name, "\"\\/ <>'`\n"); end >= 0 {
			name = name[:end]
		}
		return name
	})
	each("@v", func(at, after int) []byte {
		begin := bytes.LastIndexByte(text[max(0, at-maxName):at], '"')
		end := bytes.IndexByte(text[after:min(len(text), after+maxName)], '"')
		if begin < 0 || end < 0 {
			return nil
		}
		return text[max(0, at-maxName)+begin+1 : after+end]
	})
}

// maxName is more than a file's name can have.
const maxName = 300
