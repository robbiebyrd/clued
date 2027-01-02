package cli

import (
	"fmt"
	"os"
	"testing"
	"time"
)

// TestMeasureAMemoryRun says what `memory run` takes, with TEST_MEASURE_MEMORY_RUN set, where 20
// projects have 10 sessions each, in two checkouts:
//
//	TEST_MEASURE_MEMORY_RUN=1 go test ./cli -run TestMeasureAMemoryRun -v
func TestMeasureAMemoryRun(t *testing.T) {
	if os.Getenv("TEST_MEASURE_MEMORY_RUN") == "" {
		t.Skip("TEST_MEASURE_MEMORY_RUN is not set")
	}
	startIn(t, t.TempDir())
	r := newClaudeRelay(t, nil)
	folder := ""
	for i := range 20 {
		origin, slug := fmt.Sprintf("git@github.com:acme/p%d.git", i), fmt.Sprintf("github.com__acme__p%d", i)
		folders := []string{checkout(t, origin), checkout(t, origin)}
		keep(t, appFor(r.configPath), slug, patterns(slug), time.Now())
		for j := range 10 {
			folder = folders[j%2]
			r.workedOn(origin, fmt.Sprintf("s-%d-%d", i, j), folder, "")
		}
	}
	for _, args := range [][]string{{"memory", "run", "--session", "s-19-9", "--cwd", folder}, {"memory", "run", "--all"}, {"memory", "run", "--all"}} {
		began := time.Now()
		got := runSessionConfig(t, r.configPath, args...)
		t.Logf("%v: %v, exit %d %s", args[:3], time.Since(began).Round(time.Millisecond), got.code, got.stderr)
	}
}
