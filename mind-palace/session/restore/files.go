package restore

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/klauspost/compress/zstd"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
)

const (
	privateDir  = 0o700
	privateFile = 0o600
	// maxWindow is the most memory that a compressed file can ask for.
	maxWindow = 128 << 20
)

// open opens a rollout file below the sessions folder, unpacked.
func (r *restorer) open(rel string) (io.Reader, func(), error) {
	f, err := r.root.Open(rel)
	if err != nil {
		return nil, nil, err
	}
	if !strings.HasSuffix(rel, ".zst") {
		return f, func() { f.Close() }, nil
	}
	z, err := zstd.NewReader(f, zstd.WithDecoderConcurrency(1), zstd.WithDecoderLowmem(true), zstd.WithDecoderMaxWindow(maxWindow))
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return z, func() { z.Close(); f.Close() }, nil
}

// goesOn reports whether the file at rel has the place that base names, and
// from where the file itself goes on.
func (r *restorer) goesOn(rel string, base *codex.Base) (own *codex.Base, met bool, err error) {
	in, closeFile, err := r.open(rel)
	if err != nil {
		return nil, false, err
	}
	defer closeFile()
	lines := bufio.NewReaderSize(in, 64<<10)
	for end := int64(0); end == 0 || end < base.EndByte; {
		text, err := lines.ReadString('\n')
		if err == io.EOF {
			return own, false, nil
		}
		if err != nil {
			return nil, false, fmt.Errorf("%s cannot be read: %w", rel, err)
		}
		text = text[:len(text)-1]
		if end == 0 {
			if _, own, err = codex.FirstLine(text); err != nil {
				return nil, false, nil // no rollout
			}
		}
		end += int64(len(text)) + 1
		ends, _ := base.EndsBase(end, text)
		met = ends || base.EndByte == 0
	}
	return own, met, nil
}

// existing looks for the file on disk, in its place or in another folder, as it
// is or compressed. One with the same content takes the place of the restored
// one, and one with other content is refused.
func (r *restorer) existing(f *rollout) error {
	day, err := r.day(f.rel)
	if err != nil {
		return err
	}
	if day != nil {
		defer day.Close()
	}
	for _, name := range []string{f.Name, f.Name + ".zst"} {
		if day == nil {
			break
		}
		if info, err := day.Lstat(name); err == nil && !info.Mode().IsRegular() {
			return fmt.Errorf("%s is there already and is no regular file", filepath.Join(filepath.Dir(f.rel), name))
		} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	for _, file := range r.disk[f.ThreadID] {
		if strings.TrimSuffix(filepath.Base(file.Rel), ".zst") != f.Name {
			continue
		}
		same, err := r.same(file.Rel, f)
		if err != nil {
			return fmt.Errorf("%s is there already and cannot be compared: %w", file.Rel, err)
		}
		if !same {
			return fmt.Errorf("%s is there already with other content, and is not overwritten", file.Rel)
		}
		if f.there == "" {
			f.there = file.Rel
		}
	}
	return nil
}

// same reports whether the file at rel holds what is stored of f.
func (r *restorer) same(rel string, f *rollout) (bool, error) {
	in, closeFile, err := r.open(rel)
	if err != nil {
		return false, err
	}
	defer closeFile()
	sum := sha256.New()
	n, err := io.Copy(sum, io.LimitReader(in, f.size+1))
	return err == nil && n == f.size && [sha256.Size]byte(sum.Sum(nil)) == f.sum, err
}

// day opens the folder of a file, nil when it does not exist.
func (r *restorer) day(rel string) (*os.Root, error) {
	root, err := os.OpenRoot(string(r.root))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	day, err := below(root, filepath.Dir(rel), nil)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return day, err
}

// below opens a folder below dir, and closes dir. It follows no symlink, also
// not one that stays below dir. With made, it makes the folders that are
// missing, and calls it for each.
func below(dir *os.Root, rel string, made func(parent *os.Root, name string) error) (*os.Root, error) {
	at := ""
	for _, name := range strings.Split(filepath.ToSlash(rel), "/") {
		at = filepath.Join(at, name)
		next, err := step(dir, name, at, made)
		dir.Close()
		if err != nil {
			return nil, err
		}
		dir = next
	}
	return dir, nil
}

func step(dir *os.Root, name, at string, made func(*os.Root, string) error) (*os.Root, error) {
	info, err := dir.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) && made != nil {
		if err = dir.Mkdir(name, privateDir); err == nil {
			err = made(dir, name)
		} else if errors.Is(err, fs.ErrExist) {
			err = nil // made by another process since
		}
		if err == nil {
			info, err = dir.Lstat(name)
		}
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s in the Codex sessions folder is a link or a file, and no folder", at)
	}
	next, err := dir.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	// What was opened is what was looked at, and no link that came since.
	if opened, err := next.Stat("."); err != nil || !os.SameFile(info, opened) {
		next.Close()
		return nil, fmt.Errorf("%s in the Codex sessions folder changed while it was opened", at)
	}
	return next, nil
}

// writing is what a restore has done so far. undo takes it back.
type writing struct {
	undos []func() error
	dirs  []*os.Root
}

func (w *writing) onUndo(f func() error) { w.undos = append(w.undos, f) }

func (w *writing) undo() error {
	var errs []error
	for _, f := range slices.Backward(w.undos) {
		if err := f(); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (w *writing) close() {
	for _, d := range w.dirs {
		d.Close()
	}
}

// temporary is a file that is written and has not got its name yet.
type temporary struct {
	*rollout
	day  *os.Root
	name string
	info os.FileInfo
}

// write writes the files that are not there: each under a temporary name in its
// folder, and when all are written, each gets its name.
func (r *restorer) write(ctx context.Context) (err error) {
	files := slices.DeleteFunc(slices.Clone(r.files), func(f *rollout) bool { return f.there != "" })
	if len(files) == 0 {
		return nil
	}
	w := &writing{}
	defer w.close()
	defer func() {
		if err != nil {
			if left := w.undo(); left != nil {
				err = fmt.Errorf("%w; what was written could not be removed: %w", err, left)
			}
		}
	}()
	if err := w.makeRoot(string(r.root)); err != nil {
		return err
	}
	days := map[string]*os.Root{}
	written := make([]*temporary, 0, len(files))
	for _, f := range files {
		dir := filepath.Dir(f.rel)
		if days[dir] == nil {
			if days[dir], err = w.day(string(r.root), dir); err != nil {
				return err
			}
		}
		t, err := r.writeTemporary(ctx, w, days[dir], f)
		if err != nil {
			return err
		}
		written = append(written, t)
	}
	for _, t := range written {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := w.publish(t); err != nil {
			return err
		}
	}
	return nil
}

// makeRoot makes the sessions folder and those above it, when they are missing.
func (w *writing) makeRoot(path string) error {
	var missing []string
	for dir := path; ; dir = filepath.Dir(dir) {
		if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) || dir == filepath.Dir(dir) {
			break
		}
		missing = append(missing, dir)
	}
	for _, dir := range slices.Backward(missing) {
		if err := os.Mkdir(dir, privateDir); err == nil {
			w.onUndo(func() error { return removeEmpty(os.Remove(dir), dir) })
		} else if !errors.Is(err, fs.ErrExist) {
			return err
		}
	}
	return nil
}

// removeEmpty is the error of removing a folder, nil when it stays because
// another process has put something there.
func removeEmpty(err error, dir string) error {
	if entries, readErr := os.ReadDir(dir); err != nil && readErr == nil && len(entries) > 0 {
		return nil
	}
	return err
}

func (w *writing) day(root, rel string) (*os.Root, error) {
	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	made := func(parent *os.Root, name string) error {
		// parent is closed by then.
		keep, err := parent.OpenRoot(".")
		if err != nil {
			return errors.Join(err, parent.Remove(name))
		}
		w.dirs = append(w.dirs, keep)
		w.onUndo(func() error { return removeEmpty(keep.Remove(name), filepath.Join(keep.Name(), name)) })
		return nil
	}
	day, err := below(dir, rel, made)
	if err == nil {
		w.dirs = append(w.dirs, day)
	}
	return day, err
}

// writeTemporary writes the lines of f, which have to be those that were
// checked. The name is none that Codex or the capture takes for a rollout.
func (r *restorer) writeTemporary(ctx context.Context, w *writing, day *os.Root, f *rollout) (*temporary, error) {
	t := &temporary{rollout: f, day: day, name: ".clued-restore-" + rand.Text() + ".tmp"}
	file, err := day.OpenFile(t.name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, privateFile)
	if err != nil {
		return nil, err
	}
	w.onUndo(func() error { return day.Remove(t.name) })
	sum := sha256.New()
	out := bufio.NewWriterSize(io.MultiWriter(file, sum), 64<<10)
	_, err = r.each(ctx, f, func(l session.OriginalLine) error {
		_, err := out.WriteString(l.Original + "\n")
		return err
	})
	if err == nil {
		err = out.Flush()
	}
	if err == nil && [sha256.Size]byte(sum.Sum(nil)) != f.sum {
		err = fmt.Errorf("the stored lines of %s changed while they were read; try again", f.Name)
	}
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return nil, err
	}
	// The time of the last line: a session of last year is not one of today
	// for the capture and for Codex.
	if !f.last.IsZero() && f.last.Before(time.Now()) {
		if err := day.Chtimes(t.name, f.last, f.last); err != nil {
			return nil, err
		}
	}
	t.info, err = day.Lstat(t.name)
	return t, err
}

// link gives a file a second name, and fails when the name is taken. Tests
// replace it.
var link = (*os.Root).Link

// publish gives a written file its name. A rename would overwrite a file that
// has come since; a link does not. Where the file system has no links, the
// rename follows a last look.
func (w *writing) publish(t *temporary) error {
	err := link(t.day, t.name, t.Name)
	if err != nil && !errors.Is(err, fs.ErrExist) {
		if _, err = t.day.Lstat(t.Name); errors.Is(err, fs.ErrNotExist) {
			err = t.day.Rename(t.name, t.Name)
		} else if err == nil {
			err = fs.ErrExist
		}
	}
	if errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("%s has come since it was looked for, and is not overwritten", t.rel)
	}
	if err != nil {
		return err
	}
	w.onUndo(func() error {
		// Only the file as it was written: Codex can have gone on with it.
		now, err := t.day.Lstat(t.Name)
		if err != nil {
			return err
		}
		if !os.SameFile(now, t.info) || now.Size() != t.info.Size() {
			return fmt.Errorf("%s is in use", t.rel)
		}
		return t.day.Remove(t.Name)
	})
	if err := t.day.Remove(t.name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
