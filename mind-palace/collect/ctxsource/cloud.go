package ctxsource

import (
	"context"

	"github.com/robbiebyrd/clued/mind-palace/collect/ctxdata"
)

// cloudSource is what Clued Cloud gives the repository: the notes of its people, and the
// settings that it changed. It is off on a machine that is not linked. It is collected on every
// render, since what it reads is on this machine and each hook can change it.
func cloudSource(d Deps) Source {
	return Source{
		Name: "cloud", Field: "Cloud",
		Rule: Rule{Always: true},
		New:  func() ctxdata.Value { return &ctxdata.Cloud{} },
		Collect: func(context.Context) (ctxdata.Value, error) {
			if d.Cloud != nil {
				if c := d.Cloud(); c != nil {
					return fresh(c), nil
				}
			}
			return disabled(&ctxdata.Cloud{}, ""), nil
		},
		Sentinel: fallbackSentinel("CLOUD NOTES"),
	}
}
