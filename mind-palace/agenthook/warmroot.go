package agenthook

import "path/filepath"

// WarmRoot is the project directory whose context cache a hook event should
// warm: the event's cwd (for cwd.changed, the new directory, which adapters
// put in Session.CWD). ok is false for an event that warms nothing, or whose
// directory is missing or not absolute.
func WarmRoot(ev *Event) (root string, ok bool) {
	if ev == nil {
		return "", false
	}
	switch ev.Kind {
	case KindSessionStart, KindPromptSubmitted, KindToolPost, KindFileEdited, KindAgentStop, KindCwdChanged:
		root = ev.Session.CWD
	}
	if !filepath.IsAbs(root) {
		return "", false
	}
	return filepath.Clean(root), true
}
