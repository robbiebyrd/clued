// Adapted from github.com/speakeasy-api/agenthooks v0.7.7 (matcher.go: ToolMatcher and CompileMatcher for Claude Code), Copyright (c) 2026 Speakeasy, MIT licence; see LICENSE.agenthooks.

package claudecode

import (
	"sort"
	"strings"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
)

// ToolMatcher selects tool calls by native name, neutral kind or MCP glob
// ("server/*", "server/tool").
type ToolMatcher struct {
	Names []string
	Kinds []agenthook.ToolKind
	MCP   []string
}

// Compile renders the matcher as a hooks.json matcher regular expression.
// ok is false when the matcher is empty (match everything).
func (m ToolMatcher) Compile() (expr string, ok bool) {
	var alts []string
	alts = append(alts, m.Names...)
	for _, k := range m.Kinds {
		alts = append(alts, toolNames(k)...)
	}
	for _, g := range m.MCP {
		server, tool, cut := strings.Cut(g, "/")
		if !cut {
			server, tool = g, "*"
		}
		if server == "*" {
			server = ".*"
		}
		if tool == "*" {
			tool = ".*"
		}
		alts = append(alts, "mcp__"+server+"__"+tool)
	}
	if len(alts) == 0 {
		return "", false
	}
	sort.Strings(alts)
	return strings.Join(alts, "|"), true
}
