package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/collect/prime"
	"github.com/robbiebyrd/clued/mind-palace/server/auth"
	"github.com/robbiebyrd/clued/mind-palace/server/sessionapi"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/linestore"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex/codextest"
	"github.com/robbiebyrd/clued/mind-palace/session/ingest"
	"github.com/robbiebyrd/clued/mind-palace/session/limits"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

const (
	linesPath     = sessionapi.Prefix + "/transcript-lines"
	codexSession  = "01a29e9a-2fda-7690-8e3c-979d499c38ee"
	codexSubagent = "01a29e9a-399d-74a1-ac0c-986c28ea9345"
)

// codexRelay is a machine in remote mode with codexCapture on, and its server.
type codexRelay struct {
	t                  *testing.T
	backing            session.Store
	configPath, root   string
	mu                 sync.Mutex
	old                bool // the server is one from before transcriptLines
	bodies             []string
	requests           []string
	answer             func(w http.ResponseWriter, r *http.Request) bool // takes a request before the server
	configDir, logPath string
}

func newCodexRelay(t *testing.T, more map[string]any) *codexRelay {
	t.Helper()
	c := &codexRelay{t: t, backing: linestore.Wrap(memsession.New())}
	account := func(r *http.Request) (string, bool) {
		p, ok := auth.FromContext(r.Context())
		return p.AccountID, ok
	}
	current := sessionapi.Handler(c.backing, sessionapi.Options{Account: account, TranscriptLines: true})
	old := sessionapi.Handler(c.backing, sessionapi.Options{Account: account})
	h := auth.Middleware(stubTokenSource{token: relayToken, account: testAccount})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		c.mu.Lock()
		c.requests = append(c.requests, r.Method+" "+r.URL.Path)
		c.bodies = append(c.bodies, string(body))
		isOld, answer := c.old, c.answer
		c.mu.Unlock()
		if answer != nil && answer(w, r) {
			return
		}
		if isOld {
			old.ServeHTTP(w, r)
			return
		}
		current.ServeHTTP(w, r)
	}))
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c.configPath, _ = relayConfig(t, srv.URL, relayToken)
	c.configDir = filepath.Dir(c.configPath)
	c.logPath = filepath.Join(c.configDir, "hook.log")
	c.root = filepath.Join(t.TempDir(), "sessions")
	raw, err := os.ReadFile(c.configPath)
	if err != nil {
		t.Fatal(err)
	}
	cfg := map[string]any{}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	cfg["codexCapture"], cfg["codexSessionsDir"] = true, c.root
	for k, v := range more {
		cfg[k] = v
	}
	raw, _ = json.Marshal(cfg)
	if err := os.WriteFile(c.configPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return c
}

// write puts a rollout into the folder, and returns its path.
func (c *codexRelay) write(name, text string) string {
	c.t.Helper()
	path := filepath.Join(c.root, "2026", "12", "22", name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		c.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		c.t.Fatal(err)
	}
	return path
}

// hook runs the hook of an event, and forgets the requests of the ones before.
func (c *codexRelay) hook(event string) {
	c.t.Helper()
	c.mu.Lock()
	c.requests, c.bodies = nil, nil
	c.mu.Unlock()
	if r := execStdin(c.t, event, "hook", "run", "--agent", "codex", "--background", "--config", c.configPath); r.code != 0 || r.stdout != "" {
		c.t.Fatalf("the hook must exit 0 and print nothing: %+v", r)
	}
}

// answers sets what takes a request before the server, and old which one it is.
func (c *codexRelay) answers(answer func(w http.ResponseWriter, r *http.Request) bool, old bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.answer, c.old = answer, old
}

func (c *codexRelay) count(request string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, r := range c.requests {
		if r == request {
			n++
		}
	}
	return n
}

// writes is the requests that write something.
func (c *codexRelay) writes() (out []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, r := range c.requests {
		if !strings.HasPrefix(r, "GET ") && !strings.HasSuffix(r, "/originals") {
			out = append(out, r)
		}
	}
	return out
}

func (c *codexRelay) stored(id, subagent string) string {
	c.t.Helper()
	lines, err := c.backing.OriginalLines(context.Background(), session.OriginalQuery{AccountID: testAccount, SessionID: id, SubagentID: subagent})
	if err != nil {
		c.t.Fatal(err)
	}
	var b strings.Builder
	for i, l := range lines {
		if l.Seq != i {
			c.t.Fatalf("line %d has the seq %d", i, l.Seq)
		}
		b.WriteString(l.Original + "\n")
	}
	return b.String()
}

func (c *codexRelay) samples(id string) []session.Doc {
	c.t.Helper()
	docs, err := c.backing.LimitSamples(context.Background(), session.LimitQuery{AccountID: testAccount, SessionIDs: []string{id}, Limit: 10})
	if err != nil {
		c.t.Fatal(err)
	}
	return docs
}

func codexEvent(id, path string) string {
	raw, _ := json.Marshal(map[string]any{"hook_event_name": "PostToolUse", "session_id": id, "transcript_path": path, "cwd": "/work",
		"tool_name": "Bash", "tool_input": map[string]any{"command": "ls"}})
	return string(raw)
}

func rolloutMeta(id string) string {
	return fmt.Sprintf(`{"timestamp":"2026-12-22T10:00:00Z","type":"session_meta","payload":{"id":%q,"session_id":%q,"timestamp":"2026-12-22T10:00:00Z","cwd":"/work"}}`+"\n", id, id)
}

func codexSays(text string) string {
	return fmt.Sprintf(`{"timestamp":"2026-12-22T10:00:01Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":%q}]}}`+"\n", text)
}

func codexTokens(at time.Time, used int) string {
	return fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"total_tokens":%d},"model_context_window":1000}}}`+"\n", at.UTC().Format(time.RFC3339Nano), used)
}

const codexFile = "rollout-2026-12-22T10-00-00-" + codexSession + ".jsonl"

// The recorded events of a session with a subagent bring both files to the
// server, line by line as Codex wrote them.
func TestHookRelaySendsTheRolloutsOfCodex(t *testing.T) {
	c := newCodexRelay(t, nil)
	const recordings = "../session/agents/codex/testdata/"
	texts := map[string]string{}
	rollouts, err := filepath.Glob(recordings + "rollouts/d-subagent/*.jsonl")
	if err != nil || len(rollouts) != 2 {
		t.Fatal(rollouts, err)
	}
	for _, path := range rollouts {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		c.write(filepath.Base(path), string(raw))
		id := codexSession
		if strings.Contains(filepath.Base(path), codexSubagent) {
			id = codexSubagent
		}
		texts[id] = string(raw)
	}
	events, err := filepath.Glob(recordings + "hooks/d-subagent/*.json")
	if err != nil || len(events) < 20 {
		t.Fatal(events, err)
	}
	pushed := 0
	for _, path := range events {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		c.hook(strings.ReplaceAll(string(raw), "/home/user/.codex/sessions", c.root))
		if c.count("POST "+sessionapi.Prefix+"/hook-events") == 0 {
			t.Errorf("%s: the event is not stored", filepath.Base(path))
		}
		for i, r := range c.requests {
			if r != "PUT "+linesPath && r != "PUT "+sessionapi.Prefix+"/subagent-lines" {
				continue
			}
			pushed++
			var lines []struct {
				Agent, Cwd, Original string
				Line                 any
			}
			if err := json.Unmarshal([]byte(c.bodies[i]), &lines); err != nil {
				t.Fatal(err)
			}
			for _, l := range lines {
				if l.Agent != "codex" || l.Cwd != "/tmp/scratch/codex-scratch" || l.Original == "" || l.Line == nil {
					t.Errorf("a line was sent with agent %q, cwd %q, %d bytes of original and the line %T", l.Agent, l.Cwd, len(l.Original), l.Line)
				}
			}
		}
	}
	if got := c.stored(codexSession, ""); got != texts[codexSession] {
		t.Errorf("the thread: %d bytes are stored, want %d", len(got), len(texts[codexSession]))
	}
	if got := c.stored(codexSession, codexSubagent); got != texts[codexSubagent] {
		t.Errorf("the subagent: %d bytes are stored, want %d", len(got), len(texts[codexSubagent]))
	}
	if pushed > 6 {
		t.Errorf("%d writes of lines over %d events: lines are sent more than once", pushed, len(events))
	}
	if n := len(c.samples(codexSession)); n != 0 {
		t.Errorf("%d samples of old lines", n)
	}
	if lines := fileLines(t, c.logPath); lines != nil {
		t.Errorf("hook.log = %q, want nothing", lines)
	}
}

func TestHookRelaySamplesTheLimitsOfCodex(t *testing.T) {
	c := newCodexRelay(t, nil)
	path := c.write(codexFile, rolloutMeta(codexSession)+codexTokens(time.Now(), 100))
	event := codexEvent(codexSession, path)
	stateDir := filepath.Join(c.configDir, "limits")
	want := func(what string, n int) {
		t.Helper()
		if got := c.samples(codexSession); len(got) != n {
			t.Fatalf("%s: %d samples, want %d: %v", what, len(got), n, got)
		}
	}
	// ago moves the last sample back, as if time had passed.
	ago := func(d time.Duration) {
		t.Helper()
		s := limits.LoadState(stateDir, codexSession)
		if s == nil {
			t.Fatal("hook status would find no state")
		}
		s.At = s.At.Add(-d)
		if err := limits.SaveState(stateDir, codexSession, *s); err != nil {
			t.Fatal(err)
		}
	}
	c.hook(event)
	want("the first", 1)
	if s := c.samples(codexSession)[0]; s.Map("context_window")["used_percentage"] != 10.0 || s["cwd"] != "/work" {
		t.Errorf("sample = %v", s)
	}
	appendLine(t, path, strings.TrimSpace(codexTokens(time.Now(), 200)))
	c.hook(event)
	want("seconds later", 1)
	ago(20 * time.Second)
	appendLine(t, path, strings.TrimSpace(codexTokens(time.Now(), 300)))
	c.hook(event)
	want("after 20 seconds", 2)

	// The same lines read again give none, also when nothing here knows that.
	for _, lost := range []string{"catchup", "limits"} {
		if err := os.RemoveAll(filepath.Join(c.configDir, lost)); err != nil {
			t.Fatal(err)
		}
		appendLine(t, path, strings.TrimSpace(codexSays("no numbers")))
		c.hook(event)
		if c.count("PUT "+linesPath) == 0 {
			t.Fatal("no line was sent")
		}
		want("without the folder "+lost, 2)
	}
	if lines := fileLines(t, c.logPath); lines != nil {
		t.Errorf("hook.log = %q, want nothing", lines)
	}
}

// A line that is older than the last sample gives none, whatever it says and
// wherever that sample is known from.
func TestRelaySampleIsNeverOlderThanTheLast(t *testing.T) {
	ctx, now := context.Background(), time.Now()
	in := func(used float64) limits.Input {
		return limits.Input{SessionID: "s-1", ContextWindow: map[string]any{"used_percentage": used, "context_window_size": 1000.0}}
	}
	for name, known := range map[string]func(st session.Store, dir string) error{
		"from the state file": func(_ session.Store, dir string) error {
			return limits.SaveState(dir, "s-1", in(30).Sample(now.Add(-20*time.Second)))
		},
		"from the server": func(st session.Store, _ string) error {
			ev := in(30).Event(now)
			ev["account_id"], ev["created_at"] = testAccount, now.Add(-20*time.Second)
			return st.InsertHookEvent(ctx, ev)
		},
	} {
		t.Run(name, func(t *testing.T) {
			st, dir := memsession.New(), t.TempDir()
			if err := known(st, dir); err != nil {
				t.Fatal(err)
			}
			svc := &ingest.Service{Store: st, AccountID: testAccount, WALPath: filepath.Join(dir, "wal")}
			got := func() int {
				docs, err := st.LimitSamples(ctx, session.LimitQuery{AccountID: testAccount, SessionIDs: []string{"s-1"}, Limit: 10})
				if err != nil {
					t.Fatal(err)
				}
				return len(docs)
			}
			before := got()
			if err := relaySample(ctx, svc, dir, in(10), now.Add(-time.Minute)); err != nil || got() != before {
				t.Errorf("a stale line gave a sample: %d, %v", got()-before, err)
			}
			late, cancel := context.WithTimeout(ctx, sampleReserve/2)
			defer cancel()
			if err := relaySample(late, svc, dir, in(40), now); err != nil || got() != before {
				t.Errorf("a sample was sent without the time for it: %d, %v", got()-before, err)
			}
			if err := relaySample(ctx, svc, dir, in(40), now); err != nil || got() != before+1 {
				t.Errorf("a new line gave %d samples, %v", got()-before, err)
			}
		})
	}
}

func TestHookRelaySendsNoCodexLineToAnOldServer(t *testing.T) {
	c := newCodexRelay(t, nil)
	c.answers(nil, true)
	text := rolloutMeta(codexSession) + codexSays("hello")
	event := codexEvent(codexSession, c.write(codexFile, text))
	for range 3 {
		c.hook(event)
		if c.count("PUT "+linesPath) != 0 || c.count("POST "+sessionapi.Prefix+"/hook-events") == 0 {
			t.Errorf("requests = %v, want the event and no lines", c.requests)
		}
		if c.count("GET "+sessionapi.Prefix+"/capabilities") == 0 {
			t.Error("the server is not asked again")
		}
	}
	lines := fileLines(t, c.logPath)
	if len(lines) != 1 || !strings.Contains(lines[0], "capability transcriptLines") || strings.Contains(lines[0], relayToken) {
		t.Errorf("hook.log = %q, want one note", lines)
	}
	raw, err := os.ReadFile(c.folderState())
	if err != nil || !strings.Contains(string(raw), `"refused"`) {
		t.Errorf("the catch-up state is %s, %v", raw, err)
	}
	c.answers(nil, false)
	c.hook(event)
	if got := c.stored(codexSession, ""); got != text {
		t.Errorf("after the upgrade %q is stored", got)
	}
}

// An answer that does not name the originals is one of an old replica.
func TestHookRelayKeepsTheOffsetOfCodexWithoutTheServersCount(t *testing.T) {
	c := newCodexRelay(t, nil)
	text := rolloutMeta(codexSession)
	path := c.write(codexFile, text)
	event := codexEvent(codexSession, path)
	c.hook(event)
	appendLine(t, path, strings.TrimSpace(codexSays("one")))
	appendLine(t, path, strings.TrimSpace(codexSays("two")))
	for i, answer := range []string{`{"ok":true,"result":{"upserted":2}}`, `{"ok":true,"result":{"upserted":2,"originals":1}}`} {
		c.answers(func(w http.ResponseWriter, r *http.Request) bool {
			if r.Method+r.URL.Path != "PUT"+linesPath {
				return false
			}
			_, _ = io.WriteString(w, answer)
			return true
		}, false)
		c.hook(event)
		if lines := fileLines(t, c.logPath); len(lines) != i+1 || strings.Contains(lines[i], "one") {
			t.Fatalf("hook.log = %q", lines)
		}
	}
	c.answers(nil, false)
	c.hook(event)
	if got, want := c.stored(codexSession, ""), text+codexSays("one")+codexSays("two"); got != want {
		t.Errorf("stored = %q, want %q", got, want)
	}
}

// folderState is the path of what the catch-up knows of the sessions folder.
func (c *codexRelay) folderState() string {
	sum := sha256.Sum256([]byte(c.root))
	return filepath.Join(c.configDir, catchupDirName, "codex."+hex.EncodeToString(sum[:8])+".json")
}

// What is masked or excluded never leaves the machine.
func TestHookRelayMasksAndExcludesTheLinesOfCodex(t *testing.T) {
	c := newCodexRelay(t, map[string]any{"excludePaths": []string{"/private"}, "redactPatterns": []string{"hush[0-9]+"}, "redactAtCapture": true})
	key := "sk-" + strings.Repeat("a1B2", 8)
	path := c.write(codexFile, rolloutMeta(codexSession)+codexSays("the key is "+key+" and hush42"))
	c.hook(codexEvent(codexSession, path))
	sent := strings.Join(c.bodies, "\n")
	if strings.Contains(sent, key) || strings.Contains(sent, "hush42") || !strings.Contains(sent, "REDACTED") {
		t.Error("a secret was sent")
	}
	const other = "01a29e9a-2fda-7690-8e3c-979d499c38ef"
	hidden := strings.ReplaceAll(rolloutMeta(other), "/work", "/private/project") + codexSays("unseen words")
	path = c.write("rollout-2026-12-22T10-00-01-"+other+".jsonl", hidden)
	c.hook(codexEvent(other, path))
	if n := c.count("PUT " + linesPath); n != 0 || strings.Contains(strings.Join(c.bodies, ""), "unseen") {
		t.Errorf("%d writes of an excluded session", n)
	}
	for _, name := range []string{c.folderState(), c.logPath} {
		raw, _ := os.ReadFile(name)
		if strings.Contains(string(raw), "unseen") || strings.Contains(string(raw), key) || strings.Contains(string(raw), relayToken) {
			t.Errorf("%s = %s", name, raw)
		}
	}
}

const hookEventsPath = sessionapi.Prefix + "/hook-events"

// command is the event of a command that printed the output.
func command(id, path, cwd, output string, input map[string]any) string {
	raw, _ := json.Marshal(map[string]any{"hook_event_name": "PostToolUse", "session_id": id, "transcript_path": path, "cwd": cwd,
		"tool_name": "Bash", "tool_input": input, "tool_response": output})
	return string(raw)
}

// Nothing of a session goes out any more once something says that it was in an
// excluded folder, its hook events included. Each hook is a new process.
func TestHookRelaySendsNoEventOfAnExcludedSession(t *testing.T) {
	const at = "/private/notes"
	open := map[string]any{"command": "ls"}
	for name, c := range map[string]struct {
		capture     bool
		lines       string // that Codex writes before the event
		cwd         string
		input       map[string]any
		walEvent    bool // another event of the session waits
		serverFails bool
	}{
		"its file says it":          {capture: true, lines: strings.ReplaceAll(codextest.SecretLines["workdir"], "/secret", at), cwd: "/work", input: open},
		"while the server is down":  {capture: true, lines: strings.ReplaceAll(codextest.SecretLines["workdir"], "/secret", at), cwd: "/work", input: open, serverFails: true},
		"an event waits":            {capture: true, lines: strings.ReplaceAll(codextest.SecretLines["workdir"], "/secret", at), cwd: "/work", input: open, walEvent: true},
		"the command says it":       {capture: true, cwd: "/work", input: map[string]any{"command": "cat x", "workdir": at}},
		"in its environment":        {capture: true, cwd: "/work", input: map[string]any{"command": "cat x", "environment_id": "other"}},
		"with codexCapture off":     {cwd: "/work", input: map[string]any{"command": "cat x", "workdir": "../private/notes"}},
		"the event was there":       {capture: true, cwd: at, input: open},
		"was there, no transcripts": {cwd: at, input: open},
	} {
		t.Run(name, func(t *testing.T) {
			r := newCodexRelay(t, map[string]any{"excludePaths": []string{"/private"}, "codexCapture": c.capture})
			before := rolloutMeta(codexSession) + codexSays("before")
			path := r.write(codexFile, before)
			r.hook(command(codexSession, path, "/work", "before", open))
			if r.count("POST "+hookEventsPath) == 0 {
				t.Fatalf("the event before is not sent: %q", r.requests)
			}
			walPath := filepath.Join(r.configDir, "events.wal")
			if c.walEvent {
				if err := os.WriteFile(walPath, []byte(command(codexSession, path, "/work", "waited", open)+"\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if c.serverFails {
				r.answers(func(w http.ResponseWriter, _ *http.Request) bool { w.WriteHeader(http.StatusBadGateway); return true }, false)
			}
			appendText(t, path, codexSays("between")+c.lines)
			seen := ""
			for i, ev := range []string{command(codexSession, path, c.cwd, "PRINTED", c.input), command(codexSession, path, "/work", "PRINTED again", open)} {
				r.hook(ev)
				seen += strings.Join(r.bodies, "\n")
				if writes := r.writes(); len(writes) != 0 {
					t.Errorf("hook %d writes %q", i+1, writes)
				}
				if left := fileLines(t, walPath); !c.serverFails && len(left) != 0 || strings.Contains(strings.Join(left, ""), "PRINTED") {
					t.Errorf("hook %d: events.wal = %q", i+1, left)
				}
				appendText(t, path, codexSays("QUOTED"))
			}
			r.answers(nil, false)
			r.hook(command(codexSession, path, "/work", "PRINTED at last", open))
			seen += strings.Join(r.bodies, "\n")
			for _, word := range []string{"PRINTED", "QUOTED", "between", "waited"} {
				if strings.Contains(seen, word) {
					t.Errorf("%q was sent", word)
				}
			}
			if !c.capture {
				before = ""
			}
			if got := r.stored(codexSession, ""); got != before {
				t.Errorf("stored = %q", got)
			}
			notes := strings.Join(fileLines(t, r.logPath), "\n")
			if n := strings.Count(notes, "not stored further"); n != 1 || !strings.Contains(notes, codexSession) || strings.Contains(notes, "private") {
				t.Errorf("hook.log = %q, want one line that names the session and no folder", notes)
			}

			// It is that session alone.
			const other = "01a29e9a-2fda-7690-8e3c-979d499c38ef"
			r.hook(command(other, r.write("rollout-2026-12-22T10-00-01-"+other+".jsonl", rolloutMeta(other)), "/work", "ls", open))
			if r.count("POST "+hookEventsPath) == 0 {
				t.Error("the event of another session is not sent")
			}
		})
	}
}

// An event of which it cannot be told in time where its session was waits in the
// write-ahead log.
func TestHookRelayKeepsAnEventThatItCannotTell(t *testing.T) {
	r := newCodexRelay(t, map[string]any{"excludePaths": []string{"/private"}})
	path := r.write(codexFile, rolloutMeta(codexSession))
	old := codexLookBudget
	codexLookBudget = 0
	t.Cleanup(func() { codexLookBudget = old })
	r.hook(command(codexSession, path, "/work", "PRINTED", nil))
	if n := r.count("POST " + hookEventsPath); n != 0 {
		t.Errorf("%d events are sent", n)
	}
	if got := r.stored(codexSession, ""); got != rolloutMeta(codexSession) {
		t.Errorf("stored = %q", got)
	}
	if lines := fileLines(t, r.logPath); len(lines) != 1 || !strings.Contains(lines[0], "hook event buffered in WAL: it cannot be told whether") {
		t.Errorf("hook.log = %q, want one line", lines)
	}
	walPath := filepath.Join(r.configDir, "events.wal")
	if left := fileLines(t, walPath); len(left) != 1 || !strings.Contains(left[0], "PRINTED") {
		t.Errorf("events.wal = %q", left)
	}
	codexLookBudget = old
	r.hook(command(codexSession, path, "/work", "next", nil))
	if sent := strings.Join(r.bodies, ""); strings.Count(sent, `"next"`) != 1 || strings.Count(sent, `"PRINTED"`) != 1 {
		t.Errorf("sent = %q, want the next event and the one that waited", sent)
	}
	if left := fileLines(t, walPath); len(left) != 0 {
		t.Errorf("events.wal = %q", left)
	}

	codexLookBudget = 0
	r.hook(command(codexSession, path, "/work", "WAITS", nil))
	codexLookBudget = old
	r.hook(command(codexSession, path, "/private", "next", nil))
	if left := fileLines(t, walPath); len(left) != 0 || len(r.writes()) != 0 {
		t.Errorf("events.wal = %q, requests = %q; want the event dropped", left, r.writes())
	}
}

// So does one that names a file in a folder that cannot be read, or in one that is
// away.
func TestHookRelayKeepsAnEventWhoseFileItCannotReach(t *testing.T) {
	for name, close := range map[string]func(day, root string) (open func() error, err error){
		"unreadable": func(day, _ string) (func() error, error) {
			return func() error { return os.Chmod(day, 0o700) }, os.Chmod(day, 0)
		},
		"away": func(_, root string) (func() error, error) {
			return func() error { return os.Rename(root+".away", root) }, os.Rename(root, root+".away")
		},
	} {
		t.Run(name, func(t *testing.T) {
			if os.Geteuid() == 0 {
				t.Skip("root reads every folder")
			}
			r := newCodexRelay(t, map[string]any{"excludePaths": []string{"/private"}})
			path := r.write(codexFile, strings.ReplaceAll(rolloutMeta(codexSession), "/work", "/private"))
			open, err := close(filepath.Dir(path), r.root)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = open() })
			r.hook(command(codexSession, path, "/work", "PRINTED", nil))
			walPath := filepath.Join(r.configDir, "events.wal")
			if left := fileLines(t, walPath); r.count("POST "+hookEventsPath) != 0 || len(left) != 1 {
				t.Errorf("requests = %q, events.wal = %q; want the event to wait", r.requests, left)
			}
			if err := open(); err != nil {
				t.Fatal(err)
			}
			r.hook(command(codexSession, path, "/work", "next", nil))
			if left := fileLines(t, walPath); len(r.writes()) != 0 || len(left) != 0 {
				t.Errorf("requests = %q, events.wal = %q; want nothing", r.writes(), left)
			}
		})
	}
}

// The end of a session can have to wait too. Its trace goes out all the same,
// unless the run finds that the session was in an excluded folder.
func TestHookRelaySendsTheTraceOfAnEndThatWaits(t *testing.T) {
	for _, excluded := range []bool{false, true} {
		t.Run(fmt.Sprintf("excluded %v", excluded), func(t *testing.T) {
			sent := 0
			collector := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { sent++ }))
			defer collector.Close()
			r := newCodexRelay(t, map[string]any{"excludePaths": []string{"/private"}, "otelEndpoint": collector.URL})
			path := r.write(codexFile, rolloutMeta(codexSession))
			r.hook(command(codexSession, path, "/work", "PRINTED", nil))
			if excluded {
				appendText(t, path, strings.ReplaceAll(codextest.SecretLines["workdir"], "/secret", "/private"))
			}
			old := codexLookBudget
			codexLookBudget = 0
			t.Cleanup(func() { codexLookBudget = old })
			end, _ := json.Marshal(map[string]any{"hook_event_name": "SessionEnd", "session_id": codexSession, "transcript_path": path, "cwd": "/work"})
			r.hook(string(end))
			if want := map[bool]int{false: 1, true: 0}[excluded]; sent != want {
				t.Errorf("%d traces are sent, want %d", sent, want)
			}
		})
	}
}

// The report of `context prime` and a limits sample go by the same rule as the
// hook events.
func TestNothingThatCluedWritesOfAnExcludedSessionIsSent(t *testing.T) {
	r := newCodexRelay(t, map[string]any{"excludePaths": []string{"/private"}})
	r.hook(command(codexSession, "", "/private", "PRINTED", nil))
	r.answers(func(w http.ResponseWriter, req *http.Request) bool {
		if req.URL.Path != "/api/v1/whoami" {
			return false
		}
		auth.WhoamiHandler("test").ServeHTTP(w, req)
		return true
	}, false)
	app := New()
	defer app.close()
	app.sess.configPath = r.configPath
	report := func(id string) (writes []string) {
		t.Helper()
		r.mu.Lock()
		r.requests = nil
		r.mu.Unlock()
		if err := app.postSnapshot(context.Background(), "/work", prime.Result{SessionID: id}); err != nil {
			t.Error(err)
		}
		return r.writes()
	}
	t.Setenv("CLAUDE_SESSION_ID", "")
	if got := report("another"); len(got) == 0 {
		t.Error("the report of another session is not sent")
	}
	if got := report(codexSession); len(got) != 0 {
		t.Errorf("writes = %q", got)
	}

	cfg := app.sessionConfig()
	st, notes := memsession.New(), &problems{}
	svc, _ := relayService(cfg, r.configDir, st, notes)
	in := limits.Input{SessionID: codexSession, Cwd: "/work", ContextWindow: map[string]any{"used_percentage": 10.0}}
	if err := relaySample(context.Background(), svc, t.TempDir(), in, time.Now()); err != nil || notes.String() != "" {
		t.Errorf("sample: %v, notes %q", err, notes)
	}
	if evs, _ := st.Unenriched(context.Background(), "hook_events", "none", 10); len(evs) != 0 {
		t.Errorf("stored = %v", evs)
	}
}

// A server that does not get the lines in time still gets the event, and the
// events that waited.
func TestHookRelayLeavesTimeBesideTheRollouts(t *testing.T) {
	c := newCodexRelay(t, nil)
	path := c.write(codexFile, rolloutMeta(codexSession))
	event := codexEvent(codexSession, path)
	c.hook(event)
	walPath := filepath.Join(c.configDir, "events.wal")
	buffered := `{"hook_event_name":"PreToolUse","session_id":"` + codexSession + `","created_at":"2026-01-02T03:04:05Z"}` + "\n"
	if err := os.WriteFile(walPath, []byte(buffered), 0o600); err != nil {
		t.Fatal(err)
	}
	c.answers(func(_ http.ResponseWriter, r *http.Request) bool {
		if r.Method+r.URL.Path != "PUT"+linesPath {
			return false
		}
		select {
		case <-r.Context().Done():
		case <-time.After(10 * time.Second):
		}
		return true
	}, false)
	appendLine(t, path, strings.TrimSpace(codexSays("hello")))
	began := time.Now()
	c.hook(event)
	if took := time.Since(began); took > relayBudget+500*time.Millisecond {
		t.Errorf("the hook took %v", took)
	}
	if left := fileLines(t, walPath); len(left) != 0 {
		t.Errorf("events.wal still holds %d events", len(left))
	}
	if n := c.count("POST " + sessionapi.Prefix + "/hook-events"); n < 2 {
		t.Errorf("%d events were sent, want the hook's and the one that waited", n)
	}
	if lines := fileLines(t, c.logPath); len(lines) != 1 || !strings.Contains(lines[0], "the time was over before a line was sent") {
		t.Errorf("hook.log = %q, want a note", lines)
	}
	c.answers(nil, false)
	c.hook(event)
	if got, want := c.stored(codexSession, ""), rolloutMeta(codexSession)+codexSays("hello"); got != want {
		t.Errorf("stored = %q", got)
	}
}

// A line that needs longer than a hook has for the lines is sent all the same,
// and what comes after it too. The hook does its other work first.
func TestHookRelaySendsALineOfCodexThatNeedsLonger(t *testing.T) {
	c := newCodexRelay(t, nil)
	path := c.write(codexFile, rolloutMeta(codexSession))
	event := codexEvent(codexSession, path)
	c.hook(event)
	walPath := filepath.Join(c.configDir, "events.wal")
	buffered := `{"hook_event_name":"PreToolUse","session_id":"` + codexSession + `","created_at":"2026-01-02T03:04:05Z"}` + "\n"
	if err := os.WriteFile(walPath, []byte(buffered), 0o600); err != nil {
		t.Fatal(err)
	}
	var early []string // the events that waited when the line got through
	c.answers(func(_ http.ResponseWriter, r *http.Request) bool {
		if r.Method+r.URL.Path != "PUT"+linesPath {
			return false
		}
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		if bytes.Contains(body, []byte("HUGE")) {
			select {
			case <-r.Context().Done():
				return true
			case <-time.After(11 * time.Second): // longer than any other request may take
			}
			early = fileLines(t, walPath)
		}
		return false
	}, false)
	more := codexSays("HUGE"+strings.Repeat("x", 600<<10)) + codexSays("after it")
	appendLine(t, path, strings.TrimSpace(more))
	for range 3 {
		c.hook(event)
	}
	if got, want := c.stored(codexSession, ""), rolloutMeta(codexSession)+more; got != want {
		t.Errorf("%d bytes are stored, want %d", len(got), len(want))
	}
	if len(early) != 0 {
		t.Errorf("events.wal still held %d events", len(early))
	}
	if lines := fileLines(t, c.logPath); lines != nil {
		t.Errorf("hook.log = %q, want nothing", lines)
	}
}

// With codexCapture off nothing under the folder is looked at.
func TestHookRelayWithoutCodexCapture(t *testing.T) {
	c := newCodexRelay(t, map[string]any{"codexCapture": false})
	path := c.write(codexFile, rolloutMeta(codexSession))
	if err := os.Chmod(c.root, 0); err != nil { // a look at it would be noted
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(c.root, 0o700) })
	c.hook(codexEvent(codexSession, path))
	if c.count("PUT "+linesPath) != 0 || c.count("POST "+sessionapi.Prefix+"/hook-events") == 0 {
		t.Errorf("requests = %v", c.requests)
	}
	if lines := fileLines(t, c.logPath); lines != nil {
		t.Errorf("hook.log = %q, want nothing", lines)
	}
	if _, err := os.Stat(filepath.Join(c.configDir, catchupDirName)); err == nil {
		t.Error("there is a catch-up state")
	}
}
