package repocall

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
)

// What becomes of what a session captures when it does not go out under the settings of its
// repository (Shown.Capture). With CaptureOwn the server gave no answer about these
// (State.notKnown). The last two are for a report outside a hook (ShownFor), where this process
// cannot know what a hook will do: one asks the server, which this one does not, and looks at
// another moment and for longer.
const (
	CaptureWaits       = "waiting"
	CaptureStrictest   = "under the strictest settings this machine has"
	CaptureOwn         = "under the machine's own settings"
	CaptureByTheServer = "depends on the server (a hook here goes by an answer that settles this, and waits without one)"
	CaptureByTheHook   = "depends on the next hook (it looks again, git has more time there, and it waits when it finds the same)"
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
	// Capture is one of the constants above, and "" when the settings of the repository hold or
	// nothing is captured: in a folder that the configuration excludes, and in the run of an
	// engine of clued. Reason is why, as hook.log has it, but for CaptureByTheServer and
	// CaptureByTheHook without the last words, that the capture waits. It is empty for a folder
	// that is gone, of which hook.log has nothing.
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
func (p *Process) Shown(ctx context.Context) (Shown, bool) {
	cfg := p.Config()
	if _, linked := reposettings.IdentityOf(cfg); !linked {
		return Shown{}, false
	}
	return p.shown(ctx, p.Repo, p.capture, cfg, p.folder), true
}

// ShownFor is Shown outside a hook, for the folder dir. It asks no server, so it does not know of
// a request that cannot be made, and of the capture it says only what is true of a hook in dir
// whatever the server does. It changes nothing of p, which can serve several calls at once.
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
	var cfg session.Config
	var foldersErr error
	if o.State != nil {
		cfg, foldersErr = o.State.Applied.Config, o.State.foldersErr
	} else {
		cfg, foldersErr = p.machineConfig() // as LoadMachine, for a hook that cannot tell the repository
	}
	return p.shown(ctx, o.State, o.becomes().outside(o.State != nil, foldersErr), cfg, dir), true
}

// shown is what a report shows of r, nil when the repository cannot be told, with fate for what
// is captured in the folder dir by the configuration cfg.
func (p *Process) shown(ctx context.Context, r *State, fate fate, cfg session.Config, dir string) Shown {
	var s Shown
	if fate.capture != "" && !p.host.NoCapture() && !leavesOut(ctx, cfg, dir) {
		s.Capture = fate.capture
		if why := fate.why; why != nil {
			if s.Capture == CaptureWaits {
				why = waiting(why)
			}
			// hook.log has its lines on one line too. A name in it can have other breaks.
			s.Reason = strings.ReplaceAll(reposettings.CleanText(p.Plainly(why)), "\n", " ")
		}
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

// leavesOut reports whether cfg excludes the folder dir, so that nothing is captured there. When
// the file system does not say so in time it is false.
func leavesOut(ctx context.Context, cfg session.Config, dir string) bool {
	if dir == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, judgeTimeout)
	defer cancel()
	excluded, _ := ownExcludes(ctx, cfg, dir)
	return excluded
}

// fate is what becomes of what a call captures: Shown.Capture, and why, without the words of
// waiting.
type fate struct {
	capture string
	why     error
}

// waits is the fate of a call whose data waits for err.
func waits(err error) fate { return fate{CaptureWaits, err} }

// outside is the fate f, found outside a hook, as far as it is that of a hook too. It is when a
// reason lasts, when the repository's own configuration does not load, and when git lets nobody
// ask about the repository and the strictest settings cannot be read. It is as well with
// foldersErr, Process.FoldersErr of the call: no answer has the folders of the other
// repositories, and git says nothing of them. told is whether the repository was told: then a
// hook goes by the server's answer in place of a copy that cannot be read, and needs no
// decision when the server knows no such project.
func (f fate) outside(told bool, foldersErr error) fate {
	if f.capture != CaptureWaits {
		return f
	}
	_, unreadable := errors.AsType[*reposettings.Unreadable](f.why)
	switch {
	case errors.Is(f.why, ErrConfig), unreadable && !told:
	case foldersErr != nil:
		return waits(foldersErr)
	case unreadable:
		f.capture = CaptureByTheServer
	default:
		f.capture = CaptureByTheHook
	}
	return f
}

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
	case !o.canWait:
		return o.State.without()
	}
	return fate{}
}

// without is the fate at r when the capture does not wait and its settings are not known.
func (r *State) without() fate {
	if r.notKnown == nil {
		return fate{}
	}
	return fate{CaptureOwn, r.notKnown}
}

// passes reports whether err can be over for the background run of the same event, which begins
// at the same time and can be what holds the lock that the other run did not get.
func passes(err error) bool {
	return reposettings.Lasts(err) == nil && errors.Is(err, reposettings.ErrAskLater)
}
