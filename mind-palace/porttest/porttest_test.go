package porttest_test

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/porttest"
)

const listenEnv = "PORTTEST_LISTEN"

// TestMain also is the child process of TestAChildListensOnAKeptPort: it
// serves on the address it is given, as a daemon or a server under test does,
// until its standard input ends.
func TestMain(m *testing.M) {
	addr := os.Getenv(listenEnv)
	if addr == "" {
		os.Exit(m.Run())
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	go func() {
		_ = http.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, os.Getpid()) }))
	}()
	fmt.Println("listening")
	_, _ = io.Copy(io.Discard, os.Stdin)
	os.Exit(0)
}

func refused(t *testing.T, addr string) {
	t.Helper()
	if conn, err := net.DialTimeout("tcp", addr, 5*time.Second); err == nil {
		conn.Close()
		t.Fatal("something answers on a port nobody listens on")
	}
}

func needKept(t *testing.T) {
	t.Helper()
	if !porttest.Kept {
		t.Skip("a port cannot be kept on this system")
	}
}

// A port is refused while nobody listens, goes to a listener that names it,
// and is still the test's when that listener is gone.
func TestAddrKeepsItsPort(t *testing.T) {
	needKept(t)
	addr := porttest.Addr(t)
	for range 2 {
		refused(t, addr)
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		conn, err := net.Dial("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		conn.Close()
		ln.Close()
	}
	refused(t, addr)
}

// A process that the test starts listens on the port that the test holds.
func TestAChildListensOnAKeptPort(t *testing.T) {
	needKept(t)
	addr := porttest.Addr(t)
	for range 2 {
		refused(t, addr)
		cmd := exec.Command(os.Args[0])
		cmd.Env = append(os.Environ(), listenEnv+"="+addr)
		if _, err := cmd.StdinPipe(); err != nil { // held open: the child ends with this process
			t.Fatal(err)
		}
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		if said, err := bufio.NewReader(stdout).ReadString('\n'); said != "listening\n" {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			t.Fatalf("the child did not listen: %q, %v", said, err)
		}
		res, err := http.Get("http://" + addr)
		if err != nil {
			t.Error(err)
		} else {
			body, _ := io.ReadAll(res.Body)
			res.Body.Close()
			if string(body) != fmt.Sprint(cmd.Process.Pid) {
				t.Errorf("process %s answers, want the child, %d", body, cmd.Process.Pid)
			}
		}
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}
	refused(t, addr)
}

// A closed server refuses, and its address can be served again.
func TestServeRefusesOnceClosed(t *testing.T) {
	needKept(t)
	srv := porttest.Serve(t, http.NotFoundHandler())
	res, err := srv.Client().Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	srv.Close()
	addr := srv.Listener.Addr().String()
	refused(t, addr)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	ln.Close()
}
