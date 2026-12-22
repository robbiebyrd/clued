package agenthook

// AgentClued is the agent name of records clued itself writes (limits
// samples, memory records, context snapshots), not an agent's hook events.
const AgentClued = "clued"

// Projection is the metadata of an event as the stored `agent_event` (v:1):
// no prompt, tool input or output, notification text, transcript path or
// raw payload. The command of a shell call is the one content-bearing value
// it holds (tool.command); metadata-only capture drops it. Empty values and
// empty objects are omitted. It is built from map[string]any, []any, string,
// int, float64 and bool only, so every store and the event protocol can
// carry it as is.
func Projection(ev *Event) map[string]any {
	out := map[string]any{"v": 1}
	if ev == nil {
		return out
	}
	set(out, "agent", ev.Agent)
	set(out, "kind", string(ev.Kind))
	set(out, "native", ev.NativeName)
	sess := map[string]any{}
	set(sess, "id", ev.Session.ID)
	set(sess, "turn_id", ev.Session.TurnID)
	set(sess, "cwd", ev.Session.CWD)
	set(sess, "model", ev.Session.Model)
	set(sess, "permission_mode", ev.Session.PermissionMode)
	set(sess, "source", ev.Session.Source)
	setObj(out, "session", sess)
	if ev.Subagent != nil {
		sub := map[string]any{}
		set(sub, "id", ev.Subagent.ID)
		set(sub, "type", ev.Subagent.Type)
		setObj(out, "subagent", sub)
	}
	if t := ev.Tool; t != nil {
		tool := map[string]any{}
		set(tool, "call_id", t.CallID)
		set(tool, "name", t.Name)
		set(tool, "kind", string(t.Kind))
		if t.MCP != nil {
			mcp := map[string]any{}
			set(mcp, "server", t.MCP.Server)
			set(mcp, "tool", t.MCP.Tool)
			setObj(tool, "mcp", mcp)
		}
		set(tool, "command", t.Command)
		if t.FilesIncomplete {
			tool["files_incomplete"] = true
		}
		var files []any
		for _, f := range t.Files {
			if f.Path == "" {
				continue
			}
			m := map[string]any{"path": f.Path}
			set(m, "op", string(f.Op))
			set(m, "from", f.From)
			files = append(files, m)
		}
		if len(files) > 0 {
			tool["files"] = files
		}
		setObj(out, "tool", tool)
	}
	return out
}

func set(m map[string]any, k, v string) {
	if v != "" {
		m[k] = v
	}
}

func setObj(m map[string]any, k string, v map[string]any) {
	if len(v) > 0 {
		m[k] = v
	}
}
