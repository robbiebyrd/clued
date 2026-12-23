//go:build !linux

package daemon

import "testing"

// watchOpens reports nothing where there is no inotify.
func watchOpens(*testing.T, string) func() map[string]bool {
	return func() map[string]bool { return nil }
}
