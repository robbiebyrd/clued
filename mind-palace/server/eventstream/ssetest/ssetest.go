// Package ssetest reads a Server-Sent Events response the way a browser's
// EventSource does, for the tests of the SSE transports.
package ssetest

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// Guard bounds every wait for a frame.
const Guard = 10 * time.Second

// Frame is one dispatched event: its fields, whether it had an id line,
// and its raw bytes (blank-line terminator included).
type Frame struct {
	Event string
	ID    string
	HasID bool
	Data  string
	Raw   string
}

// Stream is an open SSE response.
type Stream struct {
	Resp *http.Response
	// LastID is the last event ID as an EventSource keeps it: set by a
	// frame with an id line, kept by one without.
	LastID string

	frames chan Frame
	done   chan struct{}
	once   sync.Once
	cancel context.CancelFunc
}

// Get opens url with the headers h. A response other than 200 is returned
// with its body unread; a 200 one is read frame by frame until the test
// ends (or Close).
func Get(t testing.TB, url string, h http.Header) *Stream {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	for k, v := range h {
		req.Header[k] = v
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	s := &Stream{Resp: resp, cancel: cancel, frames: make(chan Frame, 64), done: make(chan struct{})}
	t.Cleanup(s.Close)
	if resp.StatusCode == http.StatusOK {
		go s.read(resp.Body)
	}
	return s
}

// Close ends the request.
func (s *Stream) Close() {
	s.once.Do(func() {
		close(s.done)
		s.cancel()
		s.Resp.Body.Close()
	})
}

// Body reads the rest of a response that was not a stream.
func (s *Stream) Body(t testing.TB) string {
	t.Helper()
	b, err := io.ReadAll(s.Resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Next returns the next frame, failing the test after Guard or at the end
// of the stream.
func (s *Stream) Next(t testing.TB) Frame {
	t.Helper()
	select {
	case f, ok := <-s.frames:
		if !ok {
			t.Fatal("the stream ended")
		}
		if f.HasID {
			s.LastID = f.ID
		}
		return f
	case <-time.After(Guard):
		t.Fatal("no frame within the guard")
	}
	return Frame{}
}

// Ended waits for the end of the stream, skipping frames; false after Guard.
func (s *Stream) Ended() bool {
	deadline := time.After(Guard)
	for {
		select {
		case _, ok := <-s.frames:
			if !ok {
				return true
			}
		case <-deadline:
			return false
		}
	}
}

func (s *Stream) read(body io.Reader) {
	defer close(s.frames)
	br := bufio.NewReader(body)
	var f Frame
	var raw strings.Builder
	var data []string
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			return
		}
		if strings.HasPrefix(line, ":") {
			continue // a comment (keepalive): not part of a frame
		}
		raw.WriteString(line)
		line = strings.TrimSuffix(line, "\n")
		switch {
		case line == "":
			if f.Event != "" || data != nil || f.HasID {
				f.Data = strings.Join(data, "\n")
				f.Raw = raw.String()
				select {
				case s.frames <- f:
				case <-s.done:
					return
				}
			}
			f, data = Frame{}, nil
			raw.Reset()
		default:
			name, value, _ := strings.Cut(line, ":")
			value = strings.TrimPrefix(value, " ")
			switch name {
			case "event":
				f.Event = value
			case "id":
				f.ID, f.HasID = value, true
			case "data":
				data = append(data, value)
			}
		}
	}
}
