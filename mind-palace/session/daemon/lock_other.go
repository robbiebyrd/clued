//go:build !unix

package daemon

import (
	"errors"
	"net"
	"os"
)

// lockDaemon is never reached: without a socket (Windows) the TCP bind is
// the one-daemon guard.
func lockDaemon(string) (*os.File, error) {
	return nil, errors.New("daemon lock: no Unix socket on this system")
}

// bindPrivate listens on the Unix socket at path.
func bindPrivate(path string) (net.Listener, error) { return net.Listen("unix", path) }

// writePidFile is never reached: see lockDaemon.
func writePidFile(string, string) error {
	return errors.New("daemon pid file: no Unix socket on this system")
}

// readPidFile is never reached: see lockDaemon.
func readPidFile(string) (int, string, bool) { return 0, "", false }
