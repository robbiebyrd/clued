//go:build unix

package wal_test

import (
	"os/signal"
	"syscall"
)

func init() {
	fullDisk = func() {
		signal.Ignore(syscall.SIGXFSZ)
		if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{}); err != nil {
			panic(err)
		}
	}
}
