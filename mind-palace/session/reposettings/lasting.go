package reposettings

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

// Lasting is why the repository of some data cannot be told, or why nothing of a
// repository's settings can be fetched or kept, when no later call ends that by itself.
// Such data does not wait, since it would wait for ever: without settings of its own it goes
// out under those of Strictest. The text says what ends it, and has no path.
type Lasting struct {
	text string
	err  error
}

func (l *Lasting) Error() string { return l.text }
func (l *Lasting) Unwrap() error { return l.err }

// Lasts is the Lasting in err, nil for a reason that can pass: a time that was over, a lock
// that is held, a login that changed, a file that cannot be read (Unreadable).
func Lasts(err error) *Lasting {
	l, _ := errors.AsType[*Lasting](err)
	return l
}

// GitFailed is the Lasting for a folder in the checkout top that has a .git, and of which git
// does not tell the repository. err is git's failure, nil when it names none all the same,
// and named is whether it named the top folder. It is not for a git that ran out of time.
func GitFailed(err error, top string, named bool) error {
	const until = ", what comes from there goes out under the strictest settings on this machine"
	folder := filepath.Base(top)
	var ended *exec.ExitError
	switch {
	case err != nil && !errors.As(err, &ended):
		return &Lasting{"git cannot be started, so the repository of the folder cannot be told; until git is on the PATH of the agent" + until, err}
	case err != nil && (strings.Contains(err.Error(), "safe.directory") || strings.Contains(err.Error(), "dubious ownership")):
		return &Lasting{"git refuses the owner of the folder " + folder + ", so its repository cannot be told; until `git config --global --add safe.directory …/" + folder + "` is run, with the whole path" + until, err}
	case named:
		return &Lasting{"git does not say whether the repository has an origin; until it does" + until, err}
	}
	return &Lasting{"git does not name the repository of the folder; until it does" + until, err}
}

// CannotWrite is err, of writing the file name beside the clued config file, as a Lasting when
// it is one of the file system, and else as it is. name is how the user knows the file.
func CannotWrite(name string, err error) error {
	why := fileError(err)
	if why == nil || Lasts(err) != nil {
		return err
	}
	what := name
	if errors.Is(why, fs.ErrPermission) || errors.Is(why, syscall.EROFS) {
		what = "the folder of the clued config file"
	}
	return &Lasting{fmt.Sprintf("%s cannot be written (%v), so no settings of a repository can be fetched or kept; once it can be written that is over, and until then the data of a repository without settings here goes out under the strictest settings on this machine", what, why), err}
}

// fileError is what the file system said in err, without a path, or nil.
func fileError(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return nil
	}
	if file, ok := errors.AsType[*fs.PathError](err); ok {
		return file.Err
	}
	if link, ok := errors.AsType[*os.LinkError](err); ok {
		return link.Err
	}
	if no, ok := errors.AsType[syscall.Errno](err); ok {
		return no
	}
	return nil
}
