package ingest

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

// gatedInserts is a real store whose hook-event inserts say that they have
// begun and wait to be let go.
type gatedInserts struct {
	session.Store
	begun chan struct{}
	pass  chan struct{}
}

func (g gatedInserts) InsertHookEvent(ctx context.Context, ev session.Doc) error {
	g.begun <- struct{}{}
	<-g.pass
	return g.Store.InsertHookEvent(ctx, ev)
}

// otherProcess is a service as another process has it: over the same WAL,
// with nothing shared in memory.
func otherProcess(svc *Service, store session.Store) *Service {
	return &Service{Store: store, AccountID: svc.AccountID, Host: svc.Host, Logger: svc.Logger, WALPath: svc.WALPath}
}

// stored counts the hook events of each session id, without the changes of
// state that the service records itself.
func stored(t *testing.T, st session.Store) map[string]int {
	t.Helper()
	n := map[string]int{}
	for _, ev := range hookEvents(t, st) {
		if ev["hook_event_name"] == session.StateChangedEventName {
			continue
		}
		id, _ := ev.String("session_id")
		n[id]++
	}
	return n
}

// An event that one process buffers while another replays the file is stored
// by a replay or still in the file.
func TestAnEventBufferedDuringAnotherProcessesReplayIsKept(t *testing.T) {
	store := memsession.New()
	gate := gatedInserts{store, make(chan struct{}, 1), make(chan struct{})}
	replayer, _ := newService(t, gate, &syncBuffer{})
	other := otherProcess(replayer, failingInserts{store})
	if err := replayer.AppendWAL(session.Doc{"session_id": "waiting"}); err != nil {
		t.Fatal(err)
	}
	flushed := make(chan error, 1)
	go func() { flushed <- replayer.FlushWAL(context.Background()) }()
	<-gate.begun
	if _, err := other.Handle(context.Background(), session.Doc{"session_id": "late"}); !errors.Is(err, ErrBuffered) {
		t.Fatalf("err = %v, want ErrBuffered", err)
	}
	close(gate.pass)
	if err := <-flushed; err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(replayer.WALPath)
	if err != nil {
		t.Fatal(err)
	}
	if n := stored(t, store); n["waiting"] != 1 || n["late"]+strings.Count(string(data), `"late"`) != 1 {
		t.Fatalf("stored %v, the file holds %q: want waiting stored, and late stored or in the file", n, data)
	}
	other.Store = store
	if err := other.FlushWAL(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := stored(t, store); n["waiting"] != 1 || n["late"] != 1 {
		t.Errorf("stored %v, want each event once", n)
	}
}

// Of two replays at once one stores the events; the other leaves the file to
// it, without waiting.
func TestTwoReplaysAtOnceStoreEachEventOnce(t *testing.T) {
	store := memsession.New()
	gate := gatedInserts{store, make(chan struct{}, 10), make(chan struct{})}
	first, _ := newService(t, gate, &syncBuffer{})
	second := otherProcess(first, store)
	for i := range 3 {
		if err := first.AppendWAL(session.Doc{"session_id": fmt.Sprintf("s%d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	flushed := make(chan error, 1)
	go func() { flushed <- first.FlushWAL(context.Background()) }()
	<-gate.begun
	if err := second.FlushWAL(context.Background()); err != nil {
		t.Errorf("the second replay: %v", err)
	}
	if n := stored(t, store); len(n) != 0 {
		t.Errorf("the second replay stored %v from the first one's file", n)
	}
	close(gate.pass)
	if err := <-flushed; err != nil {
		t.Fatal(err)
	}
	if n := stored(t, store); n["s0"] != 1 || n["s1"] != 1 || n["s2"] != 1 {
		t.Errorf("stored %v, want each event once", n)
	}
}

// Many services buffer and replay one file at once: every event is stored
// once.
func TestManyServicesOnOneFile(t *testing.T) {
	store := memsession.New()
	base, _ := newService(t, store, &syncBuffer{})
	const services, events = 6, 40
	var wg sync.WaitGroup
	for i := range services {
		svc := otherProcess(base, store)
		svc.Logger = slog.New(slog.DiscardHandler)
		wg.Go(func() {
			for j := range events {
				if err := svc.AppendWAL(session.Doc{"session_id": fmt.Sprintf("s%d-%d", i, j)}); err != nil {
					t.Error(err)
				}
				if j%3 == 0 {
					if err := svc.FlushWAL(context.Background()); err != nil {
						t.Error(err)
					}
				}
			}
		})
	}
	wg.Wait()
	if err := base.FlushWAL(context.Background()); err != nil {
		t.Fatal(err)
	}
	n := stored(t, store)
	if len(n) != services*events {
		t.Errorf("%d of %d events are stored", len(n), services*events)
	}
	for id, times := range n {
		if times != 1 {
			t.Errorf("%s is stored %d times", id, times)
		}
	}
}
