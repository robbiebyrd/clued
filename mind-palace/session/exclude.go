package session

// Excluder is a store that keeps nothing of some sessions, as redact.Store does
// of those in an excluded folder.
type Excluder interface {
	// ExcludeSession has the store keep nothing more of the session.
	ExcludeSession(accountID, sessionID string)
	SessionExcluded(accountID, sessionID string) bool
}

// Announcer is an Excluder that has to be told of a session's first record when
// that is stored later than the session's first event: an event from an excluded
// folder can come in between.
type Announcer interface {
	// AnnounceSession says that first is the record that the session's first
	// event makes. It is called before that event is stored, and first has all
	// but the git info, which can still be looked up. When the session gets
	// excluded by a later event, UpsertSession still stores this record, once,
	// if there is none; when it is excluded already, nothing changes.
	AnnounceSession(first Session)
}

// ExcluderOf is the Excluder among st and the stores that it wraps, nil when
// there is none.
func ExcluderOf(st Store) Excluder { return among[Excluder](st) }

// AnnouncerOf is ExcluderOf for an Announcer.
func AnnouncerOf(st Store) Announcer { return among[Announcer](st) }

// among is the first T among st and the stores that it wraps.
func among[T any](st Store) (none T) {
	for st != nil {
		if t, ok := st.(T); ok {
			return t
		}
		w, ok := st.(interface{ Unwrap() Store })
		if !ok {
			break
		}
		st = w.Unwrap()
	}
	return none
}
