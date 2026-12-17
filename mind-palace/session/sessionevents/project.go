package sessionevents

import (
	"container/list"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/server/projects"
	"github.com/robbiebyrd/clued/mind-palace/session"
)

// slugKey identifies a cached slug: a session of one account. Another
// account's session with the same id is a different entry, so one account's
// project never labels another account's events.
type slugKey struct{ account, session string }

type slugEntry struct {
	key  slugKey
	slug string
	// until is when a negative entry (slug "") stops counting; zero for a
	// slug.
	until time.Time
}

// slugCache is a bounded LRU of (account, session) -> project slug. A known
// slug of a real account is kept until evicted; a session whose project
// stayed unknown is kept as a negative entry (slug "") until its expiry, so
// its events are not held and looked up again on every window. It is not
// safe for concurrent use; the store's mutex guards it.
type slugCache struct {
	max   int
	order *list.List // front = most recently used
	byKey map[slugKey]*list.Element
}

func newSlugCache(max int) *slugCache {
	return &slugCache{max: max, order: list.New(), byKey: map[slugKey]*list.Element{}}
}

// get is the cached slug of the session at now: ("", true) for a negative
// entry that has not expired; an expired one is removed.
func (c *slugCache) get(account, sessionID string, now time.Time) (string, bool) {
	el, ok := c.byKey[slugKey{account, sessionID}]
	if !ok {
		return "", false
	}
	e := el.Value.(*slugEntry)
	if e.slug == "" && !now.Before(e.until) {
		c.order.Remove(el)
		delete(c.byKey, e.key)
		return "", false
	}
	c.order.MoveToFront(el)
	return e.slug, true
}

// slugOf is the known slug of the session ("" when none, or a miss).
func (c *slugCache) slugOf(account, sessionID string) string {
	if el, ok := c.byKey[slugKey{account, sessionID}]; ok {
		return el.Value.(*slugEntry).slug
	}
	return ""
}

func (c *slugCache) has(account, sessionID string) bool {
	_, ok := c.byKey[slugKey{account, sessionID}]
	return ok
}

func (c *slugCache) put(account, sessionID, slug string) {
	if slug == "" || sessionID == "" || account == "" {
		return
	}
	c.set(slugEntry{key: slugKey{account, sessionID}, slug: slug})
}

// putMiss records that the session has no known project until until. It
// never replaces a known slug.
func (c *slugCache) putMiss(account, sessionID string, until time.Time) {
	if sessionID == "" || account == "" {
		return
	}
	k := slugKey{account, sessionID}
	if el, ok := c.byKey[k]; ok && el.Value.(*slugEntry).slug != "" {
		return
	}
	c.set(slugEntry{key: k, until: until})
}

// clearMisses removes the negative entries of a session id, of every
// account.
func (c *slugCache) clearMisses(sessionID string) {
	for k, el := range c.byKey {
		if k.session == sessionID && el.Value.(*slugEntry).slug == "" {
			c.order.Remove(el)
			delete(c.byKey, k)
		}
	}
}

func (c *slugCache) set(e slugEntry) {
	if el, ok := c.byKey[e.key]; ok {
		*el.Value.(*slugEntry) = e
		c.order.MoveToFront(el)
		return
	}
	c.byKey[e.key] = c.order.PushFront(&e)
	for c.order.Len() > c.max {
		last := c.order.Back()
		c.order.Remove(last)
		delete(c.byKey, last.Value.(*slugEntry).key)
	}
}

func (c *slugCache) remove(account, sessionID string) {
	k := slugKey{account, sessionID}
	if el, ok := c.byKey[k]; ok {
		c.order.Remove(el)
		delete(c.byKey, k)
	}
}

// slugOfDoc is the project slug of a stored session record.
func slugOfDoc(d session.Doc) string {
	if s, _ := d["project_slug"].(string); s != "" {
		return s
	}
	if o, _ := d["git_origin"].(string); o != "" {
		return projects.Slug(o)
	}
	return ""
}
