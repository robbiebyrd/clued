package remotesession

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/remote"
)

// agentStateFile is the file under a writer's state directory that records,
// per server URL, whether the server stores a session's agent.
func agentStateFile(dir, serverURL string) string {
	sum := sha256.Sum256([]byte(serverURL))
	return filepath.Join(dir, "agent-capability-"+hex.EncodeToString(sum[:6])+".json")
}

// agentState is what agentStateFile holds.
type agentState struct {
	Server    string    `json:"server"`
	Agent     bool      `json:"agent"`
	CheckedAt time.Time `json:"checked_at"`
}

// CheckAgentOnce tells a writer of another agent's sessions (the relay, one
// process per hook) whether the server at c drops a session's agent, asking
// its capabilities at most once per state directory and server URL: the
// answer is kept in dir (agent-capability-<hash of the URL>.json, mode
// 0600), so later calls make no request. It returns a note only on the
// call that first finds a server without the agent (a 404 for the route,
// or agent false); every later call returns "", so the note reaches the
// log once. A transport or other error is returned, nothing is kept and
// the next call asks again; a state file that cannot be written is an
// error as well (the note is then given again next time).
func CheckAgentOnce(ctx context.Context, c *remote.Client, dir string) (note string, err error) {
	path := agentStateFile(dir, c.BaseURL())
	if raw, err := os.ReadFile(path); err == nil {
		var st agentState
		if json.Unmarshal(raw, &st) == nil && st.Server == c.BaseURL() {
			return "", nil
		}
	}
	caps, err := Capabilities(ctx, c)
	if err != nil && !errors.Is(err, ErrNoAgentSupport) {
		return "", err
	}
	st := agentState{Server: c.BaseURL(), Agent: err == nil && caps.Agent, CheckedAt: time.Now().UTC()}
	if err := writeAgentState(path, st); err != nil {
		return "", fmt.Errorf("record the server's agent capability: %w", err)
	}
	if st.Agent {
		return "", nil
	}
	return fmt.Sprintf("the clued server at %s does not record a session's agent, so its Codex sessions are stored as Claude Code's; upgrade the server (release %s or later), then run `mind-palace session migrate session-agents` where its store is (noted once)", c.BaseURL(), remote.Version), nil
}

// writeAgentState writes st to path through a temporary file renamed over
// it, so a reader never sees half a file.
func writeAgentState(path string, st agentState) error {
	raw, err := json.Marshal(st)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".agent-capability-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
