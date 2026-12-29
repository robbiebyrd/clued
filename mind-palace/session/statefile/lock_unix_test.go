//go:build unix

package statefile

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// A lock file that is never removed, as all of the catch-up's are, stays the one file,
// and is opened once for each lock.
func TestTryLockKeepsAFileThatNobodyRemoves(t *testing.T) {
	path, opens := filepath.Join(t.TempDir(), "a.lock"), 0
	opened = func() { opens++ }
	defer func() { opened = func() {} }()
	var first os.FileInfo
	for i := range 20 {
		release, held, err := TryLock(path)
		if held || err != nil {
			t.Fatalf("held %v, %v", held, err)
		}
		if _, held, err := TryLock(path); !held || err != nil {
			t.Fatalf("a second one: held %v, %v", held, err)
		}
		release()
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = info
		}
		if !os.SameFile(first, info) || info.Mode().Perm() != 0o600 || info.Size() != 0 {
			t.Fatalf("the lock file is another one: %v", info)
		}
	}
	if opens != 40 {
		t.Errorf("opened %d times, want 40", opens)
	}
}

// One who opened the file before its holder removed it must not get a lock beside that
// of one who came later.
func TestTryLockAfterTheHolderRemovedTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.lock")
	holder, held, err := TryLock(path)
	if held || err != nil {
		t.Fatal(held, err)
	}
	var later func()
	opened = func() {
		opened = func() {}
		Unlink(path)
		holder()
		if later, held, err = TryLock(path); held || err != nil {
			t.Fatal(held, err)
		}
	}
	defer func() { opened = func() {} }()
	if _, held, err := TryLock(path); !held || err != nil {
		t.Fatalf("two have the lock: held %v, %v", held, err)
	}
	later()
	release, held, err := TryLock(path)
	if held || err != nil {
		t.Fatal(held, err)
	}
	release()
}

func TestALockWhoseHoldersRemoveItIsHeldByOne(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.lock")
	var wg sync.WaitGroup
	inside := make(chan struct{}, 1)
	for range 8 {
		wg.Go(func() {
			for range 50 {
				var release func()
				for held := true; held; {
					var err error
					if release, held, err = WaitLock(context.Background(), path, time.Now().Add(time.Second), nil); err != nil {
						t.Error(err)
						return
					}
				}
				select {
				case inside <- struct{}{}:
					<-inside
				default:
					t.Error("two have the lock")
				}
				Unlink(path)
				release()
			}
		})
	}
	wg.Wait()
}
