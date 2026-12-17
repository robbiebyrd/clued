package events

func init() {
	register(rows(TopicGitHub, "activity",
		"sync_started", "sync_completed", "sync_failed",
		"import_queued", "import_completed", "installation_changed")...)
}
