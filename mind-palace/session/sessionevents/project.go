package sessionevents

import (
	"container/list"

	"github.com/robbiebyrd/clued/mind-palace/server/projects"
	"github.com/robbiebyrd/clued/mind-palace/session"
)

// slugEntry is one cached session -> project slug. account is the account
// the slug was learned under; "" (learned from SetGitInfoIfMissing, which
// carries no account) is usable by any account, as the inner store keys
// that write by session id alone.
type slugEntry struct {
	session string
	account string
	slug    string
}

// slugCache is a bounded LRU of session id -> project slug. Only known,
// non-empty slugs are stored: a miss is never cached. It is not safe for
// concurrent use; the store's mutex guards it.
type slugCache struct {
	max   int
	order *list.List // front = most recently used
	byID  map[string]*list.Element
}

func newSlugCache(max int) *slugCache {
	return &slugCache{max: max, order: list.New(), byID: map[string]*list.Element{}}
}

// get returns the slug of the session for the account.
func (c *slugCache) get(account, sessionID string) (string, bool) {
	el, ok := c.byID[sessionID]
	if !ok {
		return "", false
	}
	e := el.Value.(*slugEntry)
	if e.account != "" && e.account != account {
		return "", false
	}
	c.order.MoveToFront(el)
	return e.slug, true
}

// has reports whether the session has an entry, whoever learned it.
func (c *slugCache) has(sessionID string) bool {
	_, ok := c.byID[sessionID]
	return ok
}

// put records the slug of the session, replacing an earlier entry.
func (c *slugCache) put(account, sessionID, slug string) {
	if slug == "" || sessionID == "" {
		return
	}
	if el, ok := c.byID[sessionID]; ok {
		e := el.Value.(*slugEntry)
		e.account, e.slug = account, slug
		c.order.MoveToFront(el)
		return
	}
	c.byID[sessionID] = c.order.PushFront(&slugEntry{session: sessionID, account: account, slug: slug})
	for c.order.Len() > c.max {
		last := c.order.Back()
		c.order.Remove(last)
		delete(c.byID, last.Value.(*slugEntry).session)
	}
}

func (c *slugCache) remove(sessionID string) {
	if el, ok := c.byID[sessionID]; ok {
		c.order.Remove(el)
		delete(c.byID, sessionID)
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
