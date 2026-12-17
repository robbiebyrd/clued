package sessionevents

import (
	"container/list"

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
}

// slugCache is a bounded LRU of (account, session) -> project slug. Only
// known, non-empty slugs of a real account are stored: a miss is never
// cached. It is not safe for concurrent use; the store's mutex guards it.
type slugCache struct {
	max   int
	order *list.List // front = most recently used
	byKey map[slugKey]*list.Element
}

func newSlugCache(max int) *slugCache {
	return &slugCache{max: max, order: list.New(), byKey: map[slugKey]*list.Element{}}
}

func (c *slugCache) get(account, sessionID string) (string, bool) {
	el, ok := c.byKey[slugKey{account, sessionID}]
	if !ok {
		return "", false
	}
	c.order.MoveToFront(el)
	return el.Value.(*slugEntry).slug, true
}

func (c *slugCache) has(account, sessionID string) bool {
	_, ok := c.byKey[slugKey{account, sessionID}]
	return ok
}

func (c *slugCache) put(account, sessionID, slug string) {
	if slug == "" || sessionID == "" || account == "" {
		return
	}
	k := slugKey{account, sessionID}
	if el, ok := c.byKey[k]; ok {
		el.Value.(*slugEntry).slug = slug
		c.order.MoveToFront(el)
		return
	}
	c.byKey[k] = c.order.PushFront(&slugEntry{key: k, slug: slug})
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
