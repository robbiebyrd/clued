package value

import (
	"encoding/json"
	"math"
	"reflect"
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
		want   *record.Media
	}{
		{session.Doc{"data": "aGVsbG8=", "media_type": "image/png"}, record.PartImage, &record.Media{MediaType: "image/png", Digest: sum}},
		{session.Doc{"data": "hello", "type": "text"}, record.PartDocument, &record.Media{MediaType: "application/octet-stream", Digest: sum}},
		{session.Doc{"url": address}, record.PartImage, &record.Media{MediaType: "image/*", URI: address}},
		{session.Doc{"url": address}, record.PartAudio, &record.Media{MediaType: "audio/*", URI: address}},
		{session.Doc{"url": " DATA:image/png;base64,aGVsbG8="}, record.PartImage, nil},
		{session.Doc{"data": "no base64!"}, record.PartImage, nil},
		{session.Doc{}, record.PartImage, nil},
	} {
		if got := Media(tc.source, tc.kind); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("Media(%v, %q) = %+v, want %+v", tc.source, tc.kind, got, tc.want)
		}
	}
}
