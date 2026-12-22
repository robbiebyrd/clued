package register

import (
	"errors"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

const userToml = "# my codex config\r\nmodel = \"gpt\"  # keep\r\n\r\n[hooks.state.\"/x:stop:0:0\"]\r\ntrusted_hash = \"sha256:user\"\r\n\r\n[projects.\"/p\"]\r\ntrust_level = \"trusted\"\r\n"

func TestSetTrustKeepsRestByteIdentical(t *testing.T) {
	out, err := setTrust([]byte(userToml), []TrustEntry{{Key: "/h/hooks.json:stop:0:0", Hash: "sha256:aa"}})
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if !strings.HasPrefix(s, userToml+"\r\n[hooks.state.\"/h/hooks.json:stop:0:0\"]\r\ntrusted_hash = \"sha256:aa\"\r\n") {
		t.Fatalf("got %q", s)
	}
	back, err := removeTrust(out, []string{"/h/hooks.json:stop:0:0"})
	if err != nil || string(back) != userToml {
		t.Fatalf("remove: %q %v", back, err)
	}
}

func TestSetTrustReplacesExistingTableInPlace(t *testing.T) {
	key := "/h/hooks.json:stop:0:0"
	in := "a = 1\n\n[hooks.state.\"" + key + "\"]\ntrusted_hash = \"sha256:old\"\n\n# next\n[b]\nx = 2\n"
	out, err := setTrust([]byte(in), []TrustEntry{{Key: key, Hash: "sha256:new"}})
	if err != nil {
		t.Fatal(err)
	}
	want := "a = 1\n\n[hooks.state.\"" + key + "\"]\ntrusted_hash = \"sha256:new\"\n\n# next\n[b]\nx = 2\n"
	if string(out) != want {
		t.Fatalf("got %q", out)
	}
	if strings.Count(string(out), key) != 1 {
		t.Error("header duplicated")
	}
	var v map[string]any
	if _, err := toml.Decode(string(out), &v); err != nil {
		t.Fatal(err)
	}
	again, _ := setTrust(out, []TrustEntry{{Key: key, Hash: "sha256:new"}})
	if string(again) != want {
		t.Error("not idempotent")
	}
}

func TestSetTrustLeavesUnparsableUntouched(t *testing.T) {
	in := []byte("[broken\nx = \n")
	out, err := setTrust(in, []TrustEntry{{Key: "k", Hash: "h"}})
	if !errors.Is(err, ErrTomlUnparsable) || string(out) != string(in) {
		t.Fatalf("%q %v", out, err)
	}
	out, err = removeTrust(in, []string{"k"})
	if !errors.Is(err, ErrTomlUnparsable) || string(out) != string(in) {
		t.Fatalf("%q %v", out, err)
	}
}

func TestSetTrustQuotesOddKeys(t *testing.T) {
	key := `/Users/Jo "Smith"\x/hooks.json:stop:0:0`
	out, err := setTrust(nil, []TrustEntry{{Key: key, Hash: "sha256:1"}})
	if err != nil {
		t.Fatal(err)
	}
	m, err := readTrustBytes(out)
	if err != nil || m[key] != "sha256:1" {
		t.Fatalf("%q %v %v", out, m, err)
	}
	out2, _ := setTrust(out, []TrustEntry{{Key: key, Hash: "sha256:2"}})
	if strings.Count(string(out2), "[hooks.state") != 1 {
		t.Errorf("duplicated: %q", out2)
	}
}

func readTrustBytes(b []byte) (map[string]string, error) {
	var v struct {
		Hooks struct {
			State map[string]struct {
				TrustedHash string `toml:"trusted_hash"`
			}
		}
	}
	if _, err := toml.Decode(string(b), &v); err != nil {
		return nil, err
	}
	out := map[string]string{}
	for k, s := range v.Hooks.State {
		out[k] = s.TrustedHash
	}
	return out, nil
}
