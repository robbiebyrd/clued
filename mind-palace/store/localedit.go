package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/markdown"
	"github.com/robbiebyrd/clued/mind-palace/model"
)

// Hand edits to a local copy whose store is not the primary.
//
// When the primary store is a clued server (a shared project, see
// clientcfg) the Markdown files are fan-out copies, but people and agents
// still edit a document's body in its file. MultiStore.TrackLocal makes the
// fan-out notice such an edit instead of overwriting it: after every write
// it records, per document, a hash of the local copy and the
// front_matter.updated it carried (LocalState). A later copy whose hash
// differs while its updated is still the recorded one was edited by hand
// (mind-palace stamps a new updated on every write it makes); LocalEdit
// reports it so the service can push it to the primary first, and Put
// refuses to overwrite it (ErrLocalEdit). A copy whose updated differs is
// another version of the document (a git checkout or pull, a sync) and is
// replaced by the fan-out as before.

// ErrLocalEdit is returned (wrapped) by MultiStore.Put and PutIf when the
// tracked local copy holds a hand edit that is not in the primary yet; the
// write is refused and nothing is written anywhere.
var ErrLocalEdit = errors.New("the local copy has edits that are not in the primary store")

// localOverwriteKey marks a context whose writes replace a hand edit on
// purpose (WithLocalOverwrite).
type localOverwriteKey struct{}

// WithLocalOverwrite marks ctx as carrying a write that may replace a hand
// edit in the tracked local copy: the push of that edit itself, or an
// update that supplies the whole content. Without it MultiStore.Put
// refuses with ErrLocalEdit.
func WithLocalOverwrite(ctx context.Context) context.Context {
	return context.WithValue(ctx, localOverwriteKey{}, true)
}

func localOverwrite(ctx context.Context) bool {
	v, _ := ctx.Value(localOverwriteKey{}).(bool)
	return v
}

// LocalEdit is a hand edit LocalEdit found in the tracked local copy.
type LocalEdit struct {
	// Store is the name of the local copy's store, Primary the primary's.
	Store, Primary string
	// Doc is the local copy, edit included.
	Doc *model.Document
	// Base is the primary's front_matter.updated the edit was made on: a
	// push of Doc is conditional on it (PutIf).
	Base string
	// File is the copy's file when the store keeps files ("" otherwise).
	File string
}

// LocalState keeps the per-document records of TrackLocal in a folder:
// one small JSON file per document under <dir>/<scope>/docs/, where scope
// names the kind's root (ScopeOf), plus the marker MarkShared writes. A
// write replaces one document's file atomically, so processes sharing the
// folder never corrupt each other's records.
type LocalState struct {
	dir string
	// scopes maps a kind name to its scope (see ScopeOf).
	scopes map[string]string
}

// localRecord is what LocalState keeps for one document.
type localRecord struct {
	Hash    string `json:"hash"`
	Updated string `json:"updated"`
}

// NewLocalState keeps records under dir for the kinds of roots (kind name
// to the local copy's directory of that kind).
func NewLocalState(dir string, roots map[string]string) *LocalState {
	s := &LocalState{dir: dir, scopes: map[string]string{}}
	for k, root := range roots {
		s.scopes[k] = ScopeOf(root)
	}
	return s
}

// ScopeOf is the folder name LocalState files a kind root's records
// under: a hash of its absolute, cleaned path, so two checkouts of one
// repository keep apart and the write guard finds the folder from the
// directory it guards.
func ScopeOf(root string) string {
	if abs, err := filepath.Abs(root); err == nil {
		root = abs
	}
	sum := sha256.Sum256([]byte(filepath.Clean(root)))
	return hex.EncodeToString(sum[:8])
}

// stateIDRe is the shape of an id LocalState names a file after.
var stateIDRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)

func (s *LocalState) file(kindName, id string) (string, bool) {
	scope, ok := s.scopes[kindName]
	if !ok || !stateIDRe.MatchString(id) || id == "." || id == ".." {
		return "", false
	}
	return filepath.Join(s.dir, scope, "docs", id+".json"), true
}

func (s *LocalState) get(kindName, id string) (localRecord, bool) {
	path, ok := s.file(kindName, id)
	if !ok {
		return localRecord{}, false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return localRecord{}, false
	}
	var r localRecord
	if json.Unmarshal(raw, &r) != nil || r.Hash == "" {
		return localRecord{}, false
	}
	return r, true
}

func (s *LocalState) put(kindName, id string, r localRecord) error {
	path, ok := s.file(kindName, id)
	if !ok {
		return nil
	}
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return writeStateFile(path, raw)
}

func (s *LocalState) drop(kindName, id string) {
	if path, ok := s.file(kindName, id); ok {
		_ = os.Remove(path)
	}
}

// SharedMarker is the file under a scope folder that says the kind root's
// project is shared (MarkShared); the write guard reads it.
const SharedMarker = "shared.json"

// SharedInfo is the content of SharedMarker.
type SharedInfo struct {
	Project   string `json:"project"`
	Workspace string `json:"workspace,omitempty"`
	Primary   string `json:"primary"`
	Checked   string `json:"checked"`
}

// MarkShared records, for every kind root of s, that its project is
// shared (info) or, with info nil, that it is not: the write guard then
// knows without asking the server.
func (s *LocalState) MarkShared(info *SharedInfo) error {
	var errs []error
	for _, scope := range s.scopes {
		path := filepath.Join(s.dir, scope, SharedMarker)
		if info == nil {
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				errs = append(errs, err)
			}
			continue
		}
		c := *info
		if c.Checked == "" {
			c.Checked = time.Now().UTC().Format(time.RFC3339)
		}
		raw, err := json.Marshal(c)
		if err != nil {
			return err
		}
		errs = append(errs, writeStateFile(path, raw))
	}
	return errors.Join(errs...)
}

// SharedRoot reads the marker MarkShared wrote under dir for a kind root:
// the project's SharedInfo and true when it was last found shared, false
// when it was found unshared or never asked.
func SharedRoot(dir, root string) (SharedInfo, bool) {
	raw, err := os.ReadFile(filepath.Join(dir, ScopeOf(root), SharedMarker))
	if err != nil {
		return SharedInfo{}, false
	}
	var info SharedInfo
	if json.Unmarshal(raw, &info) != nil {
		return SharedInfo{}, false
	}
	return info, true
}

// writeStateFile writes data to path atomically (0600, folders 0700).
func writeStateFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".state-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		os.Remove(name)
		return err
	}
	return nil
}

// docHash is the hash LocalState compares: of the document as the
// Markdown it renders to, so a copy read back from any store hashes the
// same as long as its fields are the same.
func docHash(d *model.Document) (string, error) {
	doc, err := markdown.RenderDocument(d)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(doc))
	return hex.EncodeToString(sum[:]), nil
}

// TrackLocal makes m guard local, one of its copies other than the
// primary, against overwriting hand edits, keeping its records in state
// (see the package comment above ErrLocalEdit). It is meant for a primary
// that is not on this machine; Open turns it on for shared projects only.
func (m *MultiStore) TrackLocal(local Store, state *LocalState) {
	m.local, m.localState = local, state
}

// Tracked is the local copy TrackLocal tracks (nil when none).
func (m *MultiStore) Tracked() Store { return m.local }

// LocalEdit reports a hand edit in the tracked local copy of a document
// that the primary does not have yet; nil when nothing is tracked, the
// copy does not exist, or it holds no such edit. When no usable record
// exists (the first command after an upgrade, a copy replaced by git) it
// compares the copy with the primary's: an equal copy is recorded as
// clean, a copy with the primary's updated and another content holds a
// hand edit, and a copy with another updated is another version that the
// next write replaces. The version a hand edit was made on is recorded too:
// once found, it stays a hand edit when the primary's copy changes.
func (m *MultiStore) LocalEdit(ctx context.Context, kindName, id string) (*LocalEdit, error) {
	if m.local == nil {
		return nil, nil
	}
	l, err := m.local.Get(ctx, kindName, id)
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the local copy %q of %s %s: %w", m.local.Name(), kindName, id, err)
	}
	h, err := docHash(l)
	if err != nil {
		return nil, err
	}
	if rec, ok := m.localState.get(kindName, id); ok {
		if rec.Hash == h {
			return nil, nil
		}
		if l.FrontMatter.Updated == rec.Updated {
			return m.localEdit(kindName, l, rec.Updated), nil
		}
	}
	p, err := m.Primary().Get(ctx, kindName, id)
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if l.FrontMatter.Updated != p.FrontMatter.Updated {
		return nil, nil
	}
	ph, err := docHash(p)
	if err != nil {
		return nil, err
	}
	_ = m.localState.put(kindName, id, localRecord{Hash: ph, Updated: p.FrontMatter.Updated})
	if ph == h {
		return nil, nil
	}
	return m.localEdit(kindName, l, p.FrontMatter.Updated), nil
}

func (m *MultiStore) localEdit(kindName string, l *model.Document, base string) *LocalEdit {
	if l.Kind == "" {
		l.Kind = kindName
	}
	e := &LocalEdit{Store: m.local.Name(), Primary: m.Primary().Name(), Doc: l, Base: base}
	if f, ok := m.local.(interface{ AbsPath(kind, rel string) string }); ok && l.Path != "" {
		e.File = f.AbsPath(kindName, l.Path)
	}
	return e
}

// checkLocal refuses a write over a recorded hand edit (ErrLocalEdit)
// unless ctx allows it (WithLocalOverwrite). It reads only the local copy
// and its record, never the primary.
func (m *MultiStore) checkLocal(ctx context.Context, kindName, id string) error {
	if m.local == nil || localOverwrite(ctx) {
		return nil
	}
	rec, ok := m.localState.get(kindName, id)
	if !ok {
		return nil
	}
	l, err := m.local.Get(ctx, kindName, id)
	if err != nil {
		return nil // no copy to lose (or none readable): the write recreates it
	}
	h, err := docHash(l)
	if err != nil || h == rec.Hash || l.FrontMatter.Updated != rec.Updated {
		return nil
	}
	e := m.localEdit(kindName, l, rec.Updated)
	where := e.Store
	if e.File != "" {
		where = e.File
	}
	return fmt.Errorf("%w: %s %s (%s)", ErrLocalEdit, kindName, id, where)
}

// recordLocal records the tracked copy of a document after a write: the
// hash of the copy as it reads back and its updated.
func (m *MultiStore) recordLocal(ctx context.Context, kindName, id string) {
	if m.local == nil {
		return
	}
	l, err := m.local.Get(ctx, kindName, id)
	if err != nil {
		m.localState.drop(kindName, id)
		return
	}
	h, err := docHash(l)
	if err != nil {
		m.localState.drop(kindName, id)
		return
	}
	_ = m.localState.put(kindName, id, localRecord{Hash: h, Updated: l.FrontMatter.Updated})
}

// localWritten reports whether the fan-out error err left the tracked
// copy written.
func (m *MultiStore) localWritten(err error) bool {
	if err == nil {
		return true
	}
	var fe *FanoutError
	if !errors.As(err, &fe) {
		return false
	}
	_, failed := fe.Failed[m.local.Name()]
	return !failed
}
