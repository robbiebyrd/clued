package store_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/kind"
	"github.com/robbiebyrd/clued/mind-palace/store"
	"github.com/robbiebyrd/clued/mind-palace/store/filestore"
	"github.com/robbiebyrd/clued/mind-palace/store/memstore"
)

var ctx = context.Background()

// trackedMulti is a shared project's store: a memory primary (the server)
// and a file copy tracked for hand edits.
func trackedMulti(t *testing.T) (*store.MultiStore, *memstore.Store, *filestore.Store, string) {
	t.Helper()
	root := t.TempDir()
	roots := map[string]string{kind.Plan: filepath.Join(root, "plans"), kind.Story: filepath.Join(root, "stories")}
	primary, files := memstore.New("server"), filestore.New("file", roots)
	if err := files.Init(ctx); err != nil {
		t.Fatal(err)
	}
	m := store.NewMulti(primary, files)
	state := t.TempDir()
	m.TrackLocal(files, store.NewLocalState(state, roots))
	return m, primary, files, state
}

func TestTrackedPutRefusesToOverwriteAHandEdit(t *testing.T) {
	m, primary, files, _ := trackedMulti(t)
	d := plan("0001-abc")
	d.FrontMatter.Updated = "2026-01-01T00:00:00.000Z"
	if err := m.Put(ctx, d); err != nil {
		t.Fatal(err)
	}
	if e, err := m.LocalEdit(ctx, kind.Plan, d.ID()); err != nil || e != nil {
		t.Fatalf("LocalEdit right after a write = %+v, %v", e, err)
	}

	file := files.AbsPath(kind.Plan, d.Path)
	raw, _ := os.ReadFile(file)
	if err := os.WriteFile(file, append(raw, "\nhand edit\n"...), 0o644); err != nil {
		t.Fatal(err)
	}
	e, err := m.LocalEdit(ctx, kind.Plan, d.ID())
	if err != nil || e == nil {
		t.Fatalf("LocalEdit after a hand edit = %+v, %v", e, err)
	}
	if e.Base != d.FrontMatter.Updated || e.File != file || e.Store != "file" || e.Primary != "server" || !strings.Contains(e.Doc.Content, "hand edit") {
		t.Errorf("LocalEdit = %+v", e)
	}

	next := plan("0001-abc")
	next.FrontMatter.Updated = "2026-01-02T00:00:00.000Z"
	next.FrontMatter.Status = "validated"
	for name, put := range map[string]func() error{
		"Put":   func() error { return m.Put(ctx, next) },
		"PutIf": func() error { return m.PutIf(ctx, next, d.FrontMatter.Updated) },
	} {
		if err := put(); !errors.Is(err, store.ErrLocalEdit) || !strings.Contains(err.Error(), file) {
			t.Errorf("%s over a hand edit = %v, want ErrLocalEdit naming the file", name, err)
		}
	}
	if got, _ := primary.Get(ctx, kind.Plan, d.ID()); got.FrontMatter.Status != "pending" {
		t.Error("a refused write reached the primary")
	}
	if raw, _ := os.ReadFile(file); !strings.Contains(string(raw), "hand edit") {
		t.Error("a refused write overwrote the file")
	}

	// A write that carries the edit (the push, or an update) may replace it.
	next.Content = e.Doc.Content
	if err := m.PutIf(store.WithLocalOverwrite(ctx), next, d.FrontMatter.Updated); err != nil {
		t.Fatal(err)
	}
	if e, err := m.LocalEdit(ctx, kind.Plan, d.ID()); err != nil || e != nil {
		t.Errorf("LocalEdit after the push = %+v, %v", e, err)
	}

	if err := m.Delete(ctx, kind.Plan, d.ID()); err != nil {
		t.Fatal(err)
	}
	if e, err := m.LocalEdit(ctx, kind.Plan, d.ID()); err != nil || e != nil {
		t.Errorf("LocalEdit after a delete = %+v, %v", e, err)
	}
}

func TestUntrackedMultiOverwritesAsBefore(t *testing.T) {
	root := t.TempDir()
	files := filestore.New("file", map[string]string{kind.Plan: filepath.Join(root, "plans"), kind.Story: filepath.Join(root, "stories")})
	m := store.NewMulti(memstore.New("server"), files)
	d := plan("0001-abc")
	if err := m.Put(ctx, d); err != nil {
		t.Fatal(err)
	}
	file := files.AbsPath(kind.Plan, d.Path)
	raw, _ := os.ReadFile(file)
	_ = os.WriteFile(file, append(raw, "\nhand edit\n"...), 0o644)
	if e, err := m.LocalEdit(ctx, kind.Plan, d.ID()); err != nil || e != nil {
		t.Errorf("LocalEdit without tracking = %+v, %v", e, err)
	}
	if err := m.Put(ctx, d); err != nil {
		t.Errorf("Put without tracking = %v", err)
	}
}

func TestSharedMarker(t *testing.T) {
	dir, root := t.TempDir(), t.TempDir()
	st := store.NewLocalState(dir, map[string]string{kind.Plan: root})
	if _, ok := store.SharedRoot(dir, root); ok {
		t.Fatal("a marker before MarkShared")
	}
	if err := st.MarkShared(&store.SharedInfo{Project: "team__thing", Workspace: "Team", Primary: "clued-server"}); err != nil {
		t.Fatal(err)
	}
	info, ok := store.SharedRoot(dir, root)
	if !ok || info.Project != "team__thing" || info.Checked == "" {
		t.Errorf("marker = %+v, %v", info, ok)
	}
	if fi, err := os.Stat(filepath.Join(dir, store.ScopeOf(root), store.SharedMarker)); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("marker mode = %v, %v", fi, err)
	}
	if err := st.MarkShared(nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := store.SharedRoot(dir, root); ok {
		t.Error("the marker survived MarkShared(nil)")
	}
}
