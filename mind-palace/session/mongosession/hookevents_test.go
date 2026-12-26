package mongosession_test

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

// TestAnAfterThatNoPageGave: an after is what a client sends, so MongoDB is not
// asked for what it would refuse.
func TestAnAfterThatNoPageGave(t *testing.T) {
	s := connected(t, io.Discard)
	ctx := context.Background()
	if err := s.InsertHookEvent(ctx, session.Doc{"session_id": "s1", "account_id": "acc", "created_at": time.Now()}); err != nil {
		t.Fatal(err)
	}
	page := func(place string, offset int) (session.HookEventPage, error) {
		after := base64.RawURLEncoding.EncodeToString([]byte(place))
		return s.HookEvents(ctx, session.HookEventQuery{AccountID: "acc", SessionID: "s1", After: after, Offset: offset})
	}
	for _, place := range []string{`{"offset":-1}`, `{"offset":-1,"ids":["a"]}`, `{"ids":[{"$gt":""}]}`, `[]`, strings.Repeat("x", 9)} {
		if _, err := page(place, 0); !errors.Is(err, session.ErrBadAfter) {
			t.Errorf("%s: %v, want ErrBadAfter", place, err)
		}
	}
	for _, offset := range []int{0, 1, 1 << 30} {
		got, err := page(`{"offset":9223372036854775807}`, offset)
		if err != nil || len(got.Events) != 0 || got.Next != "" {
			t.Errorf("the largest offset and %d: %v, %v, want an empty page", offset, got, err)
		}
	}
}
