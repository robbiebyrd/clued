//go:build unix

// Command verifycodex checks clued end to end with the real Codex program.
// scripts/verify-codex.sh builds and runs it; its header says what is checked.
//
// It makes a scratch home folder with Codex, clued and a repository, and
// stands in for the model itself (model.go), so Codex needs no login. It
// prints one line for each check and exits 1 when one failed.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

func main() {
	m := &machine{}
	flag.StringVar(&m.codex, "codex", "", "the Codex program (absolute)")
	flag.StringVar(&m.market, "market", "", "a copy of the clued checkout, which is changed")
	flag.StringVar(&m.binary, "binary", "", "mind-palace, built from the checkout")
	flag.StringVar(&m.home, "home", "", "an empty folder that becomes the home folder, with a short path")
	flag.StringVar(&m.mongoURL, "mongo", "", "the address of a MongoDB")
	flag.Parse()
	var stop context.CancelFunc
	m.ctx, stop = signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	failed, err := verify(m)
	if err != nil {
		fmt.Fprintln(os.Stderr, "verify-codex:", err)
		os.Exit(2)
	}
	if failed > 0 {
		os.Exit(1)
	}
}

// verify runs every check and returns how many failed. The error is for a
// machine that could not be set up.
func verify(m *machine) (failed int, err error) {
	if err := m.connect(fmt.Sprintf("clued_verify_codex_%d", time.Now().UnixNano())); err != nil {
		return 0, fmt.Errorf("MongoDB: %w", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = m.stopDaemon()
		_ = m.db.Drop(ctx)
		_ = m.db.Client().Disconnect(ctx)
	}()
	if m.model, err = startModel(); err != nil {
		return 0, err
	}
	defer m.model.Close()
	if err := m.setUp(); err != nil {
		return 0, err
	}

	c := checks{m: m}
	for _, step := range []struct {
		name  string
		check func() (string, error)
	}{
		{"Codex trusts the hooks that register-hooks --codex installed", c.trust},
		{"codexCapture off stores nothing of a rollout", c.captureOff},
		{"the prime report reaches the model once", c.prime},
		{"hook events and lines are stored as Codex sent and wrote them", c.stored},
		{"every stored line decodes without a note", c.decoded},
		{"the stored usage is Codex's own", c.usage},
		{"the write guard refuses a patch under docs/plans", c.guard},
		{"a restored session goes on in an empty Codex", c.restored},
		{"a masked session is restored and goes on", c.masked},
		{"sessions are captured after a plugin upgrade", c.upgraded},
		{"without trust Codex skips the hooks, and clued says so", c.untrusted},
		{"Codex and clued asked for no other address than the model's", c.network},
	} {
		detail, err := step.check()
		if m.ctx.Err() != nil {
			return failed, errors.New("stopped")
		}
		if err != nil {
			failed++
			// One line, also when a program printed more.
			fmt.Printf("FAILED  %s: %s\n", step.name, strings.Join(strings.Fields(err.Error()), " "))
			continue
		}
		fmt.Printf("ok      %s: %s\n", step.name, detail)
	}
	return failed, nil
}

// codexConfig is Codex's config.toml: the stand-in is the model, and all that
// reaches the internet or outlives the run is off. The model's commands are
// this program's own, so they need no sandbox.
const codexConfig = `model = "gpt-6-luna"
model_provider = "stand-in"
approval_policy = "never"
sandbox_mode = "danger-full-access"
web_search = "disabled"
check_for_update_on_startup = false

[model_providers.stand-in]
name = "stand-in"
base_url = "http://%s/v1"
wire_api = "responses"
request_max_retries = 0
stream_max_retries = 0

[analytics]
enabled = false

[feedback]
enabled = false

[features]
apps = false
daemon_auto_start = false
daemon_updates = false
enable_request_compression = false
plugins = false
remote_plugin = false
`

// setUp makes the home folder and installs clued in it, as docs/other-agents.md
// tells a user of Codex: the plugin from the marketplace, then the hooks.
func (m *machine) setUp() (err error) {
	for _, dir := range []string{m.data(""), m.bin(), m.codexHome(), filepath.Join(m.home, "logs"), m.repo()} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	if err := os.Symlink(m.codex, filepath.Join(m.bin(), "codex")); err != nil {
		return err
	}
	m.codex = filepath.Join(m.bin(), "codex")
	if m.port, err = freePort(); err != nil {
		return err
	}
	if m.otlpPort, err = freePort(); err != nil {
		return err
	}
	if err := os.WriteFile(m.config(), fmt.Appendf(nil, codexConfig, m.model.addr), 0o600); err != nil {
		return err
	}
	if _, err := m.run("git", "init", "-q"); err != nil {
		return err
	}
	if err := m.writeConfig(false, false); err != nil {
		return err
	}
	if _, err := m.run(m.codex, "plugin", "marketplace", "add", m.market); err != nil {
		return err
	}
	version, err := m.version()
	if err != nil {
		return err
	}
	root, err := m.addPlugin(version)
	if err != nil {
		return err
	}
	_, err = m.run(filepath.Join(root, "hooks/register-hooks"), "--codex")
	return err
}
