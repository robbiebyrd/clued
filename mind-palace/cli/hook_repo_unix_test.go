//go:build unix

package cli

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A request that is not over at its limit can still bring settings that protect.
func TestARequestThatHangsPastItsLimitMakesTheDataWait(t *testing.T) {
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	r := newClaudeRelay(t, nil)
	keep(t, appFor(r.configPath), shopSlug, repoAnswer(shopSlug, nil), time.Now())
	r.answers(blogSlug, masking(blogSlug, `CUSTOMER-[0-9]+`, nil), 0)
	// The request takes its number from this file, and a pipe has no answer and no time limit.
	pipe := filepath.Join(r.configDir, "repositories.seq")
	if err := os.Remove(pipe); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	let := func() {
		if f, err := os.OpenFile(pipe, os.O_RDWR, 0); err == nil {
			_ = os.Remove(pipe)
			time.Sleep(50 * time.Millisecond) // for the reader to open it
			_ = f.Close()
		}
	}
	t.Cleanup(let)
	r.wait("sid-b", blog, map[string]any{"prompt": customer})
	r.event("PostToolUse", shop, "ls")
	r.waiting(1)
	if events, _ := r.eventsOf("sid-b"); events != "" {
		t.Errorf("sent = %s, want it to wait", events)
	}
	if lines := r.log(); len(lines) != 1 || !strings.Contains(lines[0], "no answer within") {
		t.Errorf("hook.log = %q, want one line", lines)
	}
	let()
	r.event("PostToolUse", shop, "ls")
	r.waiting(0)
	r.sentMasked("once the request is over", "sid-b", 1, customer)
}
