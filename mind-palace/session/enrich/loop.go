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

// maxHeldPasses is how many passes in a row an enricher's page is read
// again because a document in it was held (session.ErrTransient) before
// the watermark moves on as it would have without the hold, and the held
// documents wait for the next full sweep: a provider that stays
// unavailable must not pin the queue.
const maxHeldPasses = 10

const (
	// FullSweepEvery is how often Loop reads an enricher's whole queue
	// rather than the part stored since its watermark
	// (Store.UnenrichedSince). The sweep is what finds a document the
	// watermark has passed: one whose result write failed, one put back by
	// Store.RequeueSkipped, or one stamped by a writer whose clock is
	// behind by more than WatermarkLag. A sweep pages through the queue in
	// _id order (Store.UnenrichedAfter), one batch a pass, so however many
	// batches it takes it reads the collection end to end once; the
	// enrichers' sweeps are spread over the period.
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
// still swept, a page a pass, from the first pass and every FullSweepEvery
// after.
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
// non-matching documents are marked skipped, a transient error
// (session.ErrTransient) and a failed result write are left for the next
// pass to retry; query failures are logged and the pass moves on to the
// next enricher. Pass returns the first store write error, after finishing
// the pass.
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
		read := func(limit int) ([]session.Doc, error) {
			return store.UnenrichedSince(ctx, e.Collection, e.Name, time.Time{}, limit)
		}
		started := now()
		var mark *watermark
		if marks != nil {
			mark = &marks[i]
			mark.start(started)
			read = mark.reader(ctx, store, e)
		}
		res, held, last, err := runEnricher(ctx, store, e, policy, read, logger)
		if mark != nil {
			mark.done(started, res, held, last)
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
	since    time.Time // where a query outside a sweep starts; zero: none yet
	sweepAt  time.Time // when the next sweep is due
	sweeping bool      // a sweep is under way: queries page through the whole queue
	began    time.Time // when the sweep began: it reads documents stored before then
	after    any       // the last _id the sweep has read; nil: from the first
	held     int       // passes in a row the same range was read again for a held document
}

// newWatermarks returns n watermarks that all start with a sweep, with
// their following sweeps spread evenly over FullSweepEvery from now, so
// the enrichers do not all read their collections in the same pass.
func newWatermarks(n int, now time.Time) []watermark {
	marks := make([]watermark, n)
	for i := range marks {
		marks[i].sweeping, marks[i].began = true, now
		marks[i].sweepAt = now.Add(time.Duration(i) * FullSweepEvery / time.Duration(n))
		if i == 0 {
			// Its offset is now: the sweep it starts with is that one.
			marks[i].sweepAt = now.Add(FullSweepEvery)
		}
	}
	return marks
}

// start begins a sweep when one is due at now and none is under way.
func (w *watermark) start(now time.Time) {
	if w.sweeping || now.Before(w.sweepAt) {
		return
	}
	w.sweeping, w.began, w.after = true, now, nil
	w.sweepAt = w.sweepAt.Add(FullSweepEvery)
	if w.sweepAt.Before(now) {
		w.sweepAt = now.Add(FullSweepEvery)
	}
}

// reader returns the query of e's next batch: the sweep's next page, or the
// documents stored since the watermark.
func (w *watermark) reader(ctx context.Context, store session.Store, e session.Enricher) func(limit int) ([]session.Doc, error) {
	if w.sweeping {
		after, before := w.after, w.began
		return func(limit int) ([]session.Doc, error) {
			return store.UnenrichedAfter(ctx, e.Collection, e.Name, after, before, limit)
		}
	}
	since := w.since
	return func(limit int) ([]session.Doc, error) {
		return store.UnenrichedSince(ctx, e.Collection, e.Name, since, limit)
	}
}

// done moves the watermark after a query that began at started; last is
// the _id of the last document it returned.
//
// A sweep reads the documents stored before it began, so it ends however
// fast new ones arrive. A full batch moves it past last, so the next page
// starts there and no page reads a document twice; a document that becomes
// pending behind the cursor (put back by RequeueSkipped, or a write that
// failed) waits for the next sweep. A page that drains the queue ends the
// sweep: every pending document stored before it began has been read, so
// the watermark moves to WatermarkLag before then, and the documents
// stored since are read from there. A failed page ends the sweep too and
// leaves the watermark where it was (a store that is failing, often one too
// loaded to answer, is not asked to read the collection again on every
// tick), or sets it to WatermarkLag before the sweep began when there was
// none (the first pass); what the sweep missed waits for the next one.
//
// Outside a sweep, a query that drained the queue moves the watermark to
// WatermarkLag before started; a full batch or a failure leaves it, so the
// next query reads the same range again.
//
// A query whose enricher held a document (a transient error: the provider
// refused for now) leaves everything as it was, in a sweep or not, so the
// next pass reads the same range and the document is tried again within
// one interval rather than at the next sweep; after maxHeldPasses such
// passes in a row the watermark moves as the query's result says, and the
// held documents wait for the next sweep.
func (w *watermark) done(started time.Time, res result, held bool, last any) {
	if held {
		w.held++
		if w.held <= maxHeldPasses {
			return
		}
	}
	w.held = 0
	switch {
	case w.sweeping && res == moreLeft:
		w.after = last
	case w.sweeping:
		w.sweeping, w.after = false, nil
		if res == drained || w.since.IsZero() {
			w.since = w.began.Add(-WatermarkLag)
		}
	case res == drained:
		w.since = started.Add(-WatermarkLag)
	}
}

// runEnricher enriches the batch of e's pending documents read returns
// and reports how the query went, whether a document was held
// (session.ErrTransient) and the _id of the last document read.
func runEnricher(ctx context.Context, store session.Store, e session.Enricher, policy Policy, read func(limit int) ([]session.Doc, error), logger *slog.Logger) (result, bool, any, error) {
	limit := e.BatchLimit
	if limit <= 0 {
		limit = defaultBatchLimit
	}
	docs, err := read(limit)
	if err != nil {
		logger.Error("enricher query failed", "enricher", e.Name, "collection", e.Collection, "error", err)
		return queryFailed, false, nil, nil
	}
	res := moreLeft
	if len(docs) < limit {
		res = drained
	}
	var last any
	if len(docs) > 0 {
		last = docs[len(docs)-1]["_id"]
	}
	var first error
	var anyHeld bool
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
		h, err := enrichDoc(ctx, store, e, doc, logger)
		anyHeld = anyHeld || h
		if err != nil && first == nil {
			first = err
		}
	}
	if len(batch) > 0 {
		h, err := enrichBatch(ctx, store, e, batch, logger)
		anyHeld = anyHeld || h
		if err != nil && first == nil {
			first = err
		}
	}
	return res, anyHeld, last, first
}

// enrichBatch calls EnrichBatch once over the matching docs and stores each
// result by position. A panic, or a result list of the wrong length, is
// recorded as every doc's failure. held reports whether a doc was left
// pending by a transient error.
func enrichBatch(ctx context.Context, store session.Store, e session.Enricher, docs []session.Doc, logger *slog.Logger) (held bool, first error) {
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
		h, ferr := settle(ctx, store, e, doc["_id"], docErr, logger)
		held = held || h
		if ferr != nil && first == nil {
			first = ferr
		}
	}
	return held, first
}

// enrichDoc handles one queued doc. A non-matching doc is marked skipped so it
// leaves the queue; a failing mark is logged and retried on a later pass. An
// Enrich error or panic (or a Matches panic) is recorded as the doc's failure,
// and only a failure to record that is returned; an ErrSkip marks the doc
// skipped; an ErrTransient leaves the doc untouched (held is true). A
// failed result write is logged and the doc left untouched so the next
// pass retries it.
func enrichDoc(ctx context.Context, store session.Store, e session.Enricher, doc session.Doc, logger *slog.Logger) (held bool, err error) {
	id := doc["_id"]
	matched, err := safely(func() (bool, error) { return e.Matches(doc), nil })
	if err == nil && !matched {
		markSkipped(ctx, store, e, id, logger)
		return false, nil
	}
	if err == nil {
		var result any
		result, err = safely(func() (any, error) { return e.Enrich(ctx, doc, store) })
		if err == nil {
			if err := store.SetEnrichment(ctx, e.Collection, id, e.Name, result); err != nil {
				logger.Warn("enrichment write failed; will retry", "enricher", e.Name, "id", id, "error", err)
			}
			return false, nil
		}
	}
	return settle(ctx, store, e, id, err, logger)
}

// settle records an enrichment error: ErrSkip marks the doc skipped, an
// ErrTransient leaves it pending (held is true, a warning is logged), any
// other error is its failure.
func settle(ctx context.Context, store session.Store, e session.Enricher, id any, err error, logger *slog.Logger) (held bool, ferr error) {
	switch {
	case errors.Is(err, session.ErrSkip):
		markSkipped(ctx, store, e, id, logger)
		return false, nil
	case errors.Is(err, session.ErrTransient):
		logger.Warn("enricher deferred; will retry", "enricher", e.Name, "id", id, "error", err)
		return true, nil
	}
	return false, recordFailure(ctx, store, e, id, err, logger)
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
