// Package ctxcache is the per-project cache file of the context collector:
// what each source last collected, with the fingerprint it was valid for.
// The file is 0600 in a 0700 directory under the config directory, is
// replaced atomically, and a missing, damaged or other-version file reads as
// empty so the collector simply collects again.
package ctxcache

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// Schema is the file format version; a file of another version loads empty.
const Schema = 1

// Entry is one source's cached result.
type Entry struct {
	Fingerprint string          `json:"fingerprint"`
	CollectedAt time.Time       `json:"collectedAt"`
	Data        json.RawMessage `json:"data,omitempty"`
}

// File is the content of one project's cache file.
type File struct {
	Schema   int              `json:"schema"`
	Root     string           `json:"root"`
	WarmedAt time.Time        `json:"warmedAt"`
	Entries  map[string]Entry `json:"entries"`
}

// ErrLocked is returned by Update when another writer holds the lock file;
// the caller retries or skips the write.
var ErrLocked = errors.New("ctxcache: cache file is locked")

// staleAfter is how old a lock file must be before it is reclaimed: a writer
// that holds it for longer has died.
const staleAfter = 60 * time.Second

func contextDir(configDir string) string { return filepath.Join(configDir, "context") }

// PathFor is the cache file of the project at root. Symlinks in root are
// resolved so every path to one checkout shares one file.
func PathFor(configDir, root string) string {
	abs, err := filepath.Abs(root)
	if err != nil {
		abs = filepath.Clean(root)
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = resolved
	}
	sum := sha256.Sum256([]byte(abs))
	return filepath.Join(contextDir(configDir), hex.EncodeToString(sum[:])[:16]+".json")
}

func empty() File { return File{Schema: Schema, Entries: map[string]Entry{}} }

// Load reads the cache file. A missing, unreadable, corrupt or other-version
// file is an empty File, never an error.
func Load(path string) File {
	raw, err := os.ReadFile(path)
	if err != nil {
		return empty()
	}
	var f File
	if err := json.Unmarshal(raw, &f); err != nil || f.Schema != Schema {
		return empty()
	}
	if f.Entries == nil {
		f.Entries = map[string]Entry{}
	}
	return f
}

// Update loads the file under an exclusive lock, applies fn and writes the
// result atomically, so concurrent writers lose no entry. It returns
// ErrLocked when the lock is held by a live writer.
func Update(path string, fn func(*File)) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return err
	}
	release, held, err := acquireLock(path + ".lock")
	if err != nil {
		return err
	}
	defer release()
	if held {
		return ErrLocked
	}
	f := Load(path)
	f.Schema = Schema
	fn(&f)
	if f.Entries == nil {
		f.Entries = map[string]Entry{}
	}
	raw, err := json.Marshal(f)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".ctx-*.tmp")
	if err != nil {
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}

// acquireLock creates the lock file exclusively. held reports that a live
// writer has it; a lock older than staleAfter is removed and taken. A lock
// that vanishes between the create and the stat is simply tried again, never
// removed, so a lock another writer just took is not stolen.
func acquireLock(path string) (release func(), held bool, err error) {
	for attempt := 0; attempt < 3; attempt++ {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			f.Close()
			return func() { os.Remove(path) }, false, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return func() {}, false, err
		}
		info, serr := os.Stat(path)
		if errors.Is(serr, os.ErrNotExist) {
			continue
		}
		if serr != nil {
			return func() {}, false, serr
		}
		if time.Since(info.ModTime()) < staleAfter {
			return func() {}, true, nil
		}
		if rerr := os.Remove(path); rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
			return func() {}, false, rerr
		}
	}
	return func() {}, true, nil
}

func stampPath(configDir, source string) string {
	return filepath.Join(contextDir(configDir), filepath.Base(source)+".stamp")
}

// Touch records that something the source depends on changed (a gh login, a
// refresh) by writing its stamp file.
func Touch(configDir, source string) error {
	dir := contextDir(configDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return err
	}
	p := stampPath(configDir, source)
	if err := os.WriteFile(p, nil, 0o600); err != nil {
		return err
	}
	now := time.Now()
	return os.Chtimes(p, now, now)
}

// StampSum is a string that changes whenever the source's stamp is touched,
// and is empty when the stamp does not exist.
func StampSum(configDir, source string) string {
	fi, err := os.Stat(stampPath(configDir, source))
	if err != nil {
		return ""
	}
	sum := sha256.Sum256([]byte(strconv.FormatInt(fi.ModTime().UnixNano(), 10)))
	return hex.EncodeToString(sum[:])
}
