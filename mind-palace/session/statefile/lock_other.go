//go:build !unix

package statefile

// TryLock takes the lock at path where there is no flock: one that a killed
// run left behind is taken over after StaleAfter.
func TryLock(path string) (release func(), held bool, err error) {
	lock, held, err := Acquire(path)
	return lock.Release, held, err
}

// Unlink does nothing: the release removes the file.
func Unlink(string) {}
