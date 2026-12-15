// Package prime composes the probes, the session store and the plan and
// story services into one report that primes a Claude Code session.
package prime

import (
	"context"

	"github.com/robbiebyrd/clued/mind-palace/collect/ctxdata"
)

// SessionSnapshot is what the SESSION section shows about the most recent
// captured session of a working directory.
type SessionSnapshot = ctxdata.SessionSnapshot

// SessionSource looks up captured sessions. Current returns nil, nil when no
// session was captured for cwd.
type SessionSource interface {
	Current(ctx context.Context, cwd string) (*SessionSnapshot, error)
}

// MemoryNote is one record of the MEMORY section.
type MemoryNote = ctxdata.MemoryNote

// MemorySource reads the memory bundle of a working directory's project:
// the notes to inject, in order, within budgetTokens (estimated at four
// characters a token), the smaller bundle after a compaction when compact
// is set. It returns an empty slice when the project has no memory.
type MemorySource interface {
	Bundle(ctx context.Context, cwd string, budgetTokens int, compact bool) ([]MemoryNote, error)
}

// DocSummary is one line of the STORIES or PLANS section.
type DocSummary = ctxdata.DocSummary

// DocSource reads the plans and stories mind-palace holds for a project.
type DocSource interface {
	// ActiveStories lists stories in pending, ready or in_progress status, by id.
	ActiveStories(ctx context.Context) ([]DocSummary, error)
	// ActivePlans lists in_progress plans first, then ready ones, each by id.
	ActivePlans(ctx context.Context) ([]DocSummary, error)
	// PlanContent returns the Markdown content of one plan.
	PlanContent(ctx context.Context, id string) (string, error)
}
