package mongosession

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"syscall"
)

// refusalDialer dials as the driver's default dialer does and calls giveUp
// once every host has refused a connection and none has ever accepted one.
// The driver itself keeps trying until its caller's deadline: right for a
// daemon, a second of nothing for a session's start with no MongoDB running.
// Any other failure (a silent host, a name that does not resolve) may still
// turn into an answer and counts for nothing here.
type refusalDialer struct {
	net.Dialer
	hosts  int
	giveUp context.CancelCauseFunc

	mu       sync.Mutex
	refused  map[string]bool
	accepted bool
}

func (d *refusalDialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	conn, err := d.Dialer.DialContext(ctx, network, address)
	d.mu.Lock()
	defer d.mu.Unlock()
	switch {
	case err == nil:
		d.accepted = true
	case errors.Is(err, syscall.ECONNREFUSED):
		d.refused[address] = true
		if !d.accepted && len(d.refused) >= d.hosts {
			d.giveUp(&refusedError{cause: err})
		}
	}
	return conn, err
}

// refusedError is a MongoDB that refused every connection. It is a deadline
// exceeded to errors.Is: waiting would have ended in one, and what reports
// the failure ("store unavailable (timeout)") reads the same either way.
type refusedError struct{ cause error }

func (e *refusedError) Error() string        { return fmt.Sprintf("mongodb: %v", e.cause) }
func (e *refusedError) Unwrap() error        { return e.cause }
func (e *refusedError) Is(target error) bool { return target == context.DeadlineExceeded }
