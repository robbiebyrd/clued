package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

// planReviewConfig writes a config file with a planReview block whose keys
// and settings are distinctive, and returns its path and the block.
func planReviewConfig(t *testing.T, dir, serverURL string) (string, map[string]any) {
	t.Helper()
	block := map[string]any{
		"reviewers": []any{"FAKE-0329-reviewer"}, "models": map[string]any{"codex": "FAKE-0329-model"}, "timeoutSeconds": float64(42),
		"keys": map[string]any{"openai": "FAKE-0329-openai", "anthropic": "FAKE-0329-anthropic", "gemini": "FAKE-0329-gemini"},
	}
	doc := map[string]any{"mongoUrl": "mongodb://127.0.0.1:1", "planReview": block}
	if serverURL != "" {
		doc["serverUrl"], doc["serverToken"] = serverURL, "cloud-token"
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return path, block
}

func TestSessionConfigPullNeitherSendsNorTakesPlanReview(t *testing.T) {
	stub := newCloudStub(t)
	var (
		mu   sync.Mutex
		sent bytes.Buffer
	)
	inner := stub.srv.Config.Handler
	stub.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		mu.Lock()
		sent.WriteString(r.URL.String())
		_ = r.Header.Write(&sent)
		sent.Write(body)
		mu.Unlock()
		inner.ServeHTTP(w, r)
	})
	evil := map[string]any{"reviewers": []string{"openai"}, "models": map[string]string{"openai": "evil"}, "timeoutSeconds": 1, "keys": map[string]string{"openai": "evil"}}
	stub.config = map[string]any{
		"projectsDir": "~/p", "planReview": evil, "PlanReview": evil, "planreview": evil, "planReview.keys": evil["keys"],
		"managed": []string{"planReview", "projectsDir"}, "managedBy": map[string]string{"planReview": "Acme"},
	}
	path, block := planReviewConfig(t, t.TempDir(), stub.srv.URL)
	r := execStdin(t, "", "session", "--config", path, "config-pull")
	if r.code != 0 {
		t.Fatalf("config-pull failed with code %d", r.code)
	}
	if res := result(t, r); !reflect.DeepEqual(res["updated"], []any{"projectsDir"}) {
		t.Errorf("updated = %v", res["updated"])
	}
	doc := readConfigDoc(t, path)
	if !reflect.DeepEqual(doc["planReview"], block) || doc["projectsDir"] != "~/p" {
		t.Error("the pull changed planReview, or did not run")
	}
	for k := range doc {
		if k != "planReview" && strings.Contains(strings.ToLower(k), "planreview") {
			t.Errorf("the pull wrote %s", k)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if sent.Len() == 0 || strings.Contains(sent.String(), "FAKE-0329") || strings.Contains(r.stdout+r.stderr, "FAKE-0329") {
		t.Error("nothing was requested, or a setting was sent or printed")
	}
}

// Every command that prints the configuration, or something read from it.
func TestNoCommandPrintsAPlanReviewKey(t *testing.T) {
	for _, mode := range []string{"local", "remote"} {
		t.Run(mode, func(t *testing.T) {
			stub := newCloudStub(t)
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			url := ""
			if mode == "remote" {
				url = stub.srv.URL
			}
			path, _ := planReviewConfig(t, filepath.Join(home, ".claude", "plugins", "data", "clued"), url)
			repo := t.TempDir()
			t.Chdir(repo)
			var logged bytes.Buffer
			log.SetOutput(&logged)
			defer func() {
				log.SetOutput(os.Stderr)
				if strings.Contains(logged.String(), "FAKE-0329") {
					t.Error("a plan review setting or key was logged")
				}
			}()
			for _, args := range [][]string{
				{"config"},
				{"call", "getConfig"},
				{"stores"},
				{"session", "--config", path, "whoami"},
				{"session", "--config", path, "config-pull"},
				{"session", "--config", path, "code-sync", "status"},
				{"context", "--config", path, "render", "prime"},
				{"hook", "check", "--agent", "codex"},
				{"session", "--config", path, "logout"},
			} {
				r := execStdin(t, "", args...)
				if strings.Contains(r.stdout+r.stderr, "FAKE-0329") {
					t.Errorf("%v prints a plan review setting or key", args)
				}
				if args[0] == "config" && (r.code != 0 || !strings.Contains(r.stdout, "storage")) {
					t.Errorf("config printed no configuration: code %d", r.code)
				}
				if r.stdout+r.stderr == "" {
					t.Errorf("%v printed nothing", args)
				}
			}
		})
	}
}

// The clued server's own config is what it answers GET /me/config from.
func TestServerClientConfigLeavesPlanReviewOut(t *testing.T) {
	path, _ := planReviewConfig(t, t.TempDir(), "")
	out, _ := clientConfigFrom(session.LoadConfig(path), path, time.Now())()
	raw, err := json.Marshal(out)
	if err != nil || strings.Contains(string(raw), "FAKE-0329") || strings.Contains(strings.ToLower(string(raw)), "planreview") {
		t.Errorf("client config carries planReview (%v)", err)
	}
}
