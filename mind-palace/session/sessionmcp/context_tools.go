package sessionmcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/robbiebyrd/clued/mind-palace/collect"
	"github.com/robbiebyrd/clued/mind-palace/collect/ctxtmpl"
	"github.com/robbiebyrd/clued/mind-palace/collect/prime"
	"github.com/robbiebyrd/clued/mind-palace/mcprepo"
	"github.com/robbiebyrd/clued/mind-palace/session/query"
)

// defaultRenderChars caps render_context's text when neither max_tokens nor
// the template sets a cap. A repository template's text never exceeds it,
// whatever its maxChars or max_tokens say.
const defaultRenderChars = 8000

// childGrace is what a child render may take beyond twice its budget (the
// sources, then the template): starting the process and reading the config.
const childGrace = 3 * time.Second

// childWaitDelay bounds the wait for a killed child's output to close.
const childWaitDelay = time.Second

// maxChildren is how many repository templates may render at once; a
// render past it is refused as busy rather than queued.
const maxChildren = 4

// maxRenderTokens bounds max_tokens, so the cap it gives stays a cap.
const maxRenderTokens = 1 << 20

// repoChild is how render_context runs a repository template: in a child
// process, `<exe> context render …`, killed at its deadline. text/template
// cannot be interrupted, and this server lives as long as the session, so a
// template that never ends must take its own process with it.
type repoChild struct {
	exe   func() (string, error) // nil is os.Executable
	grace time.Duration          // 0 is childGrace
	// started, when set, is told the pid of each child once it is started
	// (tests: a child killed before it ran any code of its own is still
	// a child that must not outlive the call).
	started func(pid int)
	// slots holds a token per child running, maxChildren at most; it is
	// shared by a Tools and its subsets.
	slots chan struct{}
}

type renderArgs struct {
	Template  string            `json:"template"`
	Vars      map[string]string `json:"vars"`
	Cwd       string            `json:"cwd"`
	MaxTokens int               `json:"max_tokens"`
}

type listTemplatesArgs struct {
	Cwd string `json:"cwd"`
}

// templateEntry is one template file as list_context_templates lists it.
type templateEntry struct {
	Name        string `json:"name"`
	Layer       string `json:"layer"`
	Description string `json:"description,omitempty"`
	Ignored     string `json:"ignored,omitempty"`
}

// projectDir is the directory a context tool reads: cwd when absolute;
// otherwise the call's repository directory (mcprepo.Dir: the directory
// the call's _meta names, else the server's working directory, refused
// inside a Codex plugin cache) when cwd is empty, or cwd joined to it when
// relative. It must be a directory.
func projectDir(ctx context.Context, cwd string) (string, error) {
	root := cwd
	if !filepath.IsAbs(root) {
		dir, err := mcprepo.Dir(ctx)
		if err != nil {
			return "", err
		}
		root = filepath.Join(dir, root)
	}
	root = filepath.Clean(root)
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		return "", fmt.Errorf("cwd %q is not a directory", root)
	}
	return root, nil
}

// configPath is ConfigPath made absolute, so the child, started in the
// project directory, reads the very file the server does; "" when unknown.
func (t *Tools) configPath() string {
	if t.ConfigPath == "" {
		return ""
	}
	if abs, err := filepath.Abs(t.ConfigPath); err == nil {
		return abs
	}
	return t.ConfigPath
}

// configDir holds the user's templates and the cache of collected sources;
// "" when the config path is unknown.
func (t *Tools) configDir() string {
	if p := t.configPath(); p != "" {
		return filepath.Dir(p)
	}
	return ""
}

// lookup is a collector that only finds templates: no source is wired.
func (t *Tools) lookup(root string) *prime.Collector {
	return &prime.Collector{Root: root, ConfigDir: t.configDir()}
}

func decodeArgs(req *mcp.CallToolRequest, args any) error {
	if len(req.Params.Arguments) == 0 {
		return nil
	}
	return json.Unmarshal(req.Params.Arguments, args)
}

func (t *Tools) renderContextHandler() mcp.ToolHandler {
	return func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var args renderArgs
		if err := decodeArgs(req, &args); err != nil {
			return failure(err), nil
		}
		vars, err := renderVars(args.Vars)
		if err != nil {
			return failure(err), nil
		}
		root, err := projectDir(ctx, args.Cwd)
		if err != nil {
			return failure(err), nil
		}
		tpl, err := t.lookup(root).Lookup(args.Template)
		if errors.Is(err, ctxtmpl.ErrNotFound) {
			return failure(fmt.Errorf("template %q not found", args.Template)), nil
		}
		if err != nil {
			return failure(err), nil
		}
		maxChars := 0
		if args.MaxTokens > 0 {
			maxChars = query.Budget(min(args.MaxTokens, maxRenderTokens), 0) * 4
		}
		if tpl.Layer == ctxtmpl.LayerRepoName {
			if maxChars <= 0 {
				maxChars = tpl.MaxChars
			}
			if maxChars <= 0 || maxChars > defaultRenderChars {
				maxChars = defaultRenderChars
			}
			text, err := t.renderChild(ctx, root, tpl, vars, maxChars)
			if err != nil {
				return failure(err), nil
			}
			return textResult(text), nil
		}
		collector, closeAll := t.collector(ctx, root, prime.Options{})
		defer closeAll()
		// The session the template reads is the sources' current session.
		collector.SessionID = func() string { return vars["session"] }
		res, err := collector.RenderTemplate(ctx, tpl, prime.RenderOptions{Vars: vars, MaxChars: maxChars, DefaultMaxChars: defaultRenderChars})
		if err != nil {
			return failure(errors.New(collect.CutText(res.Text, defaultRenderChars))), nil
		}
		return textResult(strings.TrimRight(res.Text, "\n")), nil
	}
}

// renderVars are the template's vars: those given, with session defaulting
// to the server's CLAUDE_SESSION_ID. A key must be one `--var key=value`
// can carry.
func renderVars(given map[string]string) (map[string]string, error) {
	vars := maps.Clone(given)
	if vars == nil {
		vars = map[string]string{}
	}
	for k, v := range vars {
		if k == "" || strings.ContainsAny(k, "=\x00") || strings.ContainsRune(v, 0) {
			return nil, fmt.Errorf("var %q: a name must be non-empty without = and neither may hold NUL", k)
		}
	}
	if _, ok := vars["session"]; !ok {
		if env := os.Getenv("CLAUDE_SESSION_ID"); env != "" {
			vars["session"] = env
		}
	}
	return vars, nil
}

// renderChild renders a repository template in a child process with the
// same config and project directory, killed when twice the template's budget
// plus the grace has passed. Everything the child needs is on its command
// line; it inherits no CLAUDE_SESSION_ID, no stdin (the MCP stream) and
// writes its output into a buffer that keeps at most maxChars+1 bytes. At
// most maxChildren run at once; one more is refused as busy, not queued.
func (t *Tools) renderChild(ctx context.Context, root string, tpl *ctxtmpl.Template, vars map[string]string, maxChars int) (string, error) {
	select {
	case t.child.slots <- struct{}{}:
		defer func() { <-t.child.slots }()
	default:
		return "", fmt.Errorf("template %q: busy, %d repository templates are rendering; try again shortly", tpl.Name, maxChildren)
	}
	exe := t.child.exe
	if exe == nil {
		exe = os.Executable
	}
	path, err := exe()
	if err != nil {
		return "", fmt.Errorf("template %q: %w", tpl.Name, err)
	}
	budget := tpl.Budget
	if budget <= 0 {
		budget = prime.DefaultRenderBudget
	}
	grace := t.child.grace
	if grace <= 0 {
		grace = childGrace
	}
	limit := 2*budget + grace
	cctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()

	argv := []string{"context", "render", "--root=" + root, "--config=" + t.configPath(),
		"--max-chars=" + strconv.Itoa(maxChars), "--budget=" + budget.String()}
	if s := vars["session"]; s != "" {
		argv = append(argv, "--session="+s)
	}
	for _, k := range slices.Sorted(maps.Keys(vars)) {
		if k != "session" {
			argv = append(argv, "--var="+k+"="+vars[k])
		}
	}
	argv = append(argv, "--", tpl.Name)

	cmd := exec.CommandContext(cctx, path, argv...)
	cmd.Dir = root
	cmd.Env = childEnv()
	out := &cappedBuffer{max: maxChars + 1}
	cmd.Stdout = out
	cmd.WaitDelay = childWaitDelay
	err = cmd.Start()
	if err == nil {
		if t.child.started != nil {
			t.child.started(cmd.Process.Pid)
		}
		err = cmd.Wait()
	}
	switch {
	case ctx.Err() != nil:
		return "", ctx.Err()
	case cctx.Err() != nil:
		return "", fmt.Errorf("template %q: timed out after %s", tpl.Name, limit)
	case err != nil:
		return "", fmt.Errorf("template %q: render process failed: %w", tpl.Name, err)
	}
	text := strings.TrimRight(string(out.buf), "\n")
	if out.over {
		// The buffer holds maxChars+1 bytes, so the cut always happens and
		// leaves room for the marker.
		text = collect.CutText(string(out.buf), maxChars)
	}
	if strings.HasPrefix(text, "[FALLBACK: template "+tpl.Name+":") {
		return "", errors.New(text)
	}
	return text, nil
}

// childEnv is the server's environment without CLAUDE_SESSION_ID: the
// session the child renders for is the one on its command line.
func childEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); name != "CLAUDE_SESSION_ID" {
			env = append(env, kv)
		}
	}
	return env
}

// cappedBuffer keeps the first max bytes written to it and drops the rest,
// so a child that prints without end neither blocks nor grows the server.
type cappedBuffer struct {
	buf  []byte
	max  int
	over bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	room := b.max - len(b.buf)
	if len(p) > room {
		b.over = true
		b.buf = append(b.buf, p[:max(room, 0)]...)
	} else {
		b.buf = append(b.buf, p...)
	}
	return len(p), nil
}

func textResult(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}
}

func (t *Tools) listTemplatesHandler() mcp.ToolHandler {
	return func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var args listTemplatesArgs
		if err := decodeArgs(req, &args); err != nil {
			return failure(err), nil
		}
		root, err := projectDir(ctx, args.Cwd)
		if err != nil {
			return failure(err), nil
		}
		out := []templateEntry{}
		for _, in := range t.lookup(root).Templates() {
			out = append(out, templateEntry{Name: in.Name, Layer: in.Layer, Description: ctxtmpl.Listed(in.Description), Ignored: ctxtmpl.Listed(in.Ignored)})
		}
		return success(out)
	}
}
