package register

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"
)

// ErrTomlUnparsable is returned (with the input untouched) when a config.toml
// does not parse: clued never rewrites a file it cannot read.
var ErrTomlUnparsable = errors.New("config.toml is not valid TOML")

// TrustEntry is one row of Codex's trust table: [hooks.state."<Key>"] with
// trusted_hash = "<Hash>".
type TrustEntry struct{ Key, Hash string }

func tomlParses(b []byte) bool {
	var v map[string]any
	_, err := toml.Decode(string(b), &v)
	return err == nil
}

// tomlQuote is a TOML basic string.
func tomlQuote(s string) string {
	var sb strings.Builder
	sb.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '\\':
			sb.WriteString(`\\`)
		case r == '"':
			sb.WriteString(`\"`)
		case r == '\n':
			sb.WriteString(`\n`)
		case r == '\t':
			sb.WriteString(`\t`)
		case r == '\r':
			sb.WriteString(`\r`)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&sb, `\u%04X`, r)
		default:
			sb.WriteRune(r)
		}
	}
	sb.WriteByte('"')
	return sb.String()
}

func trustHeader(key string) string { return "[hooks.state." + tomlQuote(key) + "]" }

// splitLines splits keeping each line's ending.
func splitLines(s string) []string {
	var out []string
	for len(s) > 0 {
		i := strings.IndexByte(s, '\n')
		if i < 0 {
			out = append(out, s)
			break
		}
		out = append(out, s[:i+1])
		s = s[i+1:]
	}
	return out
}

func detectEOL(s string) string {
	if i := strings.IndexByte(s, '\n'); i > 0 && s[i-1] == '\r' {
		return "\r\n"
	}
	return "\n"
}

func isHeaderLine(l string) bool { return strings.HasPrefix(strings.TrimLeft(l, " \t"), "[") }

func isBlankOrComment(l string) bool {
	t := strings.TrimSpace(l)
	return t == "" || strings.HasPrefix(t, "#")
}

// headerKey returns the key of a [hooks.state."<key>"] header line.
func headerKey(l string) (string, bool) {
	t := strings.TrimLeft(l, " \t")
	if !strings.HasPrefix(t, "[") || strings.HasPrefix(t, "[[") {
		return "", false
	}
	var v map[string]any
	if _, err := toml.Decode(strings.TrimRight(t, "\r\n")+"\n", &v); err != nil || len(v) != 1 {
		return "", false
	}
	h, ok := v["hooks"].(map[string]any)
	if !ok || len(h) != 1 {
		return "", false
	}
	st, ok := h["state"].(map[string]any)
	if !ok || len(st) != 1 {
		return "", false
	}
	for k := range st {
		return k, true
	}
	return "", false
}

// findTable locates the table of key: the header line index, the end of its
// body (exclusive; the blank and comment lines that lead up to the next
// header are not part of it) and ok.
func findTable(lines []string, key string) (start, end int, ok bool) {
	for i, l := range lines {
		if k, is := headerKey(l); !is || k != key {
			continue
		}
		j := i + 1
		for j < len(lines) && !isHeaderLine(lines[j]) {
			j++
		}
		for j-1 > i && isBlankOrComment(lines[j-1]) {
			j--
		}
		return i, j, true
	}
	return 0, 0, false
}

// setTrust writes [hooks.state."<key>"] tables into a config.toml: an
// existing table is replaced where it stands, a missing one is appended at
// the end after a blank line, and every other byte stays as it was. The
// result parses or an error is returned; an input that does not parse comes
// back unchanged with ErrTomlUnparsable.
func setTrust(src []byte, entries []TrustEntry) ([]byte, error) {
	if !tomlParses(src) {
		return src, ErrTomlUnparsable
	}
	text := string(src)
	eol := detectEOL(text)
	lines := splitLines(text)
	for _, e := range entries {
		body := "trusted_hash = " + tomlQuote(e.Hash) + eol
		if i, j, ok := findTable(lines, e.Key); ok {
			if !strings.HasSuffix(lines[i], "\n") {
				lines[i] += eol
			}
			rest := append([]string{body}, lines[j:]...)
			lines = append(lines[:i+1:i+1], rest...)
			continue
		}
		if n := len(lines); n > 0 {
			if !strings.HasSuffix(lines[n-1], "\n") {
				lines[n-1] += eol
			}
			lines = append(lines, eol)
		}
		lines = append(lines, trustHeader(e.Key)+eol, body)
	}
	out := []byte(strings.Join(lines, ""))
	if !tomlParses(out) {
		return src, fmt.Errorf("trust table edit produced invalid TOML: %w", ErrTomlUnparsable)
	}
	return out, nil
}

// removeTrust removes the tables of keys (and the blank line that set
// appended before one); an input that does not parse comes back unchanged
// with ErrTomlUnparsable.
func removeTrust(src []byte, keys []string) ([]byte, error) {
	if !tomlParses(src) {
		return src, ErrTomlUnparsable
	}
	lines := splitLines(string(src))
	for _, k := range keys {
		i, j, ok := findTable(lines, k)
		if !ok {
			continue
		}
		if i > 0 && strings.TrimSpace(lines[i-1]) == "" {
			i--
		}
		lines = append(lines[:i:i], lines[j:]...)
	}
	out := []byte(strings.Join(lines, ""))
	if !tomlParses(out) {
		return src, fmt.Errorf("trust table edit produced invalid TOML: %w", ErrTomlUnparsable)
	}
	return out, nil
}

// updateConfigToml reads path (missing is empty), applies edit and writes
// the result safely when it changed; a new file is 0600.
func updateConfigToml(path string, edit func([]byte) ([]byte, error)) error {
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	out, err := edit(b)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if bytes.Equal(out, b) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return writeFileMode(path, out, 0o600)
}

// readTrust reads the trusted hashes of config.toml: key to hash. A missing
// file is an empty table; ErrTomlUnparsable when it does not parse.
func readTrust(path string) (map[string]string, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	var v struct {
		Hooks struct {
			State map[string]struct {
				TrustedHash string `toml:"trusted_hash"`
			} `toml:"state"`
		} `toml:"hooks"`
	}
	if _, err := toml.Decode(string(b), &v); err != nil {
		return nil, fmt.Errorf("%s: %w", path, ErrTomlUnparsable)
	}
	out := map[string]string{}
	for k, s := range v.Hooks.State {
		out[k] = s.TrustedHash
	}
	return out, nil
}

// removeTrustIf is removeTrust for rows that still hold the hash clued wrote:
// a row at the same key with another hash is the user's (or Codex's review of
// a hook now standing there) and stays.
func removeTrustIf(src []byte, rows []TrustEntry) ([]byte, error) {
	if !tomlParses(src) {
		return src, ErrTomlUnparsable
	}
	var v struct {
		Hooks struct {
			State map[string]struct {
				TrustedHash string `toml:"trusted_hash"`
			} `toml:"state"`
		} `toml:"hooks"`
	}
	if _, err := toml.Decode(string(src), &v); err != nil {
		return src, ErrTomlUnparsable
	}
	var keys []string
	for _, r := range rows {
		if s, ok := v.Hooks.State[r.Key]; ok && s.TrustedHash == r.Hash {
			keys = append(keys, r.Key)
		}
	}
	return removeTrust(src, keys)
}
