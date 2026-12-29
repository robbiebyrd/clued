package export

import (
	"context"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

// Without excluded folders the lists are not read once more, and nothing is asked.
func TestJudgeReadsNothingWithoutExcludedFolders(t *testing.T) {
	b := bundle{session: session.Doc{"session_id": "a"}, each: func(func(string, session.Doc, int) error, ...string) error {
		t.Error("the lists are read")
		return nil
	}}
	known := func(string, string) error {
		t.Error("what is known is asked for")
		return nil
	}
	if err := judge(context.Background(), memsession.New(), "acc", b, []Known{known}); err != nil {
		t.Error(err)
	}
}
