//go:build clued_test_timescale

package timescale

// Factor multiplies the time budgets of a hook run. The whole capture then has
// 100 s instead of 5 s.
const Factor = 20
