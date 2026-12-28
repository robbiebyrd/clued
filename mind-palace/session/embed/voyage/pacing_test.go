package voyage

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

// paced returns an embedder on a server that answers status (200: one
// 4-number vector per input) with retryAfter when set, driven by a clock
// the test moves and a sleep that records what was asked and moves it.
func paced(t *testing.T, rpm int, status int, retryAfter string) (*Embedder, *[]time.Duration, *int) {
	t.Helper()
	calls := new(int)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*calls++
		var req request
		_ = json.NewDecoder(r.Body).Decode(&req)
		if status != http.StatusOK {
			if retryAfter != "" {
				w.Header().Set("Retry-After", retryAfter)
			}
			w.WriteHeader(status)
			return
		}
		var data []map[string]any
		for i := range req.Input {
			data = append(data, map[string]any{"embedding": []int{1, 2, 3, 4}, "index": i})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data, "usage": map[string]any{"total_tokens": 1}})
	}))
	t.Cleanup(srv.Close)
	e := New("k", "m", 4)
	e.URL = srv.URL
	e.RequestsPerMinute = rpm
	clock := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	slept := new([]time.Duration)
	e.now = func() time.Time { return clock }
	e.sleep = func(_ context.Context, d time.Duration) error {
		*slept = append(*slept, d)
		clock = clock.Add(d)
		return nil
	}
	return e, slept, calls
}

func TestPacedRequestsKeepTheIntervalBetweenCalls(t *testing.T) {
	e, slept, calls := paced(t, 3, http.StatusOK, "") // 20 seconds apart
	ctx := context.Background()
	for range 3 {
		if _, err := e.Embed(ctx, []string{"a"}, session.EmbedDocument); err != nil {
			t.Fatal(err)
		}
	}
	if *calls != 3 {
		t.Fatalf("%d requests sent, want 3", *calls)
	}
	want := []time.Duration{20 * time.Second, 20 * time.Second}
	if len(*slept) != len(want) || (*slept)[0] != want[0] || (*slept)[1] != want[1] {
		t.Fatalf("slept %v, want the interval before the second and third calls only", *slept)
	}
}

func TestAnUnpacedEmbedderNeverWaits(t *testing.T) {
	e, slept, _ := paced(t, 0, http.StatusOK, "")
	for range 3 {
		if _, err := e.Embed(context.Background(), []string{"a"}, session.EmbedDocument); err != nil {
			t.Fatal(err)
		}
	}
	if len(*slept) != 0 {
		t.Fatalf("slept %v, want never", *slept)
	}
}

func TestA429HoldsTheNextCallForRetryAfter(t *testing.T) {
	e, slept, _ := paced(t, 0, http.StatusTooManyRequests, "7")
	if _, err := e.Embed(context.Background(), []string{"a"}, session.EmbedDocument); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("err = %v", err)
	}
	_, _ = e.Embed(context.Background(), []string{"a"}, session.EmbedDocument)
	if len(*slept) != 1 || (*slept)[0] != 7*time.Second {
		t.Fatalf("slept %v, want the 7 seconds Retry-After asked for", *slept)
	}
}

func TestA429WithoutRetryAfterHoldsTheIntervalOrTheDefault(t *testing.T) {
	e, slept, _ := paced(t, 6, http.StatusTooManyRequests, "") // 10 seconds apart
	_, _ = e.Embed(context.Background(), []string{"a"}, session.EmbedDocument)
	_, _ = e.Embed(context.Background(), []string{"a"}, session.EmbedDocument)
	if len(*slept) != 1 || (*slept)[0] != 10*time.Second {
		t.Fatalf("paced: slept %v, want one interval", *slept)
	}

	e, slept, _ = paced(t, 0, http.StatusTooManyRequests, "")
	_, _ = e.Embed(context.Background(), []string{"a"}, session.EmbedDocument)
	_, _ = e.Embed(context.Background(), []string{"a"}, session.EmbedDocument)
	if len(*slept) != 1 || (*slept)[0] != DefaultRetryAfter {
		t.Fatalf("unpaced: slept %v, want DefaultRetryAfter", *slept)
	}
}

func TestAWaitEndsWithTheContext(t *testing.T) {
	e, _, calls := paced(t, 3, http.StatusOK, "")
	ctx, cancel := context.WithCancel(context.Background())
	if _, err := e.Embed(ctx, []string{"a"}, session.EmbedDocument); err != nil {
		t.Fatal(err)
	}
	e.sleep = func(ctx context.Context, _ time.Duration) error { cancel(); return ctx.Err() }
	if _, err := e.Embed(ctx, []string{"a"}, session.EmbedDocument); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want the context's", err)
	}
	if *calls != 1 {
		t.Fatalf("%d requests sent, want the second never sent", *calls)
	}
}

func TestTheRealSleepReturnsWhenTheContextEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := sleepCtx(ctx, time.Hour); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if err := sleepCtx(context.Background(), time.Millisecond); err != nil {
		t.Fatal(err)
	}
}

func TestACancelledWaitGivesItsSlotBack(t *testing.T) {
	e, slept, calls := paced(t, 3, http.StatusOK, "")
	ctx, cancel := context.WithCancel(context.Background())
	if _, err := e.Embed(ctx, []string{"a"}, session.EmbedDocument); err != nil {
		t.Fatal(err)
	}
	recording := e.sleep
	e.sleep = func(ctx context.Context, d time.Duration) error {
		*slept = append(*slept, d)
		cancel()
		return ctx.Err()
	}
	if _, err := e.Embed(ctx, []string{"a"}, session.EmbedDocument); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	// The cancelled call reserved nothing: one interval after the first
	// call the next one goes at once.
	e.sleep = recording
	e.now = func() time.Time { return time.Date(2026, 1, 1, 0, 0, 20, 0, time.UTC) }
	if _, err := e.Embed(context.Background(), []string{"a"}, session.EmbedDocument); err != nil {
		t.Fatal(err)
	}
	if *calls != 2 || len(*slept) != 1 {
		t.Fatalf("%d requests, slept %v: want 2 requests and no wait after the cancelled one", *calls, *slept)
	}
}

func TestRetryAfterIsCapped(t *testing.T) {
	e, slept, _ := paced(t, 0, http.StatusTooManyRequests, "99999")
	_, _ = e.Embed(context.Background(), []string{"a"}, session.EmbedDocument)
	_, _ = e.Embed(context.Background(), []string{"a"}, session.EmbedDocument)
	if len(*slept) != 1 || (*slept)[0] != MaxRetryAfter {
		t.Fatalf("slept %v, want MaxRetryAfter", *slept)
	}
}

func TestAWaitPastMaxWaitIsRefusedAtOnce(t *testing.T) {
	e, slept, calls := paced(t, 3, http.StatusOK, "") // 20 seconds apart
	e.MaxWait = 5 * time.Second
	ctx := context.Background()
	if _, err := e.Embed(ctx, []string{"a"}, session.EmbedDocument); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Embed(ctx, []string{"a"}, session.EmbedDocument); !errors.Is(err, ErrRateLimited) || !errors.Is(err, session.ErrTransient) {
		t.Fatalf("err = %v, want ErrRateLimited without waiting", err)
	}
	if len(*slept) != 0 || *calls != 1 {
		t.Fatalf("slept %v, %d requests: a wait past MaxWait must neither sleep nor send", *slept, *calls)
	}
	// The refusal reserved nothing, and a wait within MaxWait is taken.
	e.now = func() time.Time { return time.Date(2026, 1, 1, 0, 0, 16, 0, time.UTC) }
	if _, err := e.Embed(ctx, []string{"a"}, session.EmbedDocument); err != nil {
		t.Fatal(err)
	}
	if len(*slept) != 1 || (*slept)[0] != 4*time.Second || *calls != 2 {
		t.Fatalf("slept %v, %d requests: want a 4-second wait then the request", *slept, *calls)
	}
}
