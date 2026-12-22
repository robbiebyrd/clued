package session_test

import (
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/collect/snapshot"
	"github.com/robbiebyrd/clued/mind-palace/session"
)

func TestCluedRecordNamesEndWithTheSnapshotEvent(t *testing.T) {
	n := session.CluedRecordNames
	if n[len(n)-1] != snapshot.EventName {
		t.Errorf("last = %q, want snapshot.EventName %q", n[len(n)-1], snapshot.EventName)
	}
}
