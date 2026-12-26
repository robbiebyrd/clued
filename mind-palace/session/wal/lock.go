package wal

import (
	"errors"
	"os"
	"time"
)

var (
	// errHeld is a lock that another holder has.
	errHeld = errors.New("held by another process")
	// errNoLocks is a file system, or a system, without file locks.
	errNoLocks = errors.New("no file locks here")
)

const (
	lockRetry = 5 * time.Millisecond
	// staleAfter is the age of a lock without the kernel (existsLock) whose
	// holder has ended: longer than the calls to a store for one event.
	staleAfter = 5 * time.Minute
)

// lock is a lock that is held. refresh says that its holder still runs.
type lock struct{ release, refresh func() }

// systemLock is lockFile; tests replace it.
var systemLock = lockFile

// tryLock takes the lock file at path, or is errHeld at once. The kernel
// frees it when the process ends. Where it has no locks to give (some network
// file systems) the lock is a file that exists.
func tryLock(path string) (*lock, error) {
	release, err := systemLock(path)
	if errors.Is(err, errNoLocks) {
		return existsLock(path + heldLock)
	}
	if err != nil {
		return nil, err
	}
	return &lock{release, func() {}}, nil
}

// waitLock is tryLock that tries for up to wait.
func waitLock(path string, wait time.Duration) (*lock, error) {
	for deadline := time.Now().Add(wait); ; time.Sleep(lockRetry) {
		l, err := tryLock(path)
		if !errors.Is(err, errHeld) || time.Now().After(deadline) {
			return l, err
		}
	}
}

// existsLock takes the lock by creating the file. One older than staleAfter
// is that of a process that ended, and is taken over. Two processes that do
// that in the same instant can both hold it: the price of a file system
// without locks.
func existsLock(path string) (*lock, error) {
	if info, err := os.Lstat(path); err == nil && time.Since(info.ModTime()) > staleAfter {
		os.Remove(path)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if errors.Is(err, os.ErrExist) {
		return nil, errHeld
	}
	if err != nil {
		return nil, err
	}
	f.Close()
	l := &lock{
		release: func() { os.Remove(path) },
		refresh: func() { now := time.Now(); _ = os.Chtimes(path, now, now) },
	}
	l.refresh() // the time a network server gave it is of another clock
	return l, nil
}
