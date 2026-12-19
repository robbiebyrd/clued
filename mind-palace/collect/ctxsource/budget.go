package ctxsource

import (
	"context"
	"path/filepath"

	"github.com/robbiebyrd/clued/mind-palace/collect"
	"github.com/robbiebyrd/clued/mind-palace/collect/ctxdata"
)

// budgetSource is how much of its budgets the current session and the
// account have used: the session's context fill and cost and the account's
// usage limits from the status-line samples, and today's estimated cost
// from the captured usage. It is collected on every render, as the
// numbers move by the minute, and it is not warmed: three store round
// trips the SessionStart budget has no room for.
func budgetSource(d Deps, o Options) Source {
	return Source{
		Name: "budget", Field: "Budget",
		Rule:    Rule{Always: true},
		Timeout: d.storeTimeout(),
		New:     func() ctxdata.Value { return &ctxdata.Budget{} },
		Collect: func(ctx context.Context) (ctxdata.Value, error) {
			if d.Budget == nil || o.NoStore {
				return disabled(&ctxdata.Budget{}, collect.StoreDisabled), nil
			}
			b, err := d.Budget.Budget(ctx, filepath.ToSlash(d.Root), d.sessionID())
			if err != nil {
				return nil, err
			}
			return fresh(&b), nil
		},
		Sentinel: storeSentinel("BUDGET"),
	}
}
