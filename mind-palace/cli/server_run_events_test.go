package cli

import "testing"

func TestGraphKeyRoute(t *testing.T) {
	r := graphKeyRoute("github.com__o__r")
	if r.Namespace != "github.com__o__r" || r.Project != "github.com__o__r" || r.Account != "" {
		t.Errorf("route = %+v", r)
	}
}
