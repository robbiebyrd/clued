package daemon

import (
	"encoding/binary"
	"io/fs"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// watchOpens returns the names of the files and folders under root that were
// opened since it was last called.
func watchOpens(t *testing.T, root string) func() map[string]bool {
	t.Helper()
	fd, err := syscall.InotifyInit1(syscall.IN_NONBLOCK | syscall.IN_CLOEXEC)
	if err != nil {
		t.Skip("no inotify:", err)
	}
	t.Cleanup(func() { _ = syscall.Close(fd) })
	dirs := map[int32]string{}
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return err
		}
		wd, err := syscall.InotifyAddWatch(fd, path, syscall.IN_OPEN)
		dirs[int32(wd)] = path
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	read := func() map[string]bool {
		out := map[string]bool{}
		buf := make([]byte, 1<<20)
		for {
			n, err := syscall.Read(fd, buf)
			if err != nil || n <= 0 {
				return out
			}
			for b := buf[:n]; len(b) >= syscall.SizeofInotifyEvent; {
				wd, size := int32(binary.NativeEndian.Uint32(b)), int(binary.NativeEndian.Uint32(b[12:]))
				name := strings.TrimRight(string(b[syscall.SizeofInotifyEvent:syscall.SizeofInotifyEvent+size]), "\x00")
				out[filepath.Join(dirs[wd], name)] = true
				b = b[syscall.SizeofInotifyEvent+size:]
			}
		}
	}
	read() // what the walk itself opened
	return read
}
