package mcprepo

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestProtocolQuotesTheRefusal keeps PROTOCOL.md's 6.4 in step with the
// refusal's text.
func TestProtocolQuotesTheRefusal(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "PROTOCOL.md"))
	if err != nil {
		t.Skip(err)
	}
	if want := (&RefusedError{Dir: "<working directory>"}).Error(); !strings.Contains(string(b), want) {
		t.Errorf("PROTOCOL.md does not quote the refusal:\n%s", want)
	}
}
