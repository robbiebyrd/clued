package prime

// The report as the collector built it before it became the built-in prime
// template, kept as the reference the template is compared with.

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/collect"
	"github.com/robbiebyrd/clued/mind-palace/collect/ctxsource"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock"
)

// legacyCollector runs the old section functions over a Collector's probes
// and ports.
type legacyCollector struct{ *Collector }

const (
	baseLogCount  = 15
	headLogCount  = 10
	planHeadLines = 100
)

type legacySectionFn func(ctx context.Context) (name, body string)

// CollectResult is the old Collector.CollectResult.
func (c *legacyCollector) CollectResult(ctx context.Context, opts Options) Result {
	root := c.Root
	if abs, err := filepath.Abs(root); err == nil {
		root = abs
	}
	budget := c.Budget
	if budget <= 0 {
		budget = DefaultBudget
	}
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()

	var found struct {
		sync.Mutex
		id string
	}
	sections := []struct {
		name string
		fn   legacySectionFn
	}{
		{"ENV", func(ctx context.Context) (string, string) { return "ENV", c.env(ctx, root) }},
		{"CLUED", func(ctx context.Context) (string, string) { return "CLUED", c.clued(ctx) }},
		{"FILES", func(ctx context.Context) (string, string) { return "FILES", c.files() }},
		{"BRANCH", func(ctx context.Context) (string, string) { return "BRANCH", c.branch(ctx) }},
		{"LOG:base", c.baseLog},
		{"LOG:HEAD", func(ctx context.Context) (string, string) { return "LOG:HEAD", c.headLog(ctx) }},
		{"DIFF-STAT", func(ctx context.Context) (string, string) { return "DIFF-STAT", c.diffStat(ctx) }},
		{"STORIES", func(ctx context.Context) (string, string) { return "STORIES", c.stories(ctx, opts) }},
		{"PLANS", func(ctx context.Context) (string, string) { return "PLANS", c.plans(ctx, opts) }},
		{"SESSION", func(ctx context.Context) (string, string) {
			body, id := c.sessionSection(ctx, root, opts)
			found.Lock()
			found.id = id
			found.Unlock()
			return "SESSION", body
		}},
		// LINKS came after the old collector, which has no source for it.
		{"LINKS", func(ctx context.Context) (string, string) {
			if c.Links == nil || opts.NoStore {
				return "LINKS", collect.StoreDisabled
			}
			found, _ := c.Links.Links(ctx, c.Root, "", "")
			var lines []string
			for _, l := range found {
				lines = append(lines, strings.TrimSpace(strings.ReplaceAll(l.Kind, "_", " ")+": "+l.ID+" "+l.Title)+" "+l.URL)
			}
			return "LINKS", strings.Join(lines, "\n")
		}},
		{"MEMORY", func(ctx context.Context) (string, string) { return "MEMORY", c.memory(ctx, root, opts) }},
		{"BUILD", func(ctx context.Context) (string, string) { return "BUILD", c.build(ctx) }},
	}
	var report collect.Report
	for _, s := range sections {
		name, body := legacyWithBudget(ctx, s.name, s.fn)
		report.Sections = append(report.Sections, collect.Section{Name: name, Body: body})
	}
	found.Lock()
	defer found.Unlock()
	return Result{Report: report, SessionID: found.id}
}

type legacySectionResult struct{ name, body string }

// legacyWithBudget runs fn and returns its section, or the fallback when fn panics
// or the context ends first. A probe that ignores the context keeps running
// in its goroutine until it returns; its result is then discarded.
func legacyWithBudget(ctx context.Context, fallbackName string, fn legacySectionFn) (string, string) {
	done := make(chan legacySectionResult, 1)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				done <- legacySectionResult{fallbackName, collect.Fallback(fallbackName, nil)}
			}
		}()
		name, body := fn(ctx)
		done <- legacySectionResult{name, body}
	}()
	select {
	case r := <-done:
		return r.name, r.body
	case <-ctx.Done():
		return fallbackName, collect.Fallback(fallbackName, nil)
	}
}

func legacyOrNone(s string) string {
	if s == "" {
		return collect.None
	}
	return s
}

func (c *legacyCollector) env(ctx context.Context, root string) string {
	lines := []string{
		"cwd: " + collect.DisplayPath(root),
		"project_path: " + session.EncodeProjectPath(filepath.ToSlash(root)),
	}
	origin, branch := "", ""
	if c.Git != nil {
		origin, branch = c.Git.Origin(ctx), c.Git.Branch(ctx)
	}
	lines = append(lines, "git_origin: "+legacyOrNone(origin), "git_branch: "+legacyOrNone(branch))
	if p, ok := ctxsource.ServerPrincipal(ctx, c.Server); ok && p.AccountID != "" {
		lines = append(lines, "account_id: "+p.AccountID)
	} else if c.AccountID != nil {
		lines = append(lines, "account_id: "+legacyOrNone(c.AccountID()))
	}
	if c.Host != nil {
		lines = append(lines, "host: "+HostLine(c.Host()))
	}
	return strings.Join(lines, "\n")
}

func (c *legacyCollector) clued(ctx context.Context) string {
	lines := []string{"config: " + legacyOrNone(c.ConfigPath)}
	switch {
	case c.Server != nil:
		state := "unreachable"
		p, ok := ctxsource.ServerPrincipal(ctx, c.Server)
		if ok {
			state = "healthy"
		}
		line := fmt.Sprintf("server: %s (%s)", state, c.Server.BaseURL())
		var who []string
		if p.Name != "" {
			who = append(who, "token "+p.Name)
		}
		if p.AccountID != "" {
			who = append(who, "account "+p.AccountID)
		}
		if len(who) > 0 {
			line += " " + strings.Join(who, ", ")
		}
		lines = append(lines, line)
	case c.DaemonPort > 0:
		state := "not running"
		if ctxsource.DaemonHealthy(ctx, daemonsock.Endpoint{Socket: c.DaemonSocket, Port: c.DaemonPort}) {
			state = "healthy"
		}
		lines = append(lines, fmt.Sprintf("daemon: %s (port %d)", state, c.DaemonPort))
	default:
		lines = append(lines, "daemon: not configured")
	}
	lines = append(lines,
		"disabled enrichers: "+legacyNamesOrNone(c.DisabledEnrichers),
		"enabled enrichers: "+legacyNamesOrNone(c.EnabledEnrichers),
	)
	return strings.Join(lines, "\n")
}

func legacyNamesOrNone(names []string) string {
	if len(names) == 0 {
		return collect.None
	}
	return strings.Join(names, " ")
}

func (c *legacyCollector) files() string {
	if c.FS == nil {
		return collect.Fallback("FILES", nil)
	}
	var lines []string
	for _, d := range ctxsource.KeyDocs {
		if c.FS.FileExists(d.Name) != collect.Yes {
			lines = append(lines, d.Name+": no")
			continue
		}
		total := collect.ParseLimit(c.FS.CountLines(d.Name))
		head := c.FS.FileHead(d.Name, d.MaxLines)
		block := "--- " + d.Name + " ---\n" + head
		if more := total - d.MaxLines; more > 0 {
			block += fmt.Sprintf("\n... (%d more lines)", more)
		}
		lines = append(lines, block)
	}
	lines = append(lines,
		"docs/plans: "+c.FS.CountFiles([]string{"docs/plans/*.md"})+" files",
		"docs/stories: "+c.FS.CountFiles([]string{"docs/stories/*.md"})+" files",
	)
	return strings.Join(lines, "\n")
}

func (c *legacyCollector) branch(ctx context.Context) string {
	if c.Git == nil {
		return collect.NotGitRepo
	}
	status := c.Git.StatusSummary(ctx)
	if status == "" {
		return collect.NotGitRepo
	}
	branch := c.Git.Branch(ctx)
	if branch == "" {
		branch = collect.DetachedHead
	}
	body := branch + " (" + status + ")"
	if c.GH != nil && branch != collect.DetachedHead {
		body += "\npr: " + c.GH.PRForBranch(ctx, branch)
	}
	return body
}

// inRepo reports whether the root is inside a git repository.
func (c *legacyCollector) inRepo(ctx context.Context) bool {
	return c.Git != nil && c.Git.StatusSummary(ctx) != ""
}

// base is the ref the base sections read (story 0181-vhh): the
// remote-tracking default branch, else the local one. With neither, label
// is the default branch's name and ref is "".
func (c *legacyCollector) base(ctx context.Context, name string) (label, ref string) {
	if ok, _ := c.Git.HasRef(ctx, "refs/remotes/origin/"+name); ok {
		return "origin/" + name, "refs/remotes/origin/" + name
	}
	if ok, _ := c.Git.HasBranch(ctx, name); ok {
		return name, "refs/heads/" + name
	}
	return name, ""
}

func (c *legacyCollector) baseLog(ctx context.Context) (string, string) {
	if !c.inRepo(ctx) {
		return "LOG:base", collect.NotGitRepo
	}
	base := c.Git.DefaultBranch(ctx)
	if base == "" {
		return "LOG:base", collect.NoDefaultBranch
	}
	label, ref := c.base(ctx, base)
	if ref == "" {
		return "LOG:" + label, "none"
	}
	return "LOG:" + label, legacyOrNone(c.Git.Log(ctx, ref, baseLogCount))
}

func (c *legacyCollector) headLog(ctx context.Context) string {
	if !c.inRepo(ctx) {
		return collect.NotGitRepo
	}
	return legacyOrNone(c.Git.Log(ctx, "HEAD", headLogCount))
}

func (c *legacyCollector) diffStat(ctx context.Context) string {
	if !c.inRepo(ctx) {
		return collect.NotGitRepo
	}
	base := c.Git.DefaultBranch(ctx)
	if base == "" {
		return collect.NoDefaultBranch
	}
	label, ref := c.base(ctx, base)
	if ref == "" {
		return "no diff (on " + base + ")"
	}
	if stat := c.Git.DiffStat(ctx, ref); stat != "" {
		return stat
	}
	return "no diff against " + label
}

func legacyDocLine(d DocSummary) string {
	return fmt.Sprintf("%s [%s/%s] %s", d.ID, d.Type, d.Status, d.Title)
}

func (c *legacyCollector) stories(ctx context.Context, opts Options) string {
	if c.Docs == nil || opts.NoDocs {
		return collect.NoPlansDir
	}
	docs, err := c.Docs.ActiveStories(ctx)
	if err != nil {
		return collect.Fallback("STORIES", nil)
	}
	if len(docs) == 0 {
		return collect.None
	}
	lines := make([]string, 0, len(docs))
	for _, d := range docs {
		lines = append(lines, legacyDocLine(d))
	}
	return strings.Join(lines, "\n")
}

func (c *legacyCollector) plans(ctx context.Context, opts Options) string {
	if c.Docs == nil || opts.NoDocs {
		return collect.NoPlansDir
	}
	docs, err := c.Docs.ActivePlans(ctx)
	if err != nil {
		return collect.Fallback("PLANS", nil)
	}
	if len(docs) == 0 {
		return collect.None
	}
	lines := make([]string, 0, len(docs)+2)
	for _, d := range docs {
		lines = append(lines, legacyDocLine(d))
	}
	top := docs[0]
	content, err := c.Docs.PlanContent(ctx, top.ID)
	if err == nil && content != "" {
		all := strings.Split(strings.TrimRight(content, "\n"), "\n")
		head := all
		if len(all) > planHeadLines {
			head = all[:planHeadLines]
		}
		block := "--- " + top.ID + " ---\n" + strings.Join(head, "\n")
		if more := len(all) - planHeadLines; more > 0 {
			block += fmt.Sprintf("\n... (%d more lines)", more)
		}
		lines = append(lines, "", block)
	}
	return strings.Join(lines, "\n")
}

// sessionSection returns the SESSION body and the session id it found.
func (c *legacyCollector) sessionSection(ctx context.Context, root string, opts Options) (string, string) {
	if c.Sessions == nil || opts.NoStore {
		return collect.StoreDisabled, ""
	}
	ctx, cancel := context.WithTimeout(ctx, c.legacyStoreTimeout())
	defer cancel()
	snap, err := c.Sessions.Current(ctx, filepath.ToSlash(root))
	if err != nil {
		return StoreFailure(err), ""
	}
	if snap == nil {
		return collect.None, ""
	}
	return SessionBody(snap), snap.SessionID
}

// memory renders the MEMORY section: the project's memory bundle (pinned
// note, handoff, recent work, session notes, archive), within the memory
// budget, the smaller bundle after a compaction.
func (c *legacyCollector) memory(ctx context.Context, root string, opts Options) string {
	if c.Memory == nil || opts.NoStore {
		return collect.StoreDisabled
	}
	ctx, cancel := context.WithTimeout(ctx, c.legacyStoreTimeout())
	defer cancel()
	budget := c.MemoryBudget
	if budget <= 0 {
		budget = DefaultMemoryBudget
	}
	notes, err := c.Memory.Bundle(ctx, filepath.ToSlash(root), budget, opts.Compact)
	if err != nil {
		return StoreFailure(err)
	}
	return MemoryBody(notes)
}

func (c *legacyCollector) build(ctx context.Context) string {
	if c.Env == nil {
		return collect.NoBuildTool
	}
	return c.Env.DetectBuildTool(ctx)
}

func (c *legacyCollector) legacyStoreTimeout() time.Duration {
	if c.StoreTimeout > 0 {
		return c.StoreTimeout
	}
	return StoreTimeout
}
