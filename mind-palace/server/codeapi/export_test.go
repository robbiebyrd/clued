package codeapi

// SetMaxImpactRows lowers the edges one graph/impact request reads, for a
// test, and returns the function that puts the limit back.
func SetMaxImpactRows(n int) (restore func()) {
	old := maxImpactRows
	maxImpactRows = n
	return func() { maxImpactRows = old }
}
