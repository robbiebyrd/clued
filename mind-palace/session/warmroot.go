package session

import "path/filepath"

// WarmRoot is the project directory whose context cache a hook event should
// warm: the event's cwd, or new_cwd for CwdChanged. ok is false for an event
// that warms nothing, or whose directory is missing or not absolute.
func WarmRoot(event Doc) (root string, ok bool) {
	name, _ := event.String("hook_event_name")
	switch name {
	case "SessionStart", "UserPromptSubmit", "PostToolUse", "FileChanged", "Stop":
		root, _ = event.String("cwd")
	case "CwdChanged":
		root, _ = event.String("new_cwd")
	}
	if !filepath.IsAbs(root) {
		return "", false
	}
	return filepath.Clean(root), true
}
