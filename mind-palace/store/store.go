// Package store defines the storage plugin interface for documents (plans and
// stories) and their templates, a plugin registry, and the fan-out MultiStore
// that keeps every enabled copy up to date. A plugin supports every document
// kind or none: the kind is a parameter of each call.
package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/config"
	"github.com/robbiebyrd/clued/mind-palace/model"
)

// forceKey marks a context whose writes were forced (WithForce).
type forceKey struct{}

// WithForce marks ctx as carrying a forced write: the service sets it when
// a caller overrides one of its rules with force (a workflow transition, an
// unfinished dependency, another assignee's claim). A store that enforces
// such rules itself, the clued server behind remotestore, reads it with
// Forced and asks for the same override (storeapi.ForceHeader); the other
// stores persist what they are given and ignore it.
func WithForce(ctx context.Context) context.Context {
	return context.WithValue(ctx, forceKey{}, true)
}

// Forced reports whether ctx was marked with WithForce.
func Forced(ctx context.Context) bool {
	f, _ := ctx.Value(forceKey{}).(bool)
	return f
}

// operationKey carries the service operation a write belongs to.
type operationKey struct{}

// WithOperation marks ctx with the service operation that causes the
// writes made with it ("setStatus", "create", "delete"): the service sets
// it before every store call. A store that forwards writes to a clued
// server, remotestore, sends it as storeapi.OperationHeader so the server
// can say what changed; the other stores ignore it.
func WithOperation(ctx context.Context, op string) context.Context {
	return context.WithValue(ctx, operationKey{}, op)
}

// Operation is the operation WithOperation set on ctx ("" when none).
func Operation(ctx context.Context) string {
	op, _ := ctx.Value(operationKey{}).(string)
	return op
}

// ErrNotFound is returned when a document or template does not exist in a store.
var ErrNotFound = errors.New("not found")

// ErrPrecondition is returned (possibly wrapped) by PutIf when the stored
// document is missing or its front_matter.updated is not the expected one:
// someone else wrote it since it was read.
var ErrPrecondition = errors.New("precondition failed: the document changed since it was read")

// ConditionalPutter is implemented by stores that can replace a document
// only while it is unchanged, atomically (the MongoDB plugin, the memory
// plugin, MultiStore over such a primary). PutIf writes d only when the
// stored document of the same kind and id exists and its
// front_matter.updated equals prevUpdated, and returns ErrPrecondition
// otherwise, writing nothing.
type ConditionalPutter interface {
	PutIf(ctx context.Context, d *model.Document, prevUpdated string) error
}

// PutIf writes d to s only while the stored document's updated is
// prevUpdated: through s.PutIf when s is a ConditionalPutter (atomic),
// else by reading the document and comparing before Put, which narrows but
// does not close the race with a concurrent writer.
func PutIf(ctx context.Context, s Store, d *model.Document, prevUpdated string) error {
	if c, ok := s.(ConditionalPutter); ok {
		return c.PutIf(ctx, d, prevUpdated)
	}
	cur, err := s.Get(ctx, d.Kind, d.ID())
	if errors.Is(err, ErrNotFound) {
		return fmt.Errorf("%w: %s %s does not exist", ErrPrecondition, d.Kind, d.ID())
	}
	if err != nil {
		return err
	}
	if cur.FrontMatter.Updated != prevUpdated {
		return fmt.Errorf("%w: %s %s is at %q, not %q", ErrPrecondition, d.Kind, d.ID(), cur.FrontMatter.Updated, prevUpdated)
	}
	return s.Put(ctx, d)
}

// Store is the persistence contract every storage plugin implements.
// Documents are keyed by kind and ID; Path is carried along so copies stay
// interchangeable. Business rules (validation, workflow, links) live in the
// service layer, not here: a store only persists what it is given.
type Store interface {
	// Name is the configured instance name (used by sync and error messages).
	Name() string
	// Driver is the plugin kind (file, sqlite, postgres, …).
	Driver() string
	// Init prepares the backend (creates directories, tables, indexes).
	Init(ctx context.Context) error
	Close() error

	// List returns every document of a kind, ordered by ID.
	List(ctx context.Context, kind string) ([]*model.Document, error)
	Get(ctx context.Context, kind, id string) (*model.Document, error)
	// Put creates or replaces the document with the same kind and ID. When
	// the document's Path differs from the stored one (rename, archive) the
	// store moves it.
	Put(ctx context.Context, d *model.Document) error
	Delete(ctx context.Context, kind, id string) error

	// Templates are kept per kind.
	ListTemplates(ctx context.Context, kind string) ([]*model.Template, error)
	GetTemplate(ctx context.Context, kind, id string) (*model.Template, error)
	PutTemplate(ctx context.Context, t *model.Template) error
	DeleteTemplate(ctx context.Context, kind, id string) error
}

// Factory builds a store from its configuration. dirs maps each kind name
// to its configured directory, which file-like plugins use as their default
// roots.
type Factory func(def config.StorageDef, dirs map[string]string) (Store, error)

var (
	regMu     sync.RWMutex
	factories = map[string]Factory{}
)

// Register adds a plugin driver. Plugins call it from init().
func Register(driver string, f Factory) {
	regMu.Lock()
	defer regMu.Unlock()
	factories[driver] = f
}

// Drivers lists the registered plugin drivers.
func Drivers() []string {
	regMu.RLock()
	defer regMu.RUnlock()
	out := make([]string, 0, len(factories))
	for k := range factories {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Open builds a store from a definition using the registered factory.
func Open(def config.StorageDef, dirs map[string]string) (Store, error) {
	regMu.RLock()
	f, ok := factories[def.Kind]
	regMu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("storage %q: unknown kind %q (registered: %v)", def.Name, def.Kind, Drivers())
	}
	return f(def, dirs)
}

// OpenAll builds and initialises every enabled store from the configuration.
func OpenAll(ctx context.Context, cfg *config.Config) (*MultiStore, error) {
	var stores []Store
	for _, def := range cfg.EnabledStorage() {
		s, err := Open(def, cfg.Dirs())
		if err != nil {
			closeAll(stores)
			return nil, err
		}
		if err := s.Init(ctx); err != nil {
			closeAll(stores)
			return nil, fmt.Errorf("storage %q: init: %w", def.Name, err)
		}
		stores = append(stores, s)
	}
	if len(stores) == 0 {
		return nil, errors.New("no storage plugin is enabled")
	}
	return NewMulti(stores...), nil
}

func closeAll(stores []Store) {
	for _, s := range stores {
		_ = s.Close()
	}
}

// FanoutError reports stores that failed during a fan-out write. The write
// succeeded on the stores not listed.
type FanoutError struct {
	Op     string
	Failed map[string]error
}

func (e *FanoutError) Error() string {
	names := make([]string, 0, len(e.Failed))
	for n := range e.Failed {
		names = append(names, n)
	}
	sort.Strings(names)
	s := fmt.Sprintf("%s failed on %d store(s):", e.Op, len(names))
	for _, n := range names {
		s += fmt.Sprintf(" %s: %v;", n, e.Failed[n])
	}
	return s + " run `mind-palace sync` to reconcile"
}

// Locker is implemented by stores that can hold an exclusive lock on a
// document across processes (the file store, for agents sharing one
// checkout). Lock blocks until the lock is held or ctx is done; unlock
// releases it.
type Locker interface {
	Lock(ctx context.Context, kind, id string) (unlock func(), err error)
}

// Lock takes the primary store's lock on a document when the primary is a
// Locker, else its lease (LeaseLock with DefaultLeaseTTL) when it is a
// Leaser; otherwise it holds nothing and returns at once.
func (m *MultiStore) Lock(ctx context.Context, kind, id string) (func(), error) {
	switch p := m.Primary().(type) {
	case Locker:
		return p.Lock(ctx, kind, id)
	case Leaser:
		return LeaseLock(ctx, p, kind, id, DefaultLeaseTTL)
	}
	return func() {}, nil
}

// AcquireLease takes the primary's lease (Leaser); ErrNoLease when the
// primary keeps none.
func (m *MultiStore) AcquireLease(ctx context.Context, kind, id string, ttl time.Duration) (string, error) {
	if l, ok := m.Primary().(Leaser); ok {
		return l.AcquireLease(ctx, kind, id, ttl)
	}
	return "", ErrNoLease
}

// ReleaseLease releases the primary's lease; ErrNoLease when it keeps none.
func (m *MultiStore) ReleaseLease(ctx context.Context, kind, id, lease string) error {
	if l, ok := m.Primary().(Leaser); ok {
		return l.ReleaseLease(ctx, kind, id, lease)
	}
	return ErrNoLease
}

// DefaultLeaseTTL is how long a lease lives unless released: long enough
// for a claim (read, check, write), short enough that a crashed holder
// does not block the document for long.
const DefaultLeaseTTL = 30 * time.Second

// Lease errors.
var (
	// ErrLeased: someone else holds an unexpired lease on the document.
	ErrLeased = errors.New("the document is leased by someone else")
	// ErrNoLease: the store keeps no leases.
	ErrNoLease = errors.New("the store keeps no leases")
)

// Leaser is implemented by stores that keep an exclusive, expiring lease
// on a document that every process sharing the store sees (the MongoDB
// plugin; the memory plugin within one process). AcquireLease takes the
// lease for ttl when it is free or expired and returns its id, or
// ErrLeased at once; ReleaseLease ends it when lease is still the holder
// (releasing an expired or taken-over lease is not an error). The clued
// server's lock routes (storeapi) are built on it.
type Leaser interface {
	AcquireLease(ctx context.Context, kind, id string, ttl time.Duration) (lease string, err error)
	ReleaseLease(ctx context.Context, kind, id, lease string) error
}

// LeaseLock holds l's lease on a document like Locker.Lock: it retries
// AcquireLease until the lease is taken or ctx is done, and the returned
// function releases it.
func LeaseLock(ctx context.Context, l Leaser, kind, id string, ttl time.Duration) (func(), error) {
	for {
		lease, err := l.AcquireLease(ctx, kind, id, ttl)
		if err == nil {
			return func() {
				rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
				defer cancel()
				_ = l.ReleaseLease(rctx, kind, id, lease)
			}, nil
		}
		if !errors.Is(err, ErrLeased) {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("%s %s: %w (%v)", kind, id, ErrLeased, ctx.Err())
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// NewLeaseID returns a random lease id (128 bits, hex).
func NewLeaseID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// MemLeases is an in-process Leaser: the memory plugin's, and storeapi's
// for stores that keep none (which then serialise only within one server
// process). The zero value is ready to use.
type MemLeases struct {
	mu     sync.Mutex
	leases map[string]memLease
	// Now is the clock (time.Now when nil).
	Now func() time.Time
}

type memLease struct {
	id      string
	expires time.Time
}

func (m *MemLeases) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

// AcquireLease implements Leaser.
func (m *MemLeases) AcquireLease(_ context.Context, kind, id string, ttl time.Duration) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.leases == nil {
		m.leases = map[string]memLease{}
	}
	k, now := kind+"/"+id, m.now()
	if cur, ok := m.leases[k]; ok && now.Before(cur.expires) {
		return "", ErrLeased
	}
	l := memLease{id: NewLeaseID(), expires: now.Add(ttl)}
	m.leases[k] = l
	return l.id, nil
}

// ReleaseLease implements Leaser.
func (m *MemLeases) ReleaseLease(_ context.Context, kind, id, lease string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := kind + "/" + id
	if cur, ok := m.leases[k]; ok && cur.id == lease {
		delete(m.leases, k)
	}
	return nil
}

// MultiStore fans writes out to every store and reads from the primary (the
// first one). It implements Store itself so the service does not care how
// many copies exist.
type MultiStore struct {
	stores []Store
	// local and localState guard a copy against overwriting hand edits
	// (TrackLocal); nil when nothing is tracked.
	local      Store
	localState *LocalState
}

// NewMulti wraps one or more stores. The first is the primary.
func NewMulti(stores ...Store) *MultiStore {
	return &MultiStore{stores: stores}
}

// Stores returns the wrapped stores in order (primary first).
func (m *MultiStore) Stores() []Store { return m.stores }

// Primary returns the read store.
func (m *MultiStore) Primary() Store { return m.stores[0] }

// Find returns a wrapped store by name.
func (m *MultiStore) Find(name string) (Store, bool) {
	for _, s := range m.stores {
		if s.Name() == name {
			return s, true
		}
	}
	return nil, false
}

func (m *MultiStore) Name() string   { return "multi" }
func (m *MultiStore) Driver() string { return "multi" }

func (m *MultiStore) Init(ctx context.Context) error {
	for _, s := range m.stores {
		if err := s.Init(ctx); err != nil {
			return fmt.Errorf("storage %q: %w", s.Name(), err)
		}
	}
	return nil
}

func (m *MultiStore) Close() error {
	var errs []error
	for _, s := range m.stores {
		if err := s.Close(); err != nil {
			errs = append(errs, fmt.Errorf("storage %q: %w", s.Name(), err))
		}
	}
	return errors.Join(errs...)
}

func (m *MultiStore) List(ctx context.Context, kind string) ([]*model.Document, error) {
	return m.Primary().List(ctx, kind)
}

func (m *MultiStore) Get(ctx context.Context, kind, id string) (*model.Document, error) {
	return m.Primary().Get(ctx, kind, id)
}

func (m *MultiStore) ListTemplates(ctx context.Context, kind string) ([]*model.Template, error) {
	return m.Primary().ListTemplates(ctx, kind)
}

func (m *MultiStore) GetTemplate(ctx context.Context, kind, id string) (*model.Template, error) {
	return m.Primary().GetTemplate(ctx, kind, id)
}

// fanout runs fn on every store. The primary must succeed; failures on the
// other copies are reported as a FanoutError after all stores were tried.
// A primary ErrNotFound is returned as is so callers can detect it.
func (m *MultiStore) fanout(op string, fn func(s Store) error) error {
	failed := map[string]error{}
	for i, s := range m.stores {
		if err := fn(s); err != nil {
			if i == 0 {
				if errors.Is(err, ErrNotFound) {
					return ErrNotFound
				}
				return fmt.Errorf("%s on primary store %q: %w", op, s.Name(), err)
			}
			if errors.Is(err, ErrNotFound) {
				continue // already gone on this copy
			}
			failed[s.Name()] = err
		}
	}
	if len(failed) > 0 {
		return &FanoutError{Op: op, Failed: failed}
	}
	return nil
}

// Put writes d to every store. With a tracked local copy (TrackLocal) it
// first refuses, writing nothing, when that copy holds a hand edit the
// write would overwrite (ErrLocalEdit), and records the copy afterwards.
func (m *MultiStore) Put(ctx context.Context, d *model.Document) error {
	if err := m.checkLocal(ctx, d.Kind, d.ID()); err != nil {
		return err
	}
	err := m.fanout("put "+d.Kind+" "+d.ID(), func(s Store) error { return s.Put(ctx, d.Clone()) })
	if m.local != nil && m.localWritten(err) {
		m.recordLocal(ctx, d.Kind, d.ID())
	}
	return err
}

// PutIf writes d to the primary only while its stored copy's updated is
// prevUpdated (see the package function PutIf), then fans it out to the
// other stores as Put does. A failed precondition writes nothing anywhere
// and returns ErrPrecondition.
func (m *MultiStore) PutIf(ctx context.Context, d *model.Document, prevUpdated string) error {
	if err := m.checkLocal(ctx, d.Kind, d.ID()); err != nil {
		return err
	}
	first := true
	err := m.fanout("put "+d.Kind+" "+d.ID(), func(s Store) error {
		if first {
			first = false
			return PutIf(ctx, s, d.Clone(), prevUpdated)
		}
		return s.Put(ctx, d.Clone())
	})
	if m.local != nil && m.localWritten(err) {
		m.recordLocal(ctx, d.Kind, d.ID())
	}
	return err
}

func (m *MultiStore) Delete(ctx context.Context, kind, id string) error {
	err := m.fanout("delete "+kind+" "+id, func(s Store) error { return s.Delete(ctx, kind, id) })
	if m.local != nil && m.localWritten(err) {
		m.localState.drop(kind, id)
	}
	return err
}

func (m *MultiStore) PutTemplate(ctx context.Context, t *model.Template) error {
	return m.fanout("put "+t.Kind+" template "+t.ID, func(s Store) error {
		c := *t
		return s.PutTemplate(ctx, &c)
	})
}

func (m *MultiStore) DeleteTemplate(ctx context.Context, kind, id string) error {
	return m.fanout("delete "+kind+" template "+id, func(s Store) error { return s.DeleteTemplate(ctx, kind, id) })
}

var (
	_ Store             = (*MultiStore)(nil)
	_ ConditionalPutter = (*MultiStore)(nil)
	_ Leaser            = (*MultiStore)(nil)
	_ Leaser            = (*MemLeases)(nil)
)
