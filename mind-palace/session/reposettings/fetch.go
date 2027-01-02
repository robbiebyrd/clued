package reposettings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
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
	// maxRevisionBytes is the longest revision a client takes.
	maxRevisionBytes = 128
)

// Sender sends one request to the server, as remote.Client does.
type Sender interface {
	Send(ctx context.Context, method, path string, header http.Header, contentType string, body []byte) (*remote.Response, error)
}

// Fetch asks the server for the settings of the project slug. With a revision, that of
// the answer the client has, the server can say that it still holds. A Fresh answer has
// only the settings that Accept takes. What clears the answer in a copy, Gone and
// NotFound, needs the server's own error, also from the token exchange of an environment
// key: a proxy's page with the same status is Failed or NoRoute.
func Fetch(ctx context.Context, c Sender, slug, revision string) Outcome {
	header := http.Header{}
	if revision != "" {
		header.Set("If-None-Match", `"`+revision+`"`)
	}
	resp, err := c.Send(ctx, http.MethodGet, Path(slug), header, "", nil)
	if err != nil {
		// The token exchange of an environment key reports a refusal as an error.
		refused := errors.Is(err, remote.ErrUnauthorized) || errors.Is(err, remote.ErrForbidden)
		if refused && !errors.Is(err, remote.ErrForeign) {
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
// a body that is no answer: a proxy's page, or one without settings, without a
// revision that the client can send back, or with a workspace id that it cannot show.
func readAnswer(resp *remote.Response) (Answer, bool) {
	if !resp.OK || len(resp.Result) > MaxAnswerBytes {
		return Answer{}, false
	}
	var answer Answer
	if json.Unmarshal(resp.Result, &answer) != nil || !sendable(answer.Revision) || answer.Settings == nil {
		return Answer{}, false
	}
	// It is shown and stored as it came (Authority), and no part of it would name the same one.
	if len(answer.WorkspaceID) > MaxWorkspaceID || !visible(answer.WorkspaceID) {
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

// sendable reports whether revision fits between the quotes of an If-None-Match header.
// With another one each later request would fail, and the copy would never be renewed.
func sendable(revision string) bool {
	return revision != "" && len(revision) <= maxRevisionBytes && visible(revision) && !strings.Contains(revision, `"`)
}

// visible reports whether text has nothing but printable ASCII, and no space.
func visible(text string) bool {
	return !strings.ContainsFunc(text, func(r rune) bool { return r < 0x21 || r > 0x7E })
}

// Renew fetches the settings of slug and writes the outcome to its copy. started is the
// identity c sends its requests as, and current the machine's identity now, as for
// Commit. It gives the copy it wrote, which is always one of started. It gives false
// without an error when there was nothing to write: a fetch with a higher number wrote
// first, the machine is no longer linked as started, or the server gave no answer and the
// copy cannot be read. When the number of this fetch is gone, by a logout that left the
// machine linked or by hand, it writes nothing either, and the server's own word is an
// answer that is not kept (holdInHand). A slug that is no safe file
// name, a lock not taken in time (ErrLocked) and a failed write are errors: ErrAskLater
// when the last two, or the end of ctx, came before the request, and ErrNotKept after the
// server's own word. Any other after a request says that the server gave none, and that
// this could not be written. A ctx that had ended already counts as a request that got
// no answer: the time went to the exchange of a key for it.
func (s Store) Renew(ctx context.Context, c Sender, slug string, started Identity, current func() (Identity, bool)) (Copy, bool, error) {
	if !session.SafeID(slug) {
		return Copy{}, false, fmt.Errorf("the project slug %q is no safe file name", slug)
	}
	ended := ctx.Err() != nil
	n, err := s.Begin(ctx)
	if err != nil {
		return Copy{}, false, fmt.Errorf("%w: %w", ErrAskLater, err)
	}
	if !ended && ctx.Err() != nil {
		return Copy{}, false, fmt.Errorf("%w: the time was used up", ErrAskLater)
	}
	// A 304 to the revision of another identity's copy would renew nothing, and this
	// identity would never get its answer. Another version of the client may have left
	// out of its copy what this one reads, and a 304 would not bring that.
	var confirms Copy
	if stored, ok := s.Read(slug); ok && stored.Identity == started && stored.Client == s.client() {
		confirms = stored
	}
	// Commit also writes once ctx has ended, unless it has to wait for the lock.
	outcome := Fetch(ctx, c, slug, confirms.Answer.Revision)
	gone := false
	renewed, written, err := s.Commit(ctx, slug, n, started, func() (Identity, bool) {
		if gone = s.numberGone(n); gone {
			return Identity{}, false
		}
		return current()
	}, outcome)
	if id, linked := current(); gone && linked && id == started && s.holdInHand(slug, confirms.Answer, started, outcome) {
		return Copy{}, false, fmt.Errorf("%w: %w", ErrNotKept, errNumberGone)
	}
	if outcome.Kind == Failed && !written {
		s.Unkept.gaveNone(slug, started)
	}
	if err != nil && outcome.Kind != NoRoute && outcome.Kind != Failed {
		err = fmt.Errorf("%w: %w", ErrNotKept, err)
	}
	if err != nil || !written {
		return Copy{}, false, err
	}
	return renewed, true, nil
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
