// Package realpath gives a folder of this machine without the symlinks in its
// name, for rules that are asked for the same folder with every line and event.
// It keeps each answer for a moment, and no caller has to wait for a file system
// that does not answer. Never ask it for a path of another machine.
package realpath

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/timescale"
)

const (
	// KeptFor is how long an answer is used again: a link that is made or changed
	// counts after that.
	KeptFor = time.Second
	// Limit is how long a caller waits that has more to do. It is well below the
	// second in which it has to be told whether a session is excluded.
	Limit = 500 * time.Millisecond * timescale.Factor
	// keep is the number of names from which on old answers are dropped.
	keep = 4096
)

// look is one question to the file system. real and err are read once done is closed.
type look struct {
	began time.Time
	done  chan struct{}
	real  string
	err   error // one that can pass
	// before is the last answer for the name, "" for none.
	before string
}

func (l *look) answered() bool {
	select {
	case <-l.done:
		return true
	default:
		return false
	}
}

var (
	mu    sync.Mutex
	looks = map[string]*look{}
	eval  atomic.Pointer[func(string) (string, error)]
)

// Replace has eval asked in place of filepath.EvalSymlinks, until restore. It is
// for tests, of a file system that does not answer.
func Replace(with func(string) (string, error)) (restore func()) {
	old := eval.Swap(&with)
	return func() { eval.Store(old) }
}

// Of is Resolve(dir), or its answer of the last second. When the file system does
// not answer within Limit, or with an error that can pass, it is the last answer that
// it gave for dir, however old. Without one, told is false: at once after an error, and
// else once the question is as old as Limit. A patient caller gets that only when ctx
// ends, and the question is asked again until then. The question goes on after the call,
// so that a later one can have the answer.
func Of(ctx context.Context, dir string, patient bool) (real string, told bool) {
	for {
		mu.Lock()
		l := looks[dir]
		if l == nil || time.Since(l.began) >= KeptFor && l.answered() {
			l = ask(dir, l)
		}
		mu.Unlock()
		if !l.wait(ctx, patient) {
			return l.before, l.before != ""
		}
		if l.err == nil {
			return l.real, true
		}
		if l.before != "" || !patient || !sleep(ctx, KeptFor-time.Since(l.began)) {
			return l.before, l.before != ""
		}
	}
}

// wait reports whether the look has an answer, for which it waits as Of says.
func (l *look) wait(ctx context.Context, patient bool) bool {
	if l.answered() {
		return true
	}
	if left := Limit - time.Since(l.began); left > 0 {
		timer := time.NewTimer(left)
		defer timer.Stop()
		select {
		case <-l.done:
			return true
		case <-ctx.Done():
			return false
		case <-timer.C:
		}
	}
	if l.before != "" || !patient {
		return false
	}
	select {
	case <-l.done:
		return true
	case <-ctx.Done():
		return false
	}
}

// sleep reports whether the time went by before ctx ended.
func sleep(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// ask begins a look. last is the one before it, nil for none.
func ask(dir string, last *look) *look {
	if len(looks) >= keep {
		for name, l := range looks {
			if time.Since(l.began) >= KeptFor && l.answered() {
				delete(looks, name)
			}
		}
	}
	l := &look{began: time.Now(), done: make(chan struct{})}
	if last != nil {
		if l.before = last.real; last.err != nil {
			l.before = last.before
		}
	}
	looks[dir] = l
	go func() {
		defer close(l.done)
		l.real, l.err = Resolve(dir)
	}()
	return l
}

// Resolve is dir without symlinks: the deepest folder of it that can be resolved, and
// the rest of the name. So it is for a folder that is not there, and for one that will
// not be resolved later either: without permission, by a link that leads to itself, by a
// name that is too long. A link in that rest is followed by what it says, since the name
// of its target is known also while the target is away. The error is one that can pass,
// such as that of a share which is away: a link could be missed then. An error of the
// system that is not known to last counts as one that can pass, because what is stored by
// a wrong answer stays stored, while what waits for the right one is stored later.
func Resolve(dir string) (string, error) {
	links := maxLinks
	real, err := follow(dir, &links)
	if errors.Is(err, errLinks) {
		links = -1
		return follow(dir, &links)
	}
	return real, err
}

// maxLinks is how many links are followed one by one, as many as Linux follows.
const maxLinks = 40

var errLinks = errors.New("too many links")

// follow is Resolve, with errLinks once more than links were followed one by one. When
// that is below 0 none is.
func follow(dir string, links *int) (string, error) {
	resolve := filepath.EvalSymlinks
	if with := eval.Load(); with != nil {
		resolve = *with
	}
	real, err := resolve(dir)
	if err == nil {
		return real, nil
	}
	if passes(err) && !strings.ContainsRune(dir, 0) {
		return "", err
	}
	at := strings.LastIndexByte(filepath.ToSlash(dir), '/') // not filepath.Dir, which takes ".." from the name
	if at < 0 || at == len(dir)-1 && at == 0 {
		return filepath.Clean(dir), nil
	}
	above := dir[:1] // the root
	if at > 0 {
		if above, err = follow(dir[:at], links); err != nil {
			return "", err
		}
	}
	name := filepath.Join(above, dir[at+1:])
	if *links < 0 {
		return name, nil
	}
	info, err := os.Lstat(name)
	if err == nil && info.Mode()&fs.ModeSymlink == 0 {
		return name, nil
	}
	target := ""
	if err == nil {
		target, err = os.Readlink(name)
	}
	switch {
	case err != nil && passes(err) && !strings.ContainsRune(name, 0):
		return "", err
	case err != nil:
		return name, nil
	}
	if *links--; *links < 0 {
		return "", errLinks
	}
	if !filepath.IsAbs(target) {
		if os.IsPathSeparator(target[0]) { // on Windows, of the same volume
			target = filepath.VolumeName(above) + target
		} else {
			target = above + string(filepath.Separator) + target // ".." in it is of the resolved folder
		}
	}
	return follow(target, links)
}

// passes reports whether an error can pass by itself. One without a number is of package
// filepath, not of the system: too many links.
func passes(err error) bool {
	var errno syscall.Errno
	return errors.As(err, &errno) && !lasting(errno)
}
