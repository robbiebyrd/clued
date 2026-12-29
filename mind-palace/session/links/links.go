// Package links knows what a session is about: the work items and documents
// outside the repository (tickets, pull requests, documents and designs) and
// the stories and plans that clued keeps for it (documents.go). It recognises them (Parse, FromURL, Scanner), stores them as session fields
// that session.Store.SetSessionMeta merges (Fields, Removal), checks such
// fields where they arrive over the network (Check), and reads a session's
// links back (Of).
//
// What clued detects and what the user says are kept apart, under
// session.LinksField and session.UserLinksField, so a later detection never
// changes or brings back what the user set or removed.
package links

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
)

// The kinds of a link.
const (
	KindTicket      = "ticket"
	KindPullRequest = "pull_request"
	KindDocument    = "document"
	KindDesign      = "design"
	KindStory       = "story" // of clued, by its id
	KindPlan        = "plan"  // of clued, by its id
	KindLink        = "link"  // anything else the user adds
)

// Kinds lists the kinds, in the order reports show them.
var Kinds = []string{KindTicket, KindPullRequest, KindDocument, KindDesign, KindStory, KindPlan, KindLink}

// The sources of a link: who named it.
const (
	SourceUser    = "user"    // the user, through the skill, the tool or the command
	SourcePrompt  = "prompt"  // a prompt
	SourceCommand = "command" // a shell command, or what creating with one printed
	SourceTool    = "tool"    // a fetch or an MCP call
	SourceSession = "session" // the agent's own pull request record
	SourceBranch  = "branch"  // the branch the session started on
)

// Link is one artifact a session is linked to. ID is what people call it
// (ACME-123, owner/repo#7), "" when it has no such name; a ticket named
// without its address has no URL.
type Link struct {
	Kind     string `json:"kind"`
	Provider string `json:"provider,omitempty"`
	ID       string `json:"id,omitempty"`
	URL      string `json:"url,omitempty"`
	Title    string `json:"title,omitempty"`
	Source   string `json:"source"`
	// SeenAt is when it was last named; zero when that is not known.
	SeenAt time.Time `json:"seen_at,omitzero"`
}

// Key identifies the link within a session: 16 hex characters. A ticket with
// a key of its own (ACME-123) is the same one with and without its address.
func (l Link) Key() string {
	name := l.URL
	if l.Kind == KindTicket && ticketKey.MatchString(l.ID) || name == "" {
		name = l.ID
	}
	sum := sha256.Sum256([]byte(l.Kind + "\x00" + name))
	return hex.EncodeToString(sum[:8])
}

// The attributes of a stored link. Each is a string.
const (
	attrState  = "state" // of a user's link: stateLinked or stateRemoved
	attrSeenAt = "seen_at"

	stateLinked  = "linked"
	stateRemoved = "removed"
)

var attrs = []string{"kind", "provider", "id", "url", "title", "source", attrSeenAt, attrState}

const (
	maxText = 2048 // of one attribute, in bytes
	// maxTitle is the longest title that is kept, in bytes.
	maxTitle = 200
	// maxFields is the most links one SetSessionMeta call may carry.
	maxFields = 100
	// MaxOf is the most links Of returns, and the most stories and plans
	// beside them.
	MaxOf = 50
)

// Fields are the session fields that store the links, seen at the time at:
// those of SourceUser under session.UserLinksField, the others under
// session.LinksField. An attribute a link does not have is left out, so that
// the stores keep the one they have. nil for no links.
func Fields(found []Link, at time.Time) session.Doc {
	out := session.Doc{}
	for _, l := range found {
		field := session.LinksField
		doc := session.Doc{"kind": l.Kind, "source": l.Source, attrSeenAt: at.UTC().Format(time.RFC3339)}
		if l.Source == SourceUser {
			field, doc[attrState] = session.UserLinksField, stateLinked
		}
		for k, v := range l.texts() {
			if v != "" {
				doc[k] = v
			}
		}
		if out[field] == nil {
			out[field] = session.Doc{}
		}
		out[field].(session.Doc)[l.Key()] = doc
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// texts are the attributes that say what the link is, "" for one it lacks.
func (l Link) texts() map[string]string {
	return map[string]string{"provider": l.Provider, "id": l.ID, "url": l.URL, "title": l.Title}
}

// Removal are the session fields that take the link off the session, for
// good: a later detection does not bring it back, the user adding it does.
func Removal(l Link, at time.Time) session.Doc {
	return session.Doc{session.UserLinksField: session.Doc{l.Key(): session.Doc{
		"kind": l.Kind, "source": SourceUser, attrSeenAt: at.UTC().Format(time.RFC3339), attrState: stateRemoved,
	}}}
}

var fieldKey = regexp.MustCompile(`^[0-9a-f]{16}$`)

// Check returns what is wrong with a value of session.LinksField or
// session.UserLinksField that came from a client: anything but what Fields
// and Removal make.
func Check(v any) error {
	entries, ok := asDoc(v)
	if !ok {
		return errors.New("links are an object by key")
	}
	if len(entries) > maxFields {
		return fmt.Errorf("at most %d links at once", maxFields)
	}
	for key, v := range entries {
		if !fieldKey.MatchString(key) {
			return errors.New("the key of a link is 16 hex characters")
		}
		link, ok := asDoc(v)
		if !ok {
			return errors.New("a link is an object")
		}
		for name, v := range link {
			s, ok := v.(string)
			if !ok || !slices.Contains(attrs, name) {
				return errors.New("a link has the text attributes " + strings.Join(attrs, ", "))
			}
			if len(s) > maxText {
				return fmt.Errorf("an attribute of a link has at most %d bytes", maxText)
			}
		}
		if kind, _ := link.String("kind"); !slices.Contains(Kinds, kind) {
			return errors.New("the kind of a link is one of " + strings.Join(Kinds, ", "))
		}
		if u, _ := link.String("url"); u != "" && webURL(u) == nil {
			return errors.New("the url of a link is an http or https address")
		}
	}
	return nil
}

// Of returns the links of a stored session, the user's first, then the ones
// named last, at most MaxOf (Capped): what is stored as links, the pull request the
// agent recorded (pr_link) and the ticket its branch is named after. What the
// user removed is left out, wherever it came from. r is the redactor of the
// session's account in the store that is read (redact.For), nil for none: the
// branch is stored as it is, so a ticket in it that masking hides is left out
// here. What is stored as links was masked when it was written and is returned
// as it is.
func Of(r *redact.Redactor, stored session.Doc) []Link {
	byKey := map[string]Link{}
	lastSeen := timeOf(stored["last_seen"])
	if branch, _ := stored.String("git_branch"); branch != "" {
		scan := &Scanner{Masks: r}
		for _, l := range scan.tickets(scan.textOf(branch), SourceBranch) {
			l.SeenAt = lastSeen
			byKey[l.Key()] = l
		}
	}
	if pr, _ := stored.String("pr_link"); pr != "" {
		if l, ok := FromURL(pr); ok {
			l.Source, l.SeenAt = SourceSession, lastSeen
			byKey[l.Key()] = l
		}
	}
	detected, _ := asDoc(stored[session.LinksField])
	for key, v := range detected {
		if l, _, ok := read(v); ok {
			byKey[key] = Over(byKey[key], l)
		}
	}
	users, _ := asDoc(stored[session.UserLinksField])
	for key, v := range users {
		l, state, ok := read(v)
		if state == stateRemoved {
			delete(byKey, key)
		} else if ok {
			byKey[key] = Over(byKey[key], l)
		}
	}
	out := make([]Link, 0, len(byKey))
	for _, l := range byKey {
		out = append(out, l)
	}
	slices.SortFunc(out, Compare)
	return Capped(out, MaxOf, func(l Link) Link { return l })
}

// Removed are the keys of the links that the user took off a stored session.
func Removed(stored session.Doc) []string {
	var out []string
	users, _ := asDoc(stored[session.UserLinksField])
	for key, v := range users {
		if _, state, _ := read(v); state == stateRemoved {
			out = append(out, key)
		}
	}
	return out
}

// AddedAt reports whether a stored session has a link that the user added at
// the time at.
func AddedAt(stored session.Doc, at time.Time) bool {
	users, _ := asDoc(stored[session.UserLinksField])
	for _, v := range users {
		if l, state, ok := read(v); ok && state != stateRemoved && l.SeenAt.Equal(at.Truncate(time.Second)) {
			return true
		}
	}
	return false
}

// Compare orders links: the user's first, then the ones named last.
func Compare(a, b Link) int {
	if mine := a.Source == SourceUser; mine != (b.Source == SourceUser) {
		if mine {
			return -1
		}
		return 1
	}
	return cmp.Or(b.SeenAt.Compare(a.SeenAt),
		cmp.Compare(slices.Index(Kinds, a.Kind), slices.Index(Kinds, b.Kind)),
		cmp.Compare(a.ID, b.ID), cmp.Compare(a.URL, b.URL))
}

// Over is upper with what only lower has, and the later of their times.
func Over(lower, upper Link) Link {
	for _, f := range []struct{ to, from *string }{
		{&upper.Provider, &lower.Provider}, {&upper.ID, &lower.ID}, {&upper.URL, &lower.URL}, {&upper.Title, &lower.Title},
	} {
		if *f.to == "" {
			*f.to = *f.from
		}
	}
	if upper.SeenAt.Before(lower.SeenAt) {
		upper.SeenAt = lower.SeenAt
	}
	return upper
}

// read is a stored link and its state; ok is false for one that is none.
func read(v any) (l Link, state string, ok bool) {
	d, isDoc := asDoc(v)
	if !isDoc {
		return Link{}, "", false
	}
	text := func(name string) string { s, _ := d.String(name); return s }
	l = Link{Kind: text("kind"), Provider: text("provider"), ID: text("id"), URL: text("url"), Title: text("title"),
		Source: text("source"), SeenAt: timeOf(d[attrSeenAt])}
	return l, text(attrState), l.Kind != "" && (l.ID != "" || l.URL != "")
}

func asDoc(v any) (session.Doc, bool) {
	switch d := v.(type) {
	case session.Doc:
		return d, true
	case map[string]any:
		return d, true
	}
	return nil, false
}

func timeOf(v any) time.Time {
	switch t := v.(type) {
	case time.Time:
		return t
	case string:
		if at, err := time.Parse(time.RFC3339, t); err == nil {
			return at
		}
	}
	return time.Time{}
}

var (
	ticketKey = regexp.MustCompile(`^[A-Z][A-Z0-9]{1,9}-[1-9][0-9]{0,6}$`)
	shortRef  = regexp.MustCompile(`^([\w.-]+/[\w.-]+)#([1-9][0-9]*)$`)
)

// Parse reads what a user names a link by: a web address, a ticket's key
// (ACME-123, also in lower case), owner/repo#7 on GitHub, or a story or plan by
// its file or by its id (0002-a3f) with the kind. kind, when given, overrides the
// kind an address is recognised as; owner/repo#7 is a pull request without it.
func Parse(ref, kind, title string) (Link, error) {
	ref = strings.TrimSpace(ref)
	if kind != "" && !slices.Contains(Kinds, kind) {
		return Link{}, fmt.Errorf("kind must be one of %s: %q", strings.Join(Kinds, ", "), kind)
	}
	l, err := parse(ref, kind)
	if err != nil {
		return Link{}, err
	}
	if kind != "" {
		l.Kind = kind
	}
	if title = clean(title); title != "" {
		l.Title = title
	}
	l.Source = SourceUser
	return l, nil
}

func parse(ref, kind string) (Link, error) {
	if l, ok, err := parseDocument(ref, kind); ok {
		return l, err
	}
	if l, ok := FromURL(ref); ok {
		return l, nil
	}
	if u := webURL(ref); u != nil {
		u.User = nil
		return Link{Kind: KindLink, URL: u.String()}, nil
	}
	if key := strings.ToUpper(ref); ticketKey.MatchString(key) {
		return Link{Kind: KindTicket, ID: key}, nil
	}
	if m := shortRef.FindStringSubmatch(ref); m != nil {
		path := "/pull/"
		if kind == KindTicket {
			path = "/issues/"
		}
		l, _ := FromURL("https://github.com/" + m[1] + path + m[2])
		return l, nil
	}
	return Link{}, fmt.Errorf("%q is not a web address, a ticket key (ACME-123), owner/repo#7 or the file of a story or plan", ref)
}

// webURL is s as an http or https address, nil when it is none.
func webURL(s string) *url.URL {
	if len(s) > maxText || strings.ContainsAny(s, " \t\r\n") {
		return nil
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || u.Scheme != "https" && u.Scheme != "http" {
		return nil
	}
	return u
}

// clean is a title on one line, cut to maxTitle.
func clean(title string) string {
	title = strings.Join(strings.Fields(title), " ")
	if len(title) <= maxTitle {
		return title
	}
	cut := maxTitle
	for !utf8.RuneStart(title[cut]) {
		cut--
	}
	return title[:cut]
}
