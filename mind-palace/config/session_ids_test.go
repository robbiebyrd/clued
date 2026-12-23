package config

import (
	"strings"
	"testing"
)

func TestSessionIDs(t *testing.T) {
	if got := Default().SessionIDsMode(); got != SessionIDsAuto {
		t.Errorf("default = %q", got)
	}
	if got := (&Config{}).SessionIDsMode(); got != SessionIDsAuto {
		t.Errorf("unset = %q", got)
	}
	for _, tc := range []struct{ ext, body, want string }{
		{".yaml", "codeSync: false\n", SessionIDsAuto},
		{".yaml", "sessionIds: auto\n", SessionIDsAuto},
		{".yaml", "sessionIds: always\n", SessionIDsAlways},
		{".yaml", "sessionIds: ' Never '\n", SessionIDsNever},
		{".json", `{"sessionIds": "never"}`, SessionIDsNever},
	} {
		c := Default()
		if err := c.Overlay([]byte(tc.body), tc.ext); err != nil {
			t.Fatalf("%q: %v", tc.body, err)
		}
		if err := c.Validate(); err != nil || c.SessionIDsMode() != tc.want {
			t.Errorf("%q: mode %q, %v", tc.body, c.SessionIDsMode(), err)
		}
	}
	for _, v := range []string{"private", "true"} {
		c := Default()
		if err := c.Overlay([]byte("sessionIds: "+v+"\n"), ".yaml"); err != nil {
			t.Fatal(err)
		}
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "sessionIds must be auto, always or never") {
			t.Errorf("%s: err = %v", v, err)
		}
	}
}
