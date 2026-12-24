package restore

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
)

// rollout is a rollout file that the store has, and where it goes.
type rollout struct {
	session string // the session that its lines are stored under
	session.RolloutFile
	// end is the seq after its last line. Before the lines are read it is that
	// of the thread's next file, or -1.
	end  int
	rel  string // below the sessions folder
	meta codex.Meta
	base *codex.Base

	size    int64
	sum     [sha256.Size]byte
	last    time.Time // when Codex wrote its last line
	changed bool      // masking changed the length of a line
	marked  int       // the lines with a mark of redaction
	refs    []*ref
	there   string // the same file, when it is on disk: its path below the folder
}

// ref is the place in a file of its thread from which another file goes on.
type ref struct {
	from string // the name of the file that refers
	base codex.Base
	// met says that a line of a file ends there, and masked names a file of the
	// thread that does not have the place and whose length masking changed.
	met    bool
	masked string
}

// own reports whether the file goes on from an earlier one of its own thread.
func (ref *ref) own() bool {
	thread, _ := codex.ThreadOf(ref.from)
	return thread == ref.base.ThreadID
}

// among reports whether name, of a file of the thread, can be the one that ref
// means: in its own thread, a file goes on from one before it.
func (ref *ref) among(name string) bool {
	return name != ref.from && (!ref.own() || name < ref.from)
}

// restorer puts the rollout files of a session back. It reads the lines of a
// file twice, a page at a time: once to check them, before anything is written,
// and once to write them.
type restorer struct {
	store   session.Store
	account string
	root    codex.Root
	files   []*rollout
	disk    map[string][]codex.File // the files below root, by thread
}

// codexSession writes every rollout file of a session, those of its subagents
// and each missing ancestor of a fork, line by line from the original text,
// under args.CodexSessionsDir in the folder of the day that its name gives.
//
// All or nothing: everything is read and checked before a file is written, and
// a failure after that takes back what was written. A file that is there
// already stays as it is. With other content than the store's it is a reason to
// refuse, as is every line that is not stored as Codex wrote it, but for the
// marks of redaction.
func codexSession(ctx context.Context, store session.Store, accountID string, stored session.Doc, args Args) (Result, error) {
	r := &restorer{store: store, account: accountID, root: codex.Root(args.CodexSessionsDir)}
	res, err := r.restore(ctx, args, stored)
	if err != nil {
		return Result{}, fmt.Errorf("Codex session %s is not restored: %w", args.SessionID, err)
	}
	return res, nil
}

func (r *restorer) restore(ctx context.Context, args Args, stored session.Doc) (Result, error) {
	if args.ProjectPath != "" || args.ProjectsDir != "" {
		return Result{}, errors.New("a project folder can only be given for a session of Claude Code; Codex finds a session by its id, in codexSessionsDir")
	}
	if !filepath.IsAbs(string(r.root)) {
		return Result{}, fmt.Errorf("the Codex sessions folder %q is no absolute path", string(r.root))
	}
	// Before all else: a server that does not keep the texts says so.
	if _, err := r.page(ctx, &rollout{session: args.SessionID, RolloutFile: session.RolloutFile{ThreadID: args.SessionID}}, 0, 1); err != nil {
		return Result{}, err
	}
	if err := r.list(); err != nil {
		return Result{}, err
	}
	if err := r.plan(ctx, args.SessionID, stored); err != nil {
		return Result{}, err
	}
	for _, f := range r.files {
		if err := r.check(ctx, f); err != nil {
			return Result{}, err
		}
	}
	for _, f := range r.files {
		for _, ref := range f.refs {
			if err := r.resolved(ref); err != nil {
				return Result{}, err
			}
		}
	}
	for _, f := range r.files {
		if err := r.existing(f); err != nil {
			return Result{}, err
		}
	}
	// By the time in the names: an ancestor before its fork.
	slices.SortFunc(r.files, func(a, b *rollout) int { return cmp.Compare(a.Name, b.Name) })
	if err := r.write(ctx); err != nil {
		return Result{}, err
	}
	return r.result(args.SessionID), nil
}

func (r *restorer) result(id string) Result {
	res := Result{Missing: []string{}, ResumeCommand: "codex resume " + id}
	lines, masked := 0, 0
	for _, f := range r.files {
		file := File{Path: filepath.Join(string(r.root), cmp.Or(f.there, f.rel)), ThreadID: f.ThreadID, Unchanged: f.there != ""}
		if !file.Unchanged {
			res.FilesWritten++
			res.BytesWritten += int(f.size)
		}
		res.Files = append(res.Files, file)
		if f.marked > 0 {
			lines, masked = lines+f.marked, masked+1
		}
	}
	if lines > 0 {
		res.Notice = fmt.Sprintf("%s in %s hold marks of redaction ([REDACTED:<rule>] or [PRIVATE]) where text was masked when it was captured. "+
			"What they hide is not in the store. Codex reads the marks as text.", count(lines, "line"), count(masked, "file"))
	}
	return res
}

func count(n int, what string) string {
	if n != 1 {
		what += "s"
	}
	return fmt.Sprintf("%d %s", n, what)
}

// list reads which files are below the sessions folder.
func (r *restorer) list() error {
	r.disk = map[string][]codex.File{}
	for _, list := range []func() ([]codex.File, error){r.root.List, r.root.ListCompressed} {
		files, err := list()
		if err != nil {
			return fmt.Errorf("the Codex sessions folder cannot be read: %w", err)
		}
		for _, f := range files {
			r.disk[f.Thread] = append(r.disk[f.Thread], f)
		}
	}
	return nil
}

// plan finds the files to restore: those of the session, and the ancestors that
// neither the session nor the disk has.
func (r *restorer) plan(ctx context.Context, id string, stored session.Doc) error {
	list := codex.RecordedFiles(stored)
	if len(list) == 0 {
		return errors.New("no rollout file of it is stored, only what Codex's hooks sent; `mind-palace session backfill --codex` stores the files on the machine that has them")
	}
	subagents, err := r.store.SubagentIDs(ctx, r.account, id)
	if err != nil {
		return err
	}
	for _, thread := range append(subagents, id) {
		if !slices.ContainsFunc(list, func(f session.RolloutFile) bool { return f.ThreadID == thread }) {
			return fmt.Errorf("the list of its files has none of the thread %.100q", thread)
		}
	}
	if err := r.add(ctx, id, list); err != nil {
		return err
	}
	for i := 0; i < len(r.files); i++ { // add makes it longer
		if err := r.ancestors(ctx, r.files[i].Name, r.files[i].base); err != nil {
			return err
		}
	}
	return nil
}

// add plans the files of a list, of one session.
func (r *restorer) add(ctx context.Context, id string, list []session.RolloutFile) error {
	threads := map[string][]*rollout{}
	for _, e := range list {
		rel, err := place(e)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(r.files, func(f *rollout) bool { return strings.EqualFold(f.Name, e.Name) }) {
			return fmt.Errorf("the list of its files names %s twice", e.Name)
		}
		f := &rollout{session: id, RolloutFile: e, rel: rel, end: -1}
		r.files = append(r.files, f)
		threads[e.ThreadID] = append(threads[e.ThreadID], f)
	}
	for _, files := range threads {
		slices.SortFunc(files, func(a, b *rollout) int { return cmp.Compare(a.FirstSeq, b.FirstSeq) })
		for i, f := range files[1:] {
			files[i].end = f.FirstSeq
		}
		if page, err := r.page(ctx, files[0], 0, 1); err != nil {
			return err
		} else if len(page) > 0 && page[0].Seq < files[0].FirstSeq {
			return fmt.Errorf("the list of its files has none for the lines of thread %s from seq %d on", files[0].ThreadID, page[0].Seq)
		}
		for _, f := range files {
			if err := r.first(ctx, f); err != nil {
				return err
			}
		}
	}
	return nil
}

// place is the path of a file below the sessions folder, from its name alone.
// The list can come from an import, or have masked names.
func place(e session.RolloutFile) (rel string, err error) {
	thread, ok := codex.ThreadOf(e.Name)
	if !ok || strings.HasPrefix(thread, "-") {
		return "", fmt.Errorf("the name %.100q in the list of its files is no rollout's", e.Name)
	}
	at, err := time.Parse("2006-01-02T15-04-05", strings.TrimPrefix(e.Name, "rollout-")[:19])
	if err != nil {
		return "", fmt.Errorf("the name %.100q in the list of its files has no day", e.Name)
	}
	if thread != e.ThreadID || e.FirstSeq < 0 {
		return "", fmt.Errorf("the list of its files has %s for the thread %.100q, from seq %d on", e.Name, e.ThreadID, e.FirstSeq)
	}
	return filepath.Join(at.Format("2006"), at.Format("01"), at.Format("02"), e.Name), nil
}

// first reads what the file's first line says.
func (r *restorer) first(ctx context.Context, f *rollout) error {
	page, err := r.page(ctx, f, f.FirstSeq, 1)
	if err != nil {
		return err
	}
	if len(page) == 0 || f.end >= 0 && page[0].Seq >= f.end {
		return fmt.Errorf("no line of %s is stored", f.Name)
	}
	text, err := f.line(page[0], f.FirstSeq)
	if err != nil {
		return err
	}
	if f.meta, f.base, err = codex.FirstLine(text); err != nil {
		return fmt.Errorf("%s: %w", f.Name, err)
	}
	if f.meta.ThreadID != f.ThreadID || f.meta.SessionID != f.session {
		return fmt.Errorf("the first line of %s names another thread or session", f.Name)
	}
	if same, comparable := codex.IsHead(f.Head, text); comparable && !same && !codex.Masked(text) {
		return fmt.Errorf("the first line of %s is another one than the list of files says", f.Name)
	}
	return nil
}

// page is a part of the file's thread from seq on.
func (r *restorer) page(ctx context.Context, f *rollout, seq, limit int) ([]session.OriginalLine, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	q := session.OriginalQuery{AccountID: r.account, SessionID: f.session, FromSeq: seq, Limit: limit}
	if f.ThreadID != f.session {
		q.SubagentID = f.ThreadID
	}
	return r.store.OriginalLines(ctx, q)
}

// line is the text of the line that has to have the number seq.
func (f *rollout) line(l session.OriginalLine, seq int) (string, error) {
	n := seq - f.FirstSeq + 1
	switch {
	case l.Seq != seq:
		return "", f.gap(seq)
	case l.Original == "":
		return "", fmt.Errorf("line %d of %s (seq %d) is stored without its original text", n, f.Name, seq)
	case strings.Contains(l.Original, "\n"):
		return "", fmt.Errorf("the original text of line %d of %s (seq %d) is not one line", n, f.Name, seq)
	}
	return l.Original, nil
}

func (f *rollout) gap(seq int) error {
	return fmt.Errorf("line %d of %s (seq %d) is not stored: it was too large for the store, or empty", seq-f.FirstSeq+1, f.Name, seq)
}

// each visits the lines of the file in order and gives the seq after the last.
func (r *restorer) each(ctx context.Context, f *rollout, visit func(l session.OriginalLine) error) (end int, err error) {
	seq := f.FirstSeq
	for f.end < 0 || seq < f.end {
		limit := 0
		if f.end >= 0 {
			limit = min(f.end-seq, session.MaxOriginalLines)
		}
		page, err := r.page(ctx, f, seq, limit)
		if err != nil {
			return seq, err
		}
		if len(page) == 0 {
			break
		}
		for _, l := range page {
			if _, err := f.line(l, seq); err != nil {
				return seq, err
			}
			if err := visit(l); err != nil {
				return seq, err
			}
			seq++
		}
	}
	if f.end >= 0 && seq < f.end {
		return seq, f.gap(seq)
	}
	return seq, nil
}

// check reads all lines of the file.
func (r *restorer) check(ctx context.Context, f *rollout) error {
	sum, last, seq := sha256.New(), "", f.FirstSeq
	met := make([]bool, len(f.refs))
	end, err := r.each(ctx, f, func(l session.OriginalLine) error {
		if seq > f.FirstSeq && strings.Contains(l.Original, `"session_meta"`) && f.meta.Begins(l.Original) {
			return fmt.Errorf("the list of its files has none for the lines after %s, from seq %d on", f.Name, seq)
		}
		seq++
		last = l.Original
		_, _ = sum.Write([]byte(last + "\n")) // a hash takes everything
		f.size += int64(len(last)) + 1
		f.changed = f.changed || l.OriginalBytes > 0 && l.OriginalBytes != len(last)
		if l.OriginalBytes > 0 || codex.Masked(last) {
			f.marked++
		}
		for i, ref := range f.refs {
			// Without an ordinal, a line can end there by chance once masking
			// has moved the lines.
			ends, sure := ref.base.EndsBase(f.size, last)
			met[i] = met[i] || ends && (sure || !f.changed)
		}
		return nil
	})
	if err != nil {
		return err
	}
	f.end, f.last = end, codex.LineTime(last)
	sum.Sum(f.sum[:0])
	for i, ref := range f.refs {
		if met[i] || ref.base.EndByte == 0 {
			ref.met = true
		} else if f.changed && ref.among(f.Name) {
			ref.masked = f.Name
		}
	}
	return nil
}

// ancestors finds the file that another one goes on from: among the planned
// files, on disk, or in the store, from where it is planned as well.
func (r *restorer) ancestors(ctx context.Context, from string, base *codex.Base) error {
	seen := map[string]bool{}
	for base != nil {
		ref := &ref{from: from, base: *base}
		planned := func() (found bool) {
			for _, f := range r.files {
				if f.ThreadID == base.ThreadID && f.Name != from {
					f.refs = append(f.refs, ref) // whether it fits is known after check
					found = true
				}
			}
			return found
		}
		if planned() {
			return nil
		}
		// A file that is on disk is followed to its own ancestor.
		file, next, err := r.onDisk(ref)
		if err != nil {
			return err
		}
		if ref.met {
			if seen[file] {
				return nil
			}
			seen[file] = true
			from, base = file, next
			continue
		}
		// The files of a thread are planned together: the store has no other.
		if slices.ContainsFunc(r.files, func(f *rollout) bool { return f.ThreadID == base.ThreadID }) {
			return r.unmet(ref)
		}
		stored, err := r.store.GetSession(ctx, r.account, base.ThreadID)
		if errors.Is(err, session.ErrNotFound) {
			return r.unmet(ref)
		}
		if err != nil {
			return err
		}
		list := slices.DeleteFunc(codex.RecordedFiles(stored), func(f session.RolloutFile) bool { return f.ThreadID != base.ThreadID })
		if err := r.add(ctx, base.ThreadID, list); err != nil {
			return fmt.Errorf("the thread %s, from which %s goes on: %w", base.ThreadID, from, err)
		}
		if !planned() {
			if ref.own() {
				return r.unmet(ref)
			}
			return fmt.Errorf("%s goes on from the thread %s, of which no rollout file was ever captured", from, base.ThreadID)
		}
		return nil // plan goes on with the files that were added
	}
	return nil
}

// resolved is nil when the place that ref names is in one of the files. A file
// on disk that the store does not have counts too.
func (r *restorer) resolved(ref *ref) error {
	if !ref.met {
		if _, _, err := r.onDisk(ref); err != nil {
			return err
		}
	}
	if !ref.met {
		return r.unmet(ref)
	}
	return nil
}

// unmet is why the place that ref names was not found.
func (r *restorer) unmet(ref *ref) error {
	if ref.masked != "" {
		return fmt.Errorf("masking changed the length of %s, and %s goes on from byte %d of that file", ref.masked, ref.from, ref.base.EndByte)
	}
	there := slices.ContainsFunc(r.files, func(f *rollout) bool { return f.ThreadID == ref.base.ThreadID && ref.among(f.Name) }) ||
		slices.ContainsFunc(r.disk[ref.base.ThreadID], func(f codex.File) bool {
			return ref.among(strings.TrimSuffix(filepath.Base(f.Rel), ".zst"))
		})
	switch {
	case !there && ref.own():
		return fmt.Errorf("%s goes on from an earlier file of its own thread, which was never captured and is not in %s", ref.from, r.root)
	case !there:
		return fmt.Errorf("%s goes on from the thread %s, which is not in %s and is no session of its own in the store of this account: "+
			"it was never captured, or it is a subagent of another session; if so, restore that session first", ref.from, ref.base.ThreadID, r.root)
	}
	return fmt.Errorf("%s goes on from byte %d of the thread %s, and no line of its files ends there", ref.from, ref.base.EndByte, ref.base.ThreadID)
}

// onDisk looks for the place that ref names in the files of its thread that are
// on disk and not planned, and gives the name and the base of the one that has it.
func (r *restorer) onDisk(ref *ref) (name string, base *codex.Base, err error) {
	for _, f := range r.disk[ref.base.ThreadID] {
		name := strings.TrimSuffix(filepath.Base(f.Rel), ".zst")
		if name == ref.from || slices.ContainsFunc(r.files, func(p *rollout) bool { return p.Name == name }) {
			continue
		}
		base, met, err := r.goesOn(f.Rel, &ref.base)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", nil, err
		}
		if met {
			ref.met = true
			return name, base, nil
		}
	}
	return "", nil, nil
}
