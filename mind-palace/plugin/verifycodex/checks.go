//go:build unix

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

const (
	// primeStart begins each prime report.
	primeStart = "clued prime report for"
	// hookCount is how many events of Codex clued listens to.
	hookCount = 14
	// planFile is a plan the model tries to write by hand.
	planFile = "docs/plans/0001-abc-impl-by-hand.md"

	mainPrompt  = "clued check: the main session"
	shellOutput = "clued-check-shell-output"
	childOutput = "clued-check-subagent-output"
	mainReply   = "The main session is over."
)

// madeUpKey looks like a credential and is none.
var madeUpKey = "sk-" + "TESTFAKE" + strings.Repeat("0a", 10)

// checks are the checks in the order they run; the later ones read what the
// earlier ones left.
type checks struct {
	m *machine
	// main is the session that most checks look at, and files are the lines
	// that Codex wrote of it, by thread: its own and its subagent's.
	main    talk
	files   map[string][]string
	mainErr error
}

// trust: Codex itself says that it trusts each hook, and the row that clued
// wrote has the hash that Codex computes.
func (c *checks) trust() (string, error) {
	hooks, err := c.m.hooks()
	if err != nil {
		return "", err
	}
	config, err := os.ReadFile(c.m.config())
	if err != nil {
		return "", err
	}
	for _, h := range hooks {
		row := "[hooks.state." + strconv.Quote(h.Key) + "]\ntrusted_hash = " + strconv.Quote(h.CurrentHash) + "\n"
		if h.TrustStatus != "trusted" || !strings.Contains(string(config), row) {
			return "", fmt.Errorf("%s is %s, and its hash is %s for Codex", h.EventName, h.TrustStatus, h.CurrentHash)
		}
	}
	if len(hooks) != hookCount {
		return "", fmt.Errorf("Codex lists %d hooks, want %d", len(hooks), hookCount)
	}
	return fmt.Sprintf("%d hooks, each with the hash that Codex computes", len(hooks)), nil
}

// captureOff: the hook events of a session are stored, and nothing of its
// rollout.
func (c *checks) captureOff() (string, error) {
	t, err := c.m.talk([]item{shell("echo " + shellOutput)}, nil, "clued check: capture is off")
	if err != nil {
		return "", err
	}
	if err := c.m.waitForEvents(t.id, map[string]int{"SessionStart": 1, "SessionEnd": 1}); err != nil {
		return "", err
	}
	// The daemon looks at the files it follows every 2 seconds.
	time.Sleep(5 * time.Second)
	lines, err := c.m.lines(t.id, t.id)
	if err != nil {
		return "", err
	}
	record, err := c.m.session(t.id)
	if err != nil {
		return "", err
	}
	if len(lines) > 0 || record["rollout_files"] != nil {
		return "", fmt.Errorf("%d lines and the files %v are stored", len(lines), record["rollout_files"])
	}
	return "the session has its hook events, no line and no file", nil
}

// prime: the report is in the session's first request, and still once in its
// last one. This check runs the main session.
func (c *checks) prime() (string, error) {
	if c.mainErr = c.runMain(); c.mainErr != nil {
		return "", c.mainErr
	}
	first, last := strings.Count(c.main.requests[0].Body, primeStart), strings.Count(c.main.last(), primeStart)
	if first != 1 || last != 1 {
		return "", fmt.Errorf("it is %d times in the first request and %d times in the last", first, last)
	}
	return "it is in the first request, and still once in the last", nil
}

func (c *checks) runMain() (err error) {
	if err := c.m.writeConfig(true, false); err != nil {
		return err
	}
	c.main, err = c.m.talk([]item{
		shell("echo " + shellOutput),
		addFile("notes.txt", "a note"),
		addFile(planFile, "# By hand"),
		collaboration("spawn_agent", item{"task_name": "helper", "message": "Run one command.", "fork_turns": "all"}),
		collaboration("wait_agent", item{"timeout_ms": 30000}),
		text(mainReply),
	}, []item{
		shell("echo " + childOutput),
		text("The subagent is done."),
	}, "--subagents", mainPrompt)
	if err != nil {
		return err
	}
	c.files = map[string][]string{}
	for _, thread := range []string{c.main.id, c.main.child()} {
		if c.files[thread], err = c.m.rollout(thread); err != nil {
			return err
		}
	}
	return nil
}

// stored: the lines are the files', and each hook event that Codex sent is
// there once.
func (c *checks) stored() (string, error) {
	if c.mainErr != nil {
		return "", c.mainErr
	}
	for thread, lines := range c.files {
		if err := c.m.waitForLines(c.main.id, thread, lines); err != nil {
			return "", err
		}
	}
	want := map[string]int{
		"SessionStart": 1, "UserPromptSubmit": 1, "Stop": 1, "SessionEnd": 1, "SubagentStart": 1, "SubagentStop": 1,
		"PreModelRequest": len(c.main.requests), "PostModelRequest": len(c.main.requests),
		// Two commands, two patches and two calls about the subagent. The
		// refused patch has no PostToolUse.
		"PreToolUse": 6, "PostToolUse": 5,
	}
	if err := c.m.waitForEvents(c.main.id, want); err != nil {
		return "", err
	}
	got, err := c.m.events(c.main.id)
	if err != nil {
		return "", err
	}
	if !maps.Equal(got, want) {
		return "", fmt.Errorf("the hook events are %v, want %v", got, want)
	}
	if _, err := c.m.session(c.main.id); err != nil {
		return "", err
	}
	total := 0
	for _, n := range got {
		total += n
	}
	return fmt.Sprintf("%d hook events, %d lines and %d of the subagent, all of the agent codex",
		total, len(c.files[c.main.id]), len(c.files[c.main.child()])), nil
}

// decoded: a note is what the adapter did not expect, such as a new type.
func (c *checks) decoded() (string, error) {
	if c.mainErr != nil {
		return "", c.mainErr
	}
	n, types := 0, map[string]bool{}
	for thread, lines := range c.files {
		records, err := c.m.decodedLines(c.main.id, thread)
		if err != nil {
			return "", err
		}
		if len(records) != len(lines) {
			return "", fmt.Errorf("clued reads %d lines of the thread %s, and its file has %d", len(records), thread, len(lines))
		}
		for i, r := range records {
			if len(r.Notes) > 0 {
				return "", fmt.Errorf("line %d of the thread %s (%s): %s", i, thread, r.Native, strings.Join(r.Notes, "; "))
			}
			n++
			types[r.Native] = true
		}
	}
	return fmt.Sprintf("%d lines of %d types", n, len(types)), nil
}

// tokens are the totals that both sides count.
type tokens struct{ Input, Cached, Output int64 }

// usage compares `session usage` with the last total in Codex's own file.
func (c *checks) usage() (string, error) {
	if c.mainErr != nil {
		return "", c.mainErr
	}
	own, err := codexTotal(c.files[c.main.id])
	if err != nil {
		return "", err
	}
	// The enrichers run every 5 seconds.
	err = c.m.waitFor(20*time.Second, 2*time.Second, func() error {
		var answer struct {
			Total struct {
				Input  int64 `json:"input_tokens"`
				Write  int64 `json:"cache_creation_input_tokens"`
				Read   int64 `json:"cache_read_input_tokens"`
				Output int64 `json:"output_tokens"`
			}
		}
		if err := c.m.clued(&answer, "session", "usage", "--session", c.main.id); err != nil {
			return err
		}
		t := answer.Total
		if got := (tokens{t.Input + t.Write + t.Read, t.Read, t.Output}); got != own {
			return fmt.Errorf("clued has %+v, and Codex %+v", got, own)
		}
		return nil
	})
	return fmt.Sprintf("%d input tokens, %d of them cached, and %d output tokens", own.Input, own.Cached, own.Output), err
}

// codexTotal is the total of the last token_count of a rollout.
func codexTotal(lines []string) (t tokens, err error) {
	for _, l := range slices.Backward(lines) {
		var line struct {
			Payload struct {
				Type string
				Info *struct {
					Total struct {
						Input  int64 `json:"input_tokens"`
						Cached int64 `json:"cached_input_tokens"`
						Output int64 `json:"output_tokens"`
					} `json:"total_token_usage"`
				}
			}
		}
		if err := json.Unmarshal([]byte(l), &line); err != nil {
			return t, err
		}
		if p := line.Payload; p.Type == "token_count" && p.Info != nil {
			return tokens(p.Info.Total), nil
		}
	}
	return t, errors.New("Codex's file has no token_count")
}

// guard: the patch under docs/plans is refused, the model reads why, and the
// patch before it was made.
func (c *checks) guard() (string, error) {
	if c.mainErr != nil {
		return "", c.mainErr
	}
	if _, err := os.Stat(filepath.Join(c.m.repo(), "notes.txt")); err != nil {
		return "", fmt.Errorf("the allowed patch was not made: %w", err)
	}
	if _, err := os.Stat(filepath.Join(c.m.repo(), planFile)); !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("the plan's file is there (%v)", err)
	}
	if !strings.Contains(c.main.last(), "plan_create") {
		return "", errors.New("the model did not read the guard's reason, which names plan_create")
	}
	return "the file does not exist, and the model read the reason", nil
}

// restored: Codex forgets all its sessions, clued writes the main one back,
// and Codex goes on with it.
func (c *checks) restored() (string, error) {
	if c.mainErr != nil {
		return "", c.mainErr
	}
	files, _, err := c.m.forgetAndRestore(c.main.id)
	if err != nil {
		return "", err
	}
	for thread, want := range c.files {
		if !slices.Equal(files[thread], want) {
			return "", fmt.Errorf("the restored file of the thread %s is not the one that Codex wrote", thread)
		}
	}
	body, err := c.m.resume(c.main.id)
	if err != nil {
		return "", err
	}
	for _, earlier := range []string{mainPrompt, shellOutput, mainReply} {
		if !strings.Contains(body, earlier) {
			return "", fmt.Errorf("the model does not see %q of the earlier conversation", earlier)
		}
	}
	return fmt.Sprintf("%d files as Codex wrote them, the model sees the earlier conversation, and the new lines are stored", len(files)), nil
}

// masked: with redactAtCapture on, a made-up credential is in Codex's file and
// not in the store. Codex goes on with the masked file.
func (c *checks) masked() (string, error) {
	if err := c.m.writeConfig(true, true); err != nil {
		return "", err
	}
	t, err := c.m.talk([]item{shell("echo " + madeUpKey), text("I ran it.")}, nil, "clued check: the key is "+madeUpKey)
	if err != nil {
		return "", err
	}
	written, err := c.m.rollout(t.id)
	if err != nil {
		return "", err
	}
	if !strings.Contains(strings.Join(written, "\n"), madeUpKey) {
		return "", errors.New("Codex's own file does not have the credential")
	}
	const mark = "[REDACTED:api-key]"
	masked := make([]string, len(written))
	for i, l := range written {
		masked[i] = strings.ReplaceAll(l, madeUpKey, mark)
	}
	if err := c.m.waitForLines(t.id, t.id, masked); err != nil {
		return "", err
	}
	if err := c.m.waitForEvents(t.id, map[string]int{"SessionStart": 1, "SessionEnd": 1}); err != nil {
		return "", err
	}
	for _, collection := range []string{"sessions", "hook_events", "transcript_lines"} {
		docs, err := find[bson.M](c.m, collection, bson.M{"session_id": t.id}, "_id")
		if err != nil {
			return "", err
		}
		if strings.Contains(fmt.Sprint(docs), madeUpKey) {
			return "", fmt.Errorf("the credential is in %s", collection)
		}
	}
	files, notice, err := c.m.forgetAndRestore(t.id)
	if err != nil {
		return "", err
	}
	if !slices.Equal(files[t.id], masked) || notice == "" {
		return "", fmt.Errorf("the restored file is not the masked one, or there is no notice (%q)", notice)
	}
	body, err := c.m.resume(t.id)
	if err != nil {
		return "", err
	}
	if n := strings.Count(body, mark); n < 2 || strings.Contains(body, madeUpKey) {
		return "", fmt.Errorf("the model sees %d marks, want those of the prompt and the output", n)
	}
	return "Codex goes on without a complaint, and the model reads " + mark + " in place of the credential", nil
}

var patchVersion = regexp.MustCompile(`\d+$`)

// upgraded: Codex installs the next version of the plugin and removes the old
// one, whose folder the launcher names. The next session starts clued's MCP
// server, which puts the name right. That session's first hooks can come
// before it, so only its lines are asked for; the second one has every event.
func (c *checks) upgraded() (string, error) {
	version, err := c.m.version()
	if err != nil {
		return "", err
	}
	old := c.m.pluginRoot(version)
	next := patchVersion.ReplaceAllStringFunc(version, func(n string) string {
		i, _ := strconv.Atoi(n) // digits
		return strconv.Itoa(i + 1)
	})
	if err := c.m.setVersion(next); err != nil {
		return "", err
	}
	root, err := c.m.addPlugin(next)
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(old); !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("Codex left the folder of the old version (%v)", err)
	}
	if err := c.m.addServer(root); err != nil {
		return "", err
	}
	var early int
	for i, prompt := range []string{"clued check: the first session after the upgrade", "clued check: the second one"} {
		t, err := c.m.talk([]item{shell("echo " + shellOutput)}, nil, prompt)
		if err != nil {
			return "", err
		}
		lines, err := c.m.rollout(t.id)
		if err != nil {
			return "", err
		}
		if err := c.m.waitForLines(t.id, t.id, lines); err != nil {
			return "", err
		}
		if i == 0 {
			got, err := c.m.events(t.id)
			if err != nil {
				return "", err
			}
			for _, n := range got {
				early += n
			}
			continue
		}
		if err := c.m.waitForEvents(t.id, map[string]int{
			"SessionStart": 1, "UserPromptSubmit": 1, "PreModelRequest": 2, "PostModelRequest": 2,
			"PreToolUse": 1, "PostToolUse": 1, "Stop": 1, "SessionEnd": 1,
		}); err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("%s to %s; the first session has all lines and %d hook events, the second one all of both", version, next, early), nil
}

// untrusted: with the trust rows gone, no hook of a session runs. The daemon
// stores its lines and lists it a minute later, and `hook check` and
// check-setup name the entries.
func (c *checks) untrusted() (string, error) {
	if err := c.m.removeTrust(); err != nil {
		return "", err
	}
	t, err := c.m.talk(nil, nil, "clued check: no trust")
	if err != nil {
		return "", err
	}
	if strings.Contains(t.last(), primeStart) {
		return "", errors.New("the prime report reached the model")
	}
	var check struct {
		Entries []struct{ Event, State string }
	}
	if err := c.m.clued(&check, "hook", "check", "--agent", "codex"); err != nil {
		return "", err
	}
	for _, e := range check.Entries {
		if e.State != "untrusted" {
			return "", fmt.Errorf("hook check says that %s is %s", e.Event, e.State)
		}
	}
	if len(check.Entries) != hookCount {
		return "", fmt.Errorf("hook check lists %d entries, want %d", len(check.Entries), hookCount)
	}
	out, err := c.m.run(c.m.data("bin/clued-hook"), "check-setup")
	if err != nil {
		return "", err
	}
	if !strings.Contains(out, "clued: Codex hooks: SessionStart untrusted") {
		return "", fmt.Errorf("check-setup says nothing of the hooks: %.300s", out)
	}
	err = c.m.waitFor(90*time.Second, 2*time.Second, func() error {
		var status struct {
			Codex struct {
				Missing []string `json:"hooks_missing"`
			}
		}
		if err := c.m.clued(&status, "session", "status"); err != nil {
			return err
		}
		if !slices.Equal(status.Codex.Missing, []string{t.id}) {
			return fmt.Errorf("session status lists %v, want the session %s", status.Codex.Missing, t.id)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	got, err := c.m.events(t.id)
	if err != nil {
		return "", err
	}
	if len(got) > 0 {
		return "", fmt.Errorf("hook events are stored: %v", got)
	}
	return "hook check, check-setup and session status name them", nil
}

// network: the stand-in is also the proxy of Codex and clued.
func (c *checks) network() (string, error) {
	others := c.m.model.otherAddresses()
	slices.Sort(others)
	if others = slices.Compact(others); len(others) > 0 {
		return "", fmt.Errorf("the proxy was asked for %s", strings.Join(others, ", "))
	}
	return "the proxy got no request", nil
}

// session is the record of a session, which must be one of the agent codex.
func (m *machine) session(id string) (session.Doc, error) {
	docs, err := find[session.Doc](m, "sessions", bson.M{"session_id": id}, "_id")
	if err != nil {
		return nil, err
	}
	if len(docs) != 1 || docs[0]["agent"] != session.AgentCodex {
		return nil, fmt.Errorf("the session %s is not one record of the agent codex: %d records", id, len(docs))
	}
	return docs[0], nil
}

// waitForLines waits until the store has the lines of a thread, and nothing
// else of it.
func (m *machine) waitForLines(sessionID, thread string, want []string) error {
	return m.waitFor(20*time.Second, 200*time.Millisecond, func() error {
		got, err := m.lines(sessionID, thread)
		if err != nil {
			return err
		}
		if len(got) != len(want) {
			return fmt.Errorf("%d lines of the thread %s are stored, and its file has %d", len(got), thread, len(want))
		}
		for i, l := range got {
			if l.Seq != i || l.Agent != session.AgentCodex || l.Original != want[i] {
				return fmt.Errorf("line %d of the thread %s (seq %d, agent %q) is not the file's", i, thread, l.Seq, l.Agent)
			}
		}
		return nil
	})
}

// waitForEvents waits until at least the wanted hook events are stored.
func (m *machine) waitForEvents(sessionID string, want map[string]int) error {
	return m.waitFor(20*time.Second, 200*time.Millisecond, func() error {
		got, err := m.events(sessionID)
		if err != nil {
			return err
		}
		for name, n := range want {
			if got[name] < n {
				return fmt.Errorf("%d %s events of %s are stored, want %d; all are %v", got[name], name, sessionID, n, got)
			}
		}
		return nil
	})
}

// forgetAndRestore empties Codex's folder of all but its settings, restores a
// session with clued and returns its files by thread, and clued's notice.
func (m *machine) forgetAndRestore(id string) (files map[string][]string, notice string, err error) {
	entries, err := os.ReadDir(m.codexHome())
	if err != nil {
		return nil, "", err
	}
	for _, e := range entries {
		if slices.Contains([]string{"config.toml", "hooks.json", "plugins"}, e.Name()) {
			continue
		}
		if err := os.RemoveAll(filepath.Join(m.codexHome(), e.Name())); err != nil {
			return nil, "", err
		}
	}
	var answer struct {
		Files []struct {
			Thread string `json:"thread_id"`
		}
		Resume string `json:"resume_command"`
		Notice string
	}
	if err := m.clued(&answer, "session", "restore", id); err != nil {
		return nil, "", err
	}
	if want := "codex resume " + id; answer.Resume != want {
		return nil, "", fmt.Errorf("the resume command is %q, want %q", answer.Resume, want)
	}
	files = map[string][]string{}
	for _, f := range answer.Files {
		if files[f.Thread], err = m.rollout(f.Thread); err != nil {
			return nil, "", err
		}
	}
	return files, answer.Notice, nil
}

// resume goes on with a session, waits until its longer file is stored and
// returns what the model was asked.
func (m *machine) resume(id string) (body string, err error) {
	t, err := m.talk([]item{text("It goes on.")}, nil, "resume", id, "clued check: go on")
	if err != nil {
		return "", err
	}
	if t.id != id {
		return "", fmt.Errorf("Codex went on with the session %s, not %s", t.id, id)
	}
	lines, err := m.rollout(id)
	if err != nil {
		return "", err
	}
	return t.requests[0].Body, m.waitForLines(id, id, lines)
}
