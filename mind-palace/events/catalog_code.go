package events

func init() {
	register(rows(TopicCode, "committed", "worktree_updated", "worktree_removed", "ref_removed")...)
}
