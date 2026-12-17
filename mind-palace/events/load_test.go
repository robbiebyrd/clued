package events

import (
	"strings"
	"testing"
	"time"
)

func TestSlowSubscriberBoundedUnderTranscriptLoad(t *testing.T) {
	const typTranscript = "cloud.clued.transcript.lines_appended"
	h := newTestHub(t, HubOptions{})
	s := subscribe(t, h, viewerA)
	add(t, s, Selector{Topics: []string{"transcript"}}, nil)
	payload := map[string]any{"session_id": "s", "excerpt": strings.Repeat("z", 8<<10)}
	for range 10000 {
		e, err := Build(Spec{Type: typTranscript, Route: routeA, At: time.Unix(0, 0), Data: payload})
		if err != nil {
			t.Fatal(err)
		}
		h.Publish(e)
	}
	st := h.Stats()
	if st.RingBytes > 32<<20 {
		t.Errorf("RingBytes %d over 32 MiB", st.RingBytes)
	}
	if st.Dropped == 0 {
		t.Error("Dropped is 0 for a never-read stream")
	}
	for i := range 256 {
		if e := recv(t, s); e.Seq != int64(i+1) {
			t.Fatalf("queued event %d has seq %d", i, e.Seq)
		}
	}
	h.Publish(func() CloudEvent {
		e, _ := Build(Spec{Type: typTranscript, Route: routeA, At: time.Unix(0, 0), Data: payload})
		return e
	}())
	expectControl(t, s, TypeStreamGap, map[string]any{"reason": "overflow", "first_seq": 257, "last_seq": 10000})
	if e := recv(t, s); e.Seq != 10001 {
		t.Errorf("after the gap: seq %d", e.Seq)
	}
}
