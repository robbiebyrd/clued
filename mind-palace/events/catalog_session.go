package events

func init() {
	register(rows(TopicSession, "started", "updated", "state_changed", "model_changed", "deleted")...)
}
