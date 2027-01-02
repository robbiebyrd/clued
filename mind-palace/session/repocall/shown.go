package repocall

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
)

// What becomes of what a session captures when it does not go out under the settings of its
// repository (Shown.Capture).
const (
	CaptureWaits     = "waiting"
	CaptureStrictest = "under the strictest settings this machine has"
)

// Shown is what a context report shows of the settings that Clued Cloud gives a repository.
type Shown struct {
	Notes   []ShownNote
	Author  string // who may have written the notes, "" without one
	Changed []ShownChange
	Line    string // Changed in one line, "" for none (reposettings.SettingsLine)
	// Workspace is the name of the one that the answer is from, "" in the user's own account.
	Workspace string
	FetchedAt time.Time // when the server last gave or confirmed the answer, zero for never
	Unreached bool      // it gave none when it was asked last
	// Capture is CaptureWaits or CaptureStrictest, and "" when the settings of the repository
	// hold. Reason is why, as hook.log has it; it is empty for a folder that is gone, of which
	// hook.log has nothing.
	Capture, Reason string
}

// ShownNote is a note of the workspace or of the project, each line of Text set in.
type ShownNote struct{ From, Name, Text string }

// ShownChange is a setting that Clued Cloud changed, with its values as a message has them.
type ShownChange struct {
	Key, Value, From, Own string
	Held                  bool // it does not apply yet
}

// Shown is what a report shows in a hook, after BeforeListeners: what this very call goes by, so
// that a value that its own event tells of is held back in it. It is false on a machine that is
// not linked.
func (p *Process) Shown() (Shown, bool) {
	if _, linked := reposettings.IdentityOf(p.Config()); !linked {
		return Shown{}, false
	}
	return p.shown(p.Repo, p.capture), true
}

// ShownFor is Shown outside a hook, for a hook that would run in dir now. It asks no server, so
// it does not know of a request that cannot be made. It changes nothing of p, which can serve
// several calls at once.
func (p *Process) ShownFor(ctx context.Context, dir string) (Shown, bool) {
	id, linked := reposettings.IdentityOf(p.host.Own())
	if !linked {
		return Shown{}, false
	}
	o, err := within(ctx, LookTimeout, func(ctx context.Context) (Outcome, error) {
		ctx, cancel := context.WithTimeout(ctx, LookTimeout-applyReserve)
		defer cancel()
		return p.LookUp(ctx, id, &agenthook.Event{Session: agenthook.Session{CWD: dir}}, false), nil
	})
	if err != nil {
		o = Outcome{Problems: []error{err}}
	}
	return p.shown(o.State, o.becomes()), true
}

// shown is what a report shows of r, nil when the repository cannot be told, with fate for what
// is captured.
func (p *Process) shown(r *State, fate fate) Shown {
	s := Shown{Capture: fate.capture}
	if fate.why != nil {
		// hook.log has its lines on one line too. A name in it can have other breaks.
		s.Reason = strings.ReplaceAll(reposettings.CleanText(p.Plainly(fate.why)), "\n", " ")
	}
	if r == nil || r.strictest {
		return s
	}
	a := r.Applied
	switch a.State {
	case reposettings.StateFresh, reposettings.StateExpired:
	default:
		return s // nothing of a copy applies
	}
	s.Workspace = reposettings.CleanName(a.Answer.Workspace)
	s.FetchedAt, s.Unreached = r.Copy.LastAnswered, r.Copy.Failed
	s.Line = reposettings.SettingsLine(a)
	for _, c := range reposettings.Differing(a) {
		s.Changed = append(s.Changed, ShownChange{
			Key: c.Key, Value: reposettings.Show(c.Value), Own: reposettings.Show(c.Own),
			From: strings.Join(c.Sources(), ", "), Held: c.Held,
		})
	}
	if !a.Config.CloudContextEnabled() {
		return s
	}
	for _, note := range a.Notes {
		s.Notes = append(s.Notes, ShownNote{From: note.From, Name: a.Answer.Heading(note), Text: reposettings.SetIn(note.Text)})
	}
	if len(s.Notes) > 0 {
		s.Author = reposettings.Author(a.Answer)
	}
	return s
}

// fate is what becomes of what a call captures: Shown.Capture, and why.
type fate struct {
	capture string
	why     error
}

// waits is the fate of a call whose data waits for err, in the words of hook.log.
func waits(err error) fate { return fate{CaptureWaits, waiting(err)} }

// becomes is the fate after the look o. The run that the agent waits for captures nothing. It
// says of the background run of its event what the two have in common: what is on this disk, and
// what git says. The problem that decided is the last one.
func (o Outcome) becomes() fate {
	var last error
	if n := len(o.Problems); n > 0 {
		last = o.Problems[n-1]
	}
	switch {
	case o.State == nil && last != nil:
		return waits(last)
	case o.State == nil:
		return fate{capture: CaptureWaits}
	case o.State.strictest:
		return fate{CaptureStrictest, last}
	case o.fate.capture != "":
		return o.fate
	case o.State.foldersErr != nil:
		return waits(o.State.foldersErr)
	}
	return fate{}
}

// passes reports whether err can be over for the background run of the same event, which begins
// at the same time and can be what holds the lock that the other run did not get.
func passes(err error) bool {
	return reposettings.Lasts(err) == nil && errors.Is(err, reposettings.ErrAskLater)
}
