package repocall

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// The rules are below every entrypoint: they import none, and nothing of the command line.
func TestThePackageImportsNoEntrypoint(t *testing.T) {
	const module = "github.com/robbiebyrd/clued/mind-palace/"
	out, err := exec.Command("go", "list", "-deps", ".").CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v: %s", err, out)
	}
	for _, path := range strings.Fields(string(out)) {
		switch {
		case path == module+"cli", path == module+"server", path == module+"session/sessionmcp", strings.HasPrefix(path, "github.com/spf13/"):
			t.Errorf("the package depends on %s", path)
		}
	}
}

// What is left of the time differs from hook to hook, and a line that has it would be another one
// each time.
func TestATimeThatIsOverHasOneText(t *testing.T) {
	hangs := func(ctx context.Context) (int, error) { <-ctx.Done(); time.Sleep(50 * time.Millisecond); return 0, nil }
	_, one := within(t.Context(), 20*time.Millisecond, hangs)
	_, other := within(t.Context(), 19*time.Millisecond, hangs)
	if one == nil || other == nil || one.Error() != other.Error() {
		t.Errorf("%v, and %v; want the same", one, other)
	}
}
