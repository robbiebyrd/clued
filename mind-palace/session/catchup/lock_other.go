//go:build !unix

package catchup

// tryLock takes the lock at path where there is no flock: one that a killed
// run left behind is taken over after staleAfter.
func tryLock(path string) (release func(), held bool, err error) {
	lock, held, err := acquireLock(path)
	return lock.release, held, err
}
