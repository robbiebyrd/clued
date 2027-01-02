package export

import (
	"context"
	"errors"
	"os"
	"strings"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
	"github.com/robbiebyrd/clued/mind-palace/session/exclusion"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
)

// Known is exclusion.Known for a session of the agent, which is "" when the file names
// none: that is Claude Code, or Codex in the zip of an old clued.
type Known func(agent, sessionID string) error

// judge tells whether the session was in an excluded folder, as exclusion.Judge,
// before anything of it is stored: by what is known of it, the folders of its record,
// its lines, those of its subagents and its hook events. The blobs name no folder.
// Without excluded folders nothing is read. A session that is excluded once is so for
// the rest of the import, since a zip can have it twice.
func judge(ctx context.Context, store session.Store, accountID string, b bundle, known []Known) error {
	rule := redact.Excluding(store)
	if rule == nil {
		return nil
	}
	id := b.id()
	if rule.SessionExcluded(accountID, id) {
		return codex.ErrExcluded
	}
	ctx = asking(ctx, b)
	s := exclusion.Whole{ID: id,
		RecordCwd: func(ctx context.Context) (string, error) {
			doc, err := store.GetSession(ctx, accountID, id)
			if err != nil && !errors.Is(err, session.ErrNotFound) {
				return "", err
			}
			cwd, _ := doc.String("cwd")
			return cwd, nil
		},
		Names: func(ctx context.Context, cwd string) (bool, error) { return names(ctx, rule, b, cwd) },
	}
	agent, _ := b.session.String("agent")
	for _, k := range known {
		s.Known = append(s.Known, func(id string) error { return k(agent, id) })
	}
	s.Cwd, _ = b.session.String("cwd")
	project, _ := b.session.String("project_path")
	s.Folders = []string{project, s.Cwd}
	err := exclusion.Judge(ctx, rule, s)
	if errors.Is(err, codex.ErrExcluded) {
		rule.ExcludeSession(accountID, id)
	}
	return err
}

// asking is ctx for a look at the folders of the session: the file system is not asked for
// those of another machine, nor for any on the network.
func asking(ctx context.Context, b bundle) context.Context {
	if OfThisMachine(b.session) {
		return redact.NetworkByName(ctx)
	}
	return redact.ByName(ctx)
}

// names reports whether a line or a hook event of the session excludes it, in one read.
// cwd is the folder of its record.
func names(ctx context.Context, rule *redact.Store, b bundle, cwd string) (excluded bool, err error) {
	errFound := errors.New("found")
	turns := map[string]string{} // the folder of the present turn of Codex, by subagent
	err = b.each(func(list string, d session.Doc, _ int) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var err error
		if list == session.ListHookEvents {
			excluded, err = rule.JudgeEvent(ctx, d)
		} else {
			excluded, err = judgeLine(ctx, rule, d, cwd, turns)
		}
		if excluded && err == nil {
			return errFound
		}
		return err
	}, session.ListTranscript, session.ListSubagents, session.ListHookEvents)
	if errors.Is(err, errFound) {
		return true, nil
	}
	return false, err
}

// judgeLine is the rule by which the store takes the line (agentOf), and for one of
// Codex also that of its capture, which has the folder of the turn as the base of a
// command's: an export does not hold it with the line.
func judgeLine(ctx context.Context, rule *redact.Store, d session.Doc, cwd string, turns map[string]string) (bool, error) {
	agent, _ := d.String("agent")
	seq, line := intOf(d["seq"]), d["line"]
	excluded, err := rule.JudgeSentLine(ctx, agent, cwd, seq, line)
	if excluded || err != nil || agent != session.AgentCodex {
		return excluded, err
	}
	subagent, _ := d.String("subagent_id")
	if turn := codex.TurnFolder(line); turn != "" {
		turns[subagent] = turn
	}
	if turn := turns[subagent]; turn != "" && turn != cwd {
		return rule.JudgeSentLine(ctx, agent, turn, seq, line)
	}
	return false, nil
}

// OfThisMachine reports whether the record of a session can be from this machine: it
// has the same host name, or none that says otherwise, as one from a JSONL, one that
// session backfill or an import stored, or one that is masked. Only the first part
// counts and no case, because the rest can change with the network. In doubt it is
// from here, which excludes more.
func OfThisMachine(record session.Doc) bool {
	named, _ := record.Map("host").String("hostname")
	own, err := os.Hostname()
	if err != nil || named == "" || own == "" || strings.Contains(named, "[REDACTED:") || strings.Contains(named, "[PRIVATE]") {
		return true
	}
	first := func(name string) string {
		name, _, _ = strings.Cut(name, ".")
		return name
	}
	return strings.EqualFold(first(named), first(own))
}
