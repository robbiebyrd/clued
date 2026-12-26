//go:build !unix && !windows

package wal

func lockFile(string) (release func(), err error) { return nil, errNoLocks }
