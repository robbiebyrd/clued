//go:build !unix

package statefile

import (
	"os"
	"time"
)

// Alone does nothing where there is no flock.
func Alone(*os.File, time.Time) {}
