package cli

import "testing"

func TestGraphKeyRoute(t *testing.T) {
	r := graphKeyRoute("u0123456789abcdef__github.com__o__r")
	if r.Namespace != "u0123456789abcdef__github.com__o__r" || r.Project != "github.com__o__r" || r.Account != "" {
		t.Errorf("route = %+v", r)
	}
}
