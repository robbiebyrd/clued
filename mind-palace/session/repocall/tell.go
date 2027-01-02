package repocall

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
	"github.com/robbiebyrd/clued/mind-palace/timescale"
)

const (
	// judgeTimeout is what the file system gets, for all folders together, to say whether
	// something still excludes what Clued Cloud no longer does. A folder that is not judged by
	// then is named.
	judgeTimeout = 150 * time.Millisecond * timescale.Factor
	// keepReserve is the end of a listener's time in which Keep waits for no write: the
	// reply has to leave with what was recorded as told.
	keepReserve = 50 * time.Millisecond * timescale.Factor
)

// Telling is what one hook event tells of the settings that Clued Cloud gives its repository,
// and what this machine records of that (Keep). A value that loosens applies once it is
// recorded as shown, and a folder is captured again once it is freed, so both are only for what
// the user gets with this very reply.
type Telling struct {
	// The texts, "" for none: the notice of loosened values, the line for folders that are
	// captured again, the guidance, and the question about the checkout.
	Notice, Freed, Guidance, Question string
	// ToUser says that the agent shows its user a message with this event.
	ToUser bool

	Shown    []reposettings.Mark          // the values of Notice that the user was not told of before
	Revision string                       // of Guidance, when it is not the one recorded
	Asked    string                       // the session, when Question or Freed are for its first prompt alone
	Free     []reposettings.RetiredFolder // those that Freed names, when it is for the user, and those that stay excluded
}

// Context is the text for the agent.
func (t Telling) Context() string { return joinTexts("\n\n", t.Notice, t.Freed, t.Guidance) }

// Message is the text for the user. It has the notice only when a value in it is new.
func (t Telling) Message() string {
	if !t.ToUser {
		return ""
	}
	notice := t.Notice
	if len(t.Shown) == 0 {
		notice = ""
	}
	return joinTexts("\n", notice, t.Freed, t.Question)
}

func joinTexts(between string, texts ...string) string {
	return strings.Join(slices.DeleteFunc(texts, func(s string) bool { return s == "" }), between)
}

// Tell is what the event tells an agent that honours agent, after BeforeListeners. A session
// start tells the agent all but the question, and the user what is new. Of an agent that shows
// its user nothing at a session start the user is told with the prompts: of each value that is
// new, and with the first prompt of a session of the folders and the question.
//
// It tells nothing without the settings of the repository: on a machine that is not linked, in
// a call whose data waits since its repository cannot be told, and in one that goes by the
// strictest settings.
func (p *Process) Tell(ctx context.Context, ev *agenthook.Event, agent agenthook.Capabilities) Telling {
	r := p.Repo
	if r == nil || r.strictest {
		return Telling{}
	}
	shows := func(kind agenthook.Kind) bool { return agent[kind]&agenthook.CapSystemMessage != 0 }
	starts := ev.Kind == agenthook.KindSessionStart
	if !starts && (ev.Kind != agenthook.KindPromptSubmitted || shows(agenthook.KindSessionStart) || !shows(ev.Kind)) {
		return Telling{}
	}
	a, id := r.Applied, ev.Session.ID
	t := Telling{ToUser: shows(ev.Kind)}
	unannounced := a.Unannounced()
	if starts || len(unannounced) > 0 {
		t.Notice = reposettings.Notice(a)
	}
	if t.ToUser {
		for _, mark := range unannounced {
			mark.Session = id
			t.Shown = append(t.Shown, mark)
		}
	}
	if starts || id != "" && r.Copy.AskedSession != id {
		t.Freed, t.Free = p.freed(ctx, t.ToUser)
		if t.ToUser && p.undecided() {
			t.Question = reposettings.Question(a, r.Project.Slug)
		}
		if !starts && (t.Question != "" || t.Freed != "") {
			t.Asked = id
		}
	}
	if starts && p.Config().CloudContextEnabled() {
		revision, shown := a.Answer.GuidanceRevision(), r.Copy.GuidanceShown
		t.Guidance = reposettings.GuidanceBlock(a, shown != "" && shown != revision)
		if t.Guidance != "" && shown != revision {
			t.Revision = revision
		}
	}
	return t
}

// undecided reports whether the user has to say if the settings of the copy may apply in this
// checkout. An answer in which nothing is set asks for nothing, and when the decisions cannot
// be read there can be one.
func (p *Process) undecided() bool {
	r := p.Repo
	answer := r.Applied.Answer
	if r.Applied.State != reposettings.StateUndecided || len(answer.Settings)+len(answer.Notes)+len(answer.Guidance) == 0 {
		return false
	}
	store := p.Copies()
	if _, err := store.Allowed(r.ID, r.Root, r.Project.Slug, answer.Authority()); err != nil {
		return false
	}
	_, decided := store.Decided(r.ID, r.Root, r.Project.Slug, answer.Authority())
	return !decided
}

// freed is the line for the folders that are captured again, and those to let go: the ones it
// names only when it is for the user, and always those that something else still excludes, for
// which nothing changes. Without the list of the folders there is neither.
func (p *Process) freed(ctx context.Context, toUser bool) (string, []reposettings.RetiredFolder) {
	r, store := p.Repo, p.Copies()
	if p.FoldersErr != nil {
		return "", nil
	}
	retired, err := store.Retired(r.ID)
	if err != nil || len(retired) == 0 {
		return "", nil
	}
	ctx, cancel := context.WithTimeout(ctx, judgeTimeout)
	defer cancel()
	excludes, err := store.StillExcludes(ctx, r.ID, r.Applied.Own.ExcludePaths)
	if err != nil {
		return "", nil
	}
	// One answer for each folder: the file system can give another one a moment later.
	judged := map[string]bool{}
	still := func(folder string) bool {
		if _, done := judged[folder]; !done {
			judged[folder] = excludes(folder)
		}
		return judged[folder]
	}
	text, free := reposettings.FreedNotice(retired, still)
	if !toUser {
		free = slices.DeleteFunc(free, func(f reposettings.RetiredFolder) bool { return !f.StillExcluded && !still(f.Folder) })
	}
	return text, free
}

// Keep records what t tells, and returns what of it is told. It comes right before the reply,
// in the time of the listener, which ctx has: when that is nearly over no write begins, and
// none is waited for. A value or a guidance that was not recorded is told again, and the value
// does not apply until then. Of folders that cannot be let go nothing is said. When it is not
// known in time whether they were, they are named, as they can be captured then. Nothing is
// told of a login that is over.
func (p *Process) Keep(ctx context.Context, t Telling) Telling {
	if len(t.Free) == 0 && len(t.Shown) == 0 && t.Revision == "" && t.Asked == "" {
		return t
	}
	r, store := p.Repo, p.Copies()
	current := func() (reposettings.Identity, bool) { return reposettings.IdentityOf(p.host.Own()) }
	if now, linked := current(); !linked || now != r.ID {
		return Telling{}
	}
	if deadline, ok := ctx.Deadline(); ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, deadline.Add(-keepReserve))
		defer cancel()
	}
	if len(t.Free) > 0 {
		free := t.Free
		if err := p.write(ctx, func(ctx context.Context) error { return store.FreeFolders(ctx, r.ID, free, current) }); err != nil {
			t.Freed, t.Free = "", nil
			if t.Question == "" {
				t.Asked = "" // the next prompt can name them
			}
		}
	}
	if len(t.Shown) > 0 || t.Revision != "" || t.Asked != "" {
		_ = p.write(ctx, func(ctx context.Context) error {
			return store.Announce(ctx, r.Project.Slug, r.ID, t.Shown, t.Revision, t.Asked)
		})
	}
	return t
}

// errNoTime is write without one. It has no time in it, so that hook.log has the line once.
var errNoTime = errors.New("there was no time to record what was told of them")

// write is do, which is not begun after the end of ctx and is left alone at it. The error, which
// is in hook.log, says that nothing was written; a write that was left can still come.
func (p *Process) write(ctx context.Context, do func(context.Context) error) error {
	err := errNoTime
	if ctx.Err() == nil {
		done := make(chan error, 1)
		go func() {
			defer func() {
				if recover() != nil { // its value can hold what was told
					done <- errors.New("panic")
				}
			}()
			done <- do(ctx)
		}()
		select {
		case err = <-done:
		case <-ctx.Done():
			select {
			case err = <-done:
			case <-time.After(keepReserve / 5): // a wait for the lock ends with ctx
				return nil
			}
		}
	}
	if err != nil {
		p.Problem(err)
	}
	return err
}
