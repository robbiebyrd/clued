package events

func init() {
	rs := rows(TopicTranscript, "lines_appended", "subagent_lines_appended", "blob_stored")
	for i := range rs {
		rs[i].HighVolume = true
	}
	register(rs...)
}
