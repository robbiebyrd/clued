package sessiontest

import (
	"context"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/links"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
)

// MaskedByAccount is a store as a server that masks by account has it: a write
// of a session's record or fields goes through the masking of the account it
// names, and reads pass through. An account that is not in Masks has none.
type MaskedByAccount struct {
	session.Store
	Masks map[string]*redact.Redactor
	// Asked counts the calls of RedactorFor.
	Asked int
}

// RedactorFor makes it a redact.ByAccount.
func (s *MaskedByAccount) RedactorFor(_ context.Context, accountID string) *redact.Redactor {
	s.Asked++
	return s.Masks[accountID]
}

func (s *MaskedByAccount) of(accountID string) session.Store {
	return redact.Wrap(s.Store, s.Masks[accountID], nil, redact.Links(links.MaskStored))
}

func (s *MaskedByAccount) UpsertSession(ctx context.Context, in session.Session) error {
	return s.of(in.AccountID).UpsertSession(ctx, in)
}

func (s *MaskedByAccount) SetSessionMeta(ctx context.Context, accountID, sessionID string, fields session.Doc) error {
	return s.of(accountID).SetSessionMeta(ctx, accountID, sessionID, fields)
}
