package plugin_test

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// repoRoot returns the plugin root, two levels above this test file's package directory.
func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate test file")
	}
	root, err := filepath.Abs(filepath.Join(filepath.Dir(file), "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

type result struct {
	stdout, stderr string
	code           int
}

// runScript runs a script with bash, the given stdin and exactly the given environment.
func runScript(t *testing.T, script, stdin string, env []string, args ...string) result {
	t.Helper()
	return runScriptIn(t, "", script, stdin, env, args...)
}

// runScriptIn is runScript with the working directory set to dir ("" keeps
// the test's), which is what a hook sees as the project directory.
func runScriptIn(t *testing.T, dir, script, stdin string, env []string, args ...string) result {
	t.Helper()
	r, _ := runScriptBackground(t, dir, script, stdin, env, args...)
	return r
}

// runScriptBackground is runScriptIn for a test that looks at what the
// script's background work did: wait returns when that work has ended (see
// trackBackground).
func runScriptBackground(t *testing.T, dir, script, stdin string, env []string, args ...string) (_ result, wait func()) {
	t.Helper()
	cmd := exec.Command("/bin/bash", append([]string{script}, args...)...)
	cmd.Dir = dir
	// No test changes the machine's trust store: otlp-settings and
	// check-setup leave it alone unless a test sets CLUED_OTLP_TRUST.
	if !slices.ContainsFunc(env, func(kv string) bool { return strings.HasPrefix(kv, "CLUED_OTLP_TRUST=") }) {
		env = append(slices.Clip(env), "CLUED_OTLP_TRUST=off")
	}
	cmd.Env = env
	cmd.Stdin = bytes.NewBufferString(stdin)
	wait = trackBackground(t, cmd)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	code := 0
	if err := cmd.Run(); err != nil {
		ee, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("run %s: %v", script, err)
		}
		code = ee.ExitCode()
	}
	return result{out.String(), errb.String(), code}, wait
}

// backgroundTimeout is how long the background work of a script may go on
// after the script has ended.
const backgroundTimeout = 60 * time.Second

// trackBackground makes the processes cmd starts and leaves behind
// (session-start's register-hooks and backfill, a detached hook run)
// something the test can wait for. Call it before cmd starts. cmd gets the
// write end of a pipe as descriptor 3 and every process below it inherits
// that, so the pipe ends when the last of them does. wait blocks until then
// and fails the test when it takes longer than backgroundTimeout. It also
// runs when the test ends, before the temporary folders the test made
// earlier are removed: that work still writes below them.
//
// A stand-in daemon runs until the test stops it, so it closes descriptor 3.
func trackBackground(t *testing.T, cmd *exec.Cmd) (wait func()) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.ExtraFiles = []*os.File{w}
	wait = sync.OnceFunc(func() {
		w.Close()
		defer r.Close()
		if err := waitForEnd(r, backgroundTimeout); err != nil {
			t.Errorf("background work of %s: %v", strings.Join(cmd.Args, " "), err)
		}
	})
	t.Cleanup(wait)
	return wait
}

// waitForEnd returns when no process holds the write end of the pipe r any
// more, or an error after timeout.
func waitForEnd(r *os.File, timeout time.Duration) error {
	if err := r.SetReadDeadline(time.Now().Add(timeout)); err != nil {
		return err
	}
	_, err := io.Copy(io.Discard, r)
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return fmt.Errorf("a process it started still runs after %v", timeout)
	}
	return err
}

func requireJq(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq not installed")
	}
}

// writeExecutable writes an executable script at dir/name.
func writeExecutable(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

// closedPort returns a loopback port nothing listens on, so a test never
// reaches a real daemon on the default port.
func closedPort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	return strconv.Itoa(port)
}
