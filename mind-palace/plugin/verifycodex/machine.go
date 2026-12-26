//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline"
	_ "github.com/robbiebyrd/clued/mind-palace/session/agents/codex" // the adapter
	"github.com/robbiebyrd/clued/mind-palace/session/mongosession"
)

// machine is the scratch home folder with Codex, clued and a repository in it.
type machine struct {
	ctx      context.Context // over when the run is stopped
	codex    string          // the Codex program
	market   string          // a copy of the checkout, which Codex installs clued from
	binary   string          // mind-palace, built from the checkout
	home     string
	mongoURL string
	db       *mongo.Database
	model    *model
	// port and otlpPort are the daemon's.
	port, otlpPort int
	runs           int
}

func (m *machine) data(name string) string {
	return filepath.Join(m.home, ".claude/plugins/data/clued", name)
}
func (m *machine) codexHome() string { return filepath.Join(m.home, ".codex") }
func (m *machine) config() string    { return filepath.Join(m.codexHome(), "config.toml") }
func (m *machine) bin() string       { return filepath.Join(m.home, "bin") }
func (m *machine) repo() string      { return filepath.Join(m.home, "repo") }

// env is the whole environment of every program that is run. No name of a
// clued setting is in it, so the config file alone decides. The proxy is the
// stand-in, which refuses, and so is the address of clued's releases.
func (m *machine) env() []string {
	proxy := "http://" + m.model.addr
	return []string{
		"HOME=" + m.home, "CODEX_HOME=" + m.codexHome(),
		"PATH=" + m.bin() + ":" + os.Getenv("PATH"),
		"SHELL=/bin/bash", "LANG=C.UTF-8", "TZ=UTC",
		"CLUED_RELEASE_URL=" + proxy + "/no-release", "CLUED_OTLP_TRUST=off",
		"HTTPS_PROXY=" + proxy, "HTTP_PROXY=" + proxy, "ALL_PROXY=" + proxy,
		"https_proxy=" + proxy, "http_proxy=" + proxy, "all_proxy=" + proxy,
		"NO_PROXY=127.0.0.1", "no_proxy=127.0.0.1",
	}
}

// command is a program in the repository. It gets a process group of its own,
// which is killed as a whole when ctx is over.
func (m *machine) command(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir, cmd.Env, cmd.WaitDelay = m.repo(), m.env(), 5*time.Second
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	return cmd
}

// run runs a program in the repository, with nothing on stdin, and returns
// what it printed. Both outputs are kept in the folder logs too.
func (m *machine) run(name string, args ...string) (stdout string, err error) {
	ctx, cancel := context.WithTimeout(m.ctx, 90*time.Second)
	defer cancel()
	cmd := m.command(ctx, name, args...)
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	err = cmd.Run()
	m.runs++
	log := fmt.Sprintf("$ %s %s\n%s\n--- stderr\n%s\n", name, strings.Join(args, " "), out.String(), errs.String())
	if e := os.WriteFile(filepath.Join(m.home, "logs", fmt.Sprintf("%02d.txt", m.runs)), []byte(log), 0o600); e != nil {
		return "", e
	}
	if err != nil {
		all := strings.TrimSpace(errs.String() + out.String())
		return out.String(), fmt.Errorf("%s %s: %w: %s", filepath.Base(name), strings.Join(args[:min(2, len(args))], " "), err, all[max(0, len(all)-400):])
	}
	return out.String(), nil
}

// clued runs mind-palace through the hook launcher, as Codex's hooks do, and
// reads its result.
func (m *machine) clued(result any, args ...string) error {
	out, err := m.run(m.data("bin/clued-hook"), args...)
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(out), &struct{ Result any }{result})
}

type hook struct{ Key, EventName, CurrentHash, TrustStatus string }

// hooks asks Codex's app server for the hooks it knows, as its /hooks shows
// them.
func (m *machine) hooks() ([]hook, error) {
	ctx, cancel := context.WithTimeout(m.ctx, 30*time.Second)
	defer cancel()
	cmd := m.command(ctx, m.codex, "app-server")
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	defer func() {
		_ = in.Close() // ends the server
		_ = cmd.Wait()
	}()
	fmt.Fprintf(in, `{"id":1,"method":"initialize","params":{"clientInfo":{"name":"clued-check","version":"1"}}}
{"method":"initialized"}
{"id":2,"method":"hooks/list","params":{"cwds":[%s]}}
`, quoted(m.repo()))
	for dec := json.NewDecoder(out); ; {
		var answer struct {
			ID     any
			Error  any
			Result struct {
				Data []struct{ Hooks []hook }
			}
		}
		if err := dec.Decode(&answer); err != nil {
			return nil, fmt.Errorf("codex app-server: %w", err)
		}
		if answer.ID != 2.0 {
			continue
		}
		if answer.Error != nil || len(answer.Result.Data) != 1 {
			return nil, fmt.Errorf("hooks/list answered %+v", answer)
		}
		return answer.Result.Data[0].Hooks, nil
	}
}

// writeConfig writes clued's config file. A running daemon keeps the settings
// it was started with, so it is stopped: the next session of Codex starts it.
func (m *machine) writeConfig(capture, redact bool) error {
	cfg := map[string]any{
		"mongoUrl": m.mongoURL, "dbName": m.db.Name(), "port": m.port, "otlpPort": m.otlpPort,
		"redactAtCapture": redact, "memory": map[string]any{"engine": "off"},
	}
	if capture { // off is the default
		cfg["codexCapture"] = true
	}
	b, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	if err := m.stopDaemon(); err != nil {
		return err
	}
	return os.WriteFile(m.data("config.json"), b, 0o600)
}

func (m *machine) stopDaemon() error {
	b, err := os.ReadFile(m.data("daemon.pid"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	first, _, _ := strings.Cut(string(b), "\n")
	pid, err := strconv.Atoi(first)
	if err != nil || pid <= 1 {
		return fmt.Errorf("daemon.pid holds %q", first)
	}
	// The number may be another program's by now. The daemon's own command
	// names its binary, which is in the scratch home folder.
	if out, _ := exec.Command("ps", "-ww", "-o", "command=", "-p", first).Output(); !strings.Contains(string(out), m.home) {
		return nil
	}
	_ = syscall.Kill(pid, syscall.SIGTERM)
	for range 100 {
		if syscall.Kill(pid, 0) != nil {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return errors.New("the daemon did not stop")
}

// installBinary puts the binary where the shim keeps that of a release, so
// nothing is downloaded.
func (m *machine) installBinary(version string) error {
	dir := m.data("bin/releases/v" + version)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := os.ReadFile(m.binary)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "mind-palace"), b, 0o700)
}

var versionLine = regexp.MustCompile(`"version": "([^"]+)"`)

// version is that of the plugin in the marketplace.
func (m *machine) version() (string, error) {
	b, err := os.ReadFile(filepath.Join(m.market, "plugin.json"))
	if err != nil {
		return "", err
	}
	found := versionLine.FindSubmatch(b)
	if found == nil {
		return "", errors.New("plugin.json names no version")
	}
	return string(found[1]), nil
}

// setVersion makes the marketplace offer another version of the plugin.
func (m *machine) setVersion(version string) error {
	for _, name := range []string{"plugin.json", ".claude-plugin/plugin.json", ".claude-plugin/marketplace.json"} {
		path := filepath.Join(m.market, name)
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		b = versionLine.ReplaceAll(b, []byte(`"version": "`+version+`"`))
		if err := os.WriteFile(path, b, 0o600); err != nil {
			return err
		}
	}
	return nil
}

// pluginRoot is where Codex puts a version of the plugin.
func (m *machine) pluginRoot(version string) string {
	return filepath.Join(m.codexHome(), "plugins/cache/clued/clued", version)
}

// addPlugin has Codex install the plugin of the marketplace and returns the
// folder. Only this command has Codex's plugins on: with them on, a session
// fetches OpenAI's own marketplace.
func (m *machine) addPlugin(version string) (string, error) {
	if err := m.installBinary(version); err != nil {
		return "", err
	}
	if _, err := m.run(m.codex, "plugin", "add", "--enable", "plugins", "clued@clued"); err != nil {
		return "", err
	}
	root := m.pluginRoot(version)
	_, err := os.Stat(filepath.Join(root, "hooks/register-hooks"))
	return root, err
}

// addServer registers clued's MCP server in Codex's config.toml, to start as
// Codex starts that of an installed plugin: in the plugin's folder, which
// PLUGIN_ROOT names.
func (m *machine) addServer(root string) error {
	b, err := os.ReadFile(m.config())
	if err != nil {
		return err
	}
	b = fmt.Appendf(b, "\n[mcp_servers.clued]\ncommand = %q\nargs = [\"session\", \"mcp\"]\ncwd = %q\nenv = { PLUGIN_ROOT = %q }\n",
		"./scripts/clued", root, root)
	return os.WriteFile(m.config(), b, 0o600)
}

// removeTrust takes the trust of every hook out of Codex's config.toml.
func (m *machine) removeTrust() error {
	b, err := os.ReadFile(m.config())
	if err != nil {
		return err
	}
	return os.WriteFile(m.config(), trustRow.ReplaceAll(b, nil), 0o600)
}

var trustRow = regexp.MustCompile(`(?m)^\[hooks\.state\..*\]\ntrusted_hash = .*\n`)

// talk is one run of `codex exec`: the session and what the model was asked.
type talk struct {
	id       string
	requests []request
}

// child is the thread of the session's subagent.
func (t talk) child() string {
	for _, r := range t.requests {
		if !r.root() {
			return r.Thread
		}
	}
	return ""
}

// last is the last request of the session's own thread.
func (t talk) last() string {
	for i := len(t.requests) - 1; i >= 0; i-- {
		if t.requests[i].root() {
			return t.requests[i].Body
		}
	}
	return ""
}

// talk runs `codex exec` with the arguments, and the model answers from the
// two lists. No flag touches the trust of hooks.
func (m *machine) talk(root, child []item, args ...string) (talk, error) {
	m.model.script(root, child)
	_, err := m.run(m.codex, append([]string{"exec"}, args...)...)
	t := talk{requests: m.model.got()}
	if len(t.requests) > 0 {
		t.id = t.requests[0].Session
	}
	if err == nil && t.id == "" {
		err = errors.New("codex exec asked the model nothing")
	}
	return t, err
}

// rollout is the lines of the file that Codex keeps of a thread.
func (m *machine) rollout(thread string) (lines []string, err error) {
	found, err := filepath.Glob(filepath.Join(m.codexHome(), "sessions/*/*/*/rollout-*-"+thread+".jsonl"))
	if err != nil {
		return nil, err
	}
	if thread == "" || len(found) != 1 {
		return nil, fmt.Errorf("Codex has %d files of the thread %q", len(found), thread)
	}
	b, err := os.ReadFile(found[0])
	if err != nil {
		return nil, err
	}
	return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n"), nil
}

// storedLine is a line in the store.
type storedLine struct {
	Seq      int    `bson:"seq"`
	Agent    string `bson:"agent"`
	Original string `bson:"original"`
}

// find reads the documents of a collection that have the values of filter.
func find[T any](m *machine, collection string, filter bson.M, sort string) (docs []T, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cur, err := m.db.Collection(collection).Find(ctx, filter, options.Find().SetSort(bson.D{{Key: sort, Value: 1}}))
	if err != nil {
		return nil, err
	}
	return docs, cur.All(ctx, &docs)
}

// lines is what is stored of a thread: of the session itself, or of the
// subagent when thread is another.
func (m *machine) lines(sessionID, thread string) ([]storedLine, error) {
	if thread == sessionID {
		return find[storedLine](m, "transcript_lines", bson.M{"session_id": sessionID}, "seq")
	}
	return find[storedLine](m, "subagent_lines", bson.M{"session_id": sessionID, "subagent_id": thread}, "seq")
}

// decodedLines is what clued itself reads of a thread.
func (m *machine) decodedLines(sessionID, thread string) (records []agentline.Record, err error) {
	ctx, cancel := context.WithTimeout(m.ctx, 10*time.Second)
	defer cancel()
	store := mongosession.New(session.Config{MongoURL: m.mongoURL, DBName: m.db.Name()})
	if err := store.Connect(ctx); err != nil {
		return nil, err
	}
	defer func() { _ = store.Close(ctx) }()
	var docs []session.Doc
	if thread == sessionID {
		docs, err = store.TranscriptLines(ctx, session.LineQuery{SessionID: sessionID, Limit: 10000})
	} else {
		var record session.Doc
		if record, err = m.session(sessionID); err != nil {
			return nil, err
		}
		account, _ := record.String("account_id")
		docs, err = store.SubagentLines(ctx, account, sessionID, thread)
	}
	for i, d := range docs {
		agent, _ := d.String("agent")
		records = append(records, agentline.Decode(agent, i, d["line"]))
	}
	return records, err
}

// events counts the hook events of a session that Codex sent, by name.
func (m *machine) events(sessionID string) (map[string]int, error) {
	docs, err := find[session.Doc](m, "hook_events", bson.M{"session_id": sessionID, "clued_agent": session.AgentCodex}, "_id")
	count := map[string]int{}
	for _, d := range docs {
		name, _ := d.String("hook_event_name")
		count[name]++
	}
	return count, err
}

// waitFor calls try until it has no error, and returns its last one when the
// time is over.
func (m *machine) waitFor(limit, every time.Duration, try func() error) error {
	for end := time.Now().Add(limit); ; time.Sleep(every) {
		err := try()
		if err == nil || time.Now().After(end) || m.ctx.Err() != nil {
			return err
		}
	}
}

func freePort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port, nil
}

// connect waits for MongoDB, which may just have been started.
func (m *machine) connect(name string) error {
	client, err := mongo.Connect(options.Client().ApplyURI(m.mongoURL).SetServerSelectionTimeout(2 * time.Second))
	if err != nil {
		return err
	}
	m.db = client.Database(name)
	return m.waitFor(60*time.Second, 200*time.Millisecond, func() error {
		ctx, cancel := context.WithTimeout(m.ctx, 3*time.Second)
		defer cancel()
		return client.Ping(ctx, nil)
	})
}
