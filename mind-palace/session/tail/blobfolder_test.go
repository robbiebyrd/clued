package tail

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

// A copied session has other times: the transcript with the line seems older than the file.
func TestABlobNamedInAnOlderTranscript(t *testing.T) {
	for name, tc := range map[string]struct {
		look, age time.Duration
		want      []string // the folder by which the file goes, none when it waits
	}{
		"found":                        {olderLook, 0, []string{"/b"}},
		"no time to look":              {0, 0, nil},
		"no time to look for a while":  {0, 9 * time.Minute, nil},
		"no time to look for too long": {0, 11 * time.Minute, []string{""}},
	} {
		t.Run(name, func(t *testing.T) {
			defer func(d time.Duration) { olderLook = d }(olderLook)
			olderLook = tc.look
			dir := t.TempDir()
			main, sub := filepath.Join(dir, "main.jsonl"), filepath.Join(dir, "subagents", "agent-a1.jsonl")
			put := func(path, content string) {
				t.Helper()
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			put(main, `{"cwd":"/own"}`+"\n")
			line := `{"type":"user","cwd":"/b","path":"/p/tool-results/res.txt"}` + "\n"
			put(sub, line)
			old := time.Now().Add(-3 * time.Hour)
			if err := os.Chtimes(sub, old, old); err != nil {
				t.Fatal(err)
			}
			res := filepath.Join(dir, "tool-results", "res.txt")
			put(res, "x")
			written := time.Now().Add(-tc.age)
			if err := os.Chtimes(res, written, written); err != nil {
				t.Fatal(err)
			}
			st, own, asked := memsession.New(), session.Store(memsession.New()), []string{}
			folders := &Folders{Sent: 15, Moved: new(bool), Stores: func(_ context.Context, cwd string) (session.Store, error) {
				if cwd == "/own" {
					return own, nil
				}
				asked = append(asked, cwd)
				return st, nil
			}}
			folders.Main = NewRouter(own, folders.Stores, main, 15)
			info, err := os.Stat(sub)
			if err != nil {
				t.Fatal(err)
			}
			seen := map[string]FileStamp{"subagents/agent-a1.jsonl": {Size: info.Size(), MTime: info.ModTime().UnixNano(), Offset: info.Size(), Seq: 1}}
			_, counts, err := MirrorArtifactsWithProgress(t.Context(), own, folders, "a", "s", dir, "", nil, seen, func(string, FileStamp, bool) {})
			if err != nil || counts.Blobs != len(tc.want) || !slices.Equal(asked[max(0, len(asked)-1):], tc.want) {
				t.Errorf("%d blobs, %v, folders asked for = %q; want it by %q", counts.Blobs, err, asked, tc.want)
			}
		})
	}
}

func TestEachBlockHasWholeLines(t *testing.T) {
	long := strings.Repeat("x", 3<<20)
	lines := []string{"a", long, "b", "", long + "y", "c"}
	for i := range 30 {
		lines = append(lines, fmt.Sprint(i, strings.Repeat("z", 100_000)))
	}
	path := filepath.Join(t.TempDir(), "f")
	for _, end := range []string{"\n", ""} { // the last line complete, and not
		text := strings.Join(lines, "\n")
		if err := os.WriteFile(path, []byte(text+end), 0o600); err != nil {
			t.Fatal(err)
		}
		got := ""
		err := eachBlock(t.Context(), path, 0, func(block []byte, offset int64, whole bool) {
			if last := strings.HasPrefix(string(block), "29z"); whole == (last && end == "") || !whole && bytes.Count(block, []byte("\n")) != 1 {
				t.Errorf("the block at %d is whole: %v", offset, whole)
			}
			if int(offset) != len(got) || block[len(block)-1] != '\n' {
				t.Errorf("a block of %d bytes at %d after %d", len(block), offset, len(got))
			}
			got += string(block)
		})
		if err != nil || got != text+"\n" {
			t.Errorf("read %d bytes, %v; want %d", len(got), err, len(text)+1)
		}
	}
}
