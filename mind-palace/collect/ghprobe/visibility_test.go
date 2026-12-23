package ghprobe

import (
	"context"
	"errors"
	"testing"
)

func TestRepoVisibility(t *testing.T) {
	const args = "repo view github.com/acme/thing --json visibility"
	r := &scriptRunner{stdout: map[string]string{args: `{"visibility":"PRIVATE"}`}}
	got, err := Probe{Root: "/repo", Runner: r}.RepoVisibility(context.Background(), "acme/thing")
	if err != nil || got != "PRIVATE" {
		t.Errorf("RepoVisibility = %q, %v (ran %v)", got, err, r.calls)
	}
	if len(r.names) != 1 || r.names[0] != "gh" || r.dirs[0] != "/repo" || !Allowed(r.calls[0]) {
		t.Errorf("ran %v %v in %v", r.names, r.calls, r.dirs)
	}
	for name, r := range map[string]*scriptRunner{
		"gh fails": {fallErr: errors.New("exit status 4")},
		"not JSON": {stdout: map[string]string{args: "hello"}},
	} {
		if got, err := (Probe{Runner: r}).RepoVisibility(context.Background(), "acme/thing"); err == nil {
			t.Errorf("%s: %q, want an error", name, got)
		}
	}
}
