package value

import (
	"encoding/json"
	"math"
	"reflect"
	"strings"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/record"
)

func TestObjectAndList(t *testing.T) {
	want := session.Doc{"a": 1}
	for _, v := range []any{map[string]any{"a": 1}, session.Doc{"a": 1}, bson.M{"a": 1}} {
		if got := Object(v); !reflect.DeepEqual(got, want) {
			t.Errorf("Object(%T) = %v", v, got)
		}
	}
	for _, v := range []any{nil, "a", 1, []any{1}, map[string]int{"a": 1}, bson.D{{Key: "a", Value: 1}}} {
		if got := Object(v); got != nil {
			t.Errorf("Object(%T) = %v", v, got)
		}
	}
	for _, v := range []any{[]any{"a"}, bson.A{"a"}, []string{"a"}} {
		if got := List(v); !reflect.DeepEqual(got, []any{"a"}) {
			t.Errorf("List(%T) = %v", v, got)
		}
	}
	for _, v := range []any{nil, "a", 1, map[string]any{"a": 1}, session.Doc{}} {
		if got := List(v); got != nil {
			t.Errorf("List(%T) = %v", v, got)
		}
	}
}

func TestNumber(t *testing.T) {
	for _, v := range []any{-7.9, -7, int32(-7), int64(-7), json.Number("-7")} {
		if n, ok := Number(v); n != -7 || !ok || Count(v) != 0 {
			t.Errorf("Number(%T %v) = %d, %v", v, v, n, ok)
		}
	}
	for _, v := range []any{nil, "7", true, math.NaN(), math.Inf(-1), 1e16, int64(math.MaxInt64), json.Number("x")} {
		if n, ok := Number(v); n != 0 || ok {
			t.Errorf("Number(%T %v) = %d, %v", v, v, n, ok)
		}
	}
}

func TestMedia(t *testing.T) {
	const sum = "urn:sha256:2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824" // of "hello"
	const address = "https://img.example/a"
	for _, tc := range []struct {
		source session.Doc
		kind   string
		want   string
	}{
		{session.Doc{"data": "aGVsbG8=", "media_type": "image/png"}, record.PartImage, `{"media_type":"image/png","digest":"` + sum + `"}`},
		{session.Doc{"data": "hello", "type": "text"}, record.PartDocument, `{"media_type":"application/octet-stream","digest":"` + sum + `"}`},
		{session.Doc{"data": "hello"}, record.PartImage, `{"media_type":"image/*","digest":"` + sum + `"}`}, // damaged: no base64
		{session.Doc{"url": address}, record.PartImage, `{"media_type":"image/*","uri":"` + address + `"}`},
		{session.Doc{"url": address}, record.PartAudio, `{"media_type":"audio/*","uri":"` + address + `"}`},
		{session.Doc{"url": " DATA:image/png;base64,aGVsbG8="}, record.PartImage, `null`},
		{session.Doc{"data": 5.0}, record.PartImage, `null`},
		{session.Doc{}, record.PartImage, `null`},
	} {
		if got, err := json.Marshal(Media(tc.source, tc.kind)); err != nil || string(got) != tc.want {
			t.Errorf("Media(%v, %q) = %s, %v, want %s", tc.source, tc.kind, got, err, tc.want)
		}
	}
}

// TestMediaIsNotHashed: a picture can be megabytes, every reader of a line
// decodes it, and hardly one asks for the digest.
func TestMediaIsNotHashed(t *testing.T) {
	source := session.Doc{"data": strings.Repeat("aGVs", 1000), "media_type": "image/png"}
	if n := testing.AllocsPerRun(10, func() { Media(source, record.PartImage) }); n > 2 {
		t.Errorf("reading a picture allocates %v times: is it decoded?", n)
	}
}

// TestPath has the forms of utils/path-uri/src/lib.rs, and what is damaged.
func TestPath(t *testing.T) {
	const opaque = "file:///%00/bad/path/"
	for _, tc := range []struct {
		address, want string
		ok            bool
	}{
		{"", "", true},
		{"/work", "/work", true},
		{"sub/folder", "sub/folder", true},
		{`C:\work`, `C:\work`, true},
		{"file:///work/my%20shop", "/work/my shop", true},
		{"file://localhost/work", "/work", true},
		{"file:///C:/work", "C:/work", true},
		{"file://share/work", "//share/work", true},
		{opaque + "L3RtcC_DvA", "/tmp/ü", true},
		{opaque + "XABcAC4AXABwAGkAcABlAA", `\\.\pipe`, true},
		// Only file:// begins an address.
		{"FILE:///work", "FILE:///work", true},
		{"file:/work", "file:/work", true},
		// Of a damaged address, what can be read.
		{"file:///a%zz", "/a%zz", false},
		{"file://localhost/a%zz", "/a%zz", false},
		{"file://localhost.example/a%zz", "localhost.example/a%zz", false},
		{"file:///work/a#b", "/work/a", false},
		{"file:///work/a?b", "/work/a", false},
		{"file://C:/work", "//C:/work", false},
		{opaque + "XABcAC4AXABwAGkAcABlAAA", `\\.\pipe`, false},
		{opaque + "no base64!", "", false},
		{opaque + "L3RtcC9hAGI", "", false},
		{"file:///a%00b", "", false},
	} {
		if got, ok := Path(tc.address); got != tc.want || ok != tc.ok {
			t.Errorf("Path(%q) = %q, %v, want %q, %v", tc.address, got, ok, tc.want, tc.ok)
		}
	}
}

func TestLineFolder(t *testing.T) {
	for line, want := range map[string]string{
		`{"type":"user","cwd":"/a"}`:                               "/a",
		`{"type":"relocated","relocatedCwd":"/b"}`:                 "/b",
		`{"type":"relocated","relocatedCwd":"/b","cwd":"/a"}`:      "/b",
		`{"type":"relocated","cwd":"/a"}`:                          "/a",
		`{"type":"user","relocatedCwd":"/b"}`:                      "",
		`{"type":"user","message":{"cwd":"/a"},"cwd":["/a"]}`:      "",
		`{"type":"worktree-state","worktreeSession":{"cwd":"/a"}}`: "",
	} {
		var v any
		if err := json.Unmarshal([]byte(line), &v); err != nil {
			t.Fatal(err)
		}
		if got := LineFolder(Object(v)); got != want {
			t.Errorf("%s: %q, want %q", line, got, want)
		}
	}
}
