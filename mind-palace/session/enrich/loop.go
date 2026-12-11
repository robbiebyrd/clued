// Package enrich runs session enrichers over stored documents.
package enrich

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

const defaultBatchLimit = 100

const (
	// FullSweepEvery is how often Loop reads an enricher's whole queue
	// (Store.Unenriched) rather than the part stored since its watermark
	// (Store.UnenrichedSince). The sweep is what finds a document the
	// watermark has passed: one whose result write failed, one put back by
	// Store.RequeueSkipped, or one stamped by a writer whose clock is
	// behind by more than WatermarkLag. Each sweep reads the collection
	// end to end, so the enrichers' sweeps are spread over the period.
	FullSweepEvery = 15 * time.Minute
	// WatermarkLag is how far before the start of a query that drained an
	// enricher's queue the next query begins, so a document stamped
	// before that start but committed after it is still read.
	WatermarkLag = 2 * time.Minute
)

// Policy decides per document whether an enricher runs for the account the
// document is stamped with ("" for a document without one). A document the
// policy refuses is marked skipped for that enricher, so it leaves the
// queue: switching the enricher on for the account later applies to new
// documents only, unless the caller also puts the account's skipped
// documents back with session.Store.RequeueSkipped, which Loop picks up
// at the enricher's next full sweep (within FullSweepEvery). A nil Policy
// runs every enricher for everyone.
type Policy func(ctx context.Context, accountID string, e session.Enricher) bool

// Loop runs a pass immediately and then once per interval until ctx is done.
// Pass errors are logged. A nil logger means slog.Default().
//
// Unlike Pass, each enricher keeps a watermark: once a query returns fewer
// documents than its batch limit (the queue is drained), the next one asks
// only for documents stored since WatermarkLag before that query began, which
// the store answers from its _id index. Pending documents are always rare
// next to enriched ones, so reading the whole queue on every tick would
// read every document of the collection on every tick. The whole queue is
// still read on the first pass and every FullSweepEvery after.
func Loop(ctx context.Context, store session.Store, enrichers []session.Enricher, interval time.Duration, logger *slog.Logger) {
	LoopWithPolicy(ctx, store, enrichers, nil, interval, logger)
}

// LoopWithPolicy is Loop with a per-account Policy.
func LoopWithPolicy(ctx context.Context, store session.Store, enrichers []session.Enricher, policy Policy, interval time.Duration, logger *slog.Logger) {
	if logger == nil {
		logger = slog.Default()
	}
	runLoop(ctx, store, enrichers, policy, interval, logger, time.Now)
}

// runLoop is LoopWithPolicy with the clock the watermarks read.
func runLoop(ctx context.Context, store session.Store, enrichers []session.Enricher, policy Policy, interval time.Duration, logger *slog.Logger, now func() time.Time) {
	marks := newWatermarks(len(enrichers), now())
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if err := pass(ctx, store, enrichers, policy, marks, now, logger); err != nil {
			logger.Error("enrichment pass failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Pass runs every enricher once, in order, over its unenriched documents.
// Enrich errors are recorded on the document with SetEnrichmentFailure,
// non-matching documents are marked skipped, a failed result write is left for
// the next pass to retry; query failures are logged and the pass moves on to the next enricher. Pass returns
// the first store write error, after finishing the pass.
func Pass(ctx context.Context, store session.Store, enrichers []session.Enricher, logger *slog.Logger) error {
	return PassWithPolicy(ctx, store, enrichers, nil, logger)
}

// PassWithPolicy is Pass with a per-account Policy.
func PassWithPolicy(ctx context.Context, store session.Store, enrichers []session.Enricher, policy Policy, logger *slog.Logger) error {
	return pass(ctx, store, enrichers, policy, nil, time.Now, logger)
}

// pass runs every enricher once; with marks (one per enricher) each reads
// from its watermark and moves it, without them each reads its whole queue.
func pass(ctx context.Context, store session.Store, enrichers []session.Enricher, policy Policy, marks []watermark, now func() time.Time, logger *slog.Logger) error {
	if logger == nil {
		logger = slog.Default()
	}
	var first error
	for i, e := range enrichers {
		var since time.Time
		started := now()
		if marks != nil {
			since = marks[i].start(started)
		}
		res, err := runEnricher(ctx, store, e, policy, since, logger)
		if marks != nil {
			marks[i].done(started, res)
		}
		if err != nil && first == nil {
			first = err
		}
	}
	return first
}

// result is how an enricher's query went.
type result int

const (
	queryFailed result = iota // the store returned an error
	moreLeft                  // a full batch: more may be pending
	drained                   // less than a batch: nothing else pending
)

// watermark is where an enricher's next query starts in its collection.
type watermark struct {
	since   time.Time // zero: read the whole queue
	sweepAt time.Time // when the next whole-queue read is due
	before  time.Time // since as it was when the current sweep began
}

// newWatermarks returns n watermarks that all read the whole queue first,
// with their following sweeps spread evenly over FullSweepEvery from now,
// so the enrichers do not all read their collections in the same pass.
func newWatermarks(n int, now time.Time) []watermark {
	marks := make([]watermark, n)
	for i := range marks {
		marks[i].sweepAt = now.Add(time.Duration(i) * FullSweepEvery / time.Duration(n))
	}
	return marks
}

// start returns the since of a query that begins at now, starting a sweep
// (a zero since) when one is due.
func (w *watermark) start(now time.Time) time.Time {
	if !now.Before(w.sweepAt) {
		w.before, w.since, w.sweepAt = w.since, time.Time{}, w.sweepAt.Add(FullSweepEvery)
		if w.sweepAt.Before(now) {
			w.sweepAt = now.Add(FullSweepEvery)
		}
	}
	return w.since
}

// done moves the watermark after a query that began at started: one that
// drained the queue moves it to WatermarkLag before started; a full batch
// leaves it, so the next query reads the same range again. So does a
// failed query, unless it read the whole queue: a store that is failing
// (often one too loaded to answer) is not asked to read the whole
// collection again on every tick, so the watermark goes back to where it
// was before the sweep, or to WatermarkLag before started when there was
// none (the first pass), and what the sweep missed waits for the next one.
func (w *watermark) done(started time.Time, res result) {
	switch {
	case res == drained:
		w.since = started.Add(-WatermarkLag)
	case res == queryFailed && w.since.IsZero():
		w.since = w.before
		if w.since.IsZero() {
			w.since = started.Add(-WatermarkLag)
		}
	}
}

// runEnricher enriches one batch of e's pending documents stored since
// since (all of them when it is zero) and reports how the query went.
func runEnricher(ctx context.Context, store session.Store, e session.Enricher, policy Policy, since time.Time, logger *slog.Logger) (result, error) {
	limit := e.BatchLimit
	if limit <= 0 {
		limit = defaultBatchLimit
	}
	docs, err := store.UnenrichedSince(ctx, e.Collection, e.Name, since, limit)
	if err != nil {
		logger.Error("enricher query failed", "enricher", e.Name, "collection", e.Collection, "error", err)
		return queryFailed, nil
	}
	res := moreLeft
	if len(docs) < limit {
		res = drained
	}
	var first error
	var batch []session.Doc
	for _, doc := range docs {
		if policy != nil {
			accountID, _ := doc.String("account_id")
			if !policy(ctx, accountID, e) {
				markSkipped(ctx, store, e, doc["_id"], logger)
				continue
			}
		}
		if e.EnrichBatch != nil {
			matched, err := safely(func() (bool, error) { return e.Matches(doc), nil })
			switch {
			case err != nil:
				if err := recordFailure(ctx, store, e, doc["_id"], err, logger); err != nil && first == nil {
					first = err
				}
			case !matched:
				markSkipped(ctx, store, e, doc["_id"], logger)
			default:
				batch = append(batch, doc)
			}
			continue
		}
		if err := enrichDoc(ctx, store, e, doc, logger); err != nil && first == nil {
			first = err
		}
	}
	if len(batch) > 0 {
		if err := enrichBatch(ctx, store, e, batch, logger); err != nil && first == nil {
			first = err
		}
	}
	return res, first
}

// enrichBatch calls EnrichBatch once over the matching docs and stores each
// result by position. A panic, or a result list of the wrong length, is
// recorded as every doc's failure.
func enrichBatch(ctx context.Context, store session.Store, e session.Enricher, docs []session.Doc, logger *slog.Logger) error {
	type batchResult struct {
		results []any
		errs    []error
	}
	r, err := safely(func() (batchResult, error) {
		results, errs := e.EnrichBatch(ctx, docs, store)
		return batchResult{results, errs}, nil
	})
	if err == nil && (len(r.results) != len(docs) || (r.errs != nil && len(r.errs) != len(docs))) {
		err = fmt.Errorf("enricher returned %d results and %d errors for %d documents", len(r.results), len(r.errs), len(docs))
	}
	var first error
	for i, doc := range docs {
		docErr := err
		if docErr == nil && r.errs != nil {
			docErr = r.errs[i]
		}
		if docErr == nil {
			if werr := store.SetEnrichment(ctx, e.Collection, doc["_id"], e.Name, r.results[i]); werr != nil {
				logger.Warn("enrichment write failed; will retry", "enricher", e.Name, "id", doc["_id"], "error", werr)
			}
			continue
		}
		if ferr := settle(ctx, store, e, doc["_id"], docErr, logger); ferr != nil && first == nil {
			first = ferr
		}
	}
	return first
}

// enrichDoc handles one queued doc. A non-matching doc is marked skipped so it
// leaves the queue; a failing mark is logged and retried on a later pass. An
// Enrich error or panic (or a Matches panic) is recorded as the doc's failure,
// and only a failure to record that is returned; an ErrSkip marks the doc
// skipped. A failed result write is logged and the doc left untouched so
// the next pass retries it.
func enrichDoc(ctx context.Context, store session.Store, e session.Enricher, doc session.Doc, logger *slog.Logger) error {
	id := doc["_id"]
	matched, err := safely(func() (bool, error) { return e.Matches(doc), nil })
	if err == nil && !matched {
		markSkipped(ctx, store, e, id, logger)
		return nil
	}
	if err == nil {
		var result any
		result, err = safely(func() (any, error) { return e.Enrich(ctx, doc, store) })
		if err == nil {
			if err := store.SetEnrichment(ctx, e.Collection, id, e.Name, result); err != nil {
				logger.Warn("enrichment write failed; will retry", "enricher", e.Name, "id", id, "error", err)
			}
			return nil
		}
	}
	return settle(ctx, store, e, id, err, logger)
}

// settle records an enrichment error: ErrSkip marks the doc skipped, any
// other error is its failure.
func settle(ctx context.Context, store session.Store, e session.Enricher, id any, err error, logger *slog.Logger) error {
	if errors.Is(err, session.ErrSkip) {
		markSkipped(ctx, store, e, id, logger)
		return nil
	}
	return recordFailure(ctx, store, e, id, err, logger)
}

func recordFailure(ctx context.Context, store session.Store, e session.Enricher, id any, err error, logger *slog.Logger) error {
	logger.Error("enricher failed", "enricher", e.Name, "id", id, "error", err)
	return store.SetEnrichmentFailure(ctx, e.Collection, id, e.Name, err.Error(), time.Now())
}

// markSkipped marks the doc skipped; a failing mark is logged and the doc
// comes back on a later pass.
func markSkipped(ctx context.Context, store session.Store, e session.Enricher, id any, logger *slog.Logger) {
	if err := store.SetEnrichmentSkipped(ctx, e.Collection, id, e.Name); err != nil {
		logger.Error("enricher skip mark failed", "enricher", e.Name, "id", id, "error", err)
	}
}

// safely runs f, turning a panic into an error so one faulty enricher cannot
// take down the process.
func safely[T any](f func() (T, error)) (result T, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	return f()
}
