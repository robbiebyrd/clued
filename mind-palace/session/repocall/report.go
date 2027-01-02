package repocall

import (
	"context"
	"errors"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
)

// Report is what `session repo-settings` prints.
type Report struct {
	Project      string     `json:"project,omitempty"`
	State        string     `json:"state"`
	LastAnswered *time.Time `json:"last_answered"`
	Refresh      string     `json:"refresh,omitempty"`
	Problem      string     `json:"problem,omitempty"`
}

// Report is what this machine has of the settings that Clued Cloud gives the repository of dir.
// With refresh it asks for them first, unless they are not to be asked for there, and says why.
func (p *Process) Report(ctx context.Context, dir string, refresh bool) Report {
	res := Report{State: reposettings.StateNone}
	not := func(why string) Report {
		if refresh {
			res.Refresh = why
		}
		return res
	}
	problem := func(err error) {
		if res.Problem == "" {
			res.Problem = p.Plainly(err)
		}
		if refresh {
			p.Problem(err) // the detached one has no other place for it
		}
	}
	own := p.host.Own()
	id, linked := reposettings.IdentityOf(own)
	switch {
	case !own.Remote():
		return not("this machine is in local mode, so there is no server to ask")
	case !linked:
		return not("this machine is not linked to a server: its address has no scheme or no host")
	}
	if _, err := p.machineConfig(); err != nil {
		problem(err)
	}
	ctx, cancel := context.WithTimeout(ctx, refreshTimeout)
	defer cancel()
	type found struct {
		place Place
		why   string
	}
	f, err := within(ctx, refreshTimeout, func(ctx context.Context) (f found, err error) {
		if f.place, err = p.Place(ctx, dir); err != nil {
			return f, err
		}
		f.why, err = p.whyNotAsked(ctx, f.place, id)
		return f, err
	})
	if f.place.Project.Slug != "" {
		res.Project = f.place.Project.Slug
	}
	switch {
	case err != nil && res.Project == "":
		problem(err)
		return not("nothing was asked, because the repository cannot be told")
	case err != nil:
		problem(err)
		not("nothing was asked, because it cannot be told whether it may be")
	case f.why != "":
		not(f.why)
	case refresh:
		began := p.host.Now()
		how, _, err := p.Renew(ctx, f.place, id)
		if err != nil {
			problem(err)
		}
		c, _ := p.Copies().Read(res.Project)
		if res.Refresh = refreshed(how, c, id, began, p.host.Now()); errors.Is(err, ErrLoginChanged) {
			res.Refresh = "the login changed meanwhile, so nothing was kept"
		}
	}
	state, err := p.at(ctx, f.place, id, reposettings.Use{Now: p.host.Now()})
	if err != nil {
		problem(err)
	}
	if err := p.unread(state, err); err != nil {
		problem(err)
	}
	if res.State = state.Applied.State; refresh && err == nil && f.why == "" && res.State == reposettings.StateUndecided {
		res.Refresh += "; nothing of it applies in this checkout, because no yes is recorded for it"
	}
	if at := state.Copy.LastAnswered; !at.IsZero() {
		res.LastAnswered = &at
	}
	return res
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
