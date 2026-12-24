package restore

import (
	"errors"
	"os"
	"testing"
)

// WithoutLinks makes the file system one that has no hard links. before is
// called before each try.
func WithoutLinks(t testing.TB, before func()) {
	link = func(*os.Root, string, string) error {
		before()
		return errors.ErrUnsupported
	}
	t.Cleanup(func() { link = (*os.Root).Link })
}
