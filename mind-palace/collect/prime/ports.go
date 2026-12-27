// Package prime composes the probes, the session store and the plan and
// story services into one report that primes a Claude Code session.
package prime

import (
	"github.com/robbiebyrd/clued/mind-palace/collect/ctxdata"
	"github.com/robbiebyrd/clued/mind-palace/collect/ctxsource"
)

// SessionSnapshot is what the SESSION section shows about the most recent
// captured session of a working directory.
type SessionSnapshot = ctxdata.SessionSnapshot

// SessionSource looks up captured sessions. Current returns nil, nil when no
// session was captured for cwd.
type SessionSource = ctxsource.SessionSource

// TouchSource finds the captured sessions that edited a branch's files.
type TouchSource = ctxsource.TouchSource

// MemoryNote is one record of the MEMORY section.
type MemoryNote = ctxdata.MemoryNote

// MemorySource reads the memory bundle of a working directory's project.
type MemorySource = ctxsource.MemorySource

// DocSummary is one line of the STORIES or PLANS section.
type DocSummary = ctxdata.DocSummary

// DocSource reads the plans and stories mind-palace holds for a project.
type DocSource = ctxsource.DocSource

// CheckSource reads the build and test checks captured sessions ran, for
// the verify source; it is separate from SessionSource and optional.
type CheckSource = ctxsource.CheckSource

// BudgetSource reads the context fill, usage limits and today's cost of the
// budget source; it is separate from SessionSource and optional.
type BudgetSource = ctxsource.BudgetSource

// PeerSource finds the other agents working in a repository, for the peers
// source; it is separate from SessionSource and optional.
type PeerSource = ctxsource.PeerSource

// PeerSet is what a PeerSource found: the other agents, the current
// session's own edited paths and the session taken as the current one.
type PeerSet = ctxsource.PeerSet

// LinkSource reads the artifacts sessions are linked to, for the LINKS
// section; it is separate from SessionSource and optional.
type LinkSource = ctxsource.LinkSource

// ImpactSource asks the code graph about the branch's changed line ranges,
// for the impact source; *remotecode.Store implements it.
type ImpactSource = ctxsource.ImpactSource
