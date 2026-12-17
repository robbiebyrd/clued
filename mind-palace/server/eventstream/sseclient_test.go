package eventstream

import (
	"errors"
	"io"
	"strings"
	"testing"
)

func TestSSEReader(t *testing.T) {
	in := ": keepalive\n\nevent: ready\ndata: {\"seq\":1}\n\nid: e:2\nevent: cloud.clued.story.created\ndata: {\"a\":1}\n\n" +
		"data: one\ndata: two\n\nevent: empty\n\nevent: cut\ndata: x"
	r := NewSSEReader(strings.NewReader(in))
	want := []SSEFrame{
		{Event: "ready", Data: `{"seq":1}`},
		{Event: "cloud.clued.story.created", ID: "e:2", Data: `{"a":1}`},
		{Event: "message", Data: "one\ntwo"},
	}
	for i, w := range want {
		f, err := r.Next()
		if err != nil || f != w {
			t.Fatalf("frame %d = %+v, %v; want %+v", i, f, err, w)
		}
	}
	if _, err := r.Next(); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("cut frame: %v", err)
	}
	if _, err := NewSSEReader(strings.NewReader("event: a\ndata: b\n\n")).Next(); err != nil {
		t.Error(err)
	}
	r = NewSSEReader(strings.NewReader(""))
	if _, err := r.Next(); err != io.EOF {
		t.Errorf("empty: %v", err)
	}
}
