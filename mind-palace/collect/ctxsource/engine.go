package ctxsource

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/collect/ctxcache"
	"github.com/robbiebyrd/clued/mind-palace/collect/ctxdata"
	"github.com/robbiebyrd/clued/mind-palace/remote"
)

// cacheWriteTries and cacheWriteWait bound how long a render waits for the
// cache file's lock before it gives up on writing: the values it collected
// are returned either way.
const (
	cacheWriteTries = 3
	cacheWriteWait  = 20 * time.Millisecond
)

// Engine resolves sources to values, collecting only those whose cached
// collection is stale.
type Engine struct {
	Sources   Registry
	CachePath string // "" = no cache
	// Budget bounds the whole resolution; a source still running when it
	// ends is abandoned and reported unavailable. 0 is no bound.
	Budget time.Duration
	Now    func() time.Time // nil is time.Now
	// Refresh collects every source, cached or not, and caches what it
	// collected as usual.
	Refresh bool
}

type outcome struct {
	value  ctxdata.Value
	err    error
	cached bool   // the value came from the cache
	store  bool   // the value is fresh and may be cached
	sum    string // the fingerprint taken before collecting
}

// Resolve returns the value of each named source, keyed by Source.Field;
// unknown names are skipped. Sources run side by side. A source that could
// not be collected yields an unavailable value that holds no data.
func (e *Engine) Resolve(ctx context.Context, names []string) map[string]ctxdata.Value {
	// A cache that cannot be written is skipped: the render has its values.
	values, _ := e.resolve(ctx, names)
	return values
}

func (e *Engine) now() func() time.Time {
	if e.Now != nil {
		return e.Now
	}
	return time.Now
}

// resolve is Resolve with the error of caching what was collected.
func (e *Engine) resolve(ctx context.Context, names []string) (map[string]ctxdata.Value, error) {
	now := e.now()
	if e.Budget > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, e.Budget)
		defer cancel()
	}
	var cache ctxcache.File
	if e.CachePath != "" {
		cache = ctxcache.Load(e.CachePath)
	}

	var run []Source
	seen := map[string]bool{}
	for _, n := range names {
		if s, ok := e.Sources.ByName(n); ok && !seen[n] {
			seen[n] = true
			run = append(run, s)
		}
	}
	chans := make([]chan outcome, len(run))
	for i, s := range run {
		chans[i] = make(chan outcome, 1) // buffered: an abandoned source can still deliver
		go func() { chans[i] <- e.resolveOne(ctx, s, cache, now) }()
	}

	out := make(map[string]ctxdata.Value, len(run))
	collected := map[string]ctxcache.Entry{}
	for i, s := range run {
		sctx, cancel := sourceContext(ctx, s)
		var o outcome
		select {
		case o = <-chans[i]:
		case <-sctx.Done():
			// An answer already delivered wins over the deadline.
			select {
			case o = <-chans[i]:
			default:
				o = outcome{err: abandonedErr(ctx)}
			}
		}
		cancel()
		v := finish(s, o, now())
		out[s.Field] = v
		if o.store && v.Info().State == ctxdata.Fresh {
			if raw, err := json.Marshal(v); err == nil {
				collected[s.Name] = ctxcache.Entry{Fingerprint: o.sum, CollectedAt: v.Info().CollectedAt, Data: raw}
			}
		}
	}
	return out, e.write(ctx, collected)
}

// sourceContext bounds ctx by the source's own timeout.
func sourceContext(ctx context.Context, s Source) (context.Context, context.CancelFunc) {
	if s.Timeout > 0 {
		return context.WithTimeout(ctx, s.Timeout)
	}
	return context.WithCancel(ctx)
}

// abandonedErr says why a source was given up on: the render budget (or the
// caller) ended, or the source's own timeout did.
func abandonedErr(parent context.Context) error {
	if parent.Err() != nil {
		return fmt.Errorf("%w: %w", ErrBudget, parent.Err())
	}
	return context.DeadlineExceeded
}

// resolveOne takes the fingerprint, then serves the cache or collects. The
// fingerprint comes first, so a change that lands while collecting is never
// vouched for by the sum taken after it.
func (e *Engine) resolveOne(ctx context.Context, s Source, cache ctxcache.File, now func() time.Time) (o outcome) {
	sctx, cancel := sourceContext(ctx, s)
	defer cancel()
	defer func() {
		if r := recover(); r != nil {
			o = outcome{err: fmt.Errorf("%w: %v", ErrPanic, r)}
		}
	}()

	cacheable := e.CachePath != "" && !s.Rule.Always
	if cacheable {
		var ok bool
		if s.Rule.Fingerprint != nil {
			o.sum, ok = s.Rule.Fingerprint(sctx)
		} else {
			ok = true
		}
		if !ok {
			cacheable = false
		} else if v, hit := fromCache(s, cache, o.sum, now()); hit && !e.Refresh {
			o.value, o.cached = v, true
			return o
		}
	}
	v, err := s.Collect(sctx)
	// A collection that ran past the budget or the source's own timeout is
	// not accepted, whatever it returned, and the cause is the same one the
	// waiting side reports.
	if ctx.Err() != nil {
		o.err = abandonedErr(ctx)
		return o
	}
	if sctx.Err() != nil {
		o.err = context.DeadlineExceeded
		return o
	}
	if err != nil {
		o.err = err
		return o
	}
	o.value = v
	// The value is cached only if the fingerprint still holds: a change while
	// collecting (a branch switch) would file the new state's data under the
	// old one's sum, to be served when that state comes back.
	o.store = cacheable
	if cacheable && s.Rule.Fingerprint != nil {
		sum, ok := s.Rule.Fingerprint(sctx)
		o.store = ok && sum == o.sum
	}
	return o
}

// fromCache returns the cached value of s when its fingerprint holds, it is
// within the rule's maximum age and it decodes as a fresh value.
func fromCache(s Source, cache ctxcache.File, sum string, now time.Time) (ctxdata.Value, bool) {
	en, ok := cache.Entries[s.Name]
	if !ok || en.Fingerprint != sum {
		return nil, false
	}
	if s.Rule.MaxAge > 0 {
		// A collection stamped in the future (the clock moved back) is as
		// good as expired.
		if age := now.Sub(en.CollectedAt); age < 0 || age >= s.Rule.MaxAge {
			return nil, false
		}
	}
	v := s.New()
	if err := json.Unmarshal(en.Data, v); err != nil || v.Info().State != ctxdata.Fresh {
		return nil, false
	}
	return v, true
}

// finish turns an outcome into the value the caller sees. Anything that is
// not Fresh or Disabled is replaced by an empty value of the source's type:
// no partial data and never an old value.
func finish(s Source, o outcome, at time.Time) ctxdata.Value {
	if o.cached {
		return o.value
	}
	if o.err == nil && o.value != nil {
		switch o.value.Info().State {
		case ctxdata.Fresh, ctxdata.Disabled:
			o.value.Info().CollectedAt = at
			return o.value
		}
		o.err = errors.New("source returned no state")
	}
	if o.err == nil {
		o.err = errors.New("source returned no value")
	}
	v := s.New()
	m := v.Info()
	m.State = ctxdata.Unavailable
	m.Error = errorText(o.err)
	if s.Sentinel != nil {
		m.Sentinel = s.Sentinel(o.err)
	}
	m.CollectedAt = at
	return v
}

// errorText is the short cause kept in Meta.Error.
func errorText(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, ErrBudget):
		return "timeout"
	case errors.Is(err, remote.ErrUnauthorized):
		return "unauthorized"
	case errors.Is(err, remote.ErrForbidden):
		return "forbidden"
	}
	line, _, _ := strings.Cut(err.Error(), "\n")
	return line
}

// write stores the collected entries in one update. A cache that stays
// locked is skipped: a later collection stores them.
func (e *Engine) write(ctx context.Context, entries map[string]ctxcache.Entry) error {
	if e.CachePath == "" || len(entries) == 0 {
		return nil
	}
	// The fingerprint is taken once more under the file's lock: a forget
	// stamps the source and then drops its entry under the same lock, so a
	// value collected before the forget is never written back after it.
	ctx = context.WithoutCancel(ctx)
	err := updateCache(e.CachePath, func(f *ctxcache.File) {
		for name, en := range entries {
			if s, ok := e.Sources.ByName(name); ok && s.Rule.Fingerprint != nil {
				if sum, ok := s.Rule.Fingerprint(ctx); !ok || sum != en.Fingerprint {
					continue
				}
			}
			f.Entries[name] = en
		}
	})
	if errors.Is(err, ctxcache.ErrLocked) {
		return nil
	}
	return err
}

// updateCache is ctxcache.Update, tried again while another writer holds the
// file.
func updateCache(path string, fn func(*ctxcache.File)) (err error) {
	for try := 0; try < cacheWriteTries; try++ {
		if err = ctxcache.Update(path, fn); !errors.Is(err, ctxcache.ErrLocked) {
			return err
		}
		time.Sleep(cacheWriteWait)
	}
	return err
}
