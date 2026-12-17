package events

func init() {
	register(rows(TopicGraph, "index_started", "index_progress", "index_completed", "index_failed", "rebuilt", "checked")...)
}
