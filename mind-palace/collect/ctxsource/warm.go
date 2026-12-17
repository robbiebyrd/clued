package ctxsource

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/collect/ctxcache"
	"github.com/robbiebyrd/clued/mind-palace/collect/ctxdata"
)

// warmEvery is the least time between two warmings of one cache file.
const warmEvery = 2 * time.Second

// Warm collects ahead of a render the sources marked Warm whose cached
// collection is stale. It does nothing without a cache, or when the file was
// warmed less than warmEvery ago, so warmings that run at once collect once.
// The error names the sources that could not be collected, never what they
// read.
func (e *Engine) Warm(ctx context.Context) error {
	if e.CachePath == "" {
		return nil
	}
	claimed, err := e.claimWarm()
	if err != nil || !claimed {
		return err
	}
	var warm Registry
	var names []string
	for _, s := range e.Sources {
		if s.Warm {
			warm = append(warm, s)
			names = append(names, s.Name)
		}
	}
	values, err := e.resolve(ctx, names)
	var failed []string
	for _, s := range warm {
		if m := values[s.Field].Info(); m.State == ctxdata.Unavailable {
			failed = append(failed, fmt.Sprintf("%s unavailable (%s)", s.Name, errorClass(m.Error)))
		}
	}
	if len(failed) > 0 {
		err = errors.Join(errors.New(strings.Join(failed, ", ")), err)
	}
	return err
}

// claimWarm stamps the cache file as warmed now and reports whether this
// caller did: false when another warmed it less than warmEvery ago. The stamp
// is taken before collecting, under the file's lock; a lock that stays held
// leaves the warming to a later caller.
func (e *Engine) claimWarm() (claimed bool, err error) {
	now := e.now()()
	// A stamp in the future (the clock moved back) does not hold warming off.
	recent := func(at time.Time) bool { age := now.Sub(at); return age >= 0 && age < warmEvery }
	if recent(ctxcache.Load(e.CachePath).WarmedAt) {
		return false, nil
	}
	err = updateCache(e.CachePath, func(f *ctxcache.File) {
		if !recent(f.WarmedAt) {
			f.WarmedAt, claimed = now, true
		}
	})
	if errors.Is(err, ctxcache.ErrLocked) {
		return false, nil
	}
	return claimed && err == nil, err
}

// errorClass reduces Meta.Error to the causes that carry no text of the
// source's own.
func errorClass(cause string) string {
	switch cause {
	case "timeout", "unauthorized", "forbidden":
		return cause
	}
	return "failed"
}
