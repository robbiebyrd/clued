package codex

import "time"

// EntryTimeout is the timeout clued writes on every Codex hook entry, and so
// the longest a Codex hook run may take: Codex kills the hook past it. The
// synchronous listeners selected for one event must fit it together (the
// cli package checks this against its registry).
const EntryTimeout = 10 * time.Second
