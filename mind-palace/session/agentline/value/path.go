package value

import (
	"encoding/base64"
	"encoding/binary"
	"net/url"
	"strings"
	"unicode/utf16"
)

const (
	fileAddress = "file://"
	// opaquePath begins the address of a path that has none of its own.
	opaquePath = fileAddress + "/%00/bad/path/"
)

// Path reads a path that Codex may write as a file: address
// (utils/path-uri), where a Windows drive has a slash before it and a share
// is the host. Any other text is a path as it is. ok is false for an address
// that cannot be decoded; path is then what can be read of it, "" when
// nothing can.
func Path(address string) (path string, ok bool) {
	if text, is := strings.CutPrefix(address, opaquePath); is {
		path, ok = opaque(text)
	} else if rest, is := strings.CutPrefix(address, fileAddress); is {
		path, ok = plain(address, rest)
	} else {
		return address, true
	}
	if strings.ContainsRune(path, 0) { // no path has one
		return "", false
	}
	return path, ok
}

func plain(address, rest string) (string, bool) {
	u, err := url.Parse(address)
	if err != nil {
		if path, is := strings.CutPrefix(rest, "localhost/"); is {
			rest = "/" + path
		}
		return rest, false
	}
	// A query, a fragment or a port is part of a path not written as an
	// address should be.
	ok := !strings.ContainsAny(address, "?#") && !strings.Contains(u.Host, ":")
	switch {
	case len(u.Path) > 2 && u.Path[2] == ':':
		return u.Path[1:], ok
	case u.Host != "" && u.Host != "localhost":
		return "//" + u.Host + u.Path, ok
	}
	return u.Path, ok
}

// opaque is the path in an opaque address: the bytes of a Unix path, or the
// UTF-16 of a Windows one, whose second byte is 0.
func opaque(text string) (string, bool) {
	raw, err := base64.RawURLEncoding.DecodeString(text)
	if err != nil {
		return "", false
	}
	if len(raw) < 2 || raw[0] == '/' || raw[1] != 0 {
		return strings.ToValidUTF8(string(raw), "\uFFFD"), true
	}
	units := make([]uint16, len(raw)/2)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(raw[2*i:])
	}
	return string(utf16.Decode(units)), len(raw)%2 == 0
}

// scheme begins every address.
const scheme = "file:"

// Folder is the folder that path names, false when it is an address that
// cannot be decoded. It reads the ways to write an address that Codex does
// not use as well (another case, one slash), and gives the path of an address
// with slashes, as the globs have them.
func Folder(path string) (string, bool) {
	if !IsAddress(path) {
		return path, true
	}
	rest := path[len(scheme):]
	switch {
	case !strings.HasPrefix(rest, "/"): // no whole path
		return "", false
	case !strings.HasPrefix(rest, "//"):
		rest = "//" + rest
	}
	const local = "//localhost/"
	if len(rest) >= len(local) && strings.EqualFold(rest[:len(local)], local) {
		rest = "//" + rest[len(local)-1:]
	}
	folder, ok := Path(scheme + rest)
	if strings.HasPrefix(folder, `\\`) || len(folder) > 1 && folder[1] == ':' {
		folder = strings.ReplaceAll(folder, `\`, "/")
	}
	return folder, ok && folder != ""
}

// IsAddress reports whether path is a file: address.
func IsAddress(path string) bool {
	return len(path) >= len(scheme) && strings.EqualFold(path[:len(scheme)], scheme)
}
