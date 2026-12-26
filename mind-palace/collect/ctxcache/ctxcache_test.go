package ctxcache

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := PathFor(dir, t.TempDir())
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	err := Update(path, func(f *File) {
		f.Root = "/r"
		f.WarmedAt = at
		f.Entries["git"] = Entry{Fingerprint: "abc", CollectedAt: at, Data: json.RawMessage(`{"a":1}`)}
	})
	if err != nil {
		t.Fatal(err)
	}
	got := Load(path)
	if got.Schema != Schema || got.Root != "/r" || !got.WarmedAt.Equal(at) {
		t.Fatalf("header: %+v", got)
	}
	e := got.Entries["git"]
	if e.Fingerprint != "abc" || !e.CollectedAt.Equal(at) || string(e.Data) != `{"a":1}` {
		t.Fatalf("entry: %+v", e)
	}
}

func TestModes(t *testing.T) {
	dir := t.TempDir()
	path := PathFor(dir, t.TempDir())
	if err := Update(path, func(f *File) { f.Entries["x"] = Entry{} }); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("file mode %v", fi.Mode().Perm())
	}
	di, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if di.Mode().Perm() != 0o700 {
		t.Errorf("dir mode %v", di.Mode().Perm())
	}
	if _, err := os.Stat(path + ".lock"); !os.IsNotExist(err) {
		t.Errorf("lock left behind: %v", err)
	}
}

func TestUnreadableIsEmpty(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]string{
		"missing":   "",
		"truncated": `{"schema":1,"entries":{"a":`,
		"other":     `{"schema":99,"root":"/r","entries":{"a":{"fingerprint":"x"}}}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(dir, name+".json")
			if body != "" {
				if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			f := Load(path)
			if len(f.Entries) != 0 || f.Root != "" {
				t.Fatalf("not empty: %+v", f)
			}
			if f.Entries == nil || f.Schema != Schema {
				t.Fatalf("want usable empty file, got %+v", f)
			}
		})
	}
}

func TestConcurrentUpdates(t *testing.T) {
	path := PathFor(t.TempDir(), t.TempDir())
	const n = 20
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			key := fmt.Sprintf("s%d", i)
			for {
				err := Update(path, func(f *File) { f.Entries[key] = Entry{Fingerprint: key} })
				if errors.Is(err, ErrLocked) {
					time.Sleep(time.Millisecond)
					continue
				}
				if err != nil {
					t.Error(err)
				}
				return
			}
		}()
	}
	wg.Wait()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var f File
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatalf("file does not parse: %v", err)
	}
	if len(f.Entries) != n {
		t.Fatalf("%d entries, want %d", len(f.Entries), n)
	}
}

func TestStaleLockIsTaken(t *testing.T) {
	path := PathFor(t.TempDir(), t.TempDir())
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	lock := path + ".lock"
	if err := os.WriteFile(lock, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Update(path, func(f *File) { f.Entries["a"] = Entry{} }); !errors.Is(err, ErrLocked) {
		t.Fatalf("fresh lock: err = %v, want ErrLocked", err)
	}
	old := time.Now().Add(-2 * time.Minute)
	if err := os.Chtimes(lock, old, old); err != nil {
		t.Fatal(err)
	}
	if err := Update(path, func(f *File) { f.Entries["a"] = Entry{} }); err != nil {
		t.Fatalf("stale lock blocked: %v", err)
	}
	if _, ok := Load(path).Entries["a"]; !ok {
		t.Fatal("entry missing")
	}
}

func TestSymlinkedRootSharesTheFile(t *testing.T) {
	dir := t.TempDir()
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skip(err)
	}
	if PathFor(dir, real) != PathFor(dir, link) {
		t.Fatalf("%s != %s", PathFor(dir, real), PathFor(dir, link))
	}
	if PathFor(dir, real) == PathFor(dir, t.TempDir()) {
		t.Fatal("different roots share a file")
	}
}

func TestStamp(t *testing.T) {
	dir := t.TempDir()
	if StampSum(dir, "gh") != "" {
		t.Fatal("missing stamp must be empty")
	}
	if err := Touch(dir, "gh"); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "context", "gh.stamp")
	if err := os.Chtimes(p, time.Unix(1000, 0), time.Unix(1000, 0)); err != nil {
		t.Fatal(err)
	}
	a := StampSum(dir, "gh")
	if a == "" {
		t.Fatal("empty sum")
	}
	if err := os.Chtimes(p, time.Unix(2000, 0), time.Unix(2000, 0)); err != nil {
		t.Fatal(err)
	}
	if StampSum(dir, "gh") == a {
		t.Fatal("sum did not change with mtime")
	}
	fi, _ := os.Stat(p)
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("stamp mode %v", fi.Mode().Perm())
	}
}

func TestDropRemovesTheSourcesFromEveryFile(t *testing.T) {
	dir := t.TempDir()
	a, b := PathFor(dir, t.TempDir()), PathFor(dir, t.TempDir())
	for _, p := range []string{a, b} {
		if err := Update(p, func(f *File) {
			for _, name := range []string{"memory", "session", "git"} {
				f.Entries[name] = Entry{Fingerprint: name, Data: json.RawMessage(`{"text":"secret"}`)}
			}
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := Touch(dir, "memory"); err != nil {
		t.Fatal(err)
	}
	// Another writer holds b for a moment: Drop waits for it.
	lock := b + ".lock"
	if err := os.WriteFile(lock, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	go func() { time.Sleep(50 * time.Millisecond); os.Remove(lock) }()

	if err := Drop(dir, "memory", "session"); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{a, b} {
		f := Load(p)
		_, mem := f.Entries["memory"]
		_, sess := f.Entries["session"]
		if mem || sess || f.Entries["git"].Fingerprint != "git" {
			t.Errorf("%s: entries %v", filepath.Base(p), f.Entries)
		}
		if fi, err := os.Stat(p); err != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v", filepath.Base(p), fi.Mode(), err)
		}
	}
	if StampSum(dir, "memory") == "" {
		t.Error("Drop removed the stamp")
	}
	if err := Drop(t.TempDir(), "memory"); err != nil {
		t.Errorf("no cache directory: %v", err)
	}
}

func TestDropReportsAFileItCouldNotRewrite(t *testing.T) {
	dir := t.TempDir()
	p := PathFor(dir, t.TempDir())
	if err := Update(p, func(f *File) { f.Entries["memory"] = Entry{} }); err != nil {
		t.Fatal(err)
	}
	// A live writer that keeps the lock.
	if err := os.WriteFile(p+".lock", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Drop(dir, "memory"); !errors.Is(err, ErrLocked) {
		t.Errorf("err = %v, want ErrLocked", err)
	}
}

func TestMemoryChanged(t *testing.T) {
	dir := t.TempDir()
	p := PathFor(dir, t.TempDir())
	if err := Update(p, func(f *File) {
		f.Entries["memory"], f.Entries["session"] = Entry{Fingerprint: "m"}, Entry{Fingerprint: "s"}
		f.Entries["touches"] = Entry{Fingerprint: "t"}
	}); err != nil {
		t.Fatal(err)
	}
	if err := MemoryChanged(dir, false); err != nil {
		t.Fatal(err)
	}
	if StampSum(dir, "memory") == "" || StampSum(dir, "session") != "" || len(Load(p).Entries) != 3 {
		t.Fatalf("a write: stamps %q %q, entries %v", StampSum(dir, "memory"), StampSum(dir, "session"), Load(p).Entries)
	}
	if err := MemoryChanged(dir, true); err != nil {
		t.Fatal(err)
	}
	if StampSum(dir, "session") == "" || len(Load(p).Entries) != 0 {
		t.Errorf("a delete: session stamp %q, entries %v", StampSum(dir, "session"), Load(p).Entries)
	}
}

// A report that an earlier version cached can hold the address of the
// repository with a login in it.
func TestAReportOfAnEarlierVersionIsNotServed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.json")
	for _, schema := range []int{1, 2} {
		raw := fmt.Sprintf(`{"schema":%d,"root":"/r","entries":{"git":{"fingerprint":"x","data":{"origin":"https://me:secret@example.com/a.git"}}}}`, schema)
		if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		if f := Load(path); len(f.Entries) != 0 {
			t.Errorf("schema %d: %v", schema, f.Entries)
		}
		if err := Update(path, func(*File) {}); err != nil {
			t.Fatal(err)
		}
		if raw, err := os.ReadFile(path); err != nil || strings.Contains(string(raw), "secret") {
			t.Errorf("schema %d: the file still has it: %s, %v", schema, raw, err)
		}
	}
}
