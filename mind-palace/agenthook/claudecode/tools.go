// Adapted from github.com/speakeasy-api/agenthooks v0.7.7 (event.go: CanonicalToolFor, ParseMCPName, SynthesizeToolID), Copyright (c) 2026 Speakeasy, MIT licence; see LICENSE.agenthooks.

package claudecode

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
)

var canonicalNames = map[string]agenthook.ToolKind{
	"bash": agenthook.ToolShell, "shell": agenthook.ToolShell, "run_shell_command": agenthook.ToolShell,
	"run_terminal_cmd": agenthook.ToolShell, "exec": agenthook.ToolShell, "local_shell": agenthook.ToolShell,
	"terminal": agenthook.ToolShell, "run_command": agenthook.ToolShell,
	"run_in_terminal": agenthook.ToolShell, "send_to_terminal": agenthook.ToolShell,
	"run_task": agenthook.ToolShell, "create_and_run_task": agenthook.ToolShell,
	"runtests": agenthook.ToolShell, "run_notebook_cell": agenthook.ToolShell,
	"run_playwright_code": agenthook.ToolShell,

	"read": agenthook.ToolFileRead, "read_file": agenthook.ToolFileRead, "readfile": agenthook.ToolFileRead,
	"view_file": agenthook.ToolFileRead, "read_many_files": agenthook.ToolFileRead,
	"notebookread": agenthook.ToolFileRead, "view": agenthook.ToolFileRead,

	"write": agenthook.ToolFileWrite, "write_file": agenthook.ToolFileWrite, "writefile": agenthook.ToolFileWrite,
	"create_file": agenthook.ToolFileWrite, "save_file": agenthook.ToolFileWrite, "create": agenthook.ToolFileWrite,
	"write_to_file": agenthook.ToolFileWrite,

	"edit": agenthook.ToolFileEdit, "multiedit": agenthook.ToolFileEdit, "apply_patch": agenthook.ToolFileEdit,
	"replace": agenthook.ToolFileEdit, "edit_file": agenthook.ToolFileEdit, "notebookedit": agenthook.ToolFileEdit,
	"str_replace": agenthook.ToolFileEdit, "search_replace": agenthook.ToolFileEdit, "patch": agenthook.ToolFileEdit,
	"strreplacefile": agenthook.ToolFileEdit, "replace_string_in_file": agenthook.ToolFileEdit,
	"multi_replace_string_in_file": agenthook.ToolFileEdit, "insert_edit_into_file": agenthook.ToolFileEdit,
	"edit_notebook_file": agenthook.ToolFileEdit, "edit_files": agenthook.ToolFileEdit,

	"grep": agenthook.ToolSearch, "glob": agenthook.ToolSearch, "search": agenthook.ToolSearch,
	"codebase_search": agenthook.ToolSearch, "search_file_content": agenthook.ToolSearch,
	"find_files": agenthook.ToolSearch, "list_directory": agenthook.ToolSearch, "ls": agenthook.ToolSearch,
	"glob_file_search": agenthook.ToolSearch, "grep_search": agenthook.ToolSearch, "file_search": agenthook.ToolSearch,
	"list_dir": agenthook.ToolSearch, "semantic_search": agenthook.ToolSearch,
	"search_workspace_symbols": agenthook.ToolSearch, "test_search": agenthook.ToolSearch,
	"github_repo": agenthook.ToolSearch, "github_text_search": agenthook.ToolSearch,
	"read_project_structure": agenthook.ToolSearch,

	"webfetch": agenthook.ToolFetch, "web_fetch": agenthook.ToolFetch, "websearch": agenthook.ToolFetch,
	"web_search": agenthook.ToolFetch, "fetch": agenthook.ToolFetch, "google_web_search": agenthook.ToolFetch,
	"fetch_webpage": agenthook.ToolFetch,

	"task": agenthook.ToolTask, "agent": agenthook.ToolTask, "subagent": agenthook.ToolTask,
}

// ToolKindFor classifies a native tool name; MCP names classify as ToolMCP.
func ToolKindFor(name string) agenthook.ToolKind {
	if ParseMCPName(name) != nil {
		return agenthook.ToolMCP
	}
	if c, ok := canonicalNames[strings.ToLower(name)]; ok {
		return c
	}
	return agenthook.ToolOther
}

// ParseMCPName decodes mcp__server__tool (Claude Code, Codex), mcp_server_tool
// and MCP:tool. It returns nil when the name is not MCP-shaped.
func ParseMCPName(name string) *agenthook.MCPCall {
	switch {
	case strings.HasPrefix(name, "mcp__"):
		rest := strings.TrimPrefix(name, "mcp__")
		server, tool, ok := strings.Cut(rest, "__")
		if !ok {
			return &agenthook.MCPCall{Tool: rest}
		}
		return &agenthook.MCPCall{Server: server, Tool: tool}
	case strings.HasPrefix(name, "MCP:"):
		return &agenthook.MCPCall{Tool: strings.TrimPrefix(name, "MCP:")}
	case strings.HasPrefix(name, "mcp_"):
		rest := strings.TrimPrefix(name, "mcp_")
		server, tool, ok := strings.Cut(rest, "_")
		if !ok {
			return &agenthook.MCPCall{Tool: rest}
		}
		return &agenthook.MCPCall{Server: server, Tool: tool}
	}
	return nil
}

// SynthesizeToolID derives a stable id for a call that has none:
// hash(session|turn|tool|input) -> hook_synth_<16 hex>.
func SynthesizeToolID(sessionID, turnID, toolName string, input []byte) string {
	h := sha256.New()
	h.Write([]byte(sessionID))
	h.Write([]byte{'|'})
	h.Write([]byte(turnID))
	h.Write([]byte{'|'})
	h.Write([]byte(toolName))
	h.Write([]byte{'|'})
	h.Write(input)
	return "hook_synth_" + hex.EncodeToString(h.Sum(nil))[:16]
}
