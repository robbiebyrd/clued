package events

func init() {
	register(rows(TopicPlan, "created", "updated", "deleted")...)
	register(rows(TopicStory, "created", "updated", "deleted")...)
	register(rows(TopicTemplate, "updated", "deleted")...)
}
