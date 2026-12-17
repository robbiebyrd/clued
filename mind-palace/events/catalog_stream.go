package events

func init() {
	register(rows(TopicStream, "gap", "resumed", "revoked")...)
}
