package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/collect/prime"
	"github.com/robbiebyrd/clued/mind-palace/server/sessionapi"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/linestore"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

// claudeRelay is a machine in remote mode with a session of Claude Code, and its
// server. Each hook is a relay run of its own.
type claudeRelay struct {
	t                                *testing.T
	backing                          session.Store
	srv                              *relayServer
	configPath, configDir, projects  string
	transcript, subagent, wal, state string
}

const claudeSession = "sid-c"

func newClaudeRelay(t *testing.T, more map[string]any) *claudeRelay {
	t.Helper()
	r := &claudeRelay{t: t, backing: linestore.Wrap(memsession.New())}
	r.srv = newRelayServer(t, r.backing)
	r.configPath, r.projects = relayConfig(t, r.srv.srv.URL, relayToken)
	withConfig(t, r.configPath, more)
	r.configDir = filepath.Dir(r.configPath)
	r.wal = filepath.Join(r.configDir, "events.wal")
	r.state = filepath.Join(r.configDir, catchupDirName, claudeSession+".json")
	r.transcript = transcript(t, r.projects, claudeSession)
	if err := os.WriteFile(r.transcript, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	r.subagent = filepath.Join(filepath.Dir(r.transcript), claudeSession, "subagents", "agent-a1.jsonl")
	return r
}

// excluding is the configuration of most tests.
func excluding(folders ...string) map[string]any { return map[string]any{"excludePaths": folders} }

func lineIn(cwd, text string) string {
	raw, _ := json.Marshal(map[string]any{"type": "user", "cwd": cwd, "message": map[string]any{"role": "user", "content": text}})
	return string(raw)
}

// line adds a line to the transcript.
func (r *claudeRelay) line(cwd, text string) {
	r.t.Helper()
	appendLine(r.t, r.transcript, lineIn(cwd, text))
}

// event runs a hook.
func (r *claudeRelay) event(name, cwd, text string) {
	r.t.Helper()
	raw, _ := json.Marshal(map[string]any{"hook_event_name": name, "session_id": claudeSession, "cwd": cwd,
		"transcript_path": r.transcript, "tool_name": "Bash", "tool_input": map[string]any{"command": text}})
	runRelay(r.t, r.configPath, string(raw))
}

// step is a hook after a line of the same folder and text.
func (r *claudeRelay) step(cwd, text string) {
	r.t.Helper()
	r.line(cwd, "line "+text)
	r.event("PostToolUse", cwd, "event "+text)
}

// writes is the requests that write, since the last call.
func (r *claudeRelay) writes() []string {
	r.srv.mu.Lock()
	defer r.srv.mu.Unlock()
	out := slices.DeleteFunc(r.srv.order, func(s string) bool { return strings.HasPrefix(s, "GET ") })
	r.srv.order = nil
	return out
}

// sent is the texts of the events and of the lines that the server has.
func (r *claudeRelay) sent() string {
	r.t.Helper()
	full, err := r.backing.FullSession(context.Background(), testAccount, claudeSession)
	if err != nil {
		return ""
	}
	var texts []string
	for _, ev := range full["hook_events"].([]session.Doc) {
		if text, _ := ev.Map("tool_input")["command"].(string); text != "" {
			texts = append(texts, strings.TrimPrefix(text, "event "))
		}
	}
	texts = append(texts, "|")
	raw, _ := json.Marshal(session.JSONTimes(full["transcript_lines"]))
	raw2, _ := json.Marshal(session.JSONTimes(full["subagent_lines"]))
	for _, part := range strings.Split(string(raw)+string(raw2), `"content":"line `)[1:] {
		texts = append(texts, part[:strings.Index(part, `"`)])
	}
	return strings.Join(texts, " ")
}

func (r *claudeRelay) want(sent string) {
	r.t.Helper()
	if got := r.sent(); got != sent {
		r.t.Errorf("the server has %q, want %q (events | lines)", got, sent)
	}
}

// nothing checks that no request wrote since the last call of writes.
func (r *claudeRelay) nothing() {
	r.t.Helper()
	if w := r.writes(); len(w) != 0 {
		r.t.Errorf("requests = %q, want none that writes", w)
	}
}

func (r *claudeRelay) waiting(n int) {
	r.t.Helper()
	if got := fileLines(r.t, r.wal); len(got) != n {
		r.t.Errorf("events.wal = %q, want %d events", got, n)
	}
}

func (r *claudeRelay) forget() {
	r.t.Helper()
	if err := os.RemoveAll(filepath.Join(r.configDir, catchupDirName)); err != nil {
		r.t.Fatal(err)
	}
}

func lookBudget(t *testing.T, zero bool) {
	old := codexLookBudget
	t.Cleanup(func() { codexLookBudget = old })
	if zero {
		codexLookBudget = 0
	}
}

func TestARemoteSessionThatLeftAnExcludedFolderSendsNothingMore(t *testing.T) {
	for name, inside := range map[string]func(r *claudeRelay){
		"a hook ran inside": func(r *claudeRelay) { r.step("/secret/x", "b") },
		"only a line was inside": func(r *claudeRelay) {
			r.line("/secret/x", "line b")
		},
		"only an event was inside": func(r *claudeRelay) { r.event("PostToolUse", "/secret/x", "event b") },
	} {
		t.Run(name, func(t *testing.T) {
			r := newClaudeRelay(t, excluding("/secret"))
			r.step("/work", "a")
			r.want("a | a")
			inside(r)
			r.writes()
			artifact := filepath.Join(filepath.Dir(r.transcript), claudeSession, "tool-results", "out.txt")
			if err := os.MkdirAll(filepath.Dir(artifact), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(artifact, []byte("result"), 0o600); err != nil {
				t.Fatal(err)
			}
			r.step("/work", "c")
			r.step("/work", "d")
			r.event("Stop", "/work", "event e")
			r.nothing()
			r.want("a | a")
			r.waiting(0)
			log := strings.Join(fileLines(t, filepath.Join(r.configDir, "hook.log")), "\n")
			if n := strings.Count(log, "is not stored further"); n != 1 {
				t.Errorf("hook.log = %q, want one note", log)
			}
		})
	}
}

func TestARemoteSessionThatBeganInAnExcludedFolderIsNeverSent(t *testing.T) {
	for _, firstHook := range []string{"/secret", "/work"} {
		t.Run("first hook in "+firstHook, func(t *testing.T) {
			r := newClaudeRelay(t, excluding("/secret"))
			r.line("/secret", "line a")
			r.step(firstHook, "b")
			r.step("/work", "c")
			r.nothing()
			r.want("")
		})
	}
}

// With and without excludePaths the server gets the same, by the same requests.
func TestARemoteSessionInNoExcludedFolderIsSentAsBefore(t *testing.T) {
	run := func(more map[string]any) (sent string, writes []string) {
		r := newClaudeRelay(t, more)
		r.event("SessionStart", "/work", "event a") // no line yet
		r.step("/work", "b")
		r.step("/work/deeper", "c")
		if err := os.MkdirAll(filepath.Dir(r.subagent), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(r.subagent, []byte(lineIn("/work", "line s")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		r.event("Stop", "/work", "event d")
		r.event("SessionEnd", "/work", "event e")
		r.waiting(0)
		return r.sent(), r.writes()
	}
	sent, writes := run(nil)
	if sent != "a b c d e | b c s" {
		t.Fatalf("sent = %q", sent)
	}
	gated, gatedWrites := run(excluding("/secret"))
	slices.Sort(writes) // the bookkeeping of a session is not in order
	slices.Sort(gatedWrites)
	if gated != sent || !slices.Equal(gatedWrites, writes) {
		t.Errorf("with excludePaths %q by %q, without %q by %q", gated, gatedWrites, sent, writes)
	}
}

func TestARemoteSessionIsLookedThroughAgainWhenTheRulesChange(t *testing.T) {
	r := newClaudeRelay(t, excluding("/secret"))
	r.step("/other", "a")
	r.step("/work", "b")
	r.want("a b | a b")
	r.writes()
	withConfig(t, r.configPath, excluding("/secret", "/other"))
	r.step("/work", "c")
	r.nothing()
	withConfig(t, r.configPath, excluding("/secret"))
	r.step("/work", "d")
	r.want("a b d | a b c d")
}

// A folder that only an event named is in no transcript, so it is kept.
func TestAFolderThatOnlyAnEventNamedOutlivesAChangeOfTheRules(t *testing.T) {
	r := newClaudeRelay(t, excluding("/secret"))
	r.step("/work", "a")
	r.event("PostToolUse", "/secret/x", "event b")
	r.event("PostToolUse", "/secret/y", "event c") // excluded already, and kept too
	r.writes()
	marker := filepath.Join(r.configDir, catchupDirName, claudeSession+"-excluded.json")
	if info, err := os.Stat(marker); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("marker: %v, %v", info, err)
	}
	for i, rules := range [][]string{{"/secret", "/other"}, {"/secret/x"}, {"/other", "/secret/y"}} {
		withConfig(t, r.configPath, excluding(rules...))
		r.step("/work", fmt.Sprint("d", i))
		r.step("/work", fmt.Sprint("e", i))
		r.nothing()
	}
	r.want("a | a")
	withConfig(t, r.configPath, excluding("/other"))
	r.step("/work", "f")
	r.want("a f | a d0 e0 d1 e1 d2 e2 f")
	r.writes()
	withConfig(t, r.configPath, excluding("/secret"))
	r.step("/work", "g")
	r.nothing()
}

// What says that a session is excluded, but not by which folder, excludes it under
// all rules. One that cannot be read makes the event wait.
func TestAMarkerThatCannotBeUsedLetsNothingThrough(t *testing.T) {
	for name, text := range map[string]string{
		"of an older build":   `{"version":1,"rules":"0123"}`,
		"of another version":  `{"version":2,"rules":"0123","folders":[]}`,
		"damaged":             `{"vers`,
		"empty":               ``,
		"that cannot be read": `{"version":1,"rules":"0123","folders":[]}`,
	} {
		t.Run(name, func(t *testing.T) {
			r := newClaudeRelay(t, excluding("/secret"))
			r.step("/work", "a")
			marker := filepath.Join(r.configDir, catchupDirName, claudeSession+"-excluded.json")
			if err := os.WriteFile(marker, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
			waits := 0
			if name == "that cannot be read" {
				if runtime.GOOS == "windows" || os.Geteuid() == 0 {
					t.Skip("the file can be read whatever its mode")
				}
				if err := os.Chmod(marker, 0); err != nil {
					t.Fatal(err)
				}
				waits = 1
			}
			r.writes()
			r.step("/work", "b")
			r.nothing()
			r.waiting(waits)
			if waits == 0 {
				return
			}
			if err := os.Chmod(marker, 0o600); err != nil {
				t.Fatal(err)
			}
			r.event("Stop", "/work", "event c") // a line's marker of other rules: looked through
			r.waiting(0)
			r.want("a b c | a b")
		})
	}
}

// When it cannot be kept that an event named the folder, the event waits, and says
// it to the next hooks.
func TestAnEventWaitsWhenItsFolderCannotBeKept(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("the folder can be written whatever its mode")
	}
	traces := 0
	collector := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { traces++ }))
	defer collector.Close()
	r := newClaudeRelay(t, map[string]any{"excludePaths": []string{"/secret"}, "otelEndpoint": collector.URL})
	r.step("/work", "a")
	r.writes()
	dir := filepath.Join(r.configDir, catchupDirName)
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	r.event("PostToolUse", "/secret", "event b")
	r.waiting(1)
	r.step("/work", "c")
	r.nothing()
	r.waiting(1)
	r.event("SessionEnd", "/secret", "event d")
	r.waiting(2)
	if traces != 0 {
		t.Errorf("%d traces are sent", traces)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	r.step("/work", "e")
	r.waiting(0)
	r.step("/work", "f")
	r.nothing()
	r.want("a | a")
}

func TestARemoteSessionIsLookedThroughAgainWithoutItsState(t *testing.T) {
	r := newClaudeRelay(t, excluding("/secret"))
	r.step("/work", "a")
	r.step("/secret", "b")
	r.writes()
	r.forget()
	r.step("/work", "c")
	r.nothing()

	r = newClaudeRelay(t, excluding("/secret"))
	r.step("/work", "a")
	r.forget()
	r.step("/work", "b")
	r.want("a b | a b")
}

// An older clued leaves out of the state what it does not know.
func TestARemoteSessionIsLookedThroughAgainAfterAnOlderClued(t *testing.T) {
	r := newClaudeRelay(t, excluding("/secret"))
	r.step("/work", "a")
	raw, err := os.ReadFile(r.state)
	if err != nil {
		t.Fatal(err)
	}
	var st map[string]any
	if err := json.Unmarshal(raw, &st); err != nil {
		t.Fatal(err)
	}
	if st["looked"] == nil || st["offset"] == nil {
		t.Fatalf("state = %s", raw)
	}
	r.line("/secret", "line b")
	delete(st, "looked")
	info, _ := os.Stat(r.transcript)
	st["offset"], st["seq"] = info.Size(), 2 // it sent the line
	raw, _ = json.Marshal(st)
	if err := os.WriteFile(r.state, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	r.writes()
	r.step("/work", "c")
	r.nothing()
}

func TestARemoteSessionIsLookedThroughAgainWhenItsTranscriptShrinks(t *testing.T) {
	r := newClaudeRelay(t, excluding("/secret"))
	r.step("/work", strings.Repeat("a", 500))
	if err := os.WriteFile(r.transcript, []byte(lineIn("/secret", "line b")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.writes()
	r.event("PostToolUse", "/work", "event c")
	r.nothing()
}

func TestAnEventWaitsWhileTheTranscriptCannotBeRead(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("the file can be read whatever its mode")
	}
	for _, folder := range []string{"/work", "/secret"} {
		t.Run(folder, func(t *testing.T) {
			r := newClaudeRelay(t, excluding("/secret"))
			r.line(folder, "line a")
			if err := os.Chmod(r.transcript, 0); err != nil {
				t.Fatal(err)
			}
			r.event("PostToolUse", "/work", "event a")
			r.event("PostToolUse", "/work", "event b")
			r.nothing()
			r.waiting(2)
			if err := os.Chmod(r.transcript, 0o600); err != nil {
				t.Fatal(err)
			}
			r.event("PostToolUse", "/work", "event c")
			r.waiting(0)
			if folder == "/secret" {
				r.nothing()
				return
			}
			for _, text := range []string{"a", "b", "c"} {
				if sent := r.sent(); strings.Count(strings.Split(sent, "|")[0], text) != 1 || !strings.HasSuffix(sent, "| a") {
					t.Errorf("sent = %q", sent)
				}
			}
		})
	}
}

func TestAnEventWaitsWhenItsLookIsOverItsTime(t *testing.T) {
	for _, folder := range []string{"/work", "/secret"} {
		t.Run(folder, func(t *testing.T) {
			lookBudget(t, false)
			inTime := codexLookBudget
			r := newClaudeRelay(t, excluding("/secret"))
			codexLookBudget = 0
			r.line(folder, "line a")
			r.event("PostToolUse", "/work", "event a")
			r.nothing()
			r.waiting(1)
			codexLookBudget = inTime
			r.event("PostToolUse", "/work", "event b")
			r.waiting(0)
			if folder == "/secret" {
				r.nothing()
				return
			}
			r.want("a b | a")
		})
	}
}

// An event of another session does not wait for the one that cannot be told.
func TestAWaitingEventHoldsNoOtherSession(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("the file can be read whatever its mode")
	}
	r := newClaudeRelay(t, excluding("/secret"))
	r.line("/work", "line a")
	if err := os.Chmod(r.transcript, 0); err != nil {
		t.Fatal(err)
	}
	r.event("PostToolUse", "/work", "event a")
	other := transcript(t, r.projects, "sid-other", lineIn("/work", "line o"))
	runRelay(t, r.configPath, hookEvent("PostToolUse", "sid-other", other))
	if full, err := r.backing.FullSession(context.Background(), testAccount, "sid-other"); err != nil || len(full["transcript_lines"].([]session.Doc)) != 1 {
		t.Errorf("the other session: %v, %v", full, err)
	}
	r.waiting(1)
}

func TestARemoteSessionWhoseSubagentWasInAnExcludedFolderSendsNothingMore(t *testing.T) {
	r := newClaudeRelay(t, excluding("/secret"))
	r.step("/work", "a")
	r.writes()
	if err := os.MkdirAll(filepath.Dir(r.subagent), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(r.subagent, []byte(lineIn("/work", "line s")+"\n"+lineIn("/secret", "line t")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.step("/work", "b")
	r.nothing()
	r.want("a | a")
}

// A hook that finds the lock held judges its event by itself, and leaves the lines
// to the next.
func TestAHookThatFindsTheLockHeldJudgesItsEvent(t *testing.T) {
	r := newClaudeRelay(t, excluding("/secret"))
	r.step("/work", "a")
	lock := filepath.Join(r.configDir, catchupDirName, claudeSession+".lock")
	hold := func() {
		if err := os.WriteFile(lock, []byte("another"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	hold()
	r.step("/work", "b")
	r.want("a b | a")
	os.Remove(lock)
	r.event("Stop", "/work", "event c")
	r.want("a b c | a b")
	r.writes()
	hold()
	r.step("/secret", "d")
	os.Remove(lock)
	r.event("PostToolUse", "/work", "event e")
	r.nothing()
}

func TestTheTraceOfAnExcludedRemoteSessionIsNotSent(t *testing.T) {
	traces := 0
	collector := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { traces++ }))
	defer collector.Close()
	for i, folder := range []string{"/work", "/secret"} {
		r := newClaudeRelay(t, map[string]any{"excludePaths": []string{"/secret"}, "otelEndpoint": collector.URL})
		r.step("/work", "a")
		r.step(folder, "b")
		r.event("SessionEnd", "/work", "event c")
		if traces != 1 {
			t.Errorf("%s: %d traces after session %d, want 1", folder, traces, i)
		}
	}
}

// An event that waited for the server is not replayed once its session is known as
// excluded.
func TestAWaitingEventOfAnExcludedRemoteSessionIsDropped(t *testing.T) {
	r := newClaudeRelay(t, excluding("/secret"))
	withConfig(t, r.configPath, map[string]any{"serverUrl": "http://127.0.0.1:1"})
	r.step("/work", "a")
	r.waiting(1)
	withConfig(t, r.configPath, map[string]any{"serverUrl": r.srv.srv.URL})
	r.step("/secret", "b")
	r.waiting(0)
	r.nothing()
}

// A limits sample and the report of `context prime` go by the same rule.
func TestNothingThatCluedWritesOfAnExcludedClaudeSessionIsSent(t *testing.T) {
	r := newClaudeRelay(t, excluding("/secret"))
	app := New()
	defer app.close()
	app.sess.configPath = r.configPath
	write := func() {
		t.Helper()
		sample := session.Doc{"hook_event_name": session.LimitsEventName, "session_id": claudeSession, "cwd": "/work", "context_window": session.Doc{"used_percentage": 10.0}}
		if err := app.postSample(context.Background(), app.sessionConfig(), sample); err != nil {
			t.Error(err)
		}
		if err := app.postSnapshot(context.Background(), "/work", prime.Result{SessionID: claudeSession}); err != nil {
			t.Error(err)
		}
	}
	t.Setenv("CLAUDE_SESSION_ID", "")
	r.step("/work", "a")
	r.writes()
	write()
	if n := strings.Count(fmt.Sprint(r.writes()), "POST "+sessionapi.Prefix+"/hook-events"); n == 0 {
		t.Error("the sample of a session in no excluded folder is not sent")
	}
	r.line("/secret", "line b")
	write()
	r.nothing()
	r.waiting(0)
}

// Without excludePaths no file is read for this and the state has no new field.
func TestNothingIsLookedThroughWithoutExcludePaths(t *testing.T) {
	r := newClaudeRelay(t, nil)
	r.step("/work", "a")
	raw, err := os.ReadFile(r.state)
	if err != nil || strings.Contains(string(raw), "looked") {
		t.Errorf("state = %s, %v", raw, err)
	}
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		return
	}
	if err := os.Chmod(r.transcript, 0); err != nil {
		t.Fatal(err)
	}
	r.event("PostToolUse", "/work", "event b")
	r.waiting(0)
	r.want("a b | a")
}

// backfill runs `session backfill` and returns its counts.
func (r *claudeRelay) backfill() map[string]any {
	r.t.Helper()
	out := execStdin(r.t, "", "session", "backfill", "--config", r.configPath)
	var got struct {
		Result map[string]any `json:"result"`
	}
	if err := json.Unmarshal([]byte(out.stdout), &got); err != nil || out.code != 0 {
		r.t.Fatalf("backfill: %+v", out)
	}
	return got.Result
}

// The backfill of each session start goes by what the hooks keep.
func TestABackfillLeavesOutWhatAHookFound(t *testing.T) {
	r := newClaudeRelay(t, excluding("/secret"))
	r.step("/work", "a")
	r.event("PostToolUse", "/secret", "event b") // no line names it
	r.line("/work", "line c")
	r.writes()
	if got := r.backfill(); fmt.Sprint(got) != "map[left_out:1 lines:0 sessions:0]" {
		t.Errorf("counts = %v", got)
	}
	r.nothing()
	r.want("a | a")

	marker := filepath.Join(r.configDir, catchupDirName, claudeSession+"-excluded.json")
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(marker, 0o700); err != nil { // cannot be read as a file
		t.Fatal(err)
	}
	if got := r.backfill(); fmt.Sprint(got) != "map[left_out:0 lines:0 sessions:0 untold:1]" {
		t.Errorf("counts = %v", got)
	}
	r.nothing()

	// The event waits, since it could not be kept that it excludes the session.
	if err := os.WriteFile(r.wal, []byte(`{"session_id":"`+claudeSession+`","cwd":"/secret"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	if got := r.backfill(); fmt.Sprint(got) != "map[left_out:1 lines:0 sessions:0]" {
		t.Errorf("counts = %v", got)
	}
	r.nothing()
}

func TestABackfillSendsTheOtherRemoteSessions(t *testing.T) {
	for _, more := range []map[string]any{nil, excluding("/secret")} {
		r := newClaudeRelay(t, more)
		r.line("/work", "line a")
		if got := r.backfill(); fmt.Sprint(got) != "map[left_out:0 lines:1 sessions:1]" {
			t.Errorf("counts = %v", got)
		}
		r.want("| a")
	}
}
