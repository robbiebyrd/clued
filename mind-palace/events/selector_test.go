package events

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestSelectorValidate(t *testing.T) {
	good := []Selector{
		{Topics: []string{"session"}},
		{Topics: []string{"*"}, Scope: ScopeAccount, Projects: []string{"p1"}},
		{Topics: []string{"hook", "transcript"}, Scope: ScopeProject},
		{Topics: []string{"*"}, Types: []string{"cloud.clued.session.*", "cloud.clued.plan.created", "*"}},
		{Topics: []string{"story"}, Subjects: []string{"d1"}},
	}
	for _, s := range good {
		if err := s.Validate(); err != nil {
			t.Errorf("%+v: %v", s, err)
		}
	}
	bad := map[string]Selector{
		"no topics":      {},
		"unknown topic":  {Topics: []string{"nope"}},
		"empty topic":    {Topics: []string{""}},
		"scope x":        {Topics: []string{"session"}, Scope: "x"},
		"inner star":     {Topics: []string{"*"}, Types: []string{"a*b"}},
		"two stars":      {Topics: []string{"*"}, Types: []string{"cloud.*.*"}},
		"empty type":     {Topics: []string{"*"}, Types: []string{""}},
		"empty subject":  {Topics: []string{"*"}, Subjects: []string{""}},
		"empty project":  {Topics: []string{"*"}, Scope: ScopeAccount, Projects: []string{""}},
		"leading star":   {Topics: []string{"*"}, Types: []string{"*.created"}},
		"star in topics": {Topics: []string{"se*"}},
	}
	for name, s := range bad {
		err := s.Validate()
		if err == nil {
			t.Errorf("%s: no error", name)
			continue
		}
		if !errors.Is(err, ErrInvalidSelector) {
			t.Errorf("%s: %v is not ErrInvalidSelector", name, err)
		}
	}
}

func TestVisible(t *testing.T) {
	v := Viewer{Account: "a", Project: "p1", Namespace: "n1"}
	proj := Selector{Topics: []string{"*"}}
	acct := Selector{Topics: []string{"*"}, Scope: ScopeAccount}
	cases := []struct {
		name   string
		r      Route
		sel    Selector
		single bool
		want   bool
	}{
		{"own project", Route{Account: "a", Project: "p1"}, proj, false, true},
		{"other project", Route{Account: "a", Project: "p2"}, proj, false, false},
		{"other account", Route{Account: "b", Project: "p1"}, proj, false, false},
		{"other account in account scope", Route{Account: "b", Project: "p1"}, acct, false, false},
		{"own namespace", Route{Account: "a", Namespace: "n1", Project: "p9"}, proj, false, true},
		{"own account other namespace", Route{Account: "a", Namespace: "n2", Project: "p1"}, proj, false, false},
		{"account scope any project", Route{Account: "a", Project: "p2"}, acct, false, true},
		{"account scope narrowed", Route{Account: "a", Project: "p2"}, Selector{Scope: ScopeAccount, Projects: []string{"p1"}}, false, false},
		{"shared in project scope", Route{Namespace: "n1", Project: "p1"}, proj, false, true},
		{"shared other namespace", Route{Namespace: "n2", Project: "p1"}, proj, false, false},
		{"shared account scope unshared", Route{Namespace: "n1", Project: "p1"}, acct, false, false},
		{"shared account scope shared", Route{Namespace: "n1", Project: "p1"}, Selector{Scope: ScopeAccount, Shared: map[string]string{"p1": "n1"}}, false, true},
		{"shared account scope wrong ns", Route{Namespace: "n1", Project: "p1"}, Selector{Scope: ScopeAccount, Shared: map[string]string{"p1": "n2"}}, false, false},
		{"unrouted multi-tenant", Route{}, proj, false, false},
		{"unrouted single-tenant", Route{}, proj, true, true},
	}
	for _, c := range cases {
		if got := visible(c.r, c.sel, v, c.single); got != c.want {
			t.Errorf("%s: visible = %v", c.name, got)
		}
	}
}

func TestPositionParseAndString(t *testing.T) {
	p, err := ParsePosition("7f3c9a1e:48213")
	if err != nil || p != (Position{Epoch: "7f3c9a1e", Seq: 48213}) {
		t.Fatalf("ParsePosition = %v, %v", p, err)
	}
	if p.String() != "7f3c9a1e:48213" {
		t.Errorf("String = %q", p.String())
	}
	if p, err := ParsePosition("e:0"); err != nil || p.Seq != 0 {
		t.Errorf("e:0 = %v, %v", p, err)
	}
	for _, s := range []string{"", ":1", "e:", "e:-1", "e:x", "e", "e:1.5", "e: 1"} {
		if _, err := ParsePosition(s); !errors.Is(err, ErrInvalidPosition) {
			t.Errorf("ParsePosition(%q) err = %v", s, err)
		}
	}
}

func TestPositionJSON(t *testing.T) {
	var a, b Position
	if err := json.Unmarshal([]byte(`"ep:12"`), &a); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(`{"epoch":"ep","seq":12}`), &b); err != nil {
		t.Fatal(err)
	}
	if a != b || a != (Position{Epoch: "ep", Seq: 12}) {
		t.Errorf("a %v b %v", a, b)
	}
	raw, _ := json.Marshal(a)
	if string(raw) != `{"epoch":"ep","seq":12}` {
		t.Errorf("Marshal = %s", raw)
	}
	for _, bad := range []string{`"nope"`, `{"epoch":"ep","seq":"x"}`, `{"epoch":"","seq":1}`, `{"epoch":"ep","seq":-1}`, `12`, `[]`} {
		var p Position
		if err := json.Unmarshal([]byte(bad), &p); err == nil {
			t.Errorf("Unmarshal(%s) accepted: %v", bad, p)
		}
	}
	var holder struct {
		Since *Position `json:"since"`
	}
	if err := json.Unmarshal([]byte(`{"since":null}`), &holder); err != nil || holder.Since != nil {
		t.Errorf("null since = %v, %v", holder.Since, err)
	}
}
