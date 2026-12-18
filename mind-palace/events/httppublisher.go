package events

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// MaxPublishBytes caps the body of one forward to the daemon's
	// /publish: {"events": [CloudEvent…]}.
	MaxPublishBytes = 1 << 20
	// httpPublisherFlush bounds Close.
	httpPublisherFlush = 500 * time.Millisecond
	// httpPublisherTimeout bounds one POST of the default client.
	httpPublisherTimeout = 2 * time.Second
	// maxDrainedBody is the most of an answer read so the connection can
	// be reused.
	maxDrainedBody = 64 << 10
)

// forwardTopics are the topics a local writer may forward to the daemon:
// the session-derived ones, which sessionevents publishes.
var forwardTopics = map[string]bool{
	TopicSession: true, TopicHook: true, TopicTranscript: true, TopicContext: true,
	TopicMemory: true, TopicLimits: true, TopicUsage: true,
}

// PublishRequest is the body a local writer posts to the daemon's /publish.
type PublishRequest struct {
	Events []CloudEvent `json:"events"`
}

// ErrNotForwardable is returned (wrapped) by Forwarded for an event the
// daemon does not take from a local writer.
var ErrNotForwardable = errors.New("not a forwardable event")

// Forwarded is a posted event as the daemon republishes it. Its type must be
// in the catalogue under a session-derived topic, its tier one of full,
// preview and notice, and its data a JSON value of at most MaxFullBytes. The
// route is rebuilt, never read from the writer: Account is account, Project
// comes from cluedproject and Session from cluedsession (the caller
// validates both). The derived envelope fields (source, cluedtopic,
// dataschema, specversion, datacontenttype) are recomputed, and the posted
// id, cluedseq and cluedepoch dropped for the hub to stamp.
func Forwarded(e CloudEvent, account string) (CloudEvent, error) {
	ti, ok := Lookup(e.Type)
	switch {
	case !ok:
		return CloudEvent{}, fmt.Errorf("%w: unknown type %q", ErrNotForwardable, e.Type)
	case !forwardTopics[ti.Topic]:
		return CloudEvent{}, fmt.Errorf("%w: topic %q is not session-derived", ErrNotForwardable, ti.Topic)
	}
	switch e.Payload {
	case TierFull, TierPreview, TierNotice:
	default:
		return CloudEvent{}, fmt.Errorf("%w: cluedpayload %q", ErrNotForwardable, e.Payload)
	}
	if len(e.Data) == 0 || bytes.Equal(bytes.TrimSpace(e.Data), []byte("null")) {
		return CloudEvent{}, fmt.Errorf("%w: no data", ErrNotForwardable)
	}
	if len(e.Data) > MaxFullBytes {
		return CloudEvent{}, fmt.Errorf("%w: data over %d bytes", ErrNotForwardable, MaxFullBytes)
	}
	source := "/accounts/self"
	if e.Project != "" {
		source = "/projects/" + e.Project
	}
	return CloudEvent{
		SpecVersion:     "1.0",
		Source:          source,
		Type:            e.Type,
		Subject:         e.Subject,
		Time:            e.Time.UTC(),
		DataContentType: "application/json",
		DataSchema:      SchemaBase + Short(e.Type) + ".json",
		Data:            e.Data,
		Topic:           ti.Topic,
		Project:         e.Project,
		Session:         e.Session,
		Payload:         e.Payload,
		Route:           Route{Account: account, Project: e.Project, Session: e.Session},
	}, nil
}

// HTTPPublisherOptions configures NewHTTPPublisher.
type HTTPPublisherOptions struct {
	// Client posts the batches (an http.Client with a 2 s timeout).
	Client *http.Client
	// QueueLen caps the queue of events waiting to be posted (256).
	QueueLen int
	// Token, when set, is the bearer each post sends, read when the post
	// is made (the daemon's publish-only token). When it reports none the
	// publisher fails closed: nothing is posted and the batch counts as
	// failed, unless SendWithoutToken is set. The token is never logged.
	Token func() (string, bool)
	// SendWithoutToken posts a batch with no bearer when Token reports none.
	// An explicit opt-in for tests; never the default.
	SendWithoutToken bool
}

// HTTPPublisherStats are an HTTPPublisher's counters: Sent counts the events
// the daemon accepted, Dropped those a full queue refused or Close left
// behind, Failed those whose post failed or was refused.
type HTTPPublisherStats struct {
	Sent    uint64 `json:"sent"`
	Dropped uint64 `json:"dropped"`
	Failed  uint64 `json:"failed"`
}

// HTTPPublisher is the Publisher of a local writer outside the daemon: it
// forwards events to the daemon's /publish. Publish enqueues and never
// blocks; one goroutine posts the queue as JSON bodies of at most
// MaxPublishBytes. Errors are counted, never returned or logged: with no
// daemon running, nothing happens.
type HTTPPublisher struct {
	url    string
	client *http.Client
	token  func() (string, bool)
	// bare posts without a bearer when token reports none (opt-in).
	bare bool
	q    chan CloudEvent

	closed    atomic.Bool
	stop      chan struct{}
	done      chan struct{}
	closeOnce sync.Once
	// ctx ends the post in flight when Close gives up.
	ctx    context.Context
	cancel context.CancelFunc

	sent, dropped, failed atomic.Uint64
}

// NewHTTPPublisher starts a publisher posting to url (the daemon's
// http://127.0.0.1:<port>/publish).
func NewHTTPPublisher(url string, o HTTPPublisherOptions) *HTTPPublisher {
	if o.Client == nil {
		o.Client = &http.Client{Timeout: httpPublisherTimeout}
	}
	if o.QueueLen <= 0 {
		o.QueueLen = DefaultQueueLen
	}
	p := &HTTPPublisher{
		url:    url,
		client: o.Client,
		token:  o.Token,
		bare:   o.SendWithoutToken,
		q:      make(chan CloudEvent, o.QueueLen),
		stop:   make(chan struct{}),
		done:   make(chan struct{}),
	}
	p.ctx, p.cancel = context.WithCancel(context.Background())
	go p.run()
	return p
}

// Publish enqueues e; a full queue, or a closed publisher, drops it.
func (p *HTTPPublisher) Publish(e CloudEvent) {
	if p.closed.Load() {
		p.dropped.Add(1)
		return
	}
	select {
	case p.q <- e:
	default:
		p.dropped.Add(1)
	}
}

// Close stops taking events and posts the queued ones, for at most 500 ms
// (less when ctx ends first). Past that the post in flight is abandoned and
// what is left is counted as dropped; a transport that ignores the
// cancellation is not waited for. Close returns ctx's error when the flush
// did not finish. It is idempotent.
func (p *HTTPPublisher) Close(ctx context.Context) error {
	p.closeOnce.Do(func() {
		p.closed.Store(true)
		close(p.stop)
	})
	ctx, cancel := context.WithTimeout(ctx, httpPublisherFlush)
	defer cancel()
	select {
	case <-p.done:
		return nil
	case <-ctx.Done():
		p.cancel()
		return ctx.Err()
	}
}

// Stats returns the counters.
func (p *HTTPPublisher) Stats() HTTPPublisherStats {
	return HTTPPublisherStats{Sent: p.sent.Load(), Dropped: p.dropped.Load(), Failed: p.failed.Load()}
}

func (p *HTTPPublisher) run() {
	defer close(p.done)
	defer p.cancel()
	for {
		select {
		case e := <-p.q:
			p.sendQueued(e)
		case <-p.stop:
			// Flush: what was queued before Close goes out too.
			for {
				select {
				case e := <-p.q:
					p.sendQueued(e)
				default:
					return
				}
			}
		}
	}
}

// sendQueued posts first and what is queued behind it, at most a queue's
// worth of events, in bodies of at most MaxPublishBytes.
func (p *HTTPPublisher) sendQueued(first CloudEvent) {
	const envelope = len(`{"events":[]}`)
	var batch []json.RawMessage
	size := envelope
	add := func(e CloudEvent) {
		raw, err := json.Marshal(e)
		if err != nil {
			p.failed.Add(1)
			return
		}
		if len(batch) > 0 && size+len(raw)+1 > MaxPublishBytes {
			p.post(batch)
			batch, size = nil, envelope
		}
		batch = append(batch, raw)
		size += len(raw) + 1
	}
	add(first)
	for more := cap(p.q) - 1; more > 0; more-- {
		select {
		case e := <-p.q:
			add(e)
		default:
			more = 0
		}
	}
	if len(batch) > 0 {
		p.post(batch)
	}
}

// post sends one batch. A failed or refused post counts its events as
// failed; once Close has given up they count as dropped.
func (p *HTTPPublisher) post(batch []json.RawMessage) {
	n := uint64(len(batch))
	if p.ctx.Err() != nil {
		p.dropped.Add(n)
		return
	}
	var bearer string
	if p.token != nil {
		tok, ok := p.token()
		switch {
		case ok:
			bearer = "Bearer " + tok
		case !p.bare:
			// Fail closed: no token, no post.
			p.failed.Add(n)
			return
		}
	}
	var body bytes.Buffer
	body.WriteString(`{"events":[`)
	for i, raw := range batch {
		if i > 0 {
			body.WriteByte(',')
		}
		body.Write(raw)
	}
	body.WriteString(`]}`)
	req, err := http.NewRequestWithContext(p.ctx, http.MethodPost, p.url, &body)
	if err != nil {
		p.failed.Add(n)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	if bearer != "" {
		req.Header.Set("Authorization", bearer)
	}
	res, err := p.client.Do(req)
	if err != nil {
		if p.ctx.Err() != nil {
			p.dropped.Add(n)
		} else {
			p.failed.Add(n)
		}
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, maxDrainedBody))
	res.Body.Close()
	if res.StatusCode/100 != 2 {
		p.failed.Add(n)
		return
	}
	p.sent.Add(n)
}
