package events

// hookEventNames are the events registered in hooks/hooks.json, in snake
// case; session/sessionevents tests that the file and this list agree.
var hookEventNames = []string{
	"config_change", "cwd_changed", "elicitation", "elicitation_result",
	"file_changed", "instructions_loaded", "notification", "permission_denied",
	"permission_request", "post_compact", "post_tool_batch", "post_tool_use",
	"post_tool_use_failure", "pre_compact", "pre_tool_use", "session_end",
	"session_start", "setup", "stop", "stop_failure", "subagent_start",
	"subagent_stop", "task_completed", "task_created", "teammate_idle",
	"user_prompt_expansion", "user_prompt_submit", "worktree_create",
	"worktree_remove",
	// other carries any hook event not registered above.
	"other",
}

func init() {
	rs := rows(TopicHook, hookEventNames...)
	for i := range rs {
		rs[i].HighVolume = true
	}
	register(rs...)
}
