// Package tickets holds the short-lived, reusable event tickets of the
// clued server: a browser's WebSocket and EventSource cannot set an
// Authorization header, so a page mints a ticket with its bearer token
// (POST Path) and opens GET /ws?ticket=… or GET /api/v1/events?ticket=…
// with it. A ticket is bound to the principal and the project it was
// minted for, and may open several streams until it expires (an
// EventSource reconnect repeats the URL).
//
// A ticket is 32 random bytes in unpadded base64url. The store keeps it in
// memory only and looks it up by its full value; nothing here logs it.
package tickets

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/server/auth"
)

// Path is the route that mints a ticket: POST, bearer-authenticated, the
// project from the X-Clued-Project header or ?project=; the envelope's
// result is {ticket, expires_at, project}. It answers cross-origin
// requests (Access-Control-Allow-Origin: *, never with credentials).
const Path = "/api/v1/events/ticket"

// Defaults of Options.
const (
	DefaultTTL          = 5 * time.Minute
	DefaultPerPrincipal = 20
	DefaultPerAccount   = 100
	DefaultMax          = 10000
)

// ErrFull is returned by Mint when the principal already holds
// PerPrincipal live tickets, its account PerAccount, or the store Max.
var ErrFull = errors.New("tickets: too many live tickets; reuse one or wait for one to expire")

// Options configure a Store; zero values take the defaults.
type Options struct {
	// TTL is how long a ticket stays valid (DefaultTTL).
	TTL time.Duration
	// PerPrincipal caps the live tickets of one principal (DefaultPerPrincipal).
	PerPrincipal int
	// PerAccount caps the live tickets of all of one account's tokens
	// together (DefaultPerAccount), so one account cannot fill the store
	// every account shares by minting with many tokens. Principals without
	// an account (a single-tenant server's) are not counted.
	PerAccount int
	// Max caps the live tickets of the store (DefaultMax).
	Max int
	// Now is the clock (time.Now).
	Now func() time.Time
	// Check, when set, is asked on every Redeem about the token that minted
	// the ticket (by identity, never the raw token; auth.Checker.Current):
	// it returns the token's principal as it is now, or false when the
	// token is gone, revoked or expired. A false answer, or a token no
	// longer allowed the ticket's project, drops the ticket. Nil checks
	// nothing beyond the ticket's own expiry.
	Check func(p auth.Principal) (auth.Principal, bool)
}

// Store holds the live tickets. It is safe for concurrent use.
type Store struct {
	o Options

	mu   sync.Mutex
	byID map[string]ticket
	per  map[string]int // principal key -> live tickets held
	acct map[string]int // account -> live tickets held
}

type ticket struct {
	principal auth.Principal
	project   string
	expires   time.Time
	owner     string // principalKey
	account   string
}

// New returns an empty store.
func New(o Options) *Store {
	if o.TTL <= 0 {
		o.TTL = DefaultTTL
	}
	if o.PerPrincipal <= 0 {
		o.PerPrincipal = DefaultPerPrincipal
	}
	if o.PerAccount <= 0 {
		o.PerAccount = DefaultPerAccount
	}
	if o.Max <= 0 {
		o.Max = DefaultMax
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Store{o: o, byID: map[string]ticket{}, per: map[string]int{}, acct: map[string]int{}}
}

// principalKey tells principals apart for the per-principal cap: a token
// name is unique within an account, not across accounts, and a host whose
// names are not unique sets TokenID.
func principalKey(p auth.Principal) string {
	return p.AccountID + "\x00" + p.Name + "\x00" + p.TokenID
}

// Mint creates a ticket for p and project, valid until expires: TTL from
// now, or p.Expires (the minting token's end) when that comes first. Expired
// tickets are pruned first; ErrFull when p already holds PerPrincipal live
// tickets, p's account PerAccount, or the store Max. The caller has checked that p may open
// project.
func (s *Store) Mint(p auth.Principal, project string) (string, time.Time, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", time.Time{}, err
	}
	t := base64.RawURLEncoding.EncodeToString(raw[:])
	now := s.o.Now()
	key := principalKey(p)

	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(now)
	if s.per[key] >= s.o.PerPrincipal || len(s.byID) >= s.o.Max ||
		(p.AccountID != "" && s.acct[p.AccountID] >= s.o.PerAccount) {
		return "", time.Time{}, ErrFull
	}
	p.Projects = slices.Clone(p.Projects)
	expires := now.Add(s.o.TTL)
	if !p.Expires.IsZero() && p.Expires.Before(expires) {
		expires = p.Expires
	}
	s.byID[t] = ticket{principal: p, project: project, expires: expires, owner: key, account: p.AccountID}
	s.per[key]++
	if p.AccountID != "" {
		s.acct[p.AccountID]++
	}
	return t, expires, nil
}

// Redeem returns the principal and project a live ticket was minted for;
// it may be redeemed any number of times until it expires. With Check set
// the principal is the minting token's as it is now. An unknown or expired
// ticket, or one whose token Check refuses or no longer allows the
// project, reports false (and the latter two are dropped).
func (s *Store) Redeem(t string) (auth.Principal, string, bool) {
	if t == "" {
		return auth.Principal{}, "", false
	}
	now := s.o.Now()
	s.mu.Lock()
	tk, ok := s.byID[t]
	if ok && !now.Before(tk.expires) {
		s.dropLocked(t, tk)
		ok = false
	}
	s.mu.Unlock()
	if !ok {
		return auth.Principal{}, "", false
	}
	p := tk.principal
	p.Projects = slices.Clone(p.Projects)
	if s.o.Check == nil {
		return p, tk.project, true
	}
	// The check may read a token file: run it outside the store's lock.
	cur, live := s.o.Check(p)
	if !live || !auth.AllowProject(cur, tk.project) {
		s.mu.Lock()
		if held, ok := s.byID[t]; ok && held.expires.Equal(tk.expires) {
			s.dropLocked(t, held)
		}
		s.mu.Unlock()
		return auth.Principal{}, "", false
	}
	cur.Projects = slices.Clone(cur.Projects)
	return cur, tk.project, true
}

// Len is the number of tickets held, expired ones not yet pruned included.
func (s *Store) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.byID)
}

func (s *Store) pruneLocked(now time.Time) {
	for t, tk := range s.byID {
		if !now.Before(tk.expires) {
			s.dropLocked(t, tk)
		}
	}
}

func (s *Store) dropLocked(t string, tk ticket) {
	delete(s.byID, t)
	if s.per[tk.owner] <= 1 {
		delete(s.per, tk.owner)
	} else {
		s.per[tk.owner]--
	}
	if tk.account == "" {
		return
	}
	if s.acct[tk.account] <= 1 {
		delete(s.acct, tk.account)
	} else {
		s.acct[tk.account]--
	}
}
