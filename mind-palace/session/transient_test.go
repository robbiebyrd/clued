package session_test

import (
	"errors"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

func TestTransientKeepsTheMessageAndMatchesBothErrors(t *testing.T) {
	base := errors.New("provider: rate limited")
	err := session.Transient(base)
	if err.Error() != base.Error() {
		t.Fatalf("message = %q, want the wrapped error's", err.Error())
	}
	if !errors.Is(err, session.ErrTransient) {
		t.Fatal("a transient error must match ErrTransient")
	}
	if !errors.Is(err, base) {
		t.Fatal("a transient error must still match the error it wraps")
	}
	if errors.Is(err, session.ErrSkip) {
		t.Fatal("a transient error is not a skip")
	}
}
