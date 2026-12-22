package hookguard

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/codex"
	"github.com/robbiebyrd/clued/mind-palace/kind"
	"github.com/robbiebyrd/clued/mind-palace/markdown"
	"github.com/robbiebyrd/clued/mind-palace/model"
)

// Dirs tells the guard where the managed documents live. Paths are
// absolute; an empty one disables that rule.
type Dirs struct {
	// Plans and Stories are the file-store roots of each kind (archive and
	// templates subdirectories included).
	Plans   string
	Stories string
	// Shared names, per kind name, the workspace (or project) of a shared
	// project, whose primary copy is on a clued server and whose files are
	// copies: the answer the last mind-palace command cached
	// (store.SharedRoot), never asked over the network here. A kind absent
	// from it is answered as a local-primary project.
	Shared map[string]string
}

// of returns the directory configured for a kind.
func (d Dirs) of(k *kind.Kind) string {
	if k.Name == kind.Story {
		return d.Stories
	}
	return d.Plans
}

// shortDir spells dir relative to cwd when it lies inside it, for messages.
func shortDir(cwd, dir string) string {
	if cwd != "" {
		if rel, err := filepath.Rel(cwd, dir); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
			return filepath.ToSlash(rel)
		}
	}
	return filepath.ToSlash(dir)
}

// SuperpowersPlansDir is the directory the superpowers writing-plans skill
// writes to; it is blocked wherever it appears in a path, since mind-palace
// stores those plans instead.
const SuperpowersPlansDir = "docs/superpowers/plans"

// SuperpowersSpecsDir is the directory the superpowers brainstorming skill
// writes design documents to. A new file there is denied wherever the
// directory appears in a path, since a design is a mind-palace design plan
// (type dsgn); the files already there are historical designs and stay
// editable.
const SuperpowersSpecsDir = "docs/superpowers/specs"

// superpowersPlansDenial and superpowersSpecsDenial are the reasons given
// for a write under those directories.
const (
	superpowersPlansDenial = "Plans are stored by mind-palace, not written to " + SuperpowersPlansDir + "/. Save a new plan with the plan_create MCP tool, or change an existing plan's content with plan_update."
	superpowersSpecsDenial = "Designs are stored by mind-palace as design plans, not written as new files under " + SuperpowersSpecsDir + "/. Fetch the layout with plan_getTemplate and the input shape with plan_getSchema, then save the design with plan_create (or `mind-palace plan create --input plan.json`) and frontMatter.type \"dsgn\" (\"drft\" while it is incomplete). The implementation plan links it with [\"<design id>\", \"parent\"] in links.plans. Files already under " + SuperpowersSpecsDir + "/ stay editable."
)

// WriteCall is what the write guard reads of a call about to run, in
// agent-neutral form.
type WriteCall struct {
	Cwd string
	// Tool is the agent's own tool name (Write, apply_patch, Bash, …).
	Tool string
	// PlanMode is "enter" or "exit" when the call starts or ends the
	// agent's plan mode, else empty.
	PlanMode string
	// Files are the file operations the call performs, paths as the agent
	// wrote them (relative ones to Cwd).
	Files []agenthook.FileOp
	// FilesIncomplete means Files could not be read in full (a patch that
	// failed to parse): the guard cannot prove the call stays clear of the
	// managed paths, so it denies.
	FilesIncomplete bool
	// Command is the shell command, if the call runs one.
	Command string
}

// Verdict is the guard's answer: a denial with its reason, or extra context
// for the assistant when the call may proceed.
type Verdict struct {
	Deny    bool
	Reason  string
	Context string
}

// Denied reports whether the verdict blocks the call.
func (v *Verdict) Denied() bool { return v != nil && v.Deny }

func deny(reason string) *Verdict { return &Verdict{Deny: true, Reason: reason} }

func withContext(ctx string) *Verdict { return &Verdict{Context: ctx} }

// toolNotebookEdit is the tool whose edit replaces a whole cell of the file.
const toolNotebookEdit = "NotebookEdit"

// planModeContext is added when Claude Code's own plan mode starts or ends,
// so the plan it produces lands in mind-palace rather than in a loose file.
const planModeContext = "mind-palace manages plans: fetch the layout with plan_getTemplate (or `mind-palace plan template get`) before writing the plan, and when it is final save it with plan_create (or `mind-palace plan create --input plan.json`) instead of writing a Markdown file. Break the work into stories with story_create and link them with story_addPlanLink."

// WriteCallFor maps a decoded PreToolUse event to the guard's input.
func WriteCallFor(ev *agenthook.Event) WriteCall {
	c := WriteCall{Cwd: ev.Session.CWD}
	t := ev.Tool
	if t == nil {
		return c
	}
	c.Tool, c.Files, c.FilesIncomplete = t.Name, t.Files, t.FilesIncomplete
	if t.Kind == agenthook.ToolShell {
		c.Command = t.Command
	}
	// A file tool that names no file is a payload the adapter could not
	// read (a drifted schema, an unparsed patch): fail closed.
	if (t.Kind == agenthook.ToolFileEdit || t.Kind == agenthook.ToolFileWrite) && len(t.Files) == 0 {
		c.FilesIncomplete = true
	}
	switch t.Name {
	case "EnterPlanMode":
		c.PlanMode = "enter"
	case "ExitPlanMode":
		c.PlanMode = "exit"
	}
	return c
}

// CheckWrite decides whether a call may touch the plans and stories
// mind-palace manages. It returns nil when the call is none of the guard's
// business, a denial naming the mind-palace tool to use instead, or extra
// context when the call proceeds but a mind-palace operation would have been
// the better route.
func CheckWrite(c WriteCall, dirs Dirs) *Verdict {
	if c.PlanMode != "" {
		return withContext(planModeContext)
	}
	bases := []string{c.Cwd}
	if c.Command != "" && len(c.Files) > 0 {
		// A shell call's paths are relative to wherever the script's own
		// `cd` left it, which the adapter does not apply: check them from
		// every directory the script reaches. When it cannot be followed, a
		// relative path cannot be placed and the call is denied.
		more, ok := cdBases(c.Cwd, c.Command)
		bases = append(bases, more...)
		if !ok {
			for _, op := range c.Files {
				for _, p := range []string{op.Path, op.From} {
					if p != "" && !filepath.IsAbs(filepath.FromSlash(p)) {
						return deny(incompleteDenial(c.Cwd, dirs))
					}
				}
			}
		}
	}
	var ctx *Verdict
	for _, base := range bases {
		for _, op := range c.Files {
			v := checkFileOp(c.Tool, base, op, dirs)
			if v.Denied() {
				return v
			}
			if ctx == nil {
				ctx = v
			}
		}
	}
	if c.FilesIncomplete {
		return deny(incompleteDenial(c.Cwd, dirs))
	}
	if c.Command != "" {
		cmd := c.Command
		if len(c.Files) > 0 {
			// The bodies of the apply_patch heredocs are patch text, checked
			// above through Files, not shell.
			cmd = stripPatchBodies(cmd)
		}
		if v := checkBash(cmd, c.Cwd, dirs, len(c.Files) > 0); v != nil {
			return v
		}
	}
	return ctx
}

// stripPatchBodies returns a script without the bodies of its apply_patch
// heredocs that bash hands over as written (patchData); a body bash expands
// first stays in the shell scan. A script the heredoc scan cannot settle is
// returned whole.
func stripPatchBodies(cmd string) string {
	scan := agenthook.ScanShell(cmd)
	if !scan.Settled {
		return cmd
	}
	return scan.Stripped(func(h agenthook.Heredoc) bool { return patchData(scan, h) })
}

// cdRe matches a cd, pushd or popd at command position (also right after a
// ( or {), with the rest of its simple command; cdWordAt finds the word
// anywhere, to find the ones the first did not read.
var (
	cdRe     = regexp.MustCompile(`(?:^|[;&|\n({])[ \t]*(cd|pushd|popd)\b(?:[ \t]+([^;&|\n)]*))?`)
	cdWordRe = regexp.MustCompile(`cd|pushd|popd`)
	chdirRe  = regexp.MustCompile(`(?:^|\s)env\s+(?:\S+\s+)*?(?:-C|--chdir)\b|(?:^|\s)(?:-C|--chdir)[ =]`)
	// cdTargetRe is what a followed target may hold.
	cdTargetRe = regexp.MustCompile(`^[\w./@+,:=-]+$`)
)

// cdWordStarts returns where the words cd, pushd and popd start in a script,
// wherever they stand: not inside a longer word or path, and followed by a
// blank, ;, &, |, ), <, >, a line break or the end.
func cdWordStarts(cmd string) []int {
	var out []int
	for _, loc := range cdWordRe.FindAllStringIndex(cmd, -1) {
		if loc[0] > 0 && (isWordByte(cmd[loc[0]-1]) || strings.IndexByte("./-", cmd[loc[0]-1]) >= 0) {
			continue
		}
		if loc[1] < len(cmd) && strings.IndexByte(" \t;&|)\n<>", cmd[loc[1]]) < 0 {
			continue
		}
		out = append(out, loc[0])
	}
	return out
}

func isWordByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// maxBases bounds the directories cdBases tracks; past it the script is
// taken as not followed.
const maxBases = 64

// cdBases follows the cd, pushd and popd words of a script from cwd and
// returns every directory (cwd excepted) the script may run in. Each
// relative target is applied to every directory known at that point, not
// only to the last one, so a cd inside a subshell or a group and a popd
// after a pushd, which return to a known directory, need no tracking of
// where the shell actually is: the result holds every directory the script
// can reach, and more. ok is false when the script's directory cannot be
// followed: a target outside cdTargetRe (a variable, substitution, glob, ~,
// <, >, a blank) or none, an option, any cd -, a popd beyond the script's
// own pushd, env -C, a cd word that is not where the parser read one, more
// than maxBases directories, or a heredoc the scanner cannot settle
// (agenthook.ScanShell). The body of a heredoc that goes to anything but a
// known inert command (bash <<EOF, cat <<EOF | sh, an interpreter) is read
// as script; inert and patch bodies are data.
func cdBases(cwd, cmd string) (bases []string, ok bool) {
	ok = true
	start := absPath(cwd, ".")
	scan := agenthook.ScanShell(cmd)
	if !scan.Settled {
		ok = false
	}
	// Continuations are joined and quotes and backslashes resolved so "cd",
	// 'cd', c\d and c\<newline>d are the word they run as.
	cmd = normalizeShell(scan.Stripped(func(h agenthook.Heredoc) bool { return scan.Inert(h) || patchData(scan, h) }))
	matches := cdRe.FindAllStringSubmatchIndex(cmd, -1)
	at := map[int]bool{}
	for _, m := range matches {
		at[m[2]] = true
	}
	words := cdWordStarts(cmd)
	if len(words) != len(matches) || chdirRe.MatchString(cmd) {
		ok = false
	}
	for _, w := range words {
		if !at[w] {
			ok = false
		}
	}
	known := []string{start}
	seen := map[string]bool{start: true}
	pushed := 0
	for _, m := range matches {
		word, target := cmd[m[2]:m[3]], ""
		if m[4] >= 0 {
			target = strings.TrimSpace(cmd[m[4]:m[5]])
		}
		if word == "popd" {
			if pushed == 0 || target != "" {
				ok = false
			} else {
				pushed--
			}
			continue
		}
		if target == "--" {
			target = ""
		} else if strings.HasPrefix(target, "-- ") {
			target = strings.TrimSpace(target[3:])
		}
		if target == "" || strings.HasPrefix(target, "-") || (word == "pushd" && strings.HasPrefix(target, "+")) || !cdTargetRe.MatchString(target) {
			ok = false // includes every cd -
			continue
		}
		var next []string
		if filepath.IsAbs(filepath.FromSlash(target)) {
			next = []string{absPath("", target)}
		} else {
			for _, b := range known {
				next = append(next, absPath(b, target))
			}
		}
		for _, d := range next {
			if !seen[d] {
				seen[d] = true
				known = append(known, d)
				bases = append(bases, d)
			}
		}
		if len(known) > maxBases {
			return bases, false
		}
		if word == "pushd" {
			pushed++
		}
	}
	return bases, ok
}

// incompleteDenial is the reason given when the files a call touches could
// not be read in full.
func incompleteDenial(cwd string, dirs Dirs) string {
	var protected []string
	for _, d := range []string{dirs.Plans, dirs.Stories} {
		if d != "" {
			protected = append(protected, shortDir(cwd, d)+"/")
		}
	}
	protected = append(protected, SuperpowersPlansDir+"/", SuperpowersSpecsDir+"/")
	return fmt.Sprintf("Cannot tell which files this edit changes (it could not be parsed in full), so it cannot be shown to stay clear of %s, which mind-palace manages. Send a well-formed patch, or change plans and stories through the plan_* and story_* tools.", strings.Join(protected, ", "))
}

// checkFileOp applies the rule of one file operation.
func checkFileOp(tool, cwd string, op agenthook.FileOp, dirs Dirs) *Verdict {
	if op.Path == "" {
		return nil
	}
	path := absPath(cwd, op.Path)
	switch op.Op {
	case agenthook.OpWrite:
		return checkFileWrite(true, cwd, path, op, dirs)
	case agenthook.OpEdit:
		// A notebook edit replaces a cell of the whole file: the write rule.
		return checkFileWrite(tool == toolNotebookEdit, cwd, path, op, dirs)
	case agenthook.OpDelete:
		return checkRemoval(cwd, path, dirs)
	case agenthook.OpMove:
		if v := checkRemoval(cwd, path, dirs); v != nil {
			return v
		}
		if op.From != "" {
			if v := checkRemoval(cwd, absPath(cwd, op.From), dirs); v != nil {
				return v
			}
		}
		if isNewSuperpowersSpec(path) {
			return deny(superpowersSpecsDenial)
		}
	}
	return nil
}

// checkRemoval refuses to delete or move a path the service manages: every
// path under a managed directory, and anything under docs/superpowers/plans.
func checkRemoval(cwd, path string, dirs Dirs) *Verdict {
	if isSuperpowersPlan(path) {
		return deny(superpowersPlansDenial)
	}
	if t, ok := locate(path, dirs); ok {
		return deny(shellDenial(cwd, t.kind, dirs.of(t.kind)))
	}
	return nil
}

// shellDenial is the reason given for changing files under a managed
// directory without the service.
func shellDenial(cwd string, k *kind.Kind, dir string) string {
	return fmt.Sprintf("Cannot change files under %s/ from the shell. Use %s for the content, %s for the workflow, %s to archive and %s to remove a %s; the other %s_* tools cover links, progress and criteria.",
		shortDir(cwd, dir), mcp(k, "update", "update <id> --content body.md"), mcp(k, "setStatus", "set-status <id> <status>"), mcp(k, "setStatus", "set-status <id> archived"), mcp(k, "delete", "delete <id>"), k.Name, k.Name)
}

// target is what the guard found out about a path under a managed directory.
type target struct {
	kind *kind.Kind
	// rel is the path inside the kind's directory, slash-separated.
	rel string
}

func (t target) isTemplate() bool {
	return strings.HasPrefix(t.rel, "templates/")
}

// locate reports which managed directory, if any, contains path.
func locate(path string, dirs Dirs) (target, bool) {
	for _, c := range []struct {
		k   *kind.Kind
		dir string
	}{{kind.Must(kind.Plan), dirs.Plans}, {kind.Must(kind.Story), dirs.Stories}} {
		if c.dir == "" {
			continue
		}
		rel, err := filepath.Rel(c.dir, path)
		if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		return target{kind: c.k, rel: filepath.ToSlash(rel)}, true
	}
	return target{}, false
}

func isSuperpowersPlan(path string) bool { return inDirAnywhere(path, SuperpowersPlansDir) }

// isNewSuperpowersSpec reports whether path is a file under
// SuperpowersSpecsDir that does not exist yet.
func isNewSuperpowersSpec(path string) bool {
	clean := filepath.Clean(path)
	if !inDirAnywhere(clean, SuperpowersSpecsDir) {
		return false
	}
	// path comes from the hook request. It is looked up on disk only as a
	// clean absolute path with no ".." anywhere in it whose part under the
	// specs directory is local (filepath.IsLocal); anything else under that
	// directory is treated as new, so the caller denies it (fail closed).
	if !filepath.IsAbs(clean) || strings.Contains(clean, "..") {
		return true
	}
	p := filepath.ToSlash(clean)
	rel := p[strings.LastIndex(p, "/"+SuperpowersSpecsDir+"/")+len(SuperpowersSpecsDir)+2:]
	if !filepath.IsLocal(filepath.FromSlash(rel)) {
		return true
	}
	_, err := os.Lstat(clean)
	return os.IsNotExist(err)
}

// inDirAnywhere reports whether path lies under dir (slash-separated and
// relative) wherever dir appears among its components.
func inDirAnywhere(path, dir string) bool {
	p := filepath.ToSlash(path)
	return strings.Contains(p, "/"+dir+"/") || strings.HasPrefix(p, dir+"/")
}

func absPath(cwd, p string) string {
	p = filepath.Clean(filepath.FromSlash(p))
	if filepath.IsAbs(p) {
		return p
	}
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	return filepath.Join(cwd, p)
}

// mcp names the MCP tool and the CLI command of one operation of a kind.
func mcp(k *kind.Kind, op, cli string) string {
	return fmt.Sprintf("%s_%s (MCP) or `mind-palace %s %s`", k.Name, op, k.Name, cli)
}

// checkFileWrite applies the write rule (overwrite true: the whole file is
// replaced) or the edit rule to one existing or new file.
func checkFileWrite(overwrite bool, cwd, path string, op agenthook.FileOp, dirs Dirs) *Verdict {
	if isSuperpowersPlan(path) {
		return deny(superpowersPlansDenial)
	}
	if isNewSuperpowersSpec(path) {
		return deny(superpowersSpecsDenial)
	}
	t, ok := locate(path, dirs)
	if !ok {
		return nil
	}
	k := t.kind
	dir := shortDir(cwd, dirs.of(k))
	if t.isTemplate() {
		return deny(fmt.Sprintf("%s templates are managed by mind-palace, not edited in %s/templates/. Create one with %s, or change it with %s.",
			k.Title, dir, mcp(k, "createTemplate", "template create <id> --content template.md"), mcp(k, "updateTemplate", "template update <id> --content template.md")))
	}
	_, statErr := os.Stat(path)
	exists := statErr == nil
	if exists && !model.FileNameRe.MatchString(filepath.Base(path)) {
		return nil // an existing file that is not a document (a README, say) is not managed
	}
	if !exists {
		return deny(fmt.Sprintf("%ss are created by mind-palace, not written as files under %s/. Fetch the layout with %s and the input shape with %s, then create it with %s.",
			k.Title, dir, mcp(k, "getTemplate", "template get"), mcp(k, "getSchema", "schema"), mcp(k, "create", "create --input "+k.Name+".json")))
	}
	id := documentID(path)
	if overwrite {
		return deny(fmt.Sprintf("Cannot overwrite %s %s directly. Replace its content with %s; change front matter through the setters (%s, %s, …); use the Edit tool for a change inside the body.",
			k.Name, id, mcp(k, "update", "update "+id+" --content body.md"), mcp(k, "setStatus", "set-status "+id+" <status>"), mcp(k, "setTitle", "set-title "+id+" <title>")))
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return deny(fmt.Sprintf("Cannot read %s %s to check the edit (%v); change it through mind-palace instead: %s.", k.Name, id, err, mcp(k, "update", "update "+id+" --content body.md")))
	}
	doc := strings.ReplaceAll(string(raw), "\r\n", "\n")
	if len(op.Hunks) > 0 {
		for _, h := range op.Hunks {
			if reason := protectedHunk(k, id, doc, op.Path, h); reason != "" {
				return deny(reason)
			}
		}
	} else if reason := protectedEdit(k, id, doc, strings.ReplaceAll(op.Old, "\r\n", "\n")); reason != "" {
		return deny(reason)
	}
	if ws, shared := dirs.Shared[k.Name]; shared {
		return withContext(fmt.Sprintf("Editing the body of %s %s. This project is shared (%s): its primary copy is on the clued server and this file is a copy, so the edit reaches the server at the next mind-palace command on %s %s, which sends the file first and stops with a Conflict, losing nothing, if another member changed the server's copy since. %s sends it now (update takes the file's body). Front matter changes go through mind-palace setters (%s).",
			k.Name, id, ws, k.Name, id, mcp(k, "update", "update "+id+" --content <file>"), mcp(k, "setStatus", "set-status "+id+" <status>")))
	}
	return withContext(fmt.Sprintf("Editing the body of %s %s. Front matter changes go through mind-palace setters (%s); %s replaces the whole content and keeps progress keys consistent.",
		k.Name, id, mcp(k, "setStatus", "set-status "+id+" <status>"), mcp(k, "update", "update "+id+" --content body.md")))
}

// protectedEdit returns the reason an Edit replacing old in doc must be
// refused: old is empty (the edit could land anywhere), or an occurrence of
// it overlaps the front matter or content the service owns (the H1, and for
// kinds with them the acceptance criteria and work log sections).
func protectedEdit(k *kind.Kind, id, doc, old string) string {
	if old == "" {
		return fmt.Sprintf("An edit of %s %s needs a non-empty old_string so the guard can tell front matter from body.", k.Name, id)
	}
	doc = strings.TrimPrefix(doc, "\xEF\xBB\xBF")
	_, content, err := markdown.Split(doc)
	if err != nil {
		return fmt.Sprintf("%s %s is not a valid mind-palace document (%v); repair it with %s.", k.Title, id, err, mcp(k, "update", "update "+id+" --content body.md"))
	}
	contentStart := len(doc) - len(content) // content is a suffix of doc
	ranges := protectedRanges(k, content, contentStart)
	for p := strings.Index(doc, old); p >= 0; {
		if p < contentStart {
			return frontMatterDenial(k, id)
		}
		for _, r := range ranges {
			if p < r.end && p+len(old) > r.start {
				return r.reason
			}
		}
		next := strings.Index(doc[p+1:], old)
		if next < 0 {
			break
		}
		p += 1 + next
	}
	return ""
}

// frontMatterDenial is the reason given for an edit that meets the front
// matter.
func frontMatterDenial(k *kind.Kind, id string) string {
	return fmt.Sprintf("Cannot edit the front matter of %s %s directly: status transitions follow the workflow and the managed fields (%s) are immutable. Use %s (see %s for the allowed moves), %s, %s, %s, or the link and progress tools (%s_addPlanLink, %s_setProgress, …).",
		k.Name, id, strings.Join(k.Immutable, ", "),
		mcp(k, "setStatus", "set-status "+id+" <status>"), mcp(k, "getTransitions", "transitions "+id),
		mcp(k, "setTitle", "set-title "+id+" <title>"), mcp(k, "setPriority", "set-priority "+id+" <priority>"), mcp(k, "setType", "set-type "+id+" <type>"),
		k.Name, k.Name)
}

// protectedHunk returns the reason a patch hunk must be refused: it cannot
// be located in doc, or the span it changes (the removed lines, or the
// insertion point between its context lines when it only adds) meets the
// front matter or content the service owns. Every place the hunk's
// before-removed-after sequence matches is checked.
func protectedHunk(k *kind.Kind, id, doc, path string, h agenthook.Hunk) string {
	doc = strings.TrimPrefix(doc, "\xEF\xBB\xBF")
	_, content, err := markdown.Split(doc)
	if err != nil {
		return fmt.Sprintf("%s %s is not a valid mind-palace document (%v); repair it with %s.", k.Title, id, err, mcp(k, "update", "update "+id+" --content body.md"))
	}
	contentStart := len(doc) - len(content)
	ranges := protectedRanges(k, content, contentStart)
	lines := strings.Split(doc, "\n")
	offsets := make([]int, len(lines)+1)
	for i, l := range lines {
		offsets[i+1] = offsets[i] + len(l) + 1
	}
	at := func(line int) int { return min(offsets[min(line, len(lines))], len(doc)) }
	seq := append(append(append([]string(nil), h.Before...), h.Removed...), h.After...)
	var starts []int // index of the first Before line at each match
	if len(seq) == 0 {
		starts = []int{-1} // no context at all: Codex appends at the end
	} else {
		for _, norm := range []func(string) string{
			func(s string) string { return s },
			func(s string) string { return strings.TrimRight(s, " \t\r") },
			strings.TrimSpace,
		} {
			for i := 0; i+len(seq) <= len(lines); i++ {
				ok := true
				for j, w := range seq {
					if norm(lines[i+j]) != norm(w) {
						ok = false
						break
					}
				}
				if ok {
					starts = append(starts, i)
				}
			}
			if len(starts) > 0 {
				break
			}
		}
	}
	if len(starts) == 0 {
		return fmt.Sprintf("patch does not match %s; edit it with %s", path, mcp(k, "update", "update "+id+" --content body.md"))
	}
	for _, i := range starts {
		var from, to int
		if i < 0 {
			from, to = len(doc), len(doc)
		} else {
			from, to = at(i+len(h.Before)), at(i+len(h.Before)+len(h.Removed))
		}
		if len(h.Removed) > 0 {
			if from < contentStart {
				return frontMatterDenial(k, id)
			}
			for _, r := range ranges {
				if from < r.end && to > r.start {
					return r.reason
				}
			}
			continue
		}
		// Only added lines: the insertion point may not sit in the front
		// matter, or in or at the edge of a section the service owns.
		if from <= contentStart {
			return frontMatterDenial(k, id)
		}
		for _, r := range ranges {
			if from >= r.start && (from < r.end || (from == r.end && !r.endOpen)) {
				return r.reason
			}
		}
	}
	return ""
}

// byteRange is a half-open span of doc the service owns and the denial it
// carries.
type byteRange struct {
	start, end int
	reason     string
	// endOpen means text inserted right at end is outside the range (the
	// H1 line), not an addition to it (a section's last entry).
	endOpen bool
}

// protectedRanges locates, as offsets into the whole document, the H1 line
// and the sections the service edits for this kind.
func protectedRanges(k *kind.Kind, content string, base int) []byteRange {
	lines := markdown.Lines(content)
	offsets := make([]int, len(lines)+1)
	for i, l := range lines {
		offsets[i+1] = offsets[i] + len(l.Text) + 1
	}
	span := func(s markdown.Section) (int, int) { return base + offsets[s.Start], base + offsets[s.End] }
	var out []byteRange
	for i, l := range lines {
		if l.InFence || strings.TrimSpace(l.Text) == "" {
			continue
		}
		if strings.HasPrefix(l.Text, "# ") {
			out = append(out, byteRange{base + offsets[i], base + offsets[i+1], fmt.Sprintf("The H1 of a %s is its title; change it with %s so the front matter stays in step.", k.Name, mcp(k, "setTitle", "set-title <id> <title>")), true})
		}
		break
	}
	if k.CriteriaGate {
		if s, ok := markdown.FindSection(content, markdown.CriteriaHeading); ok {
			start, end := span(s)
			out = append(out, byteRange{start, end, fmt.Sprintf("The acceptance criteria of a %s are managed by mind-palace (they gate completion). Use %s to check one, %s to add one and %s to remove one.",
				k.Name, mcp(k, "setCriterion", "check <id> <position> [done|open|not_applicable]"), mcp(k, "addCriterion", "add-criterion <id> <text>"), mcp(k, "removeCriterion", "remove-criterion <id> <position>")), false})
		}
	}
	if k.WorkLog {
		if s, ok := markdown.FindSection(content, markdown.WorkLogHeading); ok {
			start, end := span(s)
			out = append(out, byteRange{start, end, fmt.Sprintf("The work log of a %s is append-only and timestamped by mind-palace. Add an entry with %s.", k.Name, mcp(k, "appendWorkLog", "log <id> \"<entry>\"")), false})
		}
	}
	return out
}

// documentID returns the id encoded in a document's file name, or the file
// name when it has none.
func documentID(path string) string {
	name := filepath.Base(path)
	if m := model.FileNameRe.FindStringSubmatch(name); m != nil {
		return m[1]
	}
	return name
}

// shellWriteRe matches the commands that create, change, move or remove
// files (sed and perl only when editing in place, sort only with -o or
// --output and its abbreviations, xxd only with two operands, the second
// its output file (- counts; an option's value is read as an operand, which
// errs on the side of a write); git rm, mv, clean, apply and am among
// them, also after git's global options); redirections are checked by
// their target instead.
var shellWriteRe = regexp.MustCompile(`(?:^|[\s;&|(` + "`" + `])(?:xxd(?:[^\S\n]+[^\s;&|<>]+)*?[^\S\n]+` + xxdOperand + `(?:[^\S\n]+[^\s;&|<>]+)*?[^\S\n]+` + xxdOperand + `(?:[\s;&|<>)]|$)|(?:rm|mv|cp|tee|touch|truncate|dd|install|rsync|ln|shred|unlink|rmdir|mkdir|chmod|chown|git\s+(?:-[^\s;&|]*\s+(?:[^-\s;&|][^\s;&|]*\s+)?)*?(?:rm|mv|clean|apply|am))(?:\s|$)|sort(?:\s+[^\s;&|]+)*?\s+(?:-[a-zA-Z]*o\S*|--o\S*)(?:\s|$)|sed(?:\s+[^\s;&|]+)*?\s+-(?:[a-zA-Z]*i\S*|-in-place\S*)(?:\s|$)|perl(?:\s+[^\s;&|]+)*?\s+-[a-zA-Z0-9]*i\S*(?:\s|$))`)

// redirectRe captures the target of a > or >> redirection.
var redirectRe = regexp.MustCompile(`>>?\s*["']?([^\s"';&|<>]+)`)

// closesStoryRe matches a commit message that closes a story by id.
var closesStoryRe = regexp.MustCompile(`(?i)\b(?:closes?|closed|completes?|completed|fix|fixes|fixed|resolves?|resolved)(?::\s*|\s+)#?([0-9]{4}-[a-z0-9]{3})\b`)

var gitCommitRe = regexp.MustCompile(`(?:^|[\s;&|(])git\s+(?:[^;&|]*?\s)?commit(?:\s|$)`)

// checkBash applies the shell rules to a script read once as bash reads its
// words (normalizeShell: continuations joined, quotes and backslash escapes
// resolved, the bodies of data heredocs left out), so docs/pl\ans,
// "pl""ans" and pl'an's all read as plans. Relative paths are read from cwd
// and from every directory the script's cd and pushd words reach
// (cdBases), and a write run from inside a managed directory is denied.
// The simple commands that run mind-palace itself are exempt from the
// write-command rules (not from the redirect rules). A write whose path is
// a glob, a brace list or an expansion is denied when its literal parts can
// reach a managed directory (patternDenial). Last comes the backstop.
//
// A cd the guard cannot follow does not deny on its own: it only puts the
// script in backstop mode (unsure).
//
// patchesRead is true when the call's apply_patch heredocs were parsed into
// its Files (Codex) and checked above; otherwise (Claude Code's Bash) a
// patch heredoc is one more thing the shell rules cannot follow.
func checkBash(cmd, cwd string, dirs Dirs, patchesRead bool) *Verdict {
	if strings.TrimSpace(cmd) == "" {
		return nil
	}
	if gitCommitRe.MatchString(cmd) {
		if d := checkStoryCommit(cmd, dirs); d != nil {
			return d
		}
	}
	scan := agenthook.ScanShell(cmd)
	data := func(h agenthook.Heredoc) bool { return scan.Inert(h) || (patchesRead && patchData(scan, h)) }
	reached, followed := cdBases(cwd, cmd)
	unsure := !scan.Settled || !followed
	for _, h := range scan.Heredocs {
		if !data(h) {
			unsure = true
		}
	}
	stripped := scan.Stripped(data)
	norm := normalizeShell(stripped)
	bases := append([]string{cwd}, reached...)
	// A redirection into a managed directory bypasses the service even when
	// the command also runs mind-palace, so it is checked first.
	for _, m := range redirectRe.FindAllStringSubmatch(norm, -1) {
		for _, base := range bases {
			p := absPath(base, m[1])
			if isSuperpowersPlan(p) {
				return deny(superpowersPlansDenial)
			}
			if isNewSuperpowersSpec(p) {
				return deny(superpowersSpecsDenial)
			}
			if t, ok := locate(p, dirs); ok {
				return deny(fmt.Sprintf("Cannot write into %s/ from the shell. Create a %s with %s and change one with %s, %s or the other %s_* tools.",
					shortDir(cwd, dirs.of(t.kind)), t.kind.Name, mcp(t.kind, "create", "create --input "+t.kind.Name+".json"), mcp(t.kind, "update", "update <id> --content body.md"), mcp(t.kind, "setStatus", "set-status <id> <status>"), t.kind.Name))
			}
		}
	}
	rest := normalizeShell(withoutMindPalace(stripped))
	if shellWriteRe.MatchString(rest) {
		if mentionsDir(rest, cwd, reached, SuperpowersPlansDir) {
			return deny("Plans are stored by mind-palace, not kept under " + SuperpowersPlansDir + "/. Save a new plan with the plan_create MCP tool, or change an existing plan's content with plan_update.")
		}
		for _, c := range []struct {
			k   *kind.Kind
			dir string
		}{{kind.Must(kind.Plan), dirs.Plans}, {kind.Must(kind.Story), dirs.Stories}} {
			if c.dir != "" && mentionsDir(rest, cwd, reached, c.dir) {
				return deny(shellDenial(cwd, c.k, c.dir))
			}
		}
	}
	if v := patternDenial(rest, cwd, bases, unsure, dirs); v != nil {
		return v
	}
	return backstop(norm, unsure, dirs)
}

// xxdOperand is a word of xxd's that is not an option: - or a word not
// starting with -.
const xxdOperand = `(?:-|[^-\s;&|<>][^\s;&|<>]*)`

// writersExpr is what can write, delete or run a writer besides the shell
// write commands and a redirection: apply_patch, git apply and git am, and
// the interpreters.
const writersExpr = `(?:^|[^\w./-])(?:apply_patch|applypatch|git\s+(?:-[^\s;&|]*\s+(?:[^-\s;&|][^\s;&|]*\s+)?)*?(?:apply|am)|python[0-9.]*|perl|node|ruby|php|deno|bun)(?:[^\w.-]|$)`

// backstopWriteRe matches what can write, delete or run a writer: any
// redirection and writersRe (the backstop checks shellWriteRe beside it);
// writersRe is the same without the redirection.
var (
	backstopWriteRe = regexp.MustCompile(`>|` + writersExpr)
	writersRe       = regexp.MustCompile(writersExpr)
)

// backstopGitRe matches git apply, am or clean after any words at all on
// the same line (git -C "my dir" apply, git --work-tree x apply). It is
// looser than the git form of shellWriteRe and backstopWriteRe, which read
// only options and their values before the subcommand so that a commit
// message naming rm or apply stays text; the backstop uses it alone, since
// it runs only on a command the precise rules cannot follow, where
// over-matching fails closed.
var backstopGitRe = regexp.MustCompile(`(?:^|[^\w./-])git[^\S\n]+(?:[^\s;&|]+[^\S\n]+)*?(?:apply|am|clean)(?:[^\w.-]|$)`)

// expansionRe matches a parameter expansion or a command substitution;
// inlineCodeRe an interpreter given its program on the command line or on
// stdin (python -c, perl -e, node -e, python3 -).
var (
	expansionRe  = regexp.MustCompile("\\$[\\w{(@*#?!$-]|`")
	inlineCodeRe = regexp.MustCompile(`(?:^|[^\w./-])(?:python[0-9.]*|perl|node|ruby|php|deno|bun)\s+(?:\S+\s+)*?-(?:[a-zA-Z]*[ceE]\b|\s|$)`)
)

// backstop is the write guard's last rule for a shell command the precise
// rules above could not follow (unsure): the heredoc scan is not settled, a
// cd is not followed, or a heredoc goes to anything but a known inert
// command (a shell, an interpreter, a pipe, git apply; a patch heredoc only
// when its operations were not read). An interpreter running inline code
// (python -c, perl -e) or a parameter expansion or substitution in a path
// position of a write (d=plans; rm docs/$d/x, rm "$p", > "$p"; see
// expansionInWritePath) puts any command in that mode too. text is the
// script as checkBash normalised it, without the bodies of data heredocs.
// Such a command is denied when it names a managed directory (the last
// segment of its path, case ignored, anywhere in the text: plans, stories,
// superpowers/plans, superpowers/specs; the last two segments when the last
// is shorter than four characters) and holds anything that writes
// (shellWriteRe, backstopWriteRe, backstopGitRe). A command that names no
// managed directory, or whose every move is followed, keeps the precise
// rules.
func backstop(text string, unsure bool, dirs Dirs) *Verdict {
	if !unsure && !expansionInWritePath(text) && !inlineCodeRe.MatchString(text) {
		return nil
	}
	lower := strings.ToLower(text)
	named := ""
	for _, d := range []string{dirs.Plans, dirs.Stories, SuperpowersPlansDir, SuperpowersSpecsDir} {
		if t := dirTail(d); t != "" && strings.Contains(lower, strings.ToLower(t)) {
			named = t
			break
		}
	}
	if named == "" || !(shellWriteRe.MatchString(text) || backstopWriteRe.MatchString(text) || backstopGitRe.MatchString(text)) {
		return nil
	}
	return deny(fmt.Sprintf("This command names %s and can write, but the guard cannot follow it (a heredoc it cannot read or that goes to a shell or interpreter, a cd it cannot follow, or a variable or substitution in it), so it cannot be shown to stay clear of the plans and stories mind-palace manages. Write it with literal paths and a literal cd, or change plans and stories through the plan_* and story_* tools.", named))
}

// dirTail is the part of a managed directory the backstop looks for: its
// last segment, or its last two when the last is shorter than four
// characters.
func dirTail(dir string) string {
	parts := strings.Split(strings.Trim(filepath.ToSlash(dir), "/"), "/")
	if len(parts) == 0 || parts[len(parts)-1] == "" {
		return ""
	}
	tail := parts[len(parts)-1]
	if len(tail) < 4 && len(parts) > 1 {
		tail = parts[len(parts)-2] + "/" + tail
	}
	return tail
}

// patchData reports whether a heredoc is an apply_patch input bash hands
// over as written: a patch heredoc (codex.IsPatchHeredoc) that is quoted,
// or whose body holds no $, ` or \ to expand. Its operations are checked
// through the call's Files.
func patchData(scan agenthook.ShellScan, h agenthook.Heredoc) bool {
	if !codex.IsPatchHeredoc(scan, h) {
		return false
	}
	return h.Quoted || !strings.ContainsAny(strings.Join(scan.Body(h), "\n"), "$`\\")
}

// withoutMindPalace returns a script without its simple commands that run
// mind-palace (or clued) itself, so their arguments do not count as shell
// writes; every other simple command stays. A simple command holding a
// substitution is never dropped, and a script the splitter cannot read to
// the end (a quote left open) is returned whole.
func withoutMindPalace(cmd string) string {
	parts, ok := splitSimpleCommands(cmd)
	if !ok {
		return cmd
	}
	var keep []string
	for _, sc := range parts {
		words := strings.Fields(sc)
		for len(words) > 0 && (reservedShellWords[words[0]] || assignmentRe.MatchString(words[0])) {
			words = words[1:]
		}
		w := path.Base(normalizeShell(agenthook.CommandWord(words)))
		if (w == "mind-palace" || w == "clued") && !strings.Contains(sc, "$(") && !strings.Contains(sc, "`") &&
			!strings.Contains(sc, "<(") && !strings.Contains(sc, ">(") {
			continue
		}
		keep = append(keep, sc)
	}
	return strings.Join(keep, "\n")
}

var (
	reservedShellWords = map[string]bool{"then": true, "do": true, "else": true, "elif": true, "!": true, "{": true, "time": true, "if": true, "while": true, "until": true}
	assignmentRe       = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)
)

// splitSimpleCommands splits a script at the ;, &, |, (, ) and line breaks
// that are not quoted and not part of a redirection (>&, <&, &>, >|), as
// bash reads the quoting: '…', "…" with its backslash escapes, $'…' with
// its own, a backslash outside quotes; a # that starts a word comments out
// the rest of its line, which is left out. A $( … ) or ` … ` stays inside
// its simple command. ok is false when a quote or substitution is left
// open.
func splitSimpleCommands(cmd string) (parts []string, ok bool) {
	var cur strings.Builder
	quote := byte(0) // ', ", or $ for $'…'
	subst, backtick := 0, false
	for i := 0; i < len(cmd); i++ {
		c := cmd[i]
		switch {
		case quote == '\'':
			if c == '\'' {
				quote = 0
			}
		case quote == '"' || quote == '$':
			if c == '\\' && i+1 < len(cmd) {
				cur.WriteByte(c)
				i++
				c = cmd[i]
			} else if (quote == '"' && c == '"') || (quote == '$' && c == '\'') {
				quote = 0
			}
		case c == '\\':
			if i+1 < len(cmd) {
				cur.WriteByte(c)
				i++
				c = cmd[i]
			}
		case c == '#' && (i == 0 || strings.IndexByte(" \t\n;&|()", cmd[i-1]) >= 0):
			for i+1 < len(cmd) && cmd[i+1] != '\n' {
				i++
			}
			continue
		case c == '$' && i+1 < len(cmd) && cmd[i+1] == '\'':
			quote = '$'
			cur.WriteByte(c)
			i++
			c = cmd[i]
		case c == '\'' || c == '"':
			quote = c
		case c == '`':
			backtick = !backtick
		case c == '$' && i+1 < len(cmd) && cmd[i+1] == '(':
			subst++
			cur.WriteByte(c)
			i++
			c = cmd[i]
		case c == '(' && subst > 0:
			subst++
		case c == ')' && subst > 0:
			subst--
		case subst > 0 || backtick:
		case c == '&' && ((i > 0 && (cmd[i-1] == '>' || cmd[i-1] == '<')) || (i+1 < len(cmd) && cmd[i+1] == '>')):
		case c == '|' && i > 0 && cmd[i-1] == '>':
		case strings.IndexByte(";&|()\n", c) >= 0:
			parts = append(parts, cur.String())
			cur.Reset()
			continue
		}
		cur.WriteByte(c)
	}
	if quote != 0 || subst > 0 || backtick {
		return nil, false
	}
	return append(parts, cur.String()), true
}

// normalizeShell returns a script as bash reads its words: outside quotes a
// backslash-newline is a continuation and goes, \\ is one backslash (the
// newline after it stays), and a backslash is dropped before the character
// it escapes; '…' is kept as its text; "…" as its text with \$, \`, \", \\
// resolved and \<newline> gone; $'…' as its text with each escape's
// backslash dropped; a comment (a # that starts a word) is kept as written
// to the end of its line. A quote left open keeps the rest as it is.
func normalizeShell(s string) string {
	var b strings.Builder
	start := true // the next character starts a word: a # there opens a comment
	for i := 0; i < len(s); i++ {
		c := s[i]
		wasStart := start
		start = false
		switch {
		case c == '\\' && i+1 < len(s):
			i++
			if s[i] == '\n' {
				start = wasStart // a continuation joins the line, as if it were not there
				continue
			}
			b.WriteByte(s[i])
		case c == '#' && wasStart:
			end := strings.IndexByte(s[i:], '\n')
			if end < 0 {
				end = len(s) - i
			}
			b.WriteString(s[i : i+end])
			i += end - 1
		case c == '\'':
			end := strings.IndexByte(s[i+1:], '\'')
			if end < 0 {
				b.WriteString(s[i+1:])
				return b.String()
			}
			b.WriteString(s[i+1 : i+1+end])
			i += end + 1
		case c == '$' && i+1 < len(s) && s[i+1] == '\'':
			k := i + 2
			for ; k < len(s) && s[k] != '\''; k++ {
				if s[k] == '\\' && k+1 < len(s) {
					k++
				}
				b.WriteByte(s[k])
			}
			i = k
		case c == '"':
			k := i + 1
			for ; k < len(s) && s[k] != '"'; k++ {
				if s[k] == '\\' && k+1 < len(s) && strings.IndexByte("$`\"\\\n", s[k+1]) >= 0 {
					k++
					if s[k] == '\n' {
						continue
					}
				}
				b.WriteByte(s[k])
			}
			i = k
		default:
			b.WriteByte(c)
			start = strings.IndexByte(" \t\n;&|()", c) >= 0
		}
	}
	return b.String()
}

// mentionsDir reports whether cmd names dir as a whole path component: dir
// absolute, or written relative to cwd or to one of reached (the
// directories the script's cd words reach); a relative dir (the
// superpowers plans directory) counts wherever it appears, also as the rest
// of its path after a directory that ends in its first components. A
// reached directory inside dir counts too: the script runs there.
func mentionsDir(cmd, cwd string, reached []string, dir string) bool {
	candidates := []string{filepath.ToSlash(dir)}
	for i, base := range append([]string{cwd}, reached...) {
		if base == "" {
			continue
		}
		cd := i > 0
		if filepath.IsAbs(dir) {
			if cd && isUnder(base, dir) {
				return true
			}
			if rel, err := filepath.Rel(base, dir); err == nil && !strings.HasPrefix(rel, "..") {
				candidates = append(candidates, filepath.ToSlash(rel), "./"+filepath.ToSlash(rel))
			}
			continue
		}
		b := filepath.ToSlash(base)
		if cd && inDirAnywhere(b+"/", dir) {
			return true
		}
		parts := strings.Split(dir, "/")
		for k := 1; k < len(parts); k++ {
			if strings.HasSuffix(b, "/"+strings.Join(parts[:k], "/")) {
				candidates = append(candidates, strings.Join(parts[k:], "/"))
			}
		}
	}
	for _, c := range candidates {
		if c == "" || c == "." {
			continue
		}
		re := regexp.MustCompile(`(?:^|[\s"'=:(/])` + regexp.QuoteMeta(c) + `(?:/|[\s"';&|)]|$)`)
		if re.MatchString(cmd) {
			return true
		}
	}
	return false
}

// isUnder reports whether path lies inside dir (both absolute and clean).
func isUnder(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// checkStoryCommit refuses a commit whose message closes a story that is
// not complete, so the story's criteria gate cannot be skipped by a commit
// message.
func checkStoryCommit(cmd string, dirs Dirs) *Verdict {
	if dirs.Stories == "" {
		return nil
	}
	k := kind.Must(kind.Story)
	for _, m := range closesStoryRe.FindAllStringSubmatch(cmd, -1) {
		id := m[1]
		status, ok := storyStatus(dirs.Stories, id)
		if !ok {
			continue
		}
		if status == "complete" || status == "archived" {
			continue
		}
		return deny(fmt.Sprintf("Story %s is %s, not complete, so the commit cannot close it. Check its criteria with %s, finish its steps with %s, then close it with %s; or reference it without a closing keyword.",
			id, status, mcp(k, "getCriteria", "criteria "+id), mcp(k, "setProgress", "set-progress "+id+" <step> complete"), mcp(k, "setStatus", "set-status "+id+" complete")))
	}
	return nil
}

// storyStatus reads the status of the story with the given id from the
// stories directory or its archive.
func storyStatus(dir, id string) (string, bool) {
	for _, d := range []string{dir, filepath.Join(dir, "archive")} {
		matches, _ := filepath.Glob(filepath.Join(d, id+"-*.md"))
		for _, p := range matches {
			raw, err := os.ReadFile(p)
			if err != nil {
				continue
			}
			fm, _, err := markdown.Parse(string(raw))
			if err != nil || fm.ID != id {
				continue
			}
			return fm.Status, true
		}
	}
	return "", false
}

// expansionInWritePath reports whether a parameter expansion or a
// substitution stands where a write takes a path: in an argument of a
// simple command that writes (shellWriteRe, writersRe, backstopGitRe; any
// argument but sed's script, read as the first operand when only options
// that take no value stand before it), or in a redirection's target. An
// expansion anywhere else (echo "$HOME", a read loop's "$f") leaves the
// precise rules to judge the command.
func expansionInWritePath(text string) bool {
	text = strings.ReplaceAll(text, ">|", ">")
	for _, seg := range strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune(";&|\n", r) }) {
		words := strings.Fields(seg)
		if shellWriteRe.MatchString(seg) || writersRe.MatchString(seg) || backstopGitRe.MatchString(seg) {
			skip := sedScript(words)
			for i, w := range words {
				if i != skip && expansionRe.MatchString(w) {
					return true
				}
			}
			continue
		}
		for _, w := range redirectTargets(words) {
			if expansionRe.MatchString(w) {
				return true
			}
		}
	}
	return false
}

// sedOptionRe matches sed's options that take no value (-i with its
// suffix, -n, -E, -r, -s, -u, -z and their long forms).
var sedOptionRe = regexp.MustCompile(`^(?:-i.*|--in-place(?:=.*)?|-[nErsuz]+|--(?:quiet|silent|regexp-extended|null-data|separate|posix|debug|sandbox|unbuffered))$`)

// sedScript returns the index of sed's script among a simple command's
// words: its first operand when only sedOptionRe options stand before it
// (-e or -f make every operand a file); -1 for none.
func sedScript(words []string) int {
	for i, w := range words {
		if path.Base(w) != "sed" {
			continue
		}
		for j := i + 1; j < len(words); j++ {
			switch {
			case words[j] != "-" && strings.HasPrefix(words[j], "-"):
				if !sedOptionRe.MatchString(words[j]) {
					return -1
				}
			default:
				return j
			}
		}
		return -1
	}
	return -1
}

// redirectTargets returns the targets of a simple command's output
// redirections (>, >>, >|, &>, >&): the text after each > of a word, cut at
// a < or >, or the next word when the > ends its word; a duplication (&1,
// &-) is not a target.
func redirectTargets(words []string) []string {
	var out []string
	for i, w := range words {
		parts := strings.Split(w, ">")
		for j := 1; j < len(parts); j++ {
			t := parts[j]
			if t == "" && j < len(parts)-1 {
				continue // the first > of >>
			}
			if dup := strings.HasPrefix(t, "&"); dup {
				t = t[1:]
				if t == "-" || (t != "" && strings.Trim(t, "0123456789") == "") {
					continue
				}
			}
			if k := strings.IndexByte(t, '<'); k >= 0 {
				t = t[:k]
			}
			if t == "" && j == len(parts)-1 && i+1 < len(words) {
				t = words[i+1]
			}
			if t != "" {
				out = append(out, t)
			}
		}
	}
	return out
}
