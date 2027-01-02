//go:build unix

package statefile

import (
	"os"
	"syscall"
	"time"
)

// Alone waits until no other process is in Alone with the same file, and gives up at the time
// given. It lasts until f is closed.
func Alone(f *os.File, until time.Time) {
	for syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil && time.Now().Before(until) {
		time.Sleep(time.Millisecond)
	}
}
