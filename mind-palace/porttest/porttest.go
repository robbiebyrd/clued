// Package porttest gives tests a loopback port of their own: one where
// nothing answers, or one that a process or a goroutine under test is told to
// listen on. A port that was only free a moment ago is not that: the kernel
// can give it to another process before the test uses it.
package porttest

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
)

// Port is the port of a new Addr.
func Port(t testing.TB) int {
	t.Helper()
	_, port, err := net.SplitHostPort(Addr(t))
	if err != nil {
		t.Fatal(err)
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// Serve serves h on a new Addr until the test ends or closes the server. A
// connection to its URL after that is refused, where the port is Kept.
func Serve(t testing.TB, h http.Handler) *httptest.Server {
	t.Helper()
	ln, err := net.Listen("tcp", Addr(t))
	if err != nil {
		t.Fatal(err)
	}
	srv := &httptest.Server{Listener: ln, Config: &http.Server{Handler: h}}
	srv.Start()
	t.Cleanup(srv.Close)
	return srv
}
