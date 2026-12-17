package events

func init() {
	register(rows(TopicMemory, "saved", "forgotten")...)
	register(rows(TopicLimits, "sampled")...)
	register(rows(TopicUsage, "recorded")...)
}
