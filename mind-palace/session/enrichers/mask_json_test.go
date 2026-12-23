package enrichers

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

// madeUpSecrets are credentials of each pattern, by the label of its mask.
// They are put together here so that no scanner takes them for real ones.
func madeUpSecrets() map[string]string {
	return map[string]string{
		"api-key": "sk-" + "TESTFAKE" + strings.Repeat("0a", 10),
		"aws-key": "AKIA" + "TESTFAKE" + "01234567",
		"jwt":     "eyJ" + "TESTFAKE" + ".fake-body.fake_sum",
	}
}

// besides is what can stand right before a credential: most of it is
// written as an escape that ends in a letter or a digit.
var besides = []string{"", " ", "\n", "\t", "\r", "\b", "\f", "\x01", "<", ">", "&", `"`, `\`, "\u2028", "é"}

// jsonText is v as an agent writes it, without HTML escapes.
func jsonText(t *testing.T, v any) string {
	t.Helper()
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(b.String())
}

// callLines are the lines on which each agent stores a call of the tool T.
func callLines(t *testing.T, input any) map[string]session.Doc {
	t.Helper()
	return map[string]session.Doc{
		"claude-code": {"line": map[string]any{"type": "assistant", "message": map[string]any{"role": "assistant",
			"content": []any{map[string]any{"type": "tool_use", "id": "a", "name": "T", "input": input}}}}},
		"codex": codexLine(t, "response_item", jsonText(t, map[string]any{
			"type": "function_call", "call_id": "a", "name": "T", "arguments": jsonText(t, input)})),
	}
}

// inArguments are arguments that hold the text, in every place it can be.
func inArguments(t *testing.T, text string) map[string]map[string]any {
	return map[string]map[string]any{
		"a value":        {"command": text},
		"a nested value": {"a": map[string]any{"b": map[string]any{"c": text}}},
		"a list":         {"a": []any{1.0, []any{text}, true}},
		"a key":          {text: "v"},
		"a nested key":   {"a": []any{map[string]any{text: nil}}},
		"JSON in a text": {"a": jsonText(t, map[string]any{"b": text, text: 1})},
	}
}

func TestSearchTextMasksCredentialsInArguments(t *testing.T) {
	for label, secret := range madeUpSecrets() {
		mask := "[REDACTED:" + label + "]"
		for _, beside := range besides {
			for place, input := range inArguments(t, "x"+beside+" "+beside+secret+beside+" y") {
				masked := inArguments(t, "x"+beside+" "+beside+mask+beside+" y")[place]
				for agent, doc := range callLines(t, input) {
					want := jsonText(t, masked)
					if agent == session.AgentClaudeCode {
						escaped, _ := json.Marshal(masked)
						want = string(escaped)
					}
					if got := enrichOf(t, SearchText, doc); got != "T "+want {
						t.Errorf("%s, %s after %q in %s:\n got %s\nwant T %s", agent, label, beside, place, got, want)
					}
				}
			}
		}
	}
}

// TestSearchTextOfACutCredentialInArguments: the cut of the arguments leaves
// neither a part of a credential nor a part of its mask.
func TestSearchTextOfACutCredentialInArguments(t *testing.T) {
	const head = `{"command":"`
	more := strings.Repeat(" more", 20)
	for label, secret := range madeUpSecrets() {
		mask := "[REDACTED:" + label + "]"
		for beside, escaped := range map[string]string{" ": " ", "\n": `\n`, "\x01": `\u0001`} {
			for at := 1; at < len(secret); at++ { // so much of it is before the cut
				before := strings.Repeat("a", 500-len(head)-at-len(escaped))
				// The mask is whole, and followed by what still fits.
				want := "T " + head + before + escaped + mask + more[:max(0, at-len(mask))] + "…"
				for agent, doc := range callLines(t, map[string]any{"command": before + beside + secret + more}) {
					if got := enrichOf(t, SearchText, doc).(string); got != want {
						t.Fatalf("%s, %s after %q cut after %d bytes: the text ends in %q", agent, label, beside, at, tail(got))
					}
				}
			}
		}
	}
}

// TestSearchTextWithoutCredentialsIsUnchanged: arguments are shown as
// encoding/json writes them, whatever types a store gave them.
func TestSearchTextWithoutCredentialsIsUnchanged(t *testing.T) {
	for name, input := range map[string]map[string]any{
		"escapes":        {"z": "a\n\t\"\\<b>&\u2028\x01é\xff", "<a>\n": "", "a": []any{}, "m": map[string]any{}, "n": nil},
		"numbers":        {"a": 1e21, "b": 0.1, "c": 12345678901.0, "d": int64(1) << 60, "e": json.Number("1.50e+3"), "f": int32(-7)},
		"types of BSON":  {"a": bson.M{"y": "\n<", "b": bson.A{"\t", int32(1)}}, "l": []string{"\n"}, "b": []byte("bytes")},
		"JSON in a text": {"a": `{ "b" : "\u003c\n\/", "c": 1.0 }`, "b": `["x", `},
		"nearly one":     {"a": "\nsk-short", "b": "xAKIA" + "TESTFAKE" + "01234567", "c": "ops@example.com"},
		"an older mask":  {"a": strings.Repeat("a", 484) + "[REDACTED:api-key] more"},
		"a long one":     {"a": strings.Repeat("\né<", 200)},
	} {
		encoded, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		want := string(encoded)
		if len(want) > 500 {
			at := 500
			for want[at]&0xC0 == 0x80 {
				at--
			}
			want = want[:at] + "…"
		}
		if got := enrichOf(t, SearchText, callLines(t, input)["claude-code"]); got != "T "+want {
			t.Errorf("%s:\n got %s\nwant T %s", name, got, want)
		}
	}
}

func TestMaskStringsKeepsWhatItDoesNotMask(t *testing.T) {
	mask := func(s string) string { return strings.ReplaceAll(s, "\nkey", "\n<masked>") }
	for in, want := range map[string]string{
		`{"b":1.50,"a":"\u003c\/","b":"\nkey<"}`: `{"b":1.50,"a":"\u003c\/","b":"\n<masked><"}`,
		`{"\nkey1": 1, "\nkey2": [2e+3, true]}`:  `{"\n<masked>1": 1, "\n<masked>2": [2e+3, true]}`,
		`"\\nkey"`:                               `"\\nkey"`,
		`"open`:                                  `"open`,
		`"open\`:                                 `"open\`,
		`"\x"`:                                   `"\x"`,
		``:                                       ``,
	} {
		if got := maskStrings(in, false, mask); got != want {
			t.Errorf("%s gives %s, want %s", in, got, want)
		}
	}
	if got, want := maskStrings(`["\nkey"]`, true, mask), `["\n`+fmt.Sprintf(`\u%04x`, '<')+`masked`+fmt.Sprintf(`\u%04x`, '>')+`"]`; got != want {
		t.Errorf("escaped for HTML: %s, want %s", got, want)
	}
}

// secretPlaces are lines that hold the text outside the arguments of a call
// that are a JSON object, mostly as JSON or program text with escapes of its
// own.
func secretPlaces(t *testing.T, text string) map[string]session.Doc {
	t.Helper()
	object := jsonText(t, map[string]any{"b": text})
	claude := func(typ string, content any) session.Doc {
		return session.Doc{"line": map[string]any{"type": typ, "message": map[string]any{"role": typ, "content": content}}}
	}
	codex := func(payload map[string]any) session.Doc { return codexLine(t, "response_item", jsonText(t, payload)) }
	shell := func(command string) session.Doc {
		return claude("assistant", []any{map[string]any{"type": "tool_use", "id": "a", "name": "Bash", "input": map[string]any{"command": command}}})
	}
	return map[string]session.Doc{
		"a prompt":                 claude("user", text),
		"a JSON prompt":            claude("user", object),
		"a result":                 claude("user", []any{map[string]any{"type": "tool_result", "tool_use_id": "a", "content": text}}),
		"a JSON result":            claude("user", []any{map[string]any{"type": "tool_result", "tool_use_id": "a", "content": object}}),
		"a JSON result of Codex":   codex(map[string]any{"type": "function_call_output", "call_id": "a", "output": []any{map[string]any{"type": "input_text", "text": object}}}),
		"an older result of Codex": codex(map[string]any{"type": "function_call_output", "call_id": "a", "output": jsonText(t, map[string]any{"output": text, "metadata": map[string]any{"exit_code": 0}})}),
		"a JSON part Codex added":  injectedMessage(t, object, "Go on."),
		"an exec script":           codex(map[string]any{"type": "custom_tool_call", "call_id": "a", "name": "exec", "input": "await tools.exec_command({cmd: " + jsonText(t, text) + "})"}),
		"damaged arguments":        codex(map[string]any{"type": "function_call", "call_id": "a", "name": "T", "arguments": strings.TrimSuffix(object, "}")}),
		"JSON in a command":        shell("curl -d '" + object + "' localhost"),
		"JSON lines":               shell(object + "\n" + object),
		"JSON after a mark":        shell("\ufeff" + object),
		"a JSON string":            shell(jsonText(t, text)),
		"JSON as Python writes it": shell(`print("` + strings.ReplaceAll(jsonText(t, text), "é", `\u00e9`) + `")`),
	}
}

// replacement is how JSON in JSON writes what is not UTF-8.
var replacement = regexp.MustCompile(`\\+ufffd`)

func TestCredentialsAreMaskedBehindAnyEscape(t *testing.T) {
	for label, secret := range madeUpSecrets() {
		mask := "[REDACTED:" + label + "]"
		for _, beside := range append([]string{"\x00", "\x1f", "\u2029", "\xff"}, besides...) {
			masked := secretPlaces(t, "PATH=/bin"+beside+mask+beside+"END")
			for place, doc := range secretPlaces(t, "PATH=/bin"+beside+secret+beside+"END") {
				if beside == "" {
					continue // no word starts there
				}
				for _, e := range []session.Enricher{SearchText, PrivacyRedact} {
					got, want := fmt.Sprint(enrichOf(t, e, doc)), fmt.Sprint(enrichOf(t, e, masked[place]))
					if beside == "\xff" { // a masked text has the character itself
						got, want = replacement.ReplaceAllString(got, "\ufffd"), replacement.ReplaceAllString(want, "\ufffd")
					}
					if got != want {
						t.Errorf("%s, %s after %q in %s:\n got %s\nwant %s", e.Name, label, beside, place, got, want)
					}
				}
			}
		}
	}
}

// TestCredentialsBehindAWrittenEscape: in program text a line break, a
// colour or a NUL is written in more ways than JSON has.
func TestCredentialsBehindAWrittenEscape(t *testing.T) {
	for label, secret := range madeUpSecrets() {
		for _, escape := range []string{`\n`, `\a`, `\e`, `\v`, `\0`, `\012`, `\0012`, `\x0A`, `\u000a`, `\U0000000a`, `%0A`, `\\n`} {
			if escape == `\a` && label == "api-key" {
				continue // there it is the folder or branch ask-…
			}
			if got, want := redactSecrets("printf 'a"+escape+secret+"'"), "printf 'a"+escape+"[REDACTED:"+label+"]'"; got != want {
				t.Errorf("got %s, want %s", got, want)
			}
		}
		for _, no := range []string{"n", `\q`, `\nx`, `\x0`, `\u00`} { // the credential is not the start of a word
			if text := "a" + no + secret; redactSecrets(text) != text {
				t.Errorf("%s gives %s", text, redactSecrets(text))
			}
		}
	}
	if text := `C:\src\ask-question-dialog-component\index.ts`; redactSecrets(text) != text {
		t.Errorf("%s gives %s", text, redactSecrets(text))
	}
}
