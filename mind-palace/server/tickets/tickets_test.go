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
