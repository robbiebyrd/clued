package realpath

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func wrapped(errno error) error { return &fs.PathError{Op: "lstat", Path: "x", Err: errno} }

// An error that does not pass has the name go on from the deepest folder that resolves.
func TestALastingErrorIsAnAnswer(t *testing.T) {
	for name, err := range map[string]error{
		"not there":                              wrapped(syscall.ENOENT),
		"no permission":                          wrapped(fs.ErrPermission),
		"links in a circle, by package filepath": errors.New("EvalSymlinks: too many links"),
		"too long":                               wrapped(tooLong),
		"no folder":                              wrapped(notAFolder),
		"a circle":                               wrapped(circle),
	} {
		t.Run(name, func(t *testing.T) {
			folder := "/lasting/" + name
			defer Replace(func(name string) (string, error) {
				if strings.HasPrefix(name, folder) {
					return "", err
				}
				return filepath.Clean(name), nil
			})()
			if real, told := Of(context.Background(), folder+"/a", false); !told || real != filepath.Join(folder, "a") {
				t.Errorf("Of = %q, %v", real, told)
			}
		})
	}
}

// One that can pass, or is not known, is no answer: the last one counts, or none.
func TestAPassingErrorIsNoAnswer(t *testing.T) {
	var away atomic.Bool
	away.Store(true)
	began, errnos := time.Now(), map[string]syscall.Errno{}
	for _, errno := range append(passing, syscall.Errno(9999)) {
		// The answers outlive the test, so each run has names of its own.
		errnos[fmt.Sprintf("/passing/%d/%d/a", began.UnixNano(), errno)] = errno
	}
	defer Replace(func(name string) (string, error) {
		if errno, is := errnos[name]; is && away.Load() {
			return "", wrapped(errno)
		}
		return "/real" + name, nil
	})()
	ctx := context.Background()
	short, cancel := context.WithTimeout(ctx, Limit)
	defer cancel()
	began = time.Now()
	for name, errno := range errnos {
		if real, told := Of(ctx, name, false); told {
			t.Errorf("%v: Of = %q", errno, real)
		}
	}
	if took := time.Since(began); took >= Limit {
		t.Errorf("errors were waited for: %v", took)
	}
	for name, errno := range errnos {
		if real, told := Of(short, name, true); told {
			t.Errorf("%v: patient, Of = %q", errno, real)
		}
	}
	away.Store(false)
	for name, errno := range errnos {
		if real, told := Of(ctx, name, true); !told || real != "/real"+name {
			t.Errorf("%v: patient, after the answer: %q, %v", errno, real, told)
		}
	}
	away.Store(true)
	for range 2 { // two failures in a row keep the last answer too
		time.Sleep(KeptFor + 10*time.Millisecond)
		for name, errno := range errnos {
			if real, told := Of(ctx, name, false); !told || real != "/real"+name {
				t.Errorf("%v: after an answer: %q, %v", errno, real, told)
			}
		}
	}
}

// The system's own errors, without Replace.
func TestResolve(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	circle, long, file := filepath.Join(base, "circle"), filepath.Join(base, strings.Repeat("x", 300)), filepath.Join(base, "file")
	if err := errors.Join(os.Symlink(circle, circle), os.WriteFile(file, nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{filepath.Join(circle, "a"), filepath.Join(long, "a"), filepath.Join(file, "a"), filepath.Join(base, "gone", "a"), base + "/a\x00b"} {
		if real, err := Resolve(name); err != nil || real != name {
			t.Errorf("%.60q: %.60q, %v", name, real, err)
		}
	}
}

// A link is followed also while what it leads to is away. These are links on the disk,
// without Replace, which stands for EvalSymlinks only.
func TestALinkWhoseTargetIsAway(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	at := func(name string) string { return filepath.Join(base, filepath.FromSlash(name)) }
	if err := os.MkdirAll(at("home/sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	for link, target := range map[string]string{
		"home/work":     at("volume/work"), // its parent is away too
		"home/near":     at("home/sub/gone"),
		"home/relative": "../volume/work",
		"home/sub/up":   "../../volume",
		"home/chain":    "work",
		"home/through":  at("home/work/deep"),
		"home/a":        "b", // a and b lead to each other
		"home/b":        "a",
		"home/grows":    "grows/x",
		"entry":         at("home"),
	} {
		if err := os.Symlink(filepath.FromSlash(target), at(link)); err != nil {
			t.Fatal(err)
		}
	}
	for name, want := range map[string]string{
		"home/work":           "volume/work",
		"home/work/client/x":  "volume/work/client/x",
		"home/near/x":         "home/sub/gone/x",
		"home/relative/x":     "volume/work/x",
		"entry/relative/x":    "volume/work/x",
		"entry/sub/up/work/x": "volume/work/x",
		"home/chain/x":        "volume/work/x",
		"home/through/x":      "volume/work/deep/x",
		"home/a/x":            "home/a/x",
		"home/grows/y":        "home/grows/y",
		"entry/a/x":           "home/a/x",
	} {
		if real, err := Resolve(at(name)); err != nil || real != at(want) {
			t.Errorf("%s: %q, %v; want %q", name, real, err, at(want))
		}
	}
	if real, err := Resolve(at("home/work") + "/../x"); err != nil || real != at("volume/x") {
		t.Errorf(`".." after a link: %q, %v`, real, err)
	}
}
