package mongosession_test

import (
	"context"
	"errors"
	"net"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/mongosession"
)

// closedAddr is a loopback address nothing listens on.
func closedAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

func connectTook(t *testing.T, cfg session.Config, bound time.Duration) (time.Duration, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), bound)
	defer cancel()
	began := time.Now()
	err := mongosession.New(cfg).Connect(ctx)
	if err == nil {
		t.Fatal("connected to nothing")
	}
	return time.Since(began), err
}

// With MongoFailFast a MongoDB that refuses the connection is given up on at
// once, with the error waiting for it would have ended in.
func TestConnectFailsFastWhenEveryHostRefuses(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a refused connection is not recognised on Windows")
	}
	for name, hosts := range map[string]string{
		"one host":  closedAddr(t),
		"two hosts": closedAddr(t) + "," + closedAddr(t),
	} {
		cfg := session.Config{MongoURL: "mongodb://" + hosts, DBName: "x", MongoFailFast: true}
		took, err := connectTook(t, cfg, 20*time.Second)
		if took > 5*time.Second {
			t.Errorf("%s: took %v", name, took)
		}
		if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "refused") {
			t.Errorf("%s: error %v, want a refusal that reads as a deadline", name, err)
		}
	}
}

// Without it, and while any host may still answer, the wait is the caller's.
func TestConnectWaitsForAHostThatMayAnswer(t *testing.T) {
	silent, err := net.Listen("tcp", "127.0.0.1:0") // takes connections, says nothing
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	const bound = 400 * time.Millisecond
	for name, cfg := range map[string]session.Config{
		"off":              {MongoURL: "mongodb://" + closedAddr(t), DBName: "x"},
		"one host silent":  {MongoURL: "mongodb://" + silent.Addr().String(), DBName: "x", MongoFailFast: true},
		"one of two hosts": {MongoURL: "mongodb://" + closedAddr(t) + "," + silent.Addr().String(), DBName: "x", MongoFailFast: true},
	} {
		if took, err := connectTook(t, cfg, bound); took < bound-50*time.Millisecond {
			t.Errorf("%s: gave up after %v: %v", name, took, err)
		}
	}
}
