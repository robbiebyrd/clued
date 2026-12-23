package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/robbiebyrd/clued/mind-palace/clientcfg"
	"github.com/robbiebyrd/clued/mind-palace/config"
	"github.com/robbiebyrd/clued/mind-palace/service"
	"github.com/robbiebyrd/clued/mind-palace/session"
)

// sessionIDEnv names the variable Claude Code sets, in the commands a
// session runs and the MCP servers it starts, to the session's id.
const sessionIDEnv = "CLAUDE_CODE_SESSION_ID"

// openPalace opens the palace every command uses through clientcfg.Open:
// the repository's stores from cfg and, when the plugin's config.json (or
// the CLUED_SERVER_* variables) puts the client in remote mode, the clued
// server appended after them for the project of cwd. Notices about the
// remote store go to stderr: a server that does not answer (writes are
// still made locally and reported, `mind-palace sync --from file --to
// clued-server` reconciles) and a project derived from the directory name.
// Writes are credited to the session in CLAUDE_CODE_SESSION_ID (the
// `sessions` front matter field) as the repository's sessionIds says; `mcp`
// opens through here too, `serve` credits nothing (noSession).
func (a *App) openPalace(ctx context.Context, cwd string, cfg *config.Config) (*clientcfg.Opened, error) {
	sessionID := os.Getenv(sessionIDEnv)
	if a.noSession {
		sessionID = ""
	}
	sc := a.sessionConfig()
	if a.localOnly {
		sc = session.Config{}
	}
	opened, err := clientcfg.Open(ctx, cwd, cfg, sc, clientcfg.Options{Probe: true, Session: sessionID, StateDir: a.besideConfig("local-edits"), VisibilityDir: a.besideConfig("repo-visibility")})
	if err != nil {
		return nil, &service.Error{Kind: service.KindStorage, Message: err.Error()}
	}
	if r := opened.Remote; r != nil {
		if r.ProbeErr != nil {
			fmt.Fprintf(a.Stderr, "mind-palace: %s is not answering (%v); plans and stories are kept locally, run `mind-palace sync --from file --to %s` once it is back\n", clientcfg.RemoteStoreName, r.ProbeErr, clientcfg.RemoteStoreName)
		}
		if r.SharedErr != nil {
			fmt.Fprintf(a.Stderr, "mind-palace: could not ask %s whether project %q is shared (%v); it stays local-primary for this command\n", clientcfg.RemoteStoreName, r.Project.Slug, r.SharedErr)
		}
		if note := r.Project.Note(); note != "" {
			fmt.Fprintf(a.Stderr, "mind-palace: %s\n", note)
		}
	}
	return opened, nil
}

// besideConfig is the folder name beside the clued config file:
// local-edits/ holds the local-edit records and shared markers of shared
// projects (clientcfg.Options.StateDir), repo-visibility/ what sessionIds
// auto learned about remotes (clientcfg.Options.VisibilityDir).
func (a *App) besideConfig(name string) string {
	p := a.sess.configPath
	if p == "" {
		p = session.DefaultConfigPath()
	}
	return filepath.Join(filepath.Dir(absPath(p)), name)
}

// processDir reads the process's working directory; tests replace it to
// start a command "in" another directory without os.Chdir.
var processDir = os.Getwd

// workingDir is the directory the project is derived from: the working
// directory, which the hooks set to the hook's cwd before opening.
func workingDir() string {
	wd, err := processDir()
	if err != nil {
		return "."
	}
	return wd
}

// reviewOptions carries what the status review should note about the
// remote store: a project derived from the directory name.
func (a *App) reviewOptions() []service.ReviewOption {
	if a.remote == nil {
		return nil
	}
	if note := a.remote.Project.Note(); note != "" {
		return []service.ReviewOption{service.WithReviewNote(note)}
	}
	return nil
}
