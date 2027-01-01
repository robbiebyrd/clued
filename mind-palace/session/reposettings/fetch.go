package reposettings

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/remote"
	"github.com/robbiebyrd/clued/mind-palace/session"
)

const (
	// RenewEvery is the age from which a copy is fetched again.
	RenewEvery = 10 * time.Minute
	// Lifetime is how long after LastAnswered a copy applies in full. Later only its
	// values that tighten and its joined lists do.
	Lifetime = 24 * time.Hour
	// MaxAnswerBytes is the longest answer a client takes.
	MaxAnswerBytes = 1 << 20
)

// Sender sends one request to the server, as remote.Client does.
type Sender interface {
	Send(ctx context.Context, method, path string, header http.Header, contentType string, body []byte) (*remote.Response, error)
}

// Fetch asks the server for the settings of the project slug. With a revision, that of
// the answer the client has, the server can say that it still holds. A Fresh answer has
// only the settings that Accept takes. What clears a copy, Gone and NotFound, needs the
// server's own error: a proxy's page with the same status is Failed or NoRoute.
func Fetch(ctx context.Context, c Sender, slug, revision string) Outcome {
	header := http.Header{}
	if revision != "" {
		header.Set("If-None-Match", `"`+revision+`"`)
	}
	resp, err := c.Send(ctx, http.MethodGet, Path(slug), header, "", nil)
	if err != nil {
		// The token exchange of an environment key reports a refusal as an error, which
		// does not tell whose page it was.
		if errors.Is(err, remote.ErrUnauthorized) || errors.Is(err, remote.ErrForbidden) {
			return Outcome{Kind: Gone}
		}
		return Outcome{Kind: Failed}
	}
	// Any JSON object reads as an envelope, a gateway's too, but only the server's error
	// has a kind.
	refused := !resp.OK && resp.Kind != ""
	switch resp.Status {
	case http.StatusOK:
		if answer, ok := readAnswer(resp); ok {
			return Outcome{Kind: Fresh, Answer: answer}
		}
	case http.StatusNotModified:
		return Outcome{Kind: Same, Revision: revision}
	case http.StatusUnauthorized, http.StatusForbidden:
		if refused {
			return Outcome{Kind: Gone}
		}
	case http.StatusNotFound:
		if refused {
			return Outcome{Kind: NotFound}
		}
		return Outcome{Kind: NoRoute}
	}
	return Outcome{Kind: Failed}
}

// readAnswer is the answer in a 200 with the settings that Accept takes, and false for
// a body that is no answer: a proxy's page, or one without a revision or settings.
func readAnswer(resp *remote.Response) (Answer, bool) {
	if !resp.OK || len(resp.Result) > MaxAnswerBytes {
		return Answer{}, false
	}
	var answer Answer
	if json.Unmarshal(resp.Result, &answer) != nil || answer.Revision == "" || answer.Settings == nil {
		return Answer{}, false
	}
	for name, setting := range answer.Settings {
		if accepted, ok := Accept(name, setting); ok {
			answer.Settings[name] = accepted
		} else {
			delete(answer.Settings, name)
		}
	}
	return answer, true
}

// Renew fetches the settings of slug and writes the outcome to its copy. started is the
// identity c sends its requests as, and current the machine's identity now, as for
// Commit. It gives the copy it wrote, and false without one when it wrote none or when
// the copy is still another identity's, which a failed fetch leaves in place.
func (s Store) Renew(ctx context.Context, c Sender, slug string, started Identity, current func() (Identity, bool)) (Copy, bool) {
	if !session.SafeID(slug) {
		return Copy{}, false // Commit would not write it
	}
	n, err := s.Begin(ctx)
	if err != nil {
		return Copy{}, false
	}
	// A 304 to the revision of another identity's copy would renew nothing, and this
	// identity would never get its answer. Another version of the client may have left
	// out of its copy what this one reads, and a 304 would not bring that.
	var revision string
	if stored, ok := s.Read(slug); ok && stored.Identity == started && stored.Client == s.client() {
		revision = stored.Answer.Revision
	}
	// Commit also writes once ctx has ended, unless it has to wait for the lock.
	renewed, written, err := s.Commit(ctx, slug, n, started, current, Fetch(ctx, c, slug, revision))
	if err != nil || !written || renewed.Identity != started {
		return Copy{}, false
	}
	return renewed, true
}

// Stale reports whether a client that is current has to fetch the copy again at now. A
// copy of another identity is always stale, and so is one that was checked after now,
// since the clock was set back.
func (c Copy) Stale(now time.Time, current Identity) bool {
	if c.Identity != current || c.Checked.After(now) {
		return true
	}
	return !now.Before(c.NotFoundUntil) && now.Sub(c.Checked) > RenewEvery
}
