// Package timescale is the factor by which the time budgets of a hook run are
// longer in the binary that the plugin tests build. Those tests run real hooks
// and read what was stored and logged, which must not depend on how fast the
// machine is.
//
// Factor is a constant chosen by the build tag Tag. Without the tag, as in
// every release and dev build, it is 1. No flag, environment variable or
// configuration changes it, so an installed clued always has its real budgets.
package timescale

// Tag is the build tag that makes the budgets longer. Only tests may build
// with it.
const Tag = "clued_test_timescale"
