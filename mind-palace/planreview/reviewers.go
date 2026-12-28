package planreview

// All returns every reviewer this build has, in the order they are listed:
// installed CLIs before the APIs that need a key.
func All(s Settings) []Reviewer {
	return []Reviewer{
		// One line for each adapter, in the order of the Name constants.
		codexReviewer{s},
		claudeReviewer{s},
		antigravityReviewer{s},
		newOpenAI(s),
		newGemini(s),
		newAnthropic(s),
	}
}
