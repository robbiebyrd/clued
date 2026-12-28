package redact

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/agenthook/codex"
)

// Every case is masked as a value and as the text that says the same: a span
// is carried on in both or in none.
func TestPrivateSpanOverSeveralStrings(t *testing.T) {
	r, _ := New([]string{`corp-[0-9]+`})
	// patch is a structured patch of hunks, each the lines of one.
	patch := func(hunks ...[]string) string {
		list := []any{}
		for i, lines := range hunks {
			list = append(list, map[string]any{"oldStart": 10 * i, "oldLines": 3, "newStart": 10 * i, "newLines": 3, "lines": lines})
		}
		raw, err := json.Marshal(map[string]any{"filePath": "/a.txt", "structuredPatch": list})
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	for name, c := range map[string]struct{ text, want string }{
		"the lines of a patch": {
			patch([]string{" a", "+b <private>s1", "+s2", "+", "+s3</private> c", " d"}),
			patch([]string{" a", "+b [PRIVATE]", "+[PRIVATE]", "+[PRIVATE]", "+[PRIVATE] c", " d"}),
		},
		"a patch in which the span never closes": {
			patch([]string{" <private>", "-s1", "+s2", `\ No newline at end of file`, "s3", ""}),
			patch([]string{" [PRIVATE]", "-[PRIVATE]", "+[PRIVATE]", `\[PRIVATE]`, "[PRIVATE]", "[PRIVATE]"}),
		},
		"the hunks of a patch": {
			patch([]string{" <private>", "+s1"}, []string{" s2", "+s3", " </private>", " a"}, []string{"+b"}),
			patch([]string{" [PRIVATE]", "+[PRIVATE]"}, []string{" [PRIVATE]", "+[PRIVATE]", " [PRIVATE]", " a"}, []string{"+b"}),
		},
		"a patch that replaces the closing line": {
			patch([]string{" <private>", "-s1", "-s2</private>", "+s3", "+s4</private>", " a"}),
			patch([]string{" [PRIVATE]", "-[PRIVATE]", "-[PRIVATE]", "+[PRIVATE]", "+[PRIVATE]", " a"}),
		},
		"a patch that replaces the opening line": {
			patch([]string{"-<private>", "+  <private>", " s1", " </private>", " a"}),
			patch([]string{"-[PRIVATE]", "+  [PRIVATE]", " [PRIVATE]", " [PRIVATE]", " a"}),
		},
		"a patch that makes lines private": {
			patch([]string{" a", "+<private>", " s1", "+</private>", " b"}),
			patch([]string{" a", "+[PRIVATE]", " [PRIVATE]", "+[PRIVATE]", " b"}),
		},
		"a patch that makes lines public": {
			patch([]string{"-<private>", " s1", "+a", "-</private>", " b"}),
			patch([]string{"-[PRIVATE]", " [PRIVATE]", "+a", "-[PRIVATE]", " b"}),
		},
		"arguments": {
			`{"command":["run","-m","a <private>s1","-s2","","<private>s3</private>s4","s5</private> corp-1","-b"]}`,
			`{"command":["run","-m","a [PRIVATE]","[PRIVATE]","[PRIVATE]","[PRIVATE]","[PRIVATE] [REDACTED:pattern-1]","-b"]}`,
		},
		"content blocks": {
			`{"content":[{"type":"text","text":"a <private>s1"},{"type":"image","id":"i1"},{"text":"s2","type":"text"},{"type":"text","text":"s3</private> b"},{"type":"text","text":"c"}]}`,
			`{"content":[{"type":"text","text":"a [PRIVATE]"},{"type":"image","id":"i1"},{"text":"[PRIVATE]","type":"text"},{"type":"text","text":"[PRIVATE] b"},{"type":"text","text":"c"}]}`,
		},
		"no other field of a block": {
			`{"content":[{"type":"text","text":"<private>s1"},{"type":"tool_use","id":"i1","name":"Bash","input":{"command":"ls","text":"t"}},{"type":"tool_result","content":"out"},{"type":"tool_result","content":[{"type":"text","text":"in"}]},{"text":["x"]}]}`,
			`{"content":[{"type":"text","text":"[PRIVATE]"},{"type":"tool_use","id":"i1","name":"Bash","input":{"command":"ls","text":"t"}},{"type":"tool_result","content":"out"},{"type":"tool_result","content":[{"type":"text","text":"in"}]},{"text":["x"]}]}`,
		},
		"not from field to field, nor into or out of a list": {
			`{"a":"<private>s1","b":"kept","text":"kept","l":["kept",["<private>s2","s3"],"kept"],"m":["kept"],"lines":["kept"]}`,
			`{"a":"[PRIVATE]","b":"kept","text":"kept","l":["kept",["[PRIVATE]","[PRIVATE]"],"kept"],"m":["kept"],"lines":["kept"]}`,
		},
		"a closing tag alone": {
			`{"structuredPatch":[{"lines":[" a","+b</private>"," c"]}],"l":["a</private>","b"]}`,
			`{"structuredPatch":[{"lines":[" a","+b</private>"," c"]}],"l":["a</private>","b"]}`,
		},
		"tags written with escapes": {
			`{ "l" : [ "\u003cprivate\u003es1" , 1.0, "s2", "s3<\/private>\u0020a", "\u0062" ] }`,
			`{ "l" : [ "[PRIVATE]" , 1.0, "[PRIVATE]", "[PRIVATE] a", "\u0062" ] }`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			got := sameAsValue(t, r, c.text)
			if got != c.want {
				t.Errorf("masked = %s\nwant     %s", got, c.want)
			}
			if again := sameAsValue(t, r, got); again != got {
				t.Errorf("masked again = %s", again)
			}
			if _, fired := r.Value(decoded(t, c.text)); slices.Contains(fired, PrivateRule) != (c.text != c.want) {
				t.Errorf("the rules that fired are %q", fired)
			}
		})
	}
}

// Codex records an edit as one text, a unified diff. It is masked as the same
// edit is when it is recorded line by line.
func TestPrivateSpanInAUnifiedDiff(t *testing.T) {
	r, _ := New([]string{`corp-[0-9]+`})
	for name, c := range map[string]struct{ diff, want string }{
		"a removed closing tag": {
			"@@ -1,4 +1,5 @@\n <private>\n-s1</private>\n+s2\n+s3</private>\n a\n",
			"@@ -1,4 +1,5 @@\n [PRIVATE]\n-[PRIVATE]\n+[PRIVATE]\n+[PRIVATE]\n a\n",
		},
		"an added closing tag": {
			"@@ -1,3 +1,3 @@\n <private>\n+s1</private>\n-s2\n+a\n s3\n",
			"@@ -1,3 +1,3 @@\n [PRIVATE]\n+[PRIVATE]\n-[PRIVATE]\n+a\n [PRIVATE]\n",
		},
		"a removed opening tag": {
			"@@ -1,3 +1,2 @@\n-<private>\n+a\n s1\n-</private>\n b\n",
			"@@ -1,3 +1,2 @@\n-[PRIVATE]\n+a\n [PRIVATE]\n-[PRIVATE]\n b\n",
		},
		"the hunks of a file": {
			"@@ -1 +1,2 @@\n a <private>s1\n+s2\n@@ -9,2 +10,2 @@\n-s3</private>\n+s4</private> corp-1\n b\n",
			"@@ -1 +1,2 @@\n a [PRIVATE]\n+[PRIVATE]\n@@ -9,2 +10,2 @@\n-[PRIVATE]\n+[PRIVATE] [REDACTED:pattern-1]\n b\n",
		},
		"the text of a header is an unchanged line": {
			"@@ -1 +1 @@ a <private>s1\n-s2\n+s3\n@@ -9 +9 @@ -s4</private><private>\n s5</private>\n@@ -19 +19 @@ b\n+c\n",
			"@@ -1 +1 @@ a [PRIVATE]\n-[PRIVATE]\n+[PRIVATE]\n@@ -9 +9 @@ [PRIVATE][PRIVATE]\n [PRIVATE]\n@@ -19 +19 @@ b\n+c\n",
		},
		"what only begins as a header": {
			"@@ -1 +1 @@\n+<private>\n@@ s1 @@\n@@ -1 +1 @@s2\n",
			"@@ -1 +1 @@\n+[PRIVATE]\n[PRIVATE]\n[PRIVATE]\n",
		},
		"lines that look like those of a file": {
			"@@ -1,2 +1,2 @@\n <private>\n--- s1</private>\n+++ s2\n",
			"@@ -1,2 +1,2 @@\n [PRIVATE]\n-[PRIVATE]\n+[PRIVATE]\n",
		},
		"no newline at the end": {
			"@@ -1 +1 @@\n-a\n\\ No newline at end of file\n+<private>s1\n\\ No newline at end of file\n",
			"@@ -1 +1 @@\n-a\n\\ No newline at end of file\n+[PRIVATE]\n\\[PRIVATE]\n",
		},
		"a diff that is cut off":  {"@@ -1 +1,2 @@\n+<private>\n+s1", "@@ -1 +1,2 @@\n+[PRIVATE]\n+[PRIVATE]"},
		"a span within a line":    {"@@ -1 +1 @@\n-a <private>s1</private> b\n+c\n", "@@ -1 +1 @@\n-a [PRIVATE] b\n+c\n"},
		"a closing tag alone":     {"@@ -1 +1 @@\n-a</private>\n+b\n", "@@ -1 +1 @@\n-a</private>\n+b\n"},
		"a moved file, unchanged": {"", ""},
	} {
		t.Run(name, func(t *testing.T) {
			// Nothing runs on into the diff of the other file.
			text := func(diff string) string {
				raw, err := json.Marshal(map[string]any{"changes": map[string]any{
					"/a": map[string]any{"type": "update", "unified_diff": diff, "move_path": "/c"},
					"/b": map[string]any{"type": "update", "unified_diff": "@@ -1 +1 @@\n-kept\n+kept\n", "move_path": nil},
				}})
				if err != nil {
					t.Fatal(err)
				}
				return string(raw)
			}
			got := sameAsValue(t, r, text(c.diff))
			if !reflect.DeepEqual(decoded(t, got), decoded(t, text(c.want))) {
				t.Errorf("masked = %s\nwant     %s", got, text(c.want))
			}
			if again := sameAsValue(t, r, got); again != got {
				t.Errorf("masked again = %s", again)
			}
		})
	}
}

// The two ways to record an edit are masked alike, whatever its lines are.
func TestUnifiedDiffIsMaskedAsItsLinesAre(t *testing.T) {
	r, _ := New(nil)
	rnd := rand.New(rand.NewPCG(1, 2))
	parts := []string{openPrivate, closePrivate, "a", "b", " ", "-", "+", "@@"}
	for range 5_000 {
		diff, lines := "", []any{}
		for range rnd.IntN(8) {
			line := []string{" ", "+", "-", `\`}[rnd.IntN(4)]
			for range rnd.IntN(4) {
				line += parts[rnd.IntN(len(parts))]
			}
			diff, lines = diff+line+"\n", append(lines, line)
		}
		got, _ := r.Value(map[string]any{"unified_diff": diff, "structuredPatch": []any{map[string]any{"lines": lines}}})
		want := ""
		for _, line := range got.(map[string]any)["structuredPatch"].([]any)[0].(map[string]any)["lines"].([]any) {
			want += line.(string) + "\n"
		}
		if masked := got.(map[string]any)["unified_diff"]; masked != want {
			t.Fatalf("%q\nbecame %q\nwant   %q", diff, masked, want)
		}
	}
}

// Only the field that Codex writes a diff to is read as one.
func TestNoOtherTextIsReadAsADiff(t *testing.T) {
	r, _ := New(nil)
	const diff = "@@ -1,2 +1,2 @@\n <private>\n-s1</private>\n+a\n"
	got, _ := r.Value(map[string]any{"diff": diff, "unified_diff": []any{diff}})
	const want = "@@ -1,2 +1,2 @@\n [PRIVATE]\n+a\n"
	if !reflect.DeepEqual(got, any(map[string]any{"diff": want, "unified_diff": []any{want}})) {
		t.Errorf("got %q", got)
	}
}

// patchForms are the two ways in which Codex records the patch of an edit: the
// tool call of a rollout line and the event of a hook. PATCH stands for it.
var patchForms = map[string]string{
	"rollout": `{"type":"response_item","payload":{"type":"custom_tool_call","call_id":"c1","name":"apply_patch","input":PATCH}}`,
	"hook":    `{"hook_event_name":"PreToolUse","tool_name":"apply_patch","tool_input":{"command":PATCH},"tool_use_id":"c1"}`,
	// The order of the fields is none of JSON's.
	"rollout, name last": `{"payload":{"input":PATCH,"name":"apply_patch"}}`,
	"hook, name last":    `{"tool_input":{"command":PATCH},"tool_name":"apply_patch"}`,
}

func inForm(t *testing.T, form, patch string) string {
	t.Helper()
	raw, err := json.Marshal(patch)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Replace(form, "PATCH", string(raw), 1)
}

func TestPrivateSpanInACodexPatch(t *testing.T) {
	r, _ := New([]string{`corp-[0-9]+`})
	for name, c := range map[string]struct{ patch, want string }{
		"a removed closing tag": {
			"*** Update File: a\n@@\n <private>\n-s1</private>\n+s2\n+s3</private>\n b\n",
			"*** Update File: a\n@@\n [PRIVATE]\n-[PRIVATE]\n+[PRIVATE]\n+[PRIVATE]\n b\n",
		},
		"a removed opening tag": {
			"*** Update File: a\n@@\n-<private>\n+a\n s1\n-</private>\n b\n",
			"*** Update File: a\n@@\n-[PRIVATE]\n+a\n [PRIVATE]\n-[PRIVATE]\n b\n",
		},
		"the hunks of a file": {
			"*** Update File: a\n@@\n a <private>s1\n+s2\n@@\n-s3</private>\n+s4</private> corp-1\n*** End of File\n",
			"*** Update File: a\n@@\n a [PRIVATE]\n+[PRIVATE]\n@@\n-[PRIVATE]\n+[PRIVATE] [REDACTED:pattern-1]\n*** End of File\n",
		},
		"the text of a header is an unchanged line": {
			"*** Update File: a\n@@ <private>s1\n-s2</private>\n+s3\n@@ -s4</private>\n b\n@@ c\n+d\n",
			"*** Update File: a\n@@ [PRIVATE]\n-[PRIVATE]\n+[PRIVATE]\n@@ [PRIVATE]\n b\n@@ c\n+d\n",
		},
		"no file runs on into the next": {
			"*** Update File: a\n*** Move to: b\n@@\n+<private>\n*** Delete File: c\n*** Add File: d\n+a\n+<private>s1\n+s2\n*** Update File: e\n@@\n-a\n+b\n",
			"*** Update File: a\n*** Move to: b\n@@\n+[PRIVATE]\n*** Delete File: c\n*** Add File: d\n+a\n+[PRIVATE]\n+[PRIVATE]\n*** Update File: e\n@@\n-a\n+b\n",
		},
		"a new file": {
			"*** Add File: a\n+<private>\n+-s1\n++s2</private>\n+b\n",
			"*** Add File: a\n+[PRIVATE]\n+[PRIVATE]\n+[PRIVATE]\n+b\n",
		},
		"a line without a sign in a new file": {
			"*** Add File: a\n+<private>\n-s1\n s2</private>\n+b\n",
			"*** Add File: a\n+[PRIVATE]\n[PRIVATE]\n[PRIVATE]\n+b\n",
		},
		"blank lines": {
			"*** Update File: a\n\n@@\n+<private>\n\n+\n+</private>\n\n",
			"*** Update File: a\n\n@@\n+[PRIVATE]\n\n+[PRIVATE]\n+[PRIVATE]\n\n",
		},
		"lines that only look like a header": {
			"*** Update File: a\n@@\n+<private>\n *** Update File: s1\n+*** End Patch s2\n*** s3\n",
			"*** Update File: a\n@@\n+[PRIVATE]\n [PRIVATE]\n+[PRIVATE]\n[PRIVATE]\n",
		},
		"a span in the name of a file": {
			"*** Update File: a/<private>s1</private>/b\n*** Move to: <private>s2\n@@\n+c\n",
			"*** Update File: a/[PRIVATE]/b\n*** Move to: [PRIVATE]\n@@\n+c\n",
		},
		"Windows line ends": {
			"*** Update File: a\r\n@@\r\n <private>\r\n-s1</private>\r\n\r\n+s2\r\n",
			"*** Update File: a\r\n@@\r\n [PRIVATE]\r\n-[PRIVATE]\r\n\r\n+[PRIVATE]\r\n",
		},
		"a span within a line": {"*** Update File: a\n@@\n-a <private>s1</private> b\n+c\n", "*** Update File: a\n@@\n-a [PRIVATE] b\n+c\n"},
		"a closing tag alone":  {"*** Update File: a\n@@\n-a</private>\n+b\n", "*** Update File: a\n@@\n-a</private>\n+b\n"},
	} {
		for form, record := range patchForms {
			for _, end := range []string{"*** End Patch", "*** End Patch\n", ""} { // the last is cut off
				text := inForm(t, record, "*** Begin Patch\n"+c.patch+end)
				want := inForm(t, record, "*** Begin Patch\n"+c.want+end)
				got := sameAsValue(t, r, text)
				if !reflect.DeepEqual(decoded(t, got), decoded(t, want)) {
					t.Errorf("%s, %s: masked = %s\nwant %s", name, form, got, want)
				}
				if again := sameAsValue(t, r, got); again != got {
					t.Errorf("%s, %s: masked again = %s", name, form, again)
				}
			}
		}
	}
}

// Text around a patch is no part of a file, and what looks like a header in it
// is none.
func TestTextAroundACodexPatchIsOneText(t *testing.T) {
	r, _ := New(nil)
	const (
		patch = "a <private>s1\n*** Update File: s2\n-s3\n*** Begin Patch\n*** Add File: a\n+b <private>\n*** End Patch\n*** Add File: s4\n+s5</private>\nc"
		want  = "a [PRIVATE]\n[PRIVATE]\n[PRIVATE]\n*** Begin Patch\n*** Add File: a\n+b [PRIVATE]\n*** End Patch\n[PRIVATE]\n+[PRIVATE]\nc"
	)
	got, _ := r.Value(map[string]any{"name": "apply_patch", "input": patch})
	if input := got.(map[string]any)["input"]; input != want {
		t.Errorf("got  %q\nwant %q", input, want)
	}
}

// The masked patch has the files, hunks and lines of the original, whatever is
// in it, also when its end is cut off.
func TestAMaskedCodexPatchParsesAsTheOriginal(t *testing.T) {
	r, _ := New(nil)
	rnd := rand.New(rand.NewPCG(1, 2))
	starts := []string{" ", "+", "-", " ", "+", "-", "", "@@", "@@ ", "@", " *** ", "x", "\\",
		"*** Update File: ", "*** Update File: ", "*** Add File: ", "*** Delete File: ", "*** Move to: ", " *** Add File: ", " *** Update File: ", "*** End of File", " *** End Patch", "*** End Patch", "*** Environment ID: "}
	parts := []string{openPrivate, openPrivate, closePrivate, "a", "b", " ", "+"}
	// shape is what is left of the operations without the texts of the lines.
	shape := func(patch string) string {
		ops, err := codex.ParsePatch(patch)
		var b strings.Builder
		for _, op := range ops {
			path := func(p string) string { return strings.Join(place{}.keep(p), privateMark) }
			fmt.Fprintf(&b, "%s %q %q %d", op.Op, path(op.From), path(op.Path), strings.Count(op.New, "\n"))
			for _, h := range op.Hunks {
				fmt.Fprintf(&b, " %d-%d+%d %d", len(h.Before), len(h.Removed), len(h.Added), len(h.After))
			}
			b.WriteByte('\n')
		}
		return fmt.Sprint(b.String(), err != nil)
	}
	whole, masks := 0, 0
	for range 20_000 {
		patch := "*** Begin Patch\n*** Update File: a\n"
		for range rnd.IntN(9) {
			from := len(starts)
			if rnd.IntN(3) > 0 {
				from = 6 // most lines are of a file
			}
			patch += starts[rnd.IntN(from)]
			for range rnd.IntN(3) {
				patch += parts[rnd.IntN(len(parts))]
			}
			patch += []string{"\n", "\n", "\n", "\r\n"}[rnd.IntN(4)]
		}
		patch += []string{"*** End Patch", "*** End Patch\n", ""}[rnd.IntN(3)]
		got, _ := r.Value(map[string]any{"name": "apply_patch", "input": patch})
		masked := got.(map[string]any)["input"].(string)
		if strings.Count(masked, "\n") != strings.Count(patch, "\n") {
			t.Fatalf("%q\nbecame %q: other lines", patch, masked)
		}
		if _, err := codex.ParsePatch(patch); err != nil && err.Error() != "patch: no *** End Patch" {
			continue // read up to the first wrong line, which can be masked
		}
		if a, b := shape(patch), shape(masked); a != b {
			t.Fatalf("%q\nbecame %q\nparsed %s\nnow    %s", patch, masked, a, b)
		}
		whole++
		if masked != patch {
			masks++
		}
	}
	if whole < 2_000 || masks < 800 {
		t.Errorf("only %d patches that parse, %d of them masked", whole, masks)
	}
}

// The patch of an update is masked as the same lines are in a unified diff.
func TestCodexPatchIsMaskedAsItsDiffIs(t *testing.T) {
	r, _ := New(nil)
	rnd := rand.New(rand.NewPCG(1, 2))
	parts := []string{openPrivate, closePrivate, "a", "b", " ", "-", "+", "@@"}
	for range 5_000 {
		lines := ""
		for range rnd.IntN(8) {
			lines += []string{" ", "+", "-"}[rnd.IntN(3)]
			for range rnd.IntN(4) {
				lines += parts[rnd.IntN(len(parts))]
			}
			lines += "\n"
		}
		const head = "*** Begin Patch\n*** Update File: a\n@@\n"
		got, _ := r.Value(map[string]any{"unified_diff": lines, "name": "apply_patch", "input": head + lines + "*** End Patch"})
		m := got.(map[string]any)
		if want := head + m["unified_diff"].(string) + "*** End Patch"; m["input"] != want {
			t.Fatalf("%q\nbecame %q\nwant   %q", lines, m["input"], want)
		}
	}
}

// Only the input of the tool call is read as a patch, by the name beside it.
func TestNoOtherTextIsReadAsACodexPatch(t *testing.T) {
	r, _ := New(nil)
	const (
		patch = "*** Begin Patch\n*** Update File: a\n@@\n <private>\n-s1</private>\n+a\n*** End Patch"
		want  = "*** Begin Patch\n*** Update File: a\n@@\n [PRIVATE]\n+a\n*** End Patch"
	)
	for name, form := range map[string]string{
		"a shell command":         `{"tool_name":"Bash","tool_input":{"command":PATCH}}`,
		"a heredoc":               `{"tool_name":"shell","tool_input":{"command":["bash","-lc",PATCH]}}`,
		"another tool":            `{"type":"custom_tool_call","name":"other","input":PATCH}`,
		"no name":                 `{"input":PATCH,"tool_input":{"command":PATCH}}`,
		"another field":           `{"name":"apply_patch","output":PATCH,"tool_name":"apply_patch","tool_response":PATCH}`,
		"another field, input":    `{"tool_name":"apply_patch","tool_input":{"description":PATCH},"command":PATCH}`,
		"the name of the other":   `{"tool_name":"apply_patch","input":PATCH}`,
		"the name further out":    `{"name":"apply_patch","a":{"input":PATCH}}`,
		"the name further in":     `{"name":["apply_patch"],"a":{"name":"apply_patch"},"input":PATCH}`,
		"a name written over":     `{"name":"apply_patch","input":PATCH,"name":"other"}`,
		"a name that is no text":  `{"name":"apply_patch","input":PATCH,"name":{"name":"x"}}`,
		"a list":                  `{"name":"apply_patch","input":[PATCH],"tool_name":"apply_patch","tool_input":[{"command":PATCH}]}`,
		"a name of the next item": `[{"name":"apply_patch"},{"input":PATCH}]`,
	} {
		quote := func(s string) string { return inForm(t, "PATCH", s) }
		got := sameAsValue(t, r, strings.ReplaceAll(form, "PATCH", quote(patch)))
		if want := strings.ReplaceAll(form, "PATCH", quote(want)); !reflect.DeepEqual(decoded(t, got), decoded(t, want)) {
			t.Errorf("%s: masked = %s\nwant %s", name, got, want)
		}
	}
}

// scriptForms are the call of Codex's tool exec in a rollout, the one place
// where a script is recorded: no hook has an event for it. PATCH stands for it.
var scriptForms = map[string]string{
	"rollout":             `{"type":"response_item","payload":{"type":"custom_tool_call","call_id":"c1","name":"exec","input":PATCH}}`,
	"rollout, name last":  `{"payload":{"input":PATCH,"name":"exec"}}`,
	"a name written over": `{"payload":{"name":"apply_patch","input":PATCH,"name":"exec"}}`,
}

// In a script a private span never ends: which of its closing tags is in a
// removed line of a patch is not known.
func TestPrivateSpanInACodexScript(t *testing.T) {
	r, _ := New([]string{`corp-[0-9]+`})
	for name, c := range map[string]struct{ script, want string }{
		"a removed closing tag, a constant": {
			`const patch = "*** Begin Patch\n*** Update File: a\n@@\n <private>\n-s1</private>\n+s2\n+s3\n*** End Patch"; text(await tools.apply_patch(patch)); text("s4");`,
			`const patch = "*** Begin Patch\n*** Update File: a\n@@\n [PRIVATE]`,
		},
		"a removed closing tag, in the call": {
			`text(await tools.apply_patch("*** Begin Patch\n*** Update File: a\n@@\n <private>\n-s1</private>\n+s2\n*** End Patch"));`,
			`text(await tools.apply_patch("*** Begin Patch\n*** Update File: a\n@@\n [PRIVATE]`,
		},
		"real line breaks":              {"a\n<private>\n-s1</private>\n+s2\n", "a\n[PRIVATE]"},
		"spans that are closed":         {"a <private>s1</private> s2 <private>s3</private> s4", "a [PRIVATE]"},
		"spans in a span":               {"a <private>s1<private>s2</private></private> s3", "a [PRIVATE]"},
		"an opening tag alone":          {"a <private>", "a [PRIVATE]"},
		"an opening tag first":          {"<private>s1</private>", "[PRIVATE]"},
		"the other rules before it":     {"corp-1 </private> corp-2 <private>corp-3</private> s1", "[REDACTED:pattern-1] </private> [REDACTED:pattern-1] [PRIVATE]"},
		"the other rules without a tag": {"corp-1 </private> b", "[REDACTED:pattern-1] </private> b"},
		"nothing to mask":               {"await tools.apply_patch(patch)", "await tools.apply_patch(patch)"},
		"no text":                       {"", ""},
	} {
		for form, record := range scriptForms {
			text, want := inForm(t, record, c.script), inForm(t, record, c.want)
			got := sameAsValue(t, r, text)
			if !reflect.DeepEqual(decoded(t, got), decoded(t, want)) {
				t.Errorf("%s, %s: masked = %s\nwant %s", name, form, got, want)
			}
			if again := sameAsValue(t, r, got); again != got {
				t.Errorf("%s, %s: masked again = %s", name, form, again)
			}
		}
	}
}

// Only the string beside the name is read as a script, and no span runs on
// into it or out of it.
func TestNoOtherTextIsReadAsACodexScript(t *testing.T) {
	r, _ := New(nil)
	const in = `"a <private>s</private> b"`
	for text, want := range map[string]string{
		`{"tool_name":"exec","tool_input":{"command":IN}}`:          `{"tool_name":"exec","tool_input":{"command":"a [PRIVATE] b"}}`,
		`{"tool_name":"exec","input":IN,"tool_input":IN}`:           `{"tool_name":"exec","input":"a [PRIVATE] b","tool_input":"a [PRIVATE] b"}`,
		`{"name":"exec","input":{"command":IN}}`:                    `{"name":"exec","input":{"command":"a [PRIVATE] b"}}`,
		`{"name":"exec","input":[IN],"output":IN,"arguments":IN}`:   `{"name":"exec","input":["a [PRIVATE] b"],"output":"a [PRIVATE] b","arguments":"a [PRIVATE] b"}`,
		`{"name":"exec","a":{"input":IN}}`:                          `{"name":"exec","a":{"input":"a [PRIVATE] b"}}`,
		`{"name":"exec","input":IN,"name":["exec"]}`:                `{"name":"exec","input":"a [PRIVATE] b","name":["exec"]}`,
		`[{"name":"exec","input":"a <private>"},"b",{"text":"c"}]`:  `[{"name":"exec","input":"a [PRIVATE]"},"b",{"text":"c"}]`,
		`["<private>",{"name":"exec","input":"a"},"s</private> b"]`: `["[PRIVATE]",{"name":"exec","input":"a"},"[PRIVATE] b"]`,
	} {
		if got := sameAsValue(t, r, strings.ReplaceAll(text, "IN", in)); got != want {
			t.Errorf("%s: masked = %s\nwant %s", text, got, want)
		}
	}
}

// Each script that a recorded rollout holds is known as one, in the file of a
// subagent too.
func TestEveryRecordedCodexScriptIsMaskedToItsEnd(t *testing.T) {
	r, _ := New(nil)
	files, err := filepath.Glob("../agents/codex/testdata/rollouts/*/*.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	scripts, ofSubagents := 0, 0
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		subagent := false
		for line := range strings.Lines(string(raw)) {
			subagent = subagent || strings.Contains(line, `"type":"session_meta"`) && strings.Contains(line, `"thread_source":"subagent"`)
			payload, _ := decoded(t, line).(map[string]any)["payload"].(map[string]any)
			script, _ := payload["input"].(string)
			if payload["name"] != "exec" || script == "" {
				continue
			}
			scripts++
			if subagent {
				ofSubagents++
			}
			half := strings.IndexByte(script, '(') + 1
			quote := func(s string) string { return strings.TrimSuffix(strings.TrimPrefix(quoted(s), `"`), `"`) }
			private := strings.Replace(line, quote(script), quote(script[:half]+"<private>a</private>"+script[half:]), 1)
			got := decoded(t, sameAsValue(t, r, private)).(map[string]any)["payload"].(map[string]any)["input"]
			if want := script[:half] + privateMark; got != want {
				t.Errorf("%s: got %q, want %q", file, got, want)
			}
		}
	}
	if scripts < 40 || ofSubagents == 0 {
		t.Errorf("only %d scripts, %d of them of subagents", scripts, ofSubagents)
	}
}

// A list is private exactly where the text of its items, one after another, is.
func TestCarriedSpanIsThatOfTheWholeText(t *testing.T) {
	r, _ := New(nil)
	parts := []string{openPrivate, closePrivate, "a", ""}
	var check func(items []any, more int)
	check = func(items []any, more int) {
		if more == 0 {
			depth := 0
			want := make([]any, len(items))
			for i, item := range items {
				want[i] = item
				if depth > 0 || item == openPrivate {
					want[i] = "[PRIVATE]"
				}
				switch {
				case item == openPrivate:
					depth++
				case item == closePrivate && depth > 0:
					depth--
				}
			}
			if got, _ := r.Value(items); !reflect.DeepEqual(got, any(want)) {
				t.Fatalf("%q became %q, want %q", items, got, want)
			}
			return
		}
		for _, part := range parts {
			check(append(slices.Clone(items), part), more-1)
		}
	}
	check(nil, 6)
}

// Value masks a copy: the caller's list stays as it was.
func TestValueLeavesWhatItWasGiven(t *testing.T) {
	r, _ := New(nil)
	in := []any{"<private>s1", "s2"}
	if got, _ := r.Value(in); !reflect.DeepEqual(got, []any{"[PRIVATE]", "[PRIVATE]"}) || in[1] != "s2" {
		t.Errorf("got %q from %q", got, in)
	}
}

func TestManyPrivateItemsAreReadInLinearTime(t *testing.T) {
	r, _ := New(nil)
	const n = 100_000
	text := `["<private>"` + strings.Repeat(`,"<private>a","b</private>"`, n) + `]`
	if got := sameAsValue(t, r, text); got != `["[PRIVATE]"`+strings.Repeat(`,"[PRIVATE]"`, 2*n)+`]` {
		t.Errorf("got %.60s", got)
	}
}

// WithoutPrivate drops what Value masks, neither more nor less.
func TestWithoutPrivateDropsWhatIsMasked(t *testing.T) {
	const patch = "*** Begin Patch\n*** Update File: a\n@@\n shown1\n <private>\n-s1</private>\n+s2\n+s3</private>\n shown2\n*** End Patch"
	records := map[string]string{
		"lines":           `{"structuredPatch":[{"lines":[" shown1"," <private>","-s1</private>","+s2"]},{"lines":["+s3</private>"," s4</private>"," shown2"]}]}`,
		"a diff":          `{"unified_diff":"@@ -1,3 +1,4 @@\n shown1\n <private>\n-s1</private>\n+s2\n+s3</private>\n shown2\n"}`,
		"content blocks":  `{"content":[{"type":"text","text":"shown1 <private>s1"},{"type":"text","text":"s2"},{"type":"text","text":"s3</private> shown2"}]}`,
		"a list":          `["shown1 <private>s1","s2","s3</private> shown2",["shown3"]]`,
		"names of fields": `{"/r/<private>s1</private>a":"shown1","/r/<private>s2</private>b":"shown2","/r/":"shown3"}`,
		"a closing tag":   `{"a":"shown1 </private> shown2 <private>s1</private>"}`,
	}
	for name, form := range patchForms {
		records["a patch, "+name] = inForm(t, form, patch)
	}
	for name, form := range scriptForms {
		records["a script, "+name] = inForm(t, form, "shown1 "+patch)
	}
	none := &Redactor{}
	for name, text := range records {
		v := decoded(t, text)
		masked, _ := none.Value(v)
		want, err := json.Marshal(masked)
		if err != nil {
			t.Fatal(err)
		}
		got, found := WithoutPrivate(v)
		if !found || !reflect.DeepEqual(got, decoded(t, strings.ReplaceAll(string(want), "[PRIVATE]", ""))) {
			t.Errorf("%s: %v, %v\nmasked: %s", name, got, found, want)
		}
		if !reflect.DeepEqual(v, decoded(t, text)) {
			t.Errorf("%s: the record itself changed: %v", name, v)
		}
		if again, found := WithoutPrivate(got); found || !reflect.DeepEqual(again, got) {
			t.Errorf("%s: read again: %v, %v", name, again, found)
		}
		if again, found := WithoutPrivate(masked); found || !reflect.DeepEqual(again, masked) {
			t.Errorf("%s: a masked record changed: %v", name, again)
		}
	}
}

func TestSpellsPrivate(t *testing.T) {
	for text, want := range map[string]bool{
		`<private>`: true, `a \u003cprivate\u003e b`: true, `\\\u003Cprivate\\\u003E`: true, `\x3cprivate\x3e`: true,
		`\u{3c}private\u{3e}`: true, `\74private\076`: true, `\u003cprivate>`: true, `<private\u003e`: true,
		``: false, `private`: false, `</private>`: false, `\u003c/private\u003e`: false, `u003cprivateu003e`: false, `<privately>`: false,
	} {
		for form, v := range map[string]any{"a text": text, "an item": []any{"a", text}, "a name": map[string]any{text: 1}, "a field": map[string]any{"a": map[string]any{"b": text}}} {
			if got := SpellsPrivate(v); got != want {
				t.Errorf("%s %q: %v", form, text, got)
			}
		}
	}
}

func BenchmarkWithoutPrivateWithoutATag(b *testing.B) {
	var lines []any
	for i := range 20_000 {
		lines = append(lines, fmt.Sprintf("+line %d of a file with nothing to hide", i))
	}
	v := map[string]any{"structuredPatch": []any{map[string]any{"lines": lines}}}
	b.ReportAllocs()
	for b.Loop() {
		WithoutPrivate(v)
	}
}

func BenchmarkValueWithoutPrivateText(b *testing.B) {
	r, _ := New(nil)
	var lines []any
	for i := range 20_000 {
		lines = append(lines, fmt.Sprintf("+line %d of a file with nothing to hide", i))
	}
	v := map[string]any{"structuredPatch": []any{map[string]any{"lines": lines}}}
	b.ReportAllocs()
	for b.Loop() {
		r.Value(v)
	}
}
