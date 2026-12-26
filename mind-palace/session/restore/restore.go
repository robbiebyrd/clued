// Package restore puts a captured session's files back on disk: for Claude Code
// the transcript, the subagent transcripts and the stored blobs, in the layout
// it reads them from, and for Codex the rollout files (codex.go).
package restore

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

const (
	transcriptBatch = 500
	dirMode         = 0o755
	fileMode        = 0o644
)

// Args select the session to restore. ProjectPath overrides the project
// directory derived from the stored session; ProjectsDir is the root the
// project directory is created in, DefaultProjectsDir when it is empty. Both
// are for a session of Claude Code: with either, one of Codex is refused.
// CodexSessionsDir is the folder a session of Codex is written to.
type Args struct {
	SessionID          string `json:"session_id"`
	ProjectPath        string `json:"project_path,omitempty"`
	ProjectsDir        string `json:"projects_dir,omitempty"`
	DefaultProjectsDir string `json:"-"`
	CodexSessionsDir   string `json:"-"`
}

// Result counts what was written and names what the store did not have. The
// last three are for a session of Codex: its files, the command that opens it,
// and what to know of it.
type Result struct {
	FilesWritten  int      `json:"files_written"`
	BytesWritten  int      `json:"bytes_written"`
	Missing       []string `json:"missing"`
	Files         []File   `json:"files,omitempty"`
	ResumeCommand string   `json:"resume_command,omitempty"`
	Notice        string   `json:"notice,omitempty"`
}

// File is a rollout file of a restored Codex session. Unchanged says that it
// was there already, with the same content.
type File struct {
	Path      string `json:"path"`
	ThreadID  string `json:"thread_id"`
	Unchanged bool   `json:"unchanged,omitempty"`
}

// blobTypes are the stored blob types, in the order missing ones are reported.
var blobTypes = []string{"subagent-meta", "tool-result", "file-history"}

// writer counts the files and bytes it actually writes.
type writer struct{ result Result }

// countingFile adds the bytes written to it to the writer's result.
type countingFile struct {
	f *os.File
	w *writer
}

func (c countingFile) Write(p []byte) (int, error) {
	n, err := c.f.Write(p)
	c.w.result.BytesWritten += n
	return n, err
}

// create creates (or truncates) path, lets fill write its content, and counts
// the file once it is closed without error.
func (w *writer) create(path string, fill func(io.Writer) error) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, fileMode)
	if err != nil {
		return err
	}
	err = fill(countingFile{f, w})
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	w.result.FilesWritten++
	return nil
}

// write creates path holding content.
func (w *writer) write(path string, content []byte) error {
	return w.create(path, func(out io.Writer) error {
		_, err := out.Write(content)
		return err
	})
}

// Session puts the files of a session back: by the rules of codexSession for
// one that Codex recorded, and otherwise under args.ProjectsDir (transcript,
// subagents, subagent meta and tool results) and fileHistoryDir (file history).
//
// Writes are confined to those two directories: a session id or derived project
// directory name that is not a single local path element is an error before
// anything is created, and a blob name or subagent id that is not one is
// skipped and reported in Result.Missing as "unsafe-name:<type>/<name>". The
// files of an agent that a workflow started (session.WorkflowAgentID) go into
// the folder of its run.
func Session(ctx context.Context, store session.Store, accountID string, args Args, fileHistoryDir string) (Result, error) {
	if !isSafeName(args.SessionID) {
		return Result{}, fmt.Errorf("unsafe session id %q", args.SessionID)
	}
	stored, err := store.GetSession(ctx, accountID, args.SessionID)
	if err != nil {
		return Result{}, fmt.Errorf("session %s: %w", args.SessionID, err)
	}
	if agent, _ := stored.String("agent"); agent == session.AgentCodex {
		return codexSession(ctx, store, accountID, stored, args)
	}
	if args.ProjectsDir == "" {
		args.ProjectsDir = args.DefaultProjectsDir
	}
	projDirName, err := projectDirName(stored, args)
	if err != nil {
		return Result{}, err
	}

	if !isSafeName(projDirName) {
		return Result{}, fmt.Errorf("unsafe project directory name %q for session %s", projDirName, args.SessionID)
	}
	projectDir := filepath.Join(args.ProjectsDir, projDirName)
	sessionDir := filepath.Join(projectDir, args.SessionID)
	dirs := map[string]string{
		"subagent-meta": filepath.Join(sessionDir, "subagents"),
		"tool-result":   filepath.Join(sessionDir, "tool-results"),
		"file-history":  filepath.Join(fileHistoryDir, args.SessionID),
	}
	for _, d := range []string{projectDir, dirs["subagent-meta"], dirs["tool-result"], dirs["file-history"]} {
		if err := os.MkdirAll(d, dirMode); err != nil {
			return Result{}, err
		}
	}

	w := &writer{result: Result{Missing: []string{}}}
	if err := restoreTranscript(ctx, store, accountID, args.SessionID, projectDir, w); err != nil {
		return Result{}, err
	}
	if err := restoreSubagents(ctx, store, accountID, args.SessionID, dirs["subagent-meta"], w); err != nil {
		return Result{}, err
	}
	if err := restoreBlobs(ctx, store, accountID, args.SessionID, dirs, w); err != nil {
		return Result{}, err
	}
	return w.result, nil
}

// isSafeName reports whether name is a single path element that stays inside
// the directory it is joined onto.
func isSafeName(name string) bool {
	return filepath.IsLocal(name) && filepath.Base(name) == name
}

func unsafeName(kind, name string) string { return "unsafe-name:" + kind + "/" + name }

// projectDirName picks the project directory name: the project_path override,
// else the parent directory of the stored transcript path, else the stored
// project path.
func projectDirName(stored session.Doc, args Args) (string, error) {
	if args.ProjectPath != "" {
		return session.EncodeProjectPath(args.ProjectPath), nil
	}
	if p, _ := stored.String("transcript_path"); p != "" {
		return filepath.Base(filepath.Dir(p)), nil
	}
	if p, _ := stored.String("project_path"); p != "" {
		return session.EncodeProjectPath(p), nil
	}
	return "", fmt.Errorf("session %s has no path information to derive target directory", args.SessionID)
}

// jsonlRow is one line of a JSONL file; HTML is not escaped so the text
// matches what Claude Code wrote.
func jsonlRow(out io.Writer, line any) error {
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	return enc.Encode(line)
}

func restoreTranscript(ctx context.Context, store session.Store, accountID, sessionID, projectDir string, w *writer) error {
	total, err := store.CountTranscriptLines(ctx, accountID, sessionID)
	if err != nil {
		return err
	}
	if total == 0 {
		w.result.Missing = append(w.result.Missing, "transcript_lines")
		return nil
	}
	return w.create(filepath.Join(projectDir, sessionID+".jsonl"), func(out io.Writer) error {
		for offset := 0; offset < total; offset += transcriptBatch {
			batch, err := store.TranscriptLines(ctx, session.LineQuery{
				AccountID: accountID, SessionID: sessionID, Offset: offset, Limit: transcriptBatch,
			})
			if err != nil {
				return err
			}
			for _, doc := range batch {
				if err := jsonlRow(out, doc["line"]); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// subagentPath is the file with the extension ext of the subagent id, a safe
// name. It creates the folder of a workflow's run.
func subagentPath(subagentsDir, id, ext string) (string, error) {
	run, agent, ok := session.SplitWorkflowAgentID(id)
	if !ok {
		return filepath.Join(subagentsDir, id+ext), nil
	}
	dir := filepath.Join(subagentsDir, session.WorkflowsDir, run)
	return filepath.Join(dir, agent+ext), os.MkdirAll(dir, dirMode)
}

func restoreSubagents(ctx context.Context, store session.Store, accountID, sessionID, subagentsDir string, w *writer) error {
	ids, err := store.SubagentIDs(ctx, accountID, sessionID)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if !isSafeName(id) {
			w.result.Missing = append(w.result.Missing, unsafeName("subagent-lines", id))
			continue
		}
		lines, err := store.SubagentLines(ctx, accountID, sessionID, id)
		if err != nil {
			return err
		}
		path, err := subagentPath(subagentsDir, id, ".jsonl")
		if err != nil {
			return err
		}
		err = w.create(path, func(out io.Writer) error {
			for _, doc := range lines {
				if err := jsonlRow(out, doc["line"]); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func restoreBlobs(ctx context.Context, store session.Store, accountID, sessionID string, dirs map[string]string, w *writer) error {
	blobs, err := store.Blobs(ctx, accountID, sessionID)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, b := range blobs {
		blobType, _ := b.String("blob_type")
		seen[blobType] = true
		dir, known := dirs[blobType]
		if !known {
			continue
		}
		name, _ := b.String("name")
		if !isSafeName(name) {
			w.result.Missing = append(w.result.Missing, unsafeName(blobType, name))
			continue
		}
		content, _ := b.String("content")
		data := []byte(content)
		if encoding, _ := b.String("encoding"); encoding == "base64" {
			if data, err = base64.StdEncoding.DecodeString(content); err != nil {
				return fmt.Errorf("blob %s/%s: %w", blobType, name, err)
			}
		}
		path := filepath.Join(dir, name)
		if id, ok := strings.CutSuffix(name, session.SubagentMetaExt); ok && blobType == "subagent-meta" {
			if path, err = subagentPath(dir, id, session.SubagentMetaExt); err != nil {
				return err
			}
		}
		if err := w.write(path, data); err != nil {
			return err
		}
	}
	for _, t := range blobTypes {
		if !seen[t] {
			w.result.Missing = append(w.result.Missing, t)
		}
	}
	return nil
}
