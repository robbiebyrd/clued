package session

// Excluder is a store that keeps nothing of some sessions, as redact.Store does
// of those in an excluded folder.
type Excluder interface {
	// ExcludeSession has the store keep nothing more of the session.
	ExcludeSession(accountID, sessionID string)
	SessionExcluded(accountID, sessionID string) bool
}

// ExcluderOf is the Excluder among st and the stores that it wraps, nil when
// there is none.
func ExcluderOf(st Store) Excluder {
	for st != nil {
		if e, ok := st.(Excluder); ok {
			return e
		}
		w, ok := st.(interface{ Unwrap() Store })
		if !ok {
			break
		}
		st = w.Unwrap()
	}
	return nil
}
