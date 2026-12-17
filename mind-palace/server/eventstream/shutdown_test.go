package eventstream

import (
	"context"
	"testing"
)

// UntilShutdown ends with the shutdown context a request carries, and
// without one only with its own; WithShutdown alone ends nothing.
func TestUntilShutdown(t *testing.T) {
	done, shut := context.WithCancel(context.Background())
	carrying := WithShutdown(context.Background(), done)
	stream, cancel := UntilShutdown(carrying)
	defer cancel()
	plain, cancelPlain := UntilShutdown(context.Background())
	defer cancelPlain()
	shut()
	<-stream.Done()
	if carrying.Err() != nil {
		t.Error("WithShutdown ended the request itself")
	}
	if plain.Err() != nil {
		t.Error("a context without a shutdown ended")
	}
}
