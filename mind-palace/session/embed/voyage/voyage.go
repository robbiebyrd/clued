// Package voyage is the session.Embedder over Voyage AI's embeddings
// endpoint, with plain net/http. It asks for int8 output at the configured
// dimension; the API key is sent as a bearer token and never appears in
// an error. The embedder can pace its requests (RequestsPerMinute) and
// holds back after a 429 for the Retry-After the answer carries.
package voyage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

// The defaults New applies to an empty model and a dimension of 0.
const (
	DefaultURL   = "https://api.voyageai.com/v1/embeddings"
	DefaultModel = "voyage-3.5"
	DefaultDim   = 512
)

// maxAnswerBytes bounds the answer read: 64 vectors of 2,048 numbers in
// JSON fit well under it.
const maxAnswerBytes = 16 << 20

// DefaultRetryAfter is how long an unpaced embedder holds its next request
// after a 429 that names no Retry-After; MaxRetryAfter caps the hold a
// Retry-After asks for.
const (
	DefaultRetryAfter = 20 * time.Second
	MaxRetryAfter     = 5 * time.Minute
)

// The fixed errors of a refused call. ErrRateLimited is transient
// (session.ErrTransient): the enrichment loop tries the lines again later.
var (
	ErrUnauthorized = errors.New("voyage: the API key was refused")
	ErrRateLimited  = session.Transient(errors.New("voyage: rate limited"))
)

// Embedder calls the Voyage AI embeddings endpoint. It is safe for
// concurrent use; the pacing is shared by every caller.
type Embedder struct {
	// URL is the embeddings endpoint (DefaultURL).
	URL string
	// HTTP is the client used (one with a 60-second timeout by default).
	HTTP *http.Client
	// RequestsPerMinute, when positive, spaces the requests out by at least
	// a minute divided by it, waiting (within the context) before a call
	// that would come too soon. 0 sends every request at once. A 429 holds
	// the next request for the answer's Retry-After, or one interval
	// (DefaultRetryAfter when unpaced) without one.
	RequestsPerMinute int
	// MaxWait, when positive, is the longest a call waits for its slot: a
	// call that would wait longer fails at once with ErrRateLimited and
	// takes no slot, so an enrichment pass is not held up for minutes and
	// the lines are tried again on a later pass. 0 waits however long.
	MaxWait time.Duration

	key   string
	model string
	dim   int

	mu    sync.Mutex
	next  time.Time // the earliest the next request may go
	now   func() time.Time
	sleep func(context.Context, time.Duration) error
}

var _ session.TokenCountingEmbedder = (*Embedder)(nil)

// New returns an embedder for model (DefaultModel when empty) at dim
// numbers per vector (DefaultDim when 0 or less).
func New(apiKey, model string, dim int) *Embedder {
	if model == "" {
		model = DefaultModel
	}
	if dim <= 0 {
		dim = DefaultDim
	}
	return &Embedder{URL: DefaultURL, HTTP: &http.Client{Timeout: 60 * time.Second}, key: apiKey, model: model, dim: dim, now: time.Now, sleep: sleepCtx}
}

// interval is the least time between two requests; 0 when unpaced.
func (e *Embedder) interval() time.Duration {
	if e.RequestsPerMinute <= 0 {
		return 0
	}
	return time.Minute / time.Duration(e.RequestsPerMinute)
}

// wait takes the next request slot: it waits until the earliest the next
// request may go and, when paced, moves that one interval on. A wait
// longer than MaxWait is refused at once with ErrRateLimited, and a wait
// the context ends gives its slot back; neither moves the next request.
func (e *Embedder) wait(ctx context.Context) error {
	e.mu.Lock()
	now := e.now()
	d := e.next.Sub(now)
	if d < 0 {
		d = 0
	}
	if e.MaxWait > 0 && d > e.MaxWait {
		e.mu.Unlock()
		return ErrRateLimited
	}
	was := e.next
	taken := now.Add(d + e.interval())
	e.next = taken
	e.mu.Unlock()
	if d == 0 {
		return nil
	}
	if err := e.sleep(ctx, d); err != nil {
		e.mu.Lock()
		if e.next.Equal(taken) {
			e.next = was
		}
		e.mu.Unlock()
		return err
	}
	return nil
}

// hold moves the earliest next request past the Retry-After of a 429 (a
// number of seconds or an HTTP date, at most MaxRetryAfter), or one
// interval, or DefaultRetryAfter when unpaced, whichever the answer gives.
func (e *Embedder) hold(retryAfter string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.now()
	d := e.interval()
	if d == 0 {
		d = DefaultRetryAfter
	}
	if secs, err := strconv.Atoi(retryAfter); err == nil && secs > 0 {
		d = time.Duration(secs) * time.Second
	} else if at, err := http.ParseTime(retryAfter); err == nil && at.After(now) {
		d = at.Sub(now)
	}
	d = min(d, MaxRetryAfter)
	if until := now.Add(d); until.After(e.next) {
		e.next = until
	}
}

// sleepCtx waits d or until ctx ends, whichever is first.
func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Model is the model name.
func (e *Embedder) Model() string { return e.model }

// Dim is the number of components of each vector.
func (e *Embedder) Dim() int { return e.dim }

// Embed returns one vector per text, in order.
func (e *Embedder) Embed(ctx context.Context, texts []string, kind session.InputKind) ([][]float32, error) {
	vecs, _, err := e.EmbedCounted(ctx, texts, kind)
	return vecs, err
}

type request struct {
	Input           []string `json:"input"`
	Model           string   `json:"model"`
	InputType       string   `json:"input_type"`
	OutputDimension int      `json:"output_dimension"`
	OutputDtype     string   `json:"output_dtype"`
	Truncation      bool     `json:"truncation"`
}

type answer struct {
	Data []struct {
		Embedding []float32 `json:"embedding"`
		Index     int       `json:"index"`
	} `json:"data"`
	Usage struct {
		TotalTokens int `json:"total_tokens"`
	} `json:"usage"`
}

// EmbedCounted is Embed that also returns the tokens Voyage counted.
func (e *Embedder) EmbedCounted(ctx context.Context, texts []string, kind session.InputKind) ([][]float32, int, error) {
	if len(texts) == 0 {
		return [][]float32{}, 0, nil
	}
	if err := e.wait(ctx); err != nil {
		return nil, 0, err
	}
	body, err := json.Marshal(request{Input: texts, Model: e.model, InputType: string(kind), OutputDimension: e.dim, OutputDtype: "int8", Truncation: true})
	if err != nil {
		return nil, 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.URL, bytes.NewReader(body))
	if err != nil {
		return nil, 0, errors.New("voyage: invalid endpoint")
	}
	req.Header.Set("Authorization", "Bearer "+e.key)
	req.Header.Set("Content-Type", "application/json")
	client := e.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		// The transport error names the URL, never the header. The request
		// never reached the provider: transient, the lines are tried again.
		return nil, 0, session.Transient(fmt.Errorf("voyage: request failed: %w", err))
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return nil, 0, ErrUnauthorized
	case resp.StatusCode == http.StatusTooManyRequests:
		e.hold(resp.Header.Get("Retry-After"))
		return nil, 0, ErrRateLimited
	case resp.StatusCode != http.StatusOK:
		// The body is not reported: it could echo what was sent.
		return nil, 0, fmt.Errorf("voyage: status %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswerBytes))
	if err != nil {
		return nil, 0, fmt.Errorf("voyage: reading the answer: %w", err)
	}
	var a answer
	if err := json.Unmarshal(raw, &a); err != nil {
		return nil, 0, errors.New("voyage: the answer is not valid JSON")
	}
	if len(a.Data) != len(texts) {
		return nil, 0, fmt.Errorf("voyage: %d vectors for %d texts", len(a.Data), len(texts))
	}
	out := make([][]float32, len(texts))
	for _, d := range a.Data {
		if d.Index < 0 || d.Index >= len(texts) || out[d.Index] != nil || len(d.Embedding) != e.dim {
			return nil, 0, errors.New("voyage: the answer does not match the request")
		}
		out[d.Index] = d.Embedding
	}
	return out, a.Usage.TotalTokens, nil
}
