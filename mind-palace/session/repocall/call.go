package repocall

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
	"github.com/robbiebyrd/clued/mind-palace/timescale"
)

// RenewTimeout is the time of the step before the listeners, in which the server
// can be asked for the settings of the event's repository. It counts against the time
// that Codex gives a hook, so nobody waits longer, whatever the step is doing.
const RenewTimeout = 2 * time.Second * timescale.Factor

// applyReserve is the end of RenewTimeout that no request and no git command
// gets, so that the copy on disk still applies after a server that did not answer.
const applyReserve = 200 * time.Millisecond * timescale.Factor

// Outcome is what the step before the listeners found: no state when the machine's
// configuration stays, and the problems for hook.log.
type Outcome struct {
	State *State
	// asked is the slug for which the server was asked, "" for none, and askedErr what is
	// remembered of it (folderStores.asked).
	asked    string
	askedErr error
	Problems []error
	// fate is what the background run of the event will make of the repository's data when it
	// is not what the state says, found by the run that the agent waits for (becomes).
	fate fate
	// canWait says that this run could not ask, and that the data waits if the background run
	// cannot either.
	canWait bool
}

// BeforeListeners builds the configuration for the repository of the event, in place
// of the machine's that the entrypoint has loaded (LoadMachine), so that no listener reads
// another one. A problem is a line in hook.log and leaves the machine's configuration, or
// the one that the copy on disk gives when only the renewal failed. Without the
// repository, and without the excluded folders of the others, the line of the background
// run says that the capture waits (HoldsBack).
//
// The work can hang where no context reaches, in a file system that is away or a child
// of git. It is then abandoned after RenewTimeout, as the dispatcher does with a
// listener, and what it finds later goes nowhere: only this function changes p.
// look is that work, LookUp; a test makes it hang.
func (p *Process) BeforeListeners(ctx context.Context, ev *agenthook.Event, background bool, look func(*Process, context.Context, reposettings.Identity, *agenthook.Event, bool) Outcome) {
	id, linked := reposettings.IdentityOf(p.Config())
	if !linked {
		return
	}
	p.HookSession = ev.Session.ID
	p.call = reposettings.Call{Began: p.host.Now(), Turn: turnKey(ev)}
	if background {
		p.call.Event = eventKey(ev)
	}
	limit := time.NewTimer(RenewTimeout)
	defer limit.Stop()
	call := ctx
	ctx, cancel := context.WithTimeout(ctx, RenewTimeout-applyReserve)
	defer cancel()
	done := make(chan Outcome, 1)
	go func() {
		defer func() {
			// The panic value is left out: it may hold hook content.
			if recover() != nil {
				done <- Outcome{Problems: []error{errors.New("panic")}}
			}
		}()
		done <- look(p, ctx, id, ev, background)
	}()
	var o Outcome
	select {
	case o = <-done:
	case <-limit.C:
		o.Problems = []error{fmt.Errorf("no answer within %v", RenewTimeout)}
	}
	p.Untold = o.State == nil
	captures := background && !p.host.NoCapture()
	p.capture, p.folder = o.becomes(), CallFolder(ev)
	for _, problem := range o.Problems {
		if p.Untold && captures {
			problem = waiting(problem)
		}
		p.Problem(problem)
	}
	if o.asked != "" {
		p.repos.asked = map[string]error{o.asked: o.askedErr}
	}
	if o.State != nil {
		p.Repo, p.Cfg, p.FoldersErr = o.State, &o.State.Applied.Config, o.State.foldersErr
	}
	if problem := p.FoldersErr; problem != nil {
		if captures {
			problem = waiting(problem)
		}
		p.Problem(problem)
	}
	if captures && p.capture.capture == CaptureOwn && !leavesOut(call, p.Config(), p.folder) {
		p.Problem(p.capture.why)
	}
}

// eventKey names an event so that both of its runs, which get the same payload, have the same
// key, and no other event has: a prompt of Codex has a turn. Two starts of one session from the
// same source look alike, and reposettings.HoldFor is for that. It holds nothing of a prompt.
func eventKey(ev *agenthook.Event) string {
	return hashed(ev.Agent, string(ev.Kind), ev.Session.ID, ev.Session.TurnID, ev.Session.Source)
}

// turnKey names the turn of an event, the same for each event of it, and is "" for one outside
// a turn, as a start of a session.
func turnKey(ev *agenthook.Event) string {
	if ev.Session.TurnID == "" {
		return ""
	}
	return hashed(ev.Agent, ev.Session.ID, ev.Session.TurnID)
}

func hashed(parts ...string) string {
	sum := sha256.Sum256(fmt.Appendf(nil, "%q", parts))
	return hex.EncodeToString(sum[:8])
}

// waiting is the problem that makes the capture wait, and until when it does.
func waiting(problem error) error {
	if _, ok := errors.AsType[*reposettings.Unreadable](problem); ok {
		return fmt.Errorf("%w; the capture waits until then", problem)
	}
	return fmt.Errorf("%w; the capture waits until a hook can tell the repository", problem)
}

// LookUp finds the repository of the event and what applies there, for the machine
// linked as id. It renews the copy of what Clued Cloud sets first: at a session start
// that the agent waits for, and in the background run when the copy is missing, has no
// answer or is stale. It may go on after BeforeListeners has left, beside the listeners, so it must
// change nothing of p, and read only what is set before the hook run.
//
// The folder can be gone, as a worktree that was removed. In a checkout it has the
// settings of that one, and else the strictest ones, since git would take it for a
// project that only has its name.
//
// The state is one for the login that the call began with, or there is none: with another
// one nothing of the call may be stored or sent.
func (p *Process) LookUp(ctx context.Context, id reposettings.Identity, ev *agenthook.Event, background bool) (o Outcome) {
	defer func() {
		if o.State != nil && !o.State.isFor(id) {
			o.State = nil
			o.Problems = append(o.Problems, ErrLoginChanged)
		}
	}()
	dir := CallFolder(ev)
	if dir == "" {
		o.Problems = append(o.Problems, errors.New("the event names no folder, and there is no working directory"))
		return o
	}
	if _, err := os.Lstat(dir); errors.Is(err, fs.ErrNotExist) {
		f, err := p.lookAtFolder(ctx, dir)
		if err == nil && f.gone {
			o.State, err = p.strictest(dir, id)
		}
		if err != nil {
			o.Problems = append(o.Problems, err)
		}
		if err != nil || f.gone {
			return o
		}
		dir = f.dir
	}
	place, err := p.Place(ctx, dir)
	if err != nil {
		return p.untoldFor(o, err, dir, id)
	}
	renew := !background && ev.Kind == agenthook.KindSessionStart
	if background {
		// Without an answer each call asks again, a minute after the last request: until there
		// is one the data goes out by the machine's own configuration.
		c, has := p.Copies().Read(place.Project.Slug)
		now := p.host.Now()
		renew = c.Unanswered(has, now, id) || c.Stale(now, id)
	}
	if renew && !p.host.NoCapture() {
		how, _, err := p.Renew(ctx, place, id)
		if !errors.Is(err, ErrLoginChanged) && p.waitsFor(place, id, how) {
			if background {
				return p.untoldFor(o, err, dir, id)
			}
			if o.canWait = passes(err); !o.canWait {
				o.fate = p.untoldFor(Outcome{}, err, dir, id).becomes()
			}
		}
		if err != nil {
			o.Problems = append(o.Problems, err)
		}
		if errors.Is(err, ErrLoginChanged) {
			return o
		}
		if how.sent() {
			o.asked = place.Project.Slug
		}
		if how == AskedNotKept {
			o.askedErr = err
		}
	}
	// After the renewal: a copy that was answered later than Now counts as expired.
	state, err := p.at(ctx, place, id, reposettings.Use{Now: p.host.Now()})
	// The folders that cannot be read have a word of their own (BeforeListeners).
	if untold := p.unread(state, err); untold != nil && state.foldersErr == nil {
		if background {
			o.Problems = append(o.Problems, untold)
			return o
		}
		o.fate = waits(untold)
	}
	if err != nil {
		o.Problems = append(o.Problems, err)
	}
	o.State = state
	return o
}

// untoldFor is o for data whose settings cannot be told because of err. When that lasts it has
// the strictest settings (reposettings.Lasting), and without them the reason is why these
// cannot be told, which has to end first. Else it has no state, and the data waits.
func (p *Process) untoldFor(o Outcome, err error, dir string, id reposettings.Identity) Outcome {
	if reposettings.Lasts(err) != nil {
		state, untold := p.strictest(dir, id)
		if untold != nil {
			err = untold
		} else {
			o.State = state
		}
	}
	o.Problems = append(o.Problems, err)
	return o
}

// NowhereToWait has the data of a call that holds back go out under the strictest settings,
// when the write-ahead log cannot be written, for whatever reason of the file system: there is no
// place to wait, and the event would be lost. That is no lasting reason (reposettings.Lasting),
// and says nothing of the next call. The error says that the event is lost all the same: for
// another reason, or since these settings cannot be told, or the login changed since the call began.
func (p *Process) NowhereToWait(ev *agenthook.Event, lost error) error {
	why := reposettings.FileError(lost)
	if why == nil {
		return lost
	}
	id, _ := reposettings.IdentityOf(p.Config())
	state, err := p.strictest(CallFolder(ev), id)
	if err == nil && !state.isFor(id) {
		err = ErrLoginChanged
	}
	if err != nil {
		return fmt.Errorf("%s; it cannot go out under the strictest settings either: %s", p.Plainly(lost), p.Plainly(err))
	}
	p.Repo, p.Cfg, p.Untold, p.FoldersErr = state, &state.Applied.Config, false, nil
	p.Problem(fmt.Errorf("the write-ahead log cannot be written (%v), and data that has to wait goes out under the strictest settings on this machine instead", why))
	return nil
}
