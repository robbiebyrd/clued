package reposettings

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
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

// GitFailed is why git does not tell the repository of a folder in the checkout top that has a
// .git. err is git's failure, nil when it names none all the same, and named is whether it
// named the top folder. It is a Lasting when git is not there or may not be run, and when git
// itself has answered: a start that failed for another reason, or a git that a signal ended,
// can work the next time. It is not for a git that ran out of time.
func GitFailed(err error, top string, named bool) error {
	const until = ", what comes from there goes out under the strictest settings on this machine"
	folder := filepath.Base(top)
	var ended *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &ended) && ended.ExitCode() < 0:
		return &passing{"git was ended before it answered", err}
	case ended != nil:
		if said := err.Error(); strings.Contains(said, "safe.directory") || strings.Contains(said, "dubious ownership") {
			return &Lasting{"git refuses the owner of the folder " + folder + ", so its repository cannot be told; until `git config --global --add safe.directory …/" + folder + "` is run, with the whole path" + until, err}
		}
	case errors.Is(err, exec.ErrNotFound), errors.Is(err, exec.ErrDot), errors.Is(err, fs.ErrPermission):
		return &Lasting{"git cannot be started, so the repository of the folder cannot be told; until git is on the PATH of the agent and can be run" + until, err}
	default:
		return &passing{"git could not be started this time", err}
	}
	if named {
		return &Lasting{"git does not say whether the repository has an origin; until it does" + until, err}
	}
	return &Lasting{"git does not name the repository of the folder; until it does" + until, err}
}

// What follows when a file cannot be written.
const (
	noFetch  = "so no settings of a repository can be fetched; once it can be written that is over, and until then the data of a repository without settings here goes out under the strictest settings on this machine"
	askAgain = "so each call asks the server again for the settings of that repository; once it can be written that is over"
)

// cannotWrite is err, of writing the file name below the folder of the clued config file, with
// a text that is the same each time: what cannot be written and, when it lasts, what follows.
// It is a Lasting when nobody but a person ends it, which is for the errors of lastingWrites
// alone. What is no error of the file system stays as it is.
func cannotWrite(name, follows string, err error) error {
	why := FileError(err)
	if why == nil {
		return err
	}
	what := name
	if (errors.Is(why, fs.ErrPermission) || errors.Is(why, syscall.EROFS)) && !inTheWay(name, err) {
		if what = "the folder of the clued config file"; path.Dir(name) != "." {
			what = "the folder " + path.Dir(name) + " beside the clued config file"
		}
	}
	if slices.ContainsFunc(lastingWrites, func(last error) bool { return errors.Is(why, last) }) {
		return &Lasting{fmt.Sprintf("%s cannot be written (%v), %s", what, why, follows), err}
	}
	return &passing{fmt.Sprintf("%s cannot be written now (%v)", what, why), err}
}

// inTheWay reports whether the file name, which is there, is what err was about, and not the
// folder that lets no file be made in it. A file is written beside itself and then put in its
// place, so at the second step the folder can be written.
func inTheWay(name string, err error) bool {
	if errors.Is(err, syscall.EROFS) {
		return false
	}
	if _, ok := errors.AsType[*os.LinkError](err); ok {
		return true
	}
	file, ok := errors.AsType[*fs.PathError](err)
	if !ok || filepath.Base(file.Path) != path.Base(name) {
		return false
	}
	_, gone := os.Lstat(file.Path)
	return gone == nil
}

// lastingWrites are the errors that no later call ends by itself. A full disk, too many open
// files or an interrupted call can be over the next time. So can a folder that is not there,
// since the store makes its folders. os.Rename says EEXIST for a folder in the file's place.
var lastingWrites = []error{fs.ErrPermission, syscall.EROFS, syscall.ENOTDIR, syscall.EISDIR, syscall.EEXIST, syscall.ENAMETOOLONG, syscall.ELOOP}

// passing is an error that can be over the next time, with a text that has no path.
type passing struct {
	text string
	err  error
}

func (p *passing) Error() string { return p.text }
func (p *passing) Unwrap() error { return p.err }

// FileError is what the file system said in err, without a path, or nil.
func FileError(err error) error {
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
