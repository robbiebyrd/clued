package memsession

import (
	"context"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

func TestDeletedDocumentsLeaveNoInsertTime(t *testing.T) {
	ctx := context.Background()
	s := New()
	if err := s.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: "acc"}); err != nil {
		t.Fatal(err)
	}
	if err := s.InsertHookEvent(ctx, session.Doc{"session_id": "s1", "account_id": "acc", "tool_name": "Bash"}); err != nil {
		t.Fatal(err)
	}
	if len(s.stored) == 0 {
		t.Fatal("no insert time recorded")
	}
	if _, err := s.DeleteAccount(ctx, "acc"); err != nil {
		t.Fatal(err)
	}
	if len(s.stored) != 0 {
		t.Errorf("%d insert times kept after the account was deleted", len(s.stored))
	}
}
