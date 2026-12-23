package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/robbiebyrd/clued/mind-palace/agentguide"
	"github.com/robbiebyrd/clued/mind-palace/collect/gitprobe"
	"github.com/robbiebyrd/clued/mind-palace/service"
	"github.com/robbiebyrd/clued/mind-palace/session"
)

// agentGuideCmd groups what /clued-setup and /clued-uninstall run to point
// the user's AGENTS.md or CLAUDE.md at clued's guide for agents.
func (a *App) agentGuideCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "agent-guide",
		Short: "Add or remove the block in AGENTS.md or CLAUDE.md that points agents at clued's guide",
	}
	c.AddCommand(a.agentGuideAddCmd(), a.agentGuideRemoveCmd())
	return c
}

func bindGuideFlags(c *cobra.Command, recordFile *string, dryRun *bool) {
	c.Flags().StringVar(recordFile, "record-file", filepath.Join(filepath.Dir(session.DefaultConfigPath()), agentguide.RecordName), "the record of the files changed")
	c.Flags().BoolVar(dryRun, "dry-run", false, "say what would change and write nothing")
}

func (a *App) agentGuideAddCmd() *cobra.Command {
	var file, recordFile string
	var dryRun bool
	c := &cobra.Command{
		Use:   "add [--file f] [--dry-run]",
		Short: "Put the block into an instruction file",
		Long: `Puts a short block, between two marker comments, at the end of an agent
instruction file: the repository's AGENTS.md; its CLAUDE.md (or
.claude/CLAUDE.md) when only that exists; a new AGENTS.md when neither does;
outside a repository the user's own ~/.claude/CLAUDE.md. --file names another.
An older block is replaced in place, a current one left alone. The file is
recorded in agent-guide.json in the plugin's data folder for 'remove'.
Prints {"ok": true, "result": {"file", "target", "action", "dryRun", "block"}}:
action is created, appended, replaced or unchanged, target the file behind a
symlink, block the text (with --dry-run). A file whose markers do not form one
block is refused (Conflict, exit 9).`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if file == "" {
				var err error
				if file, err = instructionFile(cmd.Context()); err != nil {
					return a.fail(err)
				}
			}
			change, err := agentguide.Add(absPath(file), absPath(recordFile), dryRun)
			if err != nil {
				return a.guideFail(err)
			}
			res := struct {
				agentguide.Change
				DryRun bool   `json:"dryRun"`
				Block  string `json:"block,omitempty"`
			}{Change: change, DryRun: dryRun}
			if dryRun {
				res.Block = agentguide.Block
			}
			a.print(a.Stdout, map[string]any{"ok": true, "result": res})
			return nil
		},
	}
	c.Flags().StringVar(&file, "file", "", "the instruction file (default: chosen as above)")
	bindGuideFlags(c, &recordFile, &dryRun)
	return c
}

func (a *App) agentGuideRemoveCmd() *cobra.Command {
	var recordFile string
	var dryRun bool
	c := &cobra.Command{
		Use:   "remove [--dry-run]",
		Short: "Take the block out of every file 'add' changed",
		Long: `Takes the block, and nothing else, out of the files the record lists, then
deletes the record. A file that 'add' created and that holds nothing else is
deleted. Prints {"ok": true, "result": {"files": [{"file", "target",
"action"}], "dryRun"}}: action is removed, deleted, missing (the file is gone)
or absent (it has no block). A file whose markers do not form one block, or
that cannot be written, stays as it is and stays recorded; the others are
still done. The command then fails naming it (Conflict, exit 9, or
StorageError, exit 10) and still prints every file on stdout, with "ok": false
and, for that one, the action failed and an "error". --dry-run does the same.`,
		Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			files, err := agentguide.Remove(absPath(recordFile), dryRun)
			if files != nil { // also on a failure: the other files are done
				a.print(a.Stdout, map[string]any{"ok": err == nil, "result": map[string]any{"files": files, "dryRun": dryRun}})
			}
			if err != nil {
				return a.guideFail(err)
			}
			return nil
		},
	}
	bindGuideFlags(c, &recordFile, &dryRun)
	return c
}

func (a *App) guideFail(err error) error {
	k := service.KindStorage
	if errors.Is(err, agentguide.ErrRefused) {
		k = service.KindConflict
	}
	return a.fail(&service.Error{Kind: k, Message: err.Error(), Cause: err})
}

// instructionFile is the file `agent-guide add` changes by default.
func instructionFile(ctx context.Context) (string, error) {
	root, err := gitprobe.Probe{Root: workingDir()}.TopLevel(ctx)
	if err == nil {
		return agentguide.ChooseFile(root), nil
	}
	if !errors.Is(err, gitprobe.ErrNotRepo) {
		return "", fmt.Errorf("find the repository: %w (name the file with --file)", err)
	}
	dir := os.Getenv("CLAUDE_CONFIG_DIR")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".claude")
	}
	return filepath.Join(dir, "CLAUDE.md"), nil
}
