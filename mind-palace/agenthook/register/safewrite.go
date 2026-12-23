package register

import (
	"fmt"
	"os"
	"path/filepath"
)

// WriteFileSafely replaces path with data: the file keeps its mode (0644 for
// a new file), a symlink is written through to its target (so a dotfiles
// link stays a link), and the data goes to a temporary file in the target's
// directory that is synced and renamed over it; a dangling symlink is
// refused. On any error the original is untouched, no temporary file is
// left, and the error names the file.
func WriteFileSafely(path string, data []byte) error {
	return writeFileMode(path, data, 0o644)
}

// writeFileMode is WriteFileSafely with the mode of a file that does not exist yet.
func writeFileMode(path string, data []byte, newMode os.FileMode) error {
	return writeFileChecked(path, data, newMode, nil)
}

// writeFileChecked is writeFileMode that calls check, when given, once the new
// data is on disk and just before the rename; its error leaves path as it is
// and is returned as it is.
func writeFileChecked(path string, data []byte, newMode os.FileMode, check func() error) error {
	target := path
	if p, err := filepath.EvalSymlinks(path); err == nil {
		target = p
	} else if fi, lerr := os.Lstat(path); lerr == nil && fi.Mode()&os.ModeSymlink != 0 {
		// A link whose target cannot be reached cannot be written through,
		// and replacing it with a file would break the user's link.
		return fmt.Errorf("write %s: a dangling symlink (%v); point it at a file or remove it", path, err)
	}
	mode := newMode
	if fi, err := os.Stat(target); err == nil {
		mode = fi.Mode().Perm()
	}
	f, err := os.CreateTemp(filepath.Dir(target), ".clued-*.tmp")
	if err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	tmp := f.Name()
	fail := func(err error) error {
		f.Close()
		os.Remove(tmp)
		return fmt.Errorf("write %s: %w", path, err)
	}
	if _, err := f.Write(data); err != nil {
		return fail(err)
	}
	if err := f.Chmod(mode); err != nil {
		return fail(err)
	}
	if err := f.Sync(); err != nil {
		return fail(err)
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("write %s: %w", path, err)
	}
	if check != nil {
		if err := check(); err != nil {
			os.Remove(tmp)
			return err
		}
	}
	if err := os.Rename(tmp, target); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}
