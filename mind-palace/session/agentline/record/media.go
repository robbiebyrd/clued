package record

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"strings"
)

// Media names a picture, sound or document by digest or address, never by its
// bytes: in JSON it has a "digest" when it has Data. The digest is made only
// then, because the data can be megabytes, every reader of a line decodes it,
// and hardly one asks for the digest. BSON has none: Stored drops the media.
type Media struct {
	MediaType string `json:"media_type" bson:"media_type"`
	URI       string `json:"uri,omitempty" bson:"uri,omitempty"`
	// Data is the content as the line has it, in base64 unless Plain is
	// set; nil when the line has an address.
	Data  *string `json:"-" bson:"-"`
	Plain bool    `json:"-" bson:"-"`
}

// Digest names the content, "" when the line does not hold it. Damaged data,
// which is no base64, is named as it stands.
func (m Media) Digest() string {
	if m.Data == nil {
		return ""
	}
	sum := sha256.New()
	if !m.Plain {
		if _, err := io.Copy(sum, base64.NewDecoder(base64.StdEncoding, strings.NewReader(*m.Data))); err == nil {
			return digestOf(sum.Sum(nil))
		}
		sum.Reset()
	}
	io.WriteString(sum, *m.Data) // a hash never fails
	return digestOf(sum.Sum(nil))
}

func digestOf(sum []byte) string { return "urn:sha256:" + hex.EncodeToString(sum) }

// MarshalJSON adds the digest to the fields.
func (m Media) MarshalJSON() ([]byte, error) {
	type fields Media // without this method
	return json.Marshal(struct {
		fields
		Digest string `json:"digest,omitempty"`
	}{fields(m), m.Digest()})
}
