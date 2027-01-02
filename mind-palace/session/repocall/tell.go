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

// judgeTimeout is what the file system gets, for all folders together, to say whether
// something still excludes what Clued Cloud no longer does. A folder that is not judged by
// then is named.
const judgeTimeout = 150 * time.Millisecond * timescale.Factor

// Telling is what one hook event tells of the settings that Clued Cloud gives its repository,
// and what this machine records of that once the reply was written (Keep). A value that
// loosens applies once it is recorded as shown, and a folder is captured again once it is
// freed, so both are only for what the user gets with this very reply. Both begin with the
// next turn: the record names the event and its turn, and neither its background run nor a
// later hook of that turn goes by them (reposettings.Call).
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
	event    string                       // eventKey of the event that tells
	turn     string                       // its turnKey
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
	t := Telling{ToUser: shows(ev.Kind), event: eventKey(ev), turn: turnKey(ev)}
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
		t.Freed, t.Free = p.freed(ctx, t.ToUser, reposettings.FreedNotice)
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

// accepts is what `session repo-settings --accept` tells in place of a session start, for a
// user whose agent has no hooks, of the settings of p.Repo: what is new of the loosened values,
// the folders that are captured again, and the guidance when printed says that the command
// prints it and that it applies. In a checkout that needs a yes and has none it is the folders
// alone.
func (p *Process) accepts(ctx context.Context, printed bool) Telling {
	a := p.Repo.Applied
	t := Telling{ToUser: true, Shown: a.Unannounced()}
	if len(t.Shown) > 0 {
		t.Notice = reposettings.Notice(a)
	}
	t.Freed, t.Free = p.freed(ctx, true, reposettings.FreedByCommand)
	if revision := a.Answer.GuidanceRevision(); printed && revision != p.Repo.Copy.GuidanceShown {
		t.Revision = revision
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
// which nothing changes. notice words the line. Without the list of the folders there is neither.
func (p *Process) freed(ctx context.Context, toUser bool, notice func([]reposettings.RetiredFolder, func(string) bool) (string, []reposettings.RetiredFolder)) (string, []reposettings.RetiredFolder) {
	if p.FoldersErr != nil {
		return "", nil
	}
	ctx, cancel := context.WithTimeout(ctx, judgeTimeout)
	defer cancel()
	retired, still := p.retired(ctx, p.Repo)
	if len(retired) == 0 {
		return "", nil
	}
	text, free := notice(retired, still)
	if !toUser {
		free = slices.DeleteFunc(free, func(f reposettings.RetiredFolder) bool { return !f.StillExcluded && !still(f.Folder) })
	}
	return text, free
}

// retired is the folders that Clued Cloud no longer excludes and that wait for the user to be
// told, and what tells whether something else than the copies they came with excludes one. It
// is none when they cannot be read.
func (p *Process) retired(ctx context.Context, r *State) ([]reposettings.RetiredFolder, func(folder string) bool) {
	store := p.Copies()
	retired, err := store.Retired(r.ID)
	if err != nil || len(retired) == 0 {
		return nil, nil
	}
	excludes, err := store.StillExcludes(ctx, r.ID, r.Applied.Own.ExcludePaths)
	if err != nil {
		return nil, nil
	}
	// One answer for each folder: the file system can give another one a moment later.
	judged := map[string]bool{}
	return retired, func(folder string) bool {
		if _, done := judged[folder]; !done {
			judged[folder] = excludes(folder)
		}
		return judged[folder]
	}
}

// Keep records what t told. It is for after the reply to the agent was written, and for no
// other time: what is recorded counts as shown to the user from the next call on. When a hook
// ends before it, or a write fails, it is told again and no value applies, so nothing leaves
// the machine that the user was not told of. The text does not depend on it: a folder that
// could not be let go was called captured from now on, and stays excluded until a later
// session says so again.
//
// No write begins after the end of ctx, or for a login that is over. One that hangs is left by
// the caller; each puts one whole file in place, or does not.
func (p *Process) Keep(ctx context.Context, t Telling) {
	for _, err := range p.record(ctx, t) {
		if !errors.Is(err, ErrLoginChanged) {
			p.Problem(err)
		}
	}
}

// KeepAccepted is Keep for what `session repo-settings --accept` printed. Its error says that
// not all of it is recorded.
func (p *Process) KeepAccepted(ctx context.Context, t Telling) error {
	return errors.Join(p.record(ctx, t)...)
}

// record is Keep, with what went wrong.
func (p *Process) record(ctx context.Context, t Telling) []error {
	if len(t.Free) == 0 && len(t.Shown) == 0 && t.Revision == "" && t.Asked == "" {
		return nil
	}
	r, store := p.Repo, p.Copies()
	current := func() (reposettings.Identity, bool) { return reposettings.IdentityOf(p.host.Own()) }
	if now, linked := current(); !linked || now != r.ID {
		return []error{ErrLoginChanged}
	}
	told := reposettings.Told{Event: t.event, Turn: t.turn, At: p.host.Now()}
	shown := slices.Clone(t.Shown)
	for i := range shown {
		shown[i].Told = told
	}
	var errs []error
	write := func(do func() error) {
		err := errNoTime
		if ctx.Err() == nil {
			err = do()
		}
		if err != nil {
			errs = append(errs, err)
		}
	}
	if len(t.Free) > 0 {
		write(func() error { return store.FreeFolders(ctx, r.ID, t.Free, told, current) })
	}
	if len(t.Shown) > 0 || t.Revision != "" || t.Asked != "" {
		write(func() error { return store.Announce(ctx, r.Project.Slug, r.ID, shown, t.Revision, t.Asked) })
	}
	return errs
}

// errNoTime is a write that Keep did not begin. It has no time in it, so that hook.log has the
// line once.
var errNoTime = errors.New("there was no time to record what was told of them")
