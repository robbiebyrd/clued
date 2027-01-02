package reposettings

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/remote"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/statefile"
)

// NotFoundWait is how long a client does not ask again after a 404 that leaves it
// without an answer.
const NotFoundWait = time.Hour

// RetryAfter is how long this machine does not ask for the settings of a repository again
// after a request that brought no answer: its hooks would each wait for a server that is away.
const RetryAfter = time.Minute

// defaultLockWait is the LockWait of a Store that names none.
const defaultLockWait = 500 * time.Millisecond

// The files of a Store, below its Dir.
const (
	copiesName = "repositories" // a folder with one file for each slug
	lockName   = "repositories.lock"
	numberName = "repositories.seq" // the number of the last fetch, as text
)

var (
	// ErrAskLater is Renew without a request, since it cannot be made now. A later call can.
	ErrAskLater = errors.New("the server could not be asked now")
	// ErrNotKept is Renew with the server's own word on the settings, which could not be
	// written. They are in Store.Unkept alone.
	ErrNotKept    = errors.New("the server's answer could not be kept")
	errNumberGone = errors.New("the number of its request in repositories.seq was removed meanwhile, by a logout or by hand")
	// ErrLocked is a lock that was not taken in time.
	ErrLocked = errors.New("another process is writing the repository settings")
	// ErrNotLinked is a decision for a server or an account that the machine is not
	// linked to now.
	ErrNotLinked = errors.New("the machine is no longer linked to the server and account of this decision")
)

// Identity is the server and the account that a copy came from. A client knows its
// account only by its credential, so a new login counts as another account.
type Identity struct {
	Server     string `json:"server"`
	Credential string `json:"credential"` // a fingerprint, never the credential itself
}

// IdentityOf is the identity that cfg's requests have, and false in local mode or for an
// address without a scheme or a host. Server is the address in one spelling and without
// a login; a login in the address counts for Credential. As in remote.New, the server
// key counts only when there is no token.
func IdentityOf(cfg session.Config) (Identity, bool) {
	if !cfg.Remote() {
		return Identity{}, false
	}
	u, err := url.Parse(cfg.ServerURL)
	if err != nil || u.Scheme == "" || u.Hostname() == "" {
		return Identity{}, false
	}
	credential := cfg.ServerToken
	if credential == "" {
		credential = cfg.ServerKey
	}
	if u.User != nil {
		credential += "\n" + u.User.String()
	}
	sum := sha256.Sum256([]byte("clued-repo-settings\n" + credential))
	server := strings.ToLower(u.Scheme+"://"+u.Host) + strings.TrimRight(u.EscapedPath(), "/")
	return Identity{Server: server, Credential: hex.EncodeToString(sum[:16])}, true
}

// Mark records that this machine announced a loosening value.
type Mark struct {
	Key     string          `json:"key"`
	Value   json.RawMessage `json:"value"`
	From    string          `json:"from"`
	Session string          `json:"session"` // the one it was announced in
	Told
}

// Copy is what a client keeps of a repository's settings.
type Copy struct {
	Answer        Answer    `json:"answer"`           // empty when the server refused one
	Client        string    `json:"client,omitempty"` // the version of the client that wrote Answer
	Identity      Identity  `json:"identity"`
	Fetch         uint64    `json:"fetch"`                    // the number of the last fetch whose outcome was the server's own word on this copy
	OthersFetch   bool      `json:"others_fetch,omitempty"`   // Fetch had the server's word to a login before this one, which has had none
	LastAnswered  time.Time `json:"last_answered,omitzero"`   // when the server last gave or confirmed Answer
	Checked       time.Time `json:"checked,omitzero"`         // when a fetch last ended, also one that failed
	Failed        bool      `json:"failed,omitempty"`         // the fetch at Checked brought no answer
	NotFoundUntil time.Time `json:"not_found_until,omitzero"` // after a 404 that left no answer: when to ask again
	Announced     []Mark    `json:"announced,omitempty"`
	GuidanceShown string    `json:"guidance_shown,omitempty"` // the GuidanceRevision shown last
	AskedSession  string    `json:"asked_session,omitempty"`  // the last session in which a prompt asked about the checkout, or named folders that are captured again

	// InHand is a copy of Unkept that may not be written, nor what follows from it: what it was
	// asked for was removed meanwhile, as a logout does.
	InHand bool `json:"-"`
}

// GuidanceRevision is a hash of the guidance alone, and empty without any: what
// Announce takes as the guidance that was shown. Who changed it and when do not count,
// since an author's name goes with that person's rights while the guidance stays.
func (a Answer) GuidanceRevision() string {
	if len(a.Guidance) == 0 {
		return ""
	}
	texts := make([]Text, len(a.Guidance))
	for i, text := range a.Guidance {
		texts[i] = Text{From: text.From, Name: text.Name, Text: text.Text}
	}
	return Answer{Guidance: texts}.WithRevision().Revision
}

// OutcomeKind is how a fetch ended.
type OutcomeKind int

// The kinds of an Outcome.
const (
	Fresh    OutcomeKind = iota // a new answer
	Same                        // 304: the answer of the revision sent still holds
	Gone                        // 401 or 403 of the server
	NotFound                    // 404 of the server
	NoRoute                     // 404 of a server without the route, or of something in between
	Failed                      // no answer that can be used
)

// Outcome is what a fetch brought.
type Outcome struct {
	Kind     OutcomeKind
	Answer   Answer // of Fresh
	Revision string // of Same: the one that the request sent
}

// Store keeps the copies of a machine. Whatever writes takes one lock, which waits
// for LockWait; without the lock nothing is written, and that is an error.
type Store struct {
	Dir      string           // the folder of config.json, an absolute path
	Now      func() time.Time // nil is time.Now
	LockWait time.Duration    // 0 is 500 ms
	Client   string           // the version of this client; empty is remote.Version
	Unkept   *Unkept          // of this process; nil keeps none
	Call     Call             // the one that asks; Folders goes by it
}

// Unkept is the copies with the server's own word that could not be written, for the process
// that asked. There each counts as the one on disk, until a later fetch is there.
type Unkept struct {
	mu     sync.Mutex
	copies map[string]Copy     // by slug
	failed map[string]Identity // who had no answer, in a request that could not be written down either; by slug
}

// gaveNone records that the server gave id no answer about slug, which no copy has.
func (u *Unkept) gaveNone(slug string, id Identity) {
	if u == nil {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.failed == nil {
		u.failed = map[string]Identity{}
	}
	u.failed[slug] = id
}

func (u *Unkept) hadNone(slug string, id Identity) bool {
	if u == nil {
		return false
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	of, ok := u.failed[slug]
	return ok && of == id
}

func (u *Unkept) put(slug string, c Copy) {
	if u == nil {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.copies == nil {
		u.copies = map[string]Copy{}
	}
	u.copies[slug] = c
}

// drop forgets the copy for slug, as a later one is on disk.
func (u *Unkept) drop(slug string) {
	if u == nil {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	delete(u.copies, slug)
}

// all is the copies now.
func (u *Unkept) all() map[string]Copy {
	if u == nil {
		return nil
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	return maps.Clone(u.copies)
}

// checkDir is an error when Dir is no absolute path. In a hook the working directory is
// the repository, which could hold a copy, and a yes to its settings, of its own.
func (s Store) checkDir() error {
	if !filepath.IsAbs(s.Dir) {
		return errors.New("the folder of the repository settings is not an absolute path")
	}
	return nil
}

// Path is the file of the copy for slug.
func (s Store) Path(slug string) string {
	return filepath.Join(s.Dir, copiesName, slug+".json")
}

// Read is the copy for slug. One that cannot be read counts as missing, and the next
// fetch in which the server says something of it writes it again.
func (s Store) Read(slug string) (Copy, bool) {
	c, err := s.read(slug)
	return c, err == nil
}

func decodeCopy(data []byte) (Copy, error) {
	var c Copy
	// Each copy that was written names its identity.
	if json.Unmarshal(data, &c) != nil || c.Identity == (Identity{}) {
		return Copy{}, errors.New("the copy is damaged")
	}
	return c, nil
}

// Unanswered reports whether a client of the login id has to ask the server for the
// settings of a repository before it takes the copy, if has, for what is set there: no
// answer for id is in it, and the server has not said lately that there is none.
func (c Copy) Unanswered(has bool, now time.Time, id Identity) bool {
	switch {
	case !has || c.Identity != id || c.Checked.After(now):
		return true
	case !c.LastAnswered.IsZero():
		return false
	case c.Told(id): // a refusal, or that it knows no such project
		return c.Stale(now, id)
	}
	return !now.Before(c.NotFoundUntil)
}

// Begin is the number of a fetch that starts now: one more than the last one's.
func (s Store) Begin(ctx context.Context) (uint64, error) {
	release, err := s.lock(ctx)
	if err != nil {
		return 0, err
	}
	defer release()
	last, err := s.lastNumber()
	if err != nil {
		return 0, cannotWrite(numberName, noFetch, err)
	}
	n := last + 1
	return n, s.writeNumber(n)
}

// writeNumber makes n the number of the last fetch; the caller holds the lock.
func (s Store) writeNumber(n uint64) error {
	return cannotWrite(numberName, noFetch, statefile.WriteFile(filepath.Join(s.Dir, numberName), []byte(strconv.FormatUint(n, 10))))
}

// lastNumber is the number of the last fetch. When its file is missing or holds no
// number it is the highest of the copies, since a copy refuses every fetch up to its
// own number.
func (s Store) lastNumber() (uint64, error) {
	data, err := os.ReadFile(filepath.Join(s.Dir, numberName))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return 0, err
	}
	if n, err := strconv.ParseUint(strings.TrimSpace(string(data)), 10, 64); err == nil {
		return n, nil
	}
	files, err := os.ReadDir(filepath.Join(s.Dir, copiesName))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return 0, unreadableCopies(err)
	}
	var last uint64
	for _, file := range files {
		if slug, ok := strings.CutSuffix(file.Name(), ".json"); ok {
			c, _ := s.Read(slug)
			last = max(last, c.Fetch)
		}
	}
	return last, nil
}

// Commit writes the outcome of fetch n, which began as started, to the copy for slug,
// and reports whether it did. It does not when slug is no safe file name, when the
// server's own word of a fetch with this or a higher number is in the copy, or when
// current, which it asks under the lock, is no longer started: after a logout or
// another login. The Copy is the one that is there afterwards. The server's own word that
// cannot be written, for whatever reason, is in Unkept.
//
// The server's own word is Fresh, Gone, NotFound and a Same that confirmed the answer:
// only these give the copy the number n. Any other outcome writes what it changes and
// leaves the number, so that it does not shut out the answer of an earlier fetch. In the
// place of a copy that cannot be read it writes nothing, since one without settings would say
// that nothing is set there, and keeps the time of the request (FailedLately), but not where
// the folder of the copies cannot be read either: Unreadable says that.
func (s Store) Commit(ctx context.Context, slug string, n uint64, started Identity, current func() (Identity, bool), o Outcome) (Copy, bool, error) {
	if !session.SafeID(slug) {
		return Copy{}, false, nil
	}
	release, unlocked := s.lock(ctx)
	if unlocked == nil {
		defer release()
	}
	stored, unread := s.read(slug)
	if stored.InHand {
		stored, unread = s.readFile(slug)
	}
	if id, linked := current(); !linked || id != started {
		return stored, false, unlocked
	}
	if stored.Fetch >= n {
		if unlocked != nil {
			return stored, false, unlocked
		}
		return stored, false, s.raiseNumber(stored.Fetch)
	}
	next, answered := stored.after(o, started, s.client(), s.now())
	if unlocked != nil && !answered {
		return stored, false, unlocked
	}
	if !answered && unread != nil && !errors.Is(unread, fs.ErrNotExist) {
		if _, hidden := s.There(slug); hidden != nil {
			return stored, false, nil
		}
		return stored, false, s.writeFailure(slug, Failure{Identity: started, At: s.now()})
	}
	if next.Fetch = n; !answered {
		next.Fetch = stored.Fetch
		next.OthersFetch = stored.OthersFetch || stored.Identity != started && stored.Fetch > 0
	}
	err := unlocked
	if err == nil {
		err = s.write(slug, next)
	}
	if err != nil {
		if answered {
			s.Unkept.put(slug, next)
		}
		return stored, false, err
	}
	if answered {
		s.Unkept.drop(slug)
	}
	return next, true, nil
}

// holdInHand keeps the outcome of a fetch whose number is gone for this process alone, and
// reports whether it was the server's own word. asked is the answer that the request had the
// revision of: a 304 confirms it also when its copy was removed since, but not what this
// machine told of it. Only a fetch that begins later has a higher number than the copy gets.
func (s Store) holdInHand(slug string, asked Answer, id Identity, o Outcome) bool {
	c, err := s.readFile(slug)
	if err != nil || c.Identity != id {
		c = Copy{Identity: id, Fetch: c.Fetch, Answer: asked, Client: s.client()}
	}
	next, answered := c.after(o, id, s.client(), s.now())
	if !answered {
		return false
	}
	last, _ := s.lastNumber()
	next.Fetch, next.InHand = max(last, c.Fetch, 1), true
	s.Unkept.put(slug, next)
	return true
}

// numberGone reports whether the number n of a fetch that runs was removed since (Logout), also
// when another one began to count again. Nothing else makes the number lower.
func (s Store) numberGone(n uint64) bool {
	data, err := os.ReadFile(filepath.Join(s.Dir, numberName))
	if err != nil {
		return errors.Is(err, fs.ErrNotExist)
	}
	last, err := strconv.ParseUint(strings.TrimSpace(string(data)), 10, 64)
	return err == nil && last < n
}

// raiseNumber makes the number of the last fetch at least n, that of a copy. One that is
// behind, as in a file from a backup, would have each fetch up to n refused. The caller
// holds the lock.
func (s Store) raiseNumber(n uint64) error {
	last, err := s.lastNumber()
	if err != nil || last >= n {
		return cannotWrite(numberName, noFetch, err)
	}
	return s.writeNumber(n)
}

// after is c, the zero Copy for none, once a fetch for id by this version of the client
// ended with o at now, without its Fetch. answered reports whether o was the server's
// own word on the copy. A copy of another identity counts as none.
func (c Copy) after(o Outcome, id Identity, client string, now time.Time) (next Copy, answered bool) {
	if c.Identity != id {
		c = Copy{Identity: id}
	}
	switch o.Kind {
	case Fresh:
		next = Copy{
			Answer: o.Answer, Client: client, Identity: id, LastAnswered: now, Checked: now, AskedSession: c.AskedSession,
		}
		// What was shown of one authority's settings was not shown of another's.
		if o.Answer.Authority() == c.Answer.Authority() {
			for _, m := range c.Announced {
				if o.Answer.holds(m) {
					next.Announced = append(next.Announced, m)
				}
			}
			next.GuidanceShown = c.GuidanceShown
		}
		return next, true
	case Gone:
		return Copy{Identity: id, Checked: now}, true
	case NotFound:
		return Copy{Identity: id, Checked: now, NotFoundUntil: now.Add(NotFoundWait)}, true
	case NoRoute:
		// A page of something in between must not take away the settings that protect.
		if c.LastAnswered.IsZero() {
			return Copy{Identity: id, OthersFetch: c.OthersFetch, Checked: now, NotFoundUntil: now.Add(NotFoundWait)}, false
		}
	case Same:
		// A cleared copy has no revision, so nothing confirms it.
		if o.Revision != "" && o.Revision == c.Answer.Revision {
			c.LastAnswered, c.OthersFetch, answered = now, false, true
		}
	}
	c.Checked, c.Failed = now, o.Kind == Failed
	return c, answered
}

// Failure is a request that brought no answer, in a file of its own beside a copy that
// cannot be read and must stay.
type Failure struct {
	Identity Identity  `json:"identity"`
	At       time.Time `json:"at"`
}

func (s Store) failurePath(slug string) string {
	return filepath.Join(s.Dir, copiesName, slug+".failed")
}

// writeFailure writes f for slug; the caller holds the lock.
func (s Store) writeFailure(slug string, f Failure) error {
	data, err := json.Marshal(f)
	if err != nil {
		return err
	}
	return cannotWrite(copiesName+"/"+slug+".failed", askAgain, statefile.WriteFile(s.failurePath(slug), data))
}

// FailedLately reports whether a request of the login id for the settings of slug brought
// no answer less than RetryAfter ago. Whoever would ask takes that for the outcome of its
// own request. Where the copy was removed, the next one asks at once.
func (s Store) FailedLately(slug string, id Identity) bool {
	var f Failure
	if c, err := s.read(slug); err == nil {
		if !c.Failed {
			return false
		}
		f = Failure{c.Identity, c.Checked}
	} else if !session.SafeID(slug) || s.checkDir() != nil || errors.Is(err, fs.ErrNotExist) {
		return false
	} else if data, err := os.ReadFile(s.failurePath(slug)); err != nil || json.Unmarshal(data, &f) != nil {
		return false
	}
	now := s.now()
	return f.Identity == id && !f.At.After(now) && now.Sub(f.At) < RetryAfter
}

// NotKnown reports whether nothing tells the login id what is set for slug, of which the copy is
// c, has for whether there is one: the last request brought no answer, and none before it did. A
// refusal is an answer, and so is the 404 of a server without the route, also an earlier one: it
// has no settings to miss. A copy that is there and cannot be read is for Unreadable.
func (s Store) NotKnown(slug string, c Copy, has bool, id Identity) bool {
	if has && c.Identity == id {
		return c.Failed && c.LastAnswered.IsZero() && c.NotFoundUntil.IsZero() && !c.Told(id)
	}
	return s.Unkept.hadNone(slug, id)
}

// holds reports whether a still sets m's key to its value from its source.
func (a Answer) holds(m Mark) bool {
	setting, ok := a.Settings[m.Key]
	return ok && setting.From == m.From && sameValue(setting.Value, m.Value)
}

// sameValue compares two values by their meaning, as the copy's file spells one in
// another way than the server.
func sameValue(a, b json.RawMessage) bool {
	var x, y any
	return json.Unmarshal(a, &x) == nil && json.Unmarshal(b, &y) == nil && reflect.DeepEqual(x, y)
}

// Announce records in the copy for slug what this machine showed of it: the values
// shown, the guidance by its GuidanceRevision, and asked, the session in which a prompt
// put the question about the checkout or named folders that are captured again. An empty
// one leaves what is recorded. Of the first two it records only what the copy still
// holds, and nothing at all when there is no copy of id, or one that is InHand, which is
// ErrNotKept. A value that two events told at the
// same time has a mark of each, as it holds for the runs of both.
func (s Store) Announce(ctx context.Context, slug string, id Identity, shown []Mark, guidance, asked string) error {
	release, err := s.lock(ctx)
	if err != nil {
		return err
	}
	defer release()
	c, ok := s.Read(slug)
	if !ok || c.Identity != id {
		return nil
	}
	if c.InHand {
		return fmt.Errorf("what was told of the settings is not recorded: %w: %w", ErrNotKept, errNumberGone)
	}
	for _, m := range shown {
		known := slices.ContainsFunc(c.Announced, func(k Mark) bool {
			return k.Key == m.Key && k.From == m.From && sameValue(k.Value, m.Value) && k.Event == m.Event
		})
		if !known && c.Answer.holds(m) {
			c.Announced = append(c.Announced, m)
		}
	}
	if guidance != "" && guidance == c.Answer.GuidanceRevision() {
		c.GuidanceShown = guidance
	}
	if asked != "" {
		c.AskedSession = asked
	}
	return s.write(slug, c)
}

// LogoutFiles are the names of what Logout removes from the folder of the config file.
var LogoutFiles = []string{copiesName, DecisionsFile, FoldersFile, numberName}

// Logout removes every copy, every decision about a checkout, the excluded folders of every
// checkout and the number of the last fetch, with what a write that was cut off left of them.
// The machine must be unlinked before: a fetch that commits later then finds that it is, and
// one for a machine that stays linked that its number is gone (Renew). The lock stays, since it
// is held here. In the folder of the copies it removes only what this package writes, as the
// config file can be in a folder that has other things.
func (s Store) Logout(ctx context.Context) error {
	release, err := s.lock(ctx)
	if err != nil {
		return err
	}
	defer release()
	copies := filepath.Join(s.Dir, copiesName)
	var errs []error
	files, err := os.ReadDir(copies)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		errs = append(errs, unreadableCopies(err))
	}
	remove := func(path string) {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	others := false
	for _, file := range files {
		if name := file.Name(); !file.IsDir() && slices.Contains([]string{".json", ".failed", ".tmp"}, filepath.Ext(name)) {
			remove(filepath.Join(copies, name))
		} else {
			others = true
		}
	}
	if !others && len(errs) == 0 {
		remove(copies)
	}
	for _, name := range LogoutFiles[1:] {
		remove(filepath.Join(s.Dir, name))
		cut, _ := filepath.Glob(filepath.Join(literal(s.Dir), name+".*.tmp"))
		for _, path := range cut {
			remove(path)
		}
	}
	return errors.Join(errs...)
}

// lock takes the lock under which everything here is written.
func (s Store) lock(ctx context.Context) (release func(), err error) {
	if err := s.checkDir(); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return nil, cannotWrite(lockName, noFetch, err)
	}
	wait := s.LockWait
	if wait == 0 {
		wait = defaultLockWait
	}
	release, held, err := statefile.WaitLock(ctx, filepath.Join(s.Dir, lockName), time.Now().Add(wait), nil)
	if err != nil {
		return nil, cannotWrite(lockName, noFetch, fmt.Errorf("locking the repository settings: %w", err))
	}
	if held {
		return nil, ErrLocked
	}
	return release, nil
}

// write writes the copy for slug; the caller holds the lock.
func (s Store) write(slug string, c Copy) error {
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	path := s.Path(slug)
	err = os.MkdirAll(filepath.Dir(path), 0o700)
	if err == nil {
		err = statefile.WriteFile(path, data)
	}
	if err != nil {
		return cannotWrite(copiesName+"/"+slug+".json", askAgain, err)
	}
	_ = os.Remove(s.failurePath(slug)) // the copy has it
	return nil
}

func (s Store) client() string {
	if s.Client == "" {
		return remote.Version
	}
	return s.Client
}

func (s Store) now() time.Time {
	if s.Now == nil {
		return time.Now().UTC()
	}
	return s.Now().UTC()
}
