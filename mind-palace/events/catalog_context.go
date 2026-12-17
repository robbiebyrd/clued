package events

func init() {
	register(rows(TopicContext, "changed")...)
}
