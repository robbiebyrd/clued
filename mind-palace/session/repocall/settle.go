package repocall

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
)

// Settle makes the configuration of this process that of the repository of dir, for a
// command that stores or sends what sessions hold. It is the rule by which a hook sends the
// data of another folder (findStored): a repository without an answer of the server is
// asked for first, and where the hook's data would wait the command gets an error, before
// it has opened a store. Where nothing of an answer could apply it does not wait for one. In
// local mode, and on a machine that is not linked, it changes nothing.
func (p *Process) Settle(ctx context.Context, dir string) error {
	id, linked := reposettings.IdentityOf(p.host.Own())
	if !linked {
		return nil
	}
	p.begins()
	cfg, err := p.machineConfig()
	if err != nil {
		return p.refused(err)
	}
	if !filepath.IsAbs(dir) {
		return p.refused(errNoWorkingDir)
	}
	p.Cfg = &cfg
	known, began := &p.repos, p.host.Now()
	place, err := within(ctx, folderTimeout, func(ctx context.Context) (Place, error) { return p.Place(ctx, dir) })
	if err != nil && p.host.Now().Sub(began) >= folderTimeout {
		return p.refused(fmt.Errorf("%w: %w", ErrUntold, err))
	}
	known.mu.Lock()
	skips := err == nil && p.needsYes(place, id)
	if skips { // as if it had been asked for (AskFor); the refresh asks
		known.asked = map[string]error{place.Project.Slug: nil}
	}
	r, err := p.findStored(ctx, dir)
	if skips { // another checkout of the project can have an origin
		known.asked = nil
	}
	known.mu.Unlock()
	asks := false
	if err == nil && !r.state.strictest {
		// What is stored of an excluded folder is for the store to leave out.
		asks, err = within(ctx, LookTimeout, func(ctx context.Context) (bool, error) {
			why, err := p.whyNotAsked(ctx, r.state.place(), r.state.ID)
			return why == "", err
		})
	}
	if err != nil {
		if !errors.Is(err, ErrUntold) && !errors.Is(err, reposettings.ErrFoldersUnknown) {
			err = fmt.Errorf("%w: %w", ErrUntold, err)
		}
		err = p.refused(err)
		if p.host.Now().Sub(began) < folderTimeout { // else git does not answer there either
			p.commandConfig() // a copy that cannot be read is fetched again for the next try
		}
		return err
	}
	p.Repo, p.Cfg = r.state, &r.state.Applied.Config
	if asks {
		p.refreshCopy(r.state, p.host.Now())
	}
	return nil
}

// begins is the start of a command that stores or sends. What a hook tells while it runs, as
// the session start does beside which the backfill is started, does not apply in it.
func (p *Process) begins() {
	if p.call.Began.IsZero() {
		p.call.Began = p.host.Now()
	}
}

// refused is the error of a command that cannot tell by which settings it stores or sends.
func (p *Process) refused(err error) error {
	p.Cfg = nil
	return fmt.Errorf("nothing was stored or sent: %s", p.Plainly(err))
}

// SettleHere is Settle for the working directory.
func (p *Process) SettleHere(ctx context.Context) error { return p.Settle(ctx, p.host.WorkingDir()) }

// SettleCall is the sessionmcp.Tools.Storing of a server that started with the login
// began: each call settles the repository of its own folder, so p is of this call alone. opened
// is the server's store without what Capturing wraps around it.
func (p *Process) SettleCall(ctx context.Context, dir string, remembers bool, began reposettings.Identity, opened func() session.Store) (session.Store, session.Config, error) {
	settle := p.Settle
	if remembers {
		settle = p.SettleToRemember
	}
	if err := settle(ctx, dir); err != nil {
		return nil, session.Config{}, err
	}
	cfg := p.Config()
	if now, _ := reposettings.IdentityOf(cfg); now != began {
		return nil, session.Config{}, errors.New("nothing was stored or sent: the login changed since this MCP server started; start the server again")
	}
	store := opened()
	if store == nil {
		return nil, session.Config{}, errors.New("nothing was stored or sent: the store is not open")
	}
	return p.host.Capturing(store, cfg), cfg, nil
}

// SettleStrictest is Settle for a command whose sessions can be of every project
// (settleStrictest). It changes nothing on a machine that is not linked.
func (p *Process) SettleStrictest() error {
	id, linked := reposettings.IdentityOf(p.host.Own())
	if !linked {
		return nil
	}
	p.begins()
	return p.settleStrictest(id)
}

// settleStrictest is Settle for data of any repository, on a machine linked as id: it goes
// by the strictest settings of all copies here (reposettings.Strictest), as such data does in a
// hook. It asks nothing.
func (p *Process) settleStrictest(id reposettings.Identity) error {
	state, err := p.strictest("", id)
	if err == nil && !state.isFor(id) {
		err = ErrLoginChanged
	}
	if err != nil {
		return p.refused(err)
	}
	p.Repo, p.Cfg = state, &state.Applied.Config
	return nil
}

// RunSettings is what says how a text is stored. The run of an engine is told that of its
// parent (session.RunSettingsEnv), where all of it has to be there.
type RunSettings struct {
	RedactAtCapture *bool     `json:"redactAtCapture"`
	CaptureContent  *bool     `json:"captureContent"`
	CaptureLinks    *bool     `json:"captureLinks"`
	RedactPatterns  *[]string `json:"redactPatterns"`
}

// textSettings is what cfg says of how a text is stored.
func textSettings(cfg session.Config) RunSettings {
	links, patterns := cfg.CaptureLinks == nil || *cfg.CaptureLinks, append([]string{}, cfg.RedactPatterns...)
	return RunSettings{new(cfg.RedactsAtCapture()), new(cfg.CapturesContent()), &links, &patterns}
}

// EngineEnv is the environment that an engine's own run gets beside that of this process:
// what its agent remembers is masked as what this process writes is, wherever the agent runs
// and without a request. Settle or one like it has to come first. It is nil where no
// repository has settings. It holds no credential.
func (p *Process) EngineEnv() []string {
	cfg := p.Config()
	if _, linked := reposettings.IdentityOf(cfg); !linked {
		return nil
	}
	raw, err := json.Marshal(textSettings(cfg))
	if err != nil {
		raw = nil // the run then refuses to store
	}
	return []string{session.RunSettingsEnv + "=" + string(raw)}
}

// SettleToRemember is Settle for a text that an agent writes itself. In an engine's own run
// that goes by the machine's configuration with the settings of EngineEnv: the switches as
// the parent has them, and its patterns beside those of the machine, since no variable may
// take a pattern away. When they cannot be read it cannot be told how the parent masks.
func (p *Process) SettleToRemember(ctx context.Context, dir string) error {
	text, told := p.host.RunSettings()
	if _, linked := reposettings.IdentityOf(p.host.Own()); !told || !linked || !p.host.NoCapture() {
		return p.Settle(ctx, dir)
	}
	cfg, err := p.machineConfig()
	if err != nil {
		return p.refused(err)
	}
	var s RunSettings
	if err := json.Unmarshal([]byte(text), &s); err != nil || s.RedactAtCapture == nil || s.CaptureContent == nil || s.CaptureLinks == nil || s.RedactPatterns == nil {
		return p.refused(errors.New("the settings in " + session.RunSettingsEnv + ", of the run that started this one, cannot be read"))
	}
	cfg.RedactAtCapture, cfg.CaptureContent, cfg.CaptureLinks = s.RedactAtCapture, s.CaptureContent, s.CaptureLinks
	for _, pattern := range *s.RedactPatterns {
		if !slices.Contains(cfg.RedactPatterns, pattern) {
			cfg.RedactPatterns = append(slices.Clip(cfg.RedactPatterns), pattern)
		}
	}
	p.Repo, p.Cfg = nil, &cfg
	return nil
}
