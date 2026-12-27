package export

import (
	"bufio"
	"errors"
	"io"
	"os"
)

// tempFile makes a file without a name for others to find, where the system
// allows that: an export holds a whole conversation, and an ended process must
// not leave it behind. It is in dir, on the disk that takes the export, and
// not in the system's folder, which can be in memory; that is only for a dir
// that takes no file. The caller closes it with drop.
func tempFile(dir string) (*os.File, error) {
	f, err := os.CreateTemp(dir, ".clued-export-*")
	if err != nil {
		if f, err = os.CreateTemp("", "clued-export-*"); err != nil {
			return nil, err
		}
	}
	_ = os.Remove(f.Name()) // Windows keeps the name of an open file
	return f, nil
}

func drop(f *os.File) {
	_ = f.Close()
	_ = os.Remove(f.Name())
}

// spool keeps the entries of a list in a temporary file, so that the last ones
// can be dropped again.
type spool struct {
	f    *os.File
	w    *bufio.Writer
	ends []int64 // of each entry
}

func newSpool(dir string) (*spool, error) {
	f, err := tempFile(dir)
	if err != nil {
		return nil, err
	}
	return &spool{f: f, w: bufio.NewWriterSize(f, 1<<16)}, nil
}

func (s *spool) size() int64 {
	if len(s.ends) == 0 {
		return 0
	}
	return s.ends[len(s.ends)-1]
}

func (s *spool) add(entry []byte) error {
	s.ends = append(s.ends, s.size()+int64(len(entry)))
	_, err := s.w.Write(entry)
	return err
}

// truncate drops all entries but the first n.
func (s *spool) truncate(n int) error {
	if n == len(s.ends) {
		return nil
	}
	s.ends = s.ends[:n]
	if err := s.w.Flush(); err != nil {
		return err
	}
	_, err := s.f.Seek(s.size(), io.SeekStart)
	return errors.Join(err, s.f.Truncate(s.size()))
}

// copyTo writes the entries to w. None can be added after it.
func (s *spool) copyTo(w io.Writer) error {
	if err := s.w.Flush(); err != nil {
		return err
	}
	if _, err := s.f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	_, err := io.Copy(w, s.f)
	return err
}

func (s *spool) drop() {
	if s != nil {
		drop(s.f)
	}
}
