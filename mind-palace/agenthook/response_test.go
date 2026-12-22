package agenthook

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"
)

func ans(r Response) Answer { return Answer{Response: r} }

func TestMergeStrictestPermissionWins(t *testing.T) {
	got := Merge([]Answer{
		ans(Response{Permission: PermissionAllow}),
		ans(Response{Permission: PermissionDeny, Reason: "a"}),
		ans(Response{Permission: PermissionAsk}),
		ans(Response{Permission: PermissionDeny, Reason: "b"}),
	})
	if got.Permission != PermissionDeny || got.Reason != "a" {
		t.Fatalf("got %+v", got)
	}
}

func TestMergeContextInOrder(t *testing.T) {
	got := Merge([]Answer{ans(Response{Context: "x"}), ans(Response{}), ans(Response{Context: "y"})})
	if got.Context != "x\n\ny" {
		t.Fatalf("got %q", got.Context)
	}
}

func TestMergeHaltIsSticky(t *testing.T) {
	got := Merge([]Answer{
		ans(Response{}), ans(Response{Halt: true, HaltReason: "first"}),
		ans(Response{}), ans(Response{Halt: true, HaltReason: "second"}),
	})
	if !got.Halt || got.HaltReason != "first" {
		t.Fatalf("got %+v", got)
	}
}

func TestMergeKeepGoingWins(t *testing.T) {
	got := Merge([]Answer{ans(Response{}), ans(Response{KeepGoing: true, KeepGoingReason: "more"}), ans(Response{})})
	if !got.KeepGoing || got.KeepGoingReason != "more" {
		t.Fatalf("got %+v", got)
	}
}

func TestMergeNoDecisionForContextOnly(t *testing.T) {
	got := Merge([]Answer{ans(Response{Context: "x"}), ans(Response{UserMessage: "a"}), ans(Response{UserMessage: "b"})})
	if got.Permission != PermissionNone || got.UserMessage != "a\nb" {
		t.Fatalf("got %+v", got)
	}
}

func TestLowerAskToDenyWithoutCapAsk(t *testing.T) {
	c := Capabilities{KindToolPre: CapDeny | CapAllow}
	got, dropped := c.Lower(KindToolPre, Response{Permission: PermissionAsk, Reason: "why"})
	if got.Permission != PermissionDeny || got.Reason != "why" || len(dropped) != 1 {
		t.Fatalf("got %+v %v", got, dropped)
	}
	got, dropped = c.Lower(KindToolPre, Response{Context: "c"})
	if got.Context != "" || len(dropped) != 1 {
		t.Fatalf("got %+v %v", got, dropped)
	}
	got, dropped = c.Lower(KindToolPre, Response{Permission: PermissionAllow})
	if got.Permission != PermissionAllow || len(dropped) != 0 {
		t.Fatalf("got %+v %v", got, dropped)
	}
}

func TestCutMarksAndKeepsRunes(t *testing.T) {
	got := Cut(strings.Repeat("é", 50), 21)
	if !utf8.ValidString(got) || utf8.RuneCountInString(got) != 21 || !strings.HasSuffix(got, "\n[clued: cut]") {
		t.Fatalf("got %q (%d runes)", got, utf8.RuneCountInString(got))
	}
	if Cut("short", 100) != "short" {
		t.Fatal("short changed")
	}
	if g := Cut(strings.Repeat("é", 50), 5); !utf8.ValidString(g) || utf8.RuneCountInString(g) != 5 {
		t.Fatalf("tiny limit: %q", g)
	}
}

func TestBudgetRoundTrip(t *testing.T) {
	ctx := context.Background()
	if ContextBudget(ctx) != 0 {
		t.Fatal("default not 0")
	}
	if got := ContextBudget(WithContextBudget(ctx, 123)); got != 123 {
		t.Fatalf("got %d", got)
	}
	if got := ContextBudget(WithContextBudget(ctx, -5)); got != 0 {
		t.Fatalf("got %d", got)
	}
}
