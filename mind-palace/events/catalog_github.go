package events

func init() {
	register(rows(TopicGitHub, "activity")...)
}
