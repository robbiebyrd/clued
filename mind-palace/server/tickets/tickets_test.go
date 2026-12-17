package tickets

import (
	"encoding/base64"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/server/auth"
)

// clock is an injected clock the tests move by hand.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func newStore(o Options) (*Store, *clock) {
	c := &clock{now: time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)}
	o.Now = c.Now
	return New(o), c
}

var alice = auth.Principal{Name: "laptop", AccountID: "acct-a", Projects: []string{"p1"}}

func TestMintRedeemReusableUntilExpiry(t *testing.T) {
	s, clk := newStore(Options{})
	tk, exp, err := s.Mint(alice, "p1")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := base64.RawURLEncoding.DecodeString(tk)
	if err != nil || len(raw) != 32 {
		t.Fatalf("ticket %q is not 32 bytes of base64url (%d, %v)", tk, len(raw), err)
	}
	if want := clk.Now().Add(DefaultTTL); !exp.Equal(want) {
		t.Errorf("expires %v, want %v", exp, want)
	}
	if DefaultTTL != 5*time.Minute {
		t.Errorf("DefaultTTL = %v, want 5m", DefaultTTL)
	}
	// Reusable: an EventSource reconnect repeats the URL.
	for i := range 3 {
		p, project, ok := s.Redeem(tk)
		if !ok || project != "p1" || p.Name != alice.Name || p.AccountID != alice.AccountID || len(p.Projects) != 1 || p.Projects[0] != "p1" {
			t.Fatalf("redeem %d = %+v %q %v", i, p, project, ok)
		}
		clk.Advance(time.Minute)
	}
	clk.Advance(DefaultTTL - 3*time.Minute - time.Nanosecond)
	if _, _, ok := s.Redeem(tk); !ok {
		t.Error("ticket refused just before it expires")
	}
	// A principal changed by the caller does not reach the store's copy.
	p, _, _ := s.Redeem(tk)
	p.Projects[0] = "other"
	if p2, _, _ := s.Redeem(tk); p2.Projects[0] != "p1" {
		t.Errorf("redeem returned the store's own slice: %v", p2.Projects)
	}
	two, _, err := s.Mint(alice, "p1")
	if err != nil || two == tk {
		t.Errorf("second mint = %q, %v; want a fresh ticket", two, err)
	}
}

func TestExpired(t *testing.T) {
	s, clk := newStore(Options{TTL: time.Minute})
	tk, _, err := s.Mint(alice, "p1")
	if err != nil {
		t.Fatal(err)
	}
	clk.Advance(time.Minute)
	if p, project, ok := s.Redeem(tk); ok || project != "" || p.Name != "" {
		t.Fatalf("expired ticket redeemed: %+v %q", p, project)
	}
	if _, _, ok := s.Redeem("not-a-ticket"); ok {
		t.Error("unknown ticket redeemed")
	}
	if _, _, ok := s.Redeem(""); ok {
		t.Error("empty ticket redeemed")
	}
	if n := s.Len(); n != 0 {
		t.Errorf("%d tickets held after the expired one was redeemed", n)
	}
}

func TestFullPerPrincipal(t *testing.T) {
	s, clk := newStore(Options{})
	if DefaultPerPrincipal != 20 || DefaultMax != 10000 {
		t.Fatalf("defaults %d per principal, %d total; want 20 and 10000", DefaultPerPrincipal, DefaultMax)
	}
	for i := range DefaultPerPrincipal {
		if _, _, err := s.Mint(alice, "p1"); err != nil {
			t.Fatalf("mint %d: %v", i, err)
		}
	}
	if _, _, err := s.Mint(alice, "p1"); !errors.Is(err, ErrFull) {
		t.Fatalf("21st live ticket: %v, want ErrFull", err)
	}
	// Same name in another account is another principal.
	bob := auth.Principal{Name: "laptop", AccountID: "acct-b", Projects: []string{"*"}}
	if _, _, err := s.Mint(bob, "p1"); err != nil {
		t.Fatalf("another principal: %v", err)
	}
	// Expired tickets are pruned on Mint, so alice may mint again.
	clk.Advance(DefaultTTL)
	if _, _, err := s.Mint(alice, "p1"); err != nil {
		t.Fatalf("after expiry: %v", err)
	}
	if n := s.Len(); n != 1 {
		t.Errorf("%d tickets held, want 1 (the expired ones pruned)", n)
	}
}

func TestFullTotal(t *testing.T) {
	s, clk := newStore(Options{Max: 3, PerPrincipal: 2})
	for i, acct := range []string{"a", "b", "c"} {
		if _, _, err := s.Mint(auth.Principal{Name: "n", AccountID: acct}, "p"); err != nil {
			t.Fatalf("mint %d: %v", i, err)
		}
	}
	if _, _, err := s.Mint(auth.Principal{Name: "n", AccountID: "d"}, "p"); !errors.Is(err, ErrFull) {
		t.Fatalf("past Max: %v, want ErrFull", err)
	}
	clk.Advance(DefaultTTL)
	if _, _, err := s.Mint(auth.Principal{Name: "n", AccountID: "d"}, "p"); err != nil {
		t.Fatalf("after expiry: %v", err)
	}
}

// One account's tokens share one cap, so an account with many tokens
// cannot fill the store that every account shares.
func TestFullPerAccount(t *testing.T) {
	s, clk := newStore(Options{PerPrincipal: 2, PerAccount: 3})
	for i, name := range []string{"t1", "t1", "t2"} {
		if _, _, err := s.Mint(auth.Principal{Name: name, AccountID: "a"}, "p"); err != nil {
			t.Fatalf("mint %d: %v", i, err)
		}
	}
	if _, _, err := s.Mint(auth.Principal{Name: "t3", AccountID: "a"}, "p"); !errors.Is(err, ErrFull) {
		t.Fatalf("a fresh token past the account's cap: %v, want ErrFull", err)
	}
	if _, _, err := s.Mint(auth.Principal{Name: "t3", AccountID: "b"}, "p"); err != nil {
		t.Fatalf("another account: %v", err)
	}
	clk.Advance(DefaultTTL)
	if _, _, err := s.Mint(auth.Principal{Name: "t3", AccountID: "a"}, "p"); err != nil {
		t.Fatalf("after expiry: %v", err)
	}
	if DefaultPerAccount != 100 {
		t.Errorf("DefaultPerAccount %d, want 100", DefaultPerAccount)
	}
}

// A ticket never outlives the token that minted it.
func TestExpiryCappedAtToken(t *testing.T) {
	s, clk := newStore(Options{})
	short := alice
	short.Expires = clk.Now().Add(time.Minute)
	tk, exp, err := s.Mint(short, "p1")
	if err != nil {
		t.Fatal(err)
	}
	if !exp.Equal(short.Expires) {
		t.Errorf("expires %v, want the token's %v", exp, short.Expires)
	}
	clk.Advance(time.Minute - time.Nanosecond)
	if _, _, ok := s.Redeem(tk); !ok {
		t.Fatal("refused before the token expires")
	}
	clk.Advance(time.Nanosecond)
	if _, _, ok := s.Redeem(tk); ok {
		t.Fatal("redeemed after the minting token expired")
	}
	// A token living longer than the TTL keeps the TTL.
	long := alice
	long.Expires = clk.Now().Add(time.Hour)
	if _, exp, err := s.Mint(long, "p1"); err != nil || !exp.Equal(clk.Now().Add(DefaultTTL)) {
		t.Errorf("long-lived token: expires %v, %v", exp, err)
	}
}

// Every Redeem asks Check about the minting token: a revoked one ends the
// ticket (dropped), a narrowed one is what Redeem returns.
func TestRedeemRechecksToken(t *testing.T) {
	var mu sync.Mutex
	live := map[string][]string{"laptop": {"p1", "p2"}}
	s, _ := newStore(Options{Check: func(p auth.Principal) (auth.Principal, bool) {
		mu.Lock()
		defer mu.Unlock()
		projects, ok := live[p.Name]
		if !ok {
			return auth.Principal{}, false
		}
		p.Projects = append([]string(nil), projects...)
		return p, true
	}})
	tk, _, err := s.Mint(alice, "p1")
	if err != nil {
		t.Fatal(err)
	}
	if p, project, ok := s.Redeem(tk); !ok || project != "p1" || len(p.Projects) != 2 {
		t.Fatalf("redeem: %+v %q %v; want the token's current projects", p, project, ok)
	}
	mu.Lock()
	live["laptop"] = []string{"p2"}
	mu.Unlock()
	if _, _, ok := s.Redeem(tk); ok {
		t.Fatal("redeemed after the token lost the ticket's project")
	}
	tk, _, err = s.Mint(alice, "p2")
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	delete(live, "laptop")
	mu.Unlock()
	if _, _, ok := s.Redeem(tk); ok {
		t.Fatal("redeemed after the token was revoked")
	}
	if n := s.Len(); n != 0 {
		t.Errorf("%d tickets held; a ticket whose token is gone is dropped", n)
	}
}

// Two tokens of one name are two principals when the host sets TokenID:
// Check sees which one minted a ticket, so revoking one ends only its
// tickets, and each has its own PerPrincipal count.
func TestTokenIDTellsSameNamedTokensApart(t *testing.T) {
	var mu sync.Mutex
	revoked := map[string]bool{}
	s, _ := newStore(Options{PerPrincipal: 1, Check: func(p auth.Principal) (auth.Principal, bool) {
		mu.Lock()
		defer mu.Unlock()
		return p, !revoked[p.TokenID]
	}})
	one, two := alice, alice
	one.TokenID, two.TokenID = "t1", "t2"
	tk1, _, err := s.Mint(one, "p1")
	if err != nil {
		t.Fatal(err)
	}
	tk2, _, err := s.Mint(two, "p1")
	if err != nil {
		t.Fatalf("second same-named token refused: %v; it is its own principal", err)
	}
	mu.Lock()
	revoked["t1"] = true
	mu.Unlock()
	if _, _, ok := s.Redeem(tk1); ok {
		t.Fatal("ticket of the revoked token redeemed")
	}
	if p, _, ok := s.Redeem(tk2); !ok || p.TokenID != "t2" {
		t.Fatalf("ticket of the live token: %+v %v", p, ok)
	}
}
