package repocall

import (
	"context"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/clientcfg"
	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
)

// Ask is what a person has `session repo-settings` do beside showing what there is.
type Ask struct {
	Refresh bool // ask the server first
	Decide  bool // record Allow as the answer for this checkout
	Allow   bool
	Accept  bool // take notice of what an agent with hooks is told at a session start
}

// stateLocal is Report.State in local mode. The others are those of reposettings.Applied.
const stateLocal = "local"

// Report.Allowed: whether the settings of the project may apply in this checkout.
const (
	allowedByOrigin  = "origin" // the project is that of its git origin, which needs no yes
	allowedYes       = "yes"
	allowedNo        = "no"
	allowedUndecided = "undecided"
)

// Report is what `session repo-settings` prints.
type Report struct {
	Project      string     `json:"project,omitempty"`
	Source       string     `json:"source,omitempty"` // what names the project (clientcfg.Project)
	Root         string     `json:"root,omitempty"`   // the top folder of the checkout, which a decision is for
	Workspace    string     `json:"workspace,omitempty"`
	Authority    string     `json:"authority,omitempty"` // whose settings they are, which a decision is for
	Allowed      string     `json:"allowed,omitempty"`
	State        string     `json:"state"`
	LastAnswered *time.Time `json:"last_answered"`

	Settings     []ReportedSetting `json:"settings"`
	CloudContext bool              `json:"cloud_context"`
	Notes        []ReportedText    `json:"notes"`
	Guidance     []ReportedText    `json:"guidance"`
	Folders      []ReportedFolder  `json:"folders"`

	// Capture and CaptureReason are Shown's.
	Capture       string `json:"capture,omitempty"`
	CaptureReason string `json:"capture_reason,omitempty"`

	Accepted *Accepted `json:"accepted,omitempty"`
	Refresh  string    `json:"refresh,omitempty"`
	Problem  string    `json:"problem,omitempty"`
}

// ReportedSetting is a key that the answer sets (reposettings.Standing).
type ReportedSetting struct {
	Key     string `json:"key"`
	Value   any    `json:"value"` // of a joined list with the machine's own entries
	Own     any    `json:"own"`
	From    string `json:"from"`
	Applies bool   `json:"applies"`
	Held    bool   `json:"held"`
	Why     string `json:"why,omitempty"`
}

// ReportedText is a text of the notes or the guidance.
type ReportedText struct {
	From      string     `json:"from"`
	Name      string     `json:"name"`
	Text      string     `json:"text"`
	UpdatedAt *time.Time `json:"updated_at,omitempty"`
	UpdatedBy string     `json:"updated_by,omitempty"`
}

// ReportedFolder is a folder that the copy excludes in this checkout, or one of any checkout
// that no copy excludes any more and that stays excluded until the user was told.
type ReportedFolder struct {
	Folder        string `json:"folder"`
	Root          string `json:"root"`
	Project       string `json:"project"`
	Retired       bool   `json:"retired"`
	StillExcluded *bool  `json:"still_excluded,omitempty"` // of a retired one: something else excludes it
}

// Accepted is what the user takes notice of with Ask.Accept. It is recorded after it was
// printed (KeepAccepted), and holds from the next call on.
type Accepted struct {
	Settings []string `json:"settings"` // the keys of the values that apply then
	Notice   string   `json:"notice,omitempty"`
	Freed    string   `json:"freed,omitempty"`
	// NotAccepted is why no value can be accepted in this checkout, which needs a yes and has
	// none, and what ends that. A folder is freed all the same: nothing of a copy applies by it.
	NotAccepted string `json:"not_accepted,omitempty"`
}

// Refusal is why what an Ask asks for cannot be had in this checkout or on this machine,
// however often it is tried.
type Refusal struct{ why string }

func (r *Refusal) Error() string { return r.why }

// Report shows what Clued Cloud sets for the repository of dir and what of it applies there.
// Without an ask it changes nothing on this machine and sends nothing. With Refresh it asks the
// server first, unless it is not to be asked about this folder, and says why. With an error there
// is nothing to print. The Telling is for KeepAccepted, once the report was printed.
func (p *Process) Report(ctx context.Context, dir string, ask Ask) (Report, Telling, error) {
	p.looks = ask == (Ask{})
	deeds := ask.Decide || ask.Accept
	own := p.host.Own()
	res := Report{
		State: reposettings.StateNone, CloudContext: own.CloudContextEnabled(),
		Settings: []ReportedSetting{}, Notes: []ReportedText{}, Guidance: []ReportedText{}, Folders: []ReportedFolder{},
	}
	id, linked := reposettings.IdentityOf(own)
	if !linked {
		why := "this machine is not linked to a server: its address has no scheme or no host"
		if !own.Remote() {
			res.State, why = stateLocal, "this machine is in local mode, so there is no server to ask"
		}
		if deeds {
			return res, Telling{}, &Refusal{why + ", and no settings of Clued Cloud apply here"}
		}
		if ask.Refresh {
			res.Refresh = why
		}
		return res, Telling{}, nil
	}
	if ask.Decide && !ask.Allow && ask.Accept {
		return res, Telling{}, &Refusal{"--deny and --accept exclude each other: with a no for this checkout no value applies; the folders that it no longer excludes can be accepted after it, with --accept alone"}
	}
	problem := func(err error) {
		if res.Problem == "" {
			res.Problem = p.Plainly(err)
		}
		if ask.Refresh {
			p.Problem(err) // the detached one has no other place for it
		}
	}
	if _, err := p.machineConfig(); err != nil {
		problem(err)
	}

	limited, cancel := context.WithTimeout(ctx, refreshTimeout)
	defer cancel()
	type found struct {
		place Place
		why   string
	}
	f, err := within(limited, refreshTimeout, func(ctx context.Context) (f found, err error) {
		if f.place, err = p.Place(ctx, dir); err != nil {
			return f, err
		}
		f.why, err = p.whyNotAsked(ctx, f.place, id)
		return f, err
	})
	place := f.place
	res.Project, res.Source = place.Project.Slug, place.Project.Source
	if res.Root = place.Root; err != nil && res.Project == "" {
		if deeds {
			return res, Telling{}, err
		}
		problem(err)
		if ask.Refresh {
			res.Refresh = "nothing was asked, because the repository cannot be told"
		}
		shown, _ := p.ShownFor(ctx, dir)
		res.Capture, res.CaptureReason = shown.Capture, shown.Reason
		return res, Telling{}, nil
	}
	if ask.Decide && place.Project.Source == clientcfg.ProjectFromOrigin {
		return res, Telling{}, &Refusal{"the git origin of this folder names the project, so its settings apply here without a yes, and a no cannot be recorded"}
	}

	// A person who decides can do so in any folder, so what f.why has of a folder in no
	// repository does not count then; Renew itself refuses an excluded one.
	var asked *renewed
	named := func() (reposettings.Copy, bool) {
		c, has := p.Copies().Read(place.Project.Slug)
		return c, has && c.Identity == id && !c.LastAnswered.IsZero() && !c.InHand // nothing is recorded of one in hand
	}
	_, known := named()
	switch {
	case ask.Decide && (ask.Refresh || !known), ask.Refresh && err == nil && f.why == "":
		asked = &renewed{}
		began := p.host.Now()
		asked.how, _, asked.err = p.Renew(limited, place, id)
		if asked.err != nil {
			problem(asked.err)
		}
		c, _ := p.Copies().Read(place.Project.Slug)
		res.Refresh = refreshed(asked.how, c, id, began, p.host.Now())
		switch {
		case errors.Is(asked.err, ErrLoginChanged):
			res.Refresh = "the login changed meanwhile, so nothing was kept"
		case asked.how == AskNothing && f.why != "":
			res.Refresh = f.why
		}
	case err != nil:
		problem(err)
		if ask.Refresh {
			res.Refresh = "nothing was asked, because it cannot be told whether it may be"
		}
	case ask.Refresh:
		res.Refresh = f.why
	}

	if ask.Decide {
		c, known := named()
		if !known {
			return res, Telling{}, errors.New(joinTexts(": ", "no answer of the server names whose settings they are, so nothing was recorded", res.Refresh, res.Problem))
		}
		if err := p.decide(limited, place, id, c.Answer.Authority(), ask.Allow); err != nil {
			return res, Telling{}, err
		}
	}

	state, err := p.at(ctx, place, id, reposettings.Use{Now: p.host.Now()})
	if err != nil {
		problem(err)
	}
	if err := p.unread(state, err); err != nil {
		problem(err)
	}
	if asked != nil && err == nil && state.Applied.State == reposettings.StateUndecided {
		res.Refresh += "; nothing of it applies in this checkout, because no yes is recorded for it"
	}
	var shown Shown
	if asked != nil {
		shown = p.shown(ctx, state, p.settled(asked, state, err), state.Applied.Config, dir)
	} else {
		shown, _ = p.ShownFor(ctx, dir)
	}
	res.Capture, res.CaptureReason = shown.Capture, shown.Reason
	p.show(ctx, &res, state)

	if !ask.Accept {
		return res, Telling{}, nil
	}
	p.Repo, p.FoldersErr = state, state.foldersErr
	yes := res.Allowed == allowedByOrigin || res.Allowed == allowedYes
	told := p.accepts(ctx, yes && len(res.Guidance) > 0)
	res.Accepted = &Accepted{Settings: []string{}, Notice: told.Notice, Freed: told.Freed}
	if !yes {
		// The folders of the other repositories say nothing of the values here.
		here := *state
		here.foldersErr = nil
		res.Accepted.NotAccepted = p.notAccepted(res, state, p.unread(&here, err), f.why)
		if len(told.Free) == 0 {
			why := "there is nothing to accept: " + res.Accepted.NotAccepted
			if state.foldersErr != nil {
				why += "; and no folder can be freed: " + p.Plainly(state.foldersErr)
			}
			return res, Telling{}, &Refusal{why}
		}
	}
	for _, mark := range told.Shown {
		res.Accepted.Settings = append(res.Accepted.Settings, mark.Key)
	}
	return res, told, nil
}

// notAccepted is Accepted.NotAccepted for res, the report of state. untold is the error of
// unread without the folders, and notAsked of whyNotAsked. It names a command only where that can end the reason.
func (p *Process) notAccepted(res Report, state *State, untold error, notAsked string) string {
	const command = "`mind-palace session repo-settings --"
	from := "your own account"
	if res.Workspace != "" {
		from = "the workspace " + strconv.Quote(res.Workspace)
	}
	switch {
	case untold != nil:
		return p.Plainly(untold)
	case res.Allowed == allowedNo:
		return "the settings of this project from " + from + " were refused in this checkout (--deny), so nothing of them applies; " + command + "allow` in this folder takes that back"
	case res.Authority != "":
		return "no yes is recorded in this checkout for the settings of this project from " + from + ", so nothing of them applies; " + command + "allow` in this folder allows them"
	}
	// No answer names whose settings they are, so there is nothing that a yes could be for.
	ask := command + "refresh` asks it"
	switch notAsked {
	case "":
	case whyNoRepository:
		ask = "in this folder, which is in no git repository, only " + command + "allow` asks it"
	default:
		return notAsked
	}
	const changed = "; once that has changed, "
	c := state.Copy
	switch {
	case !state.Has:
		return "this machine has no answer of the server about this project; " + ask
	case c.Identity != state.ID:
		return "the answer on this machine is for another server or login; " + ask
	case c.Told(state.ID) && !c.NotFoundUntil.IsZero():
		return "the server knows no such project" + changed + ask + " again"
	case c.Told(state.ID):
		return "the server refused the request for the settings of this project" + changed + ask + " again"
	case !c.NotFoundUntil.IsZero():
		return "the server has no settings for repositories" + changed + ask + " again"
	}
	if p.Copies().FailedLately(state.Project.Slug, state.ID) { // nothing asks it before that (Renew)
		return "the server gave no answer about this project less than a minute ago; once that minute is over, " + ask + " again"
	}
	return "the server gave no answer about this project; " + ask + " again"
}

// decide records the yes or no of a person to the settings of authority at place.
func (p *Process) decide(ctx context.Context, place Place, id reposettings.Identity, authority string, allow bool) error {
	err := p.Copies().Decide(ctx, reposettings.Decision{
		Identity: id, Root: place.Root, Slug: place.Project.Slug, Authority: authority, Allowed: allow, At: p.host.Now().UTC(),
	}, func() (reposettings.Identity, bool) { return reposettings.IdentityOf(p.host.Own()) })
	if errors.Is(err, reposettings.ErrNotLinked) {
		return ErrLoginChanged
	}
	return err
}

// renewed is how a request that Report made ended.
type renewed struct {
	how Renewal
	err error
}

// settled is the fate of what a hook captures at the place of state, once the request asked was
// made, as for a background run that made it (LookUp). problem is the error of at.
func (p *Process) settled(asked *renewed, state *State, problem error) fate {
	untold := p.unread(state, problem)
	switch {
	case errors.Is(asked.err, ErrLoginChanged):
		return fate{}
	case p.waitsFor(state.place(), state.ID, asked.how):
		f := p.untoldFor(Outcome{}, asked.err, state.Dir, state.ID).becomes()
		if passes(asked.err) {
			f = f.outside(true, state.foldersErr)
		}
		return f
	case untold != nil:
		return waits(untold)
	}
	return state.without()
}

// show fills res with what state has.
func (p *Process) show(ctx context.Context, res *Report, state *State) {
	a := state.Applied
	res.State = a.State
	if at := state.Copy.LastAnswered; !at.IsZero() {
		res.LastAnswered = &at
	}
	answered := a.State != reposettings.StateNone && a.State != reposettings.StateOther
	if answered {
		res.Workspace, res.Authority = reposettings.CleanName(a.Answer.Workspace), a.Answer.Authority()
	}
	res.Allowed = p.allowed(state, res.Authority)

	standings, notes, guidance := a.Standings, a.Notes, a.Guidance
	if a.State == reposettings.StateUndecided {
		// What waits for the yes. After a no the texts are not for anybody here.
		allowed := reposettings.Effective(p.host.ConfigPath(), state.Copy, true, state.ID, reposettings.Use{Allowed: true, Root: state.Root, Now: p.host.Now()})
		standings = allowed.Standings
		if res.Allowed == allowedUndecided {
			notes, guidance = allowed.Notes, allowed.Guidance
		}
		why := "nothing of it applies in this checkout until it is allowed with --allow"
		if res.Allowed == allowedNo {
			why = "the settings of this project were refused in this checkout (--deny)"
		}
		for i := range standings {
			standings[i].Applies, standings[i].Held, standings[i].Why = false, false, why
		}
	}
	for _, s := range standings {
		res.Settings = append(res.Settings, ReportedSetting{
			Key: s.Key, Value: listed(s.Value), Own: listed(s.Own), From: strings.Join(a.Answer.SourcesOf(s.Key), ", "),
			Applies: s.Applies, Held: s.Held, Why: s.Why,
		})
	}
	if res.CloudContext {
		res.Notes, res.Guidance = append(res.Notes, texts(notes)...), append(res.Guidance, texts(guidance)...)
	}

	for _, folder := range a.Excluded() {
		res.Folders = append(res.Folders, ReportedFolder{Folder: folder, Root: state.Root, Project: state.Project.Slug})
	}
	ctx, cancel := context.WithTimeout(ctx, judgeTimeout)
	defer cancel()
	retired, still := p.retired(ctx, state)
	for _, f := range retired {
		excluded := f.StillExcluded || still(f.Folder)
		res.Folders = append(res.Folders, ReportedFolder{Folder: f.Folder, Root: f.Root, Project: f.Slug, Retired: true, StillExcluded: &excluded})
	}
}

// allowed is Report.Allowed at state for the settings of authority. It is "" without one: a yes
// or a no is for the settings of somebody, and no answer says whose they are.
func (p *Process) allowed(state *State, authority string) string {
	if state.Project.Source == clientcfg.ProjectFromOrigin {
		return allowedByOrigin
	}
	if authority == "" {
		return ""
	}
	allowed, decided := p.Copies().Decided(state.ID, state.Root, state.Project.Slug, authority)
	switch {
	case !decided:
		return allowedUndecided
	case allowed:
		return allowedYes
	}
	return allowedNo
}

// listed is v, with an empty list in place of none, which JSON would write as null.
func listed(v any) any {
	if r := reflect.ValueOf(v); r.Kind() == reflect.Slice && r.IsNil() {
		return []string{}
	}
	return v
}

func texts(from []reposettings.Text) []ReportedText {
	var out []ReportedText
	for _, text := range from {
		t := ReportedText{From: text.From, Name: text.Name, Text: text.Text, UpdatedBy: text.UpdatedBy}
		if at := text.UpdatedAt; !at.IsZero() {
			t.UpdatedAt = &at
		}
		out = append(out, t)
	}
	return out
}

// refreshed says at the time now how a request ended that began at the time began and left the copy c.
func refreshed(how Renewal, c reposettings.Copy, id reposettings.Identity, began, now time.Time) string {
	switch {
	case how == AskLater || how == AskNothing:
		return "nothing was asked"
	case how == FailedLately:
		return "nothing was asked, because the server gave no answer less than a minute ago"
	case how == AskedNotKept:
		return "the server answered, and its answer could not be kept"
	case !c.LastAnswered.Before(began):
		return "the server answered, and the copy is renewed"
	case !c.LastAnswered.IsZero():
		return "the server gave no answer, and the copy is as it was"
	case c.Checked.Before(began):
		return "the server gave no answer"
	case c.Told(id) && now.Before(c.NotFoundUntil):
		return "the server knows no such project, and is asked again in an hour"
	case c.Told(id):
		return "the server refused the request"
	case now.Before(c.NotFoundUntil):
		return "the server has no settings for repositories, and is asked again in an hour"
	}
	return "the server gave no answer"
}
