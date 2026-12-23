package query

import (
	"context"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

// The statuses of a check run. A run is passed only when its own result
// says so: a run with no result is unknown, and one whose exit status was
// hidden by a pipe or `|| true` is masked, whatever its result says.
const (
	CheckPassed      = "passed"
	CheckFailed      = "failed"
	CheckInterrupted = "interrupted"
	CheckMasked      = "masked"
	CheckUnknown     = "unknown"
)

const (
	// verifyCallLimit bounds the bash and edit lines Verification reads,
	// verifyResultLimit the tool results it pairs them with.
	verifyCallLimit   = 300
	verifyResultLimit = 500
	maxCheckRuns      = 10
	maxCheckEdits     = 200
	maxCheckLabel     = 120
)

// VerificationArgs scope Verification: the sessions whose cwd or project
// path is exactly one of Dirs (the first is the tree a run's `cd` may not
// leave), and the activity of the last Since (zero: no lower bound).
type VerificationArgs struct {
	Dirs  []string
	Since time.Duration
}

// CheckRun is the latest run of one check command. Command is its label
// (see CheckCommand); Status one of the Check* constants; ExitCode is the
// exit code the result recorded, nil when it recorded none. At is when the
// command was called. Cd is the directory it ran in, relative to the first
// of the dirs ("" for that directory itself).
type CheckRun struct {
	Command   string
	Status    string
	ExitCode  *int
	At        time.Time
	SessionID string
	ToolUseID string
	Cd        string
}

// EditEvent is one file edit: the file's base name, when and by which
// session.
type EditEvent struct {
	File      string
	At        time.Time
	SessionID string
}

// Verification is what the captured sessions say about the checks: the
// newest run of each check, newest first, and the edits made after the
// oldest of those runs, newest first.
type Verification struct {
	Runs  []CheckRun
	Edits []EditEvent
}

// Verification finds the account's sessions in args.Dirs, pairs each check
// command they ran with its result, and returns the newest run of each
// check (at most 10) with the edits made since the oldest of them (at most
// 200). It reads the store port directly, in at most four calls (the
// sessions, the bash and edit lines, the results, the rejected calls),
// because the verify report runs it on every render. A call the harness
// rejected never ran and is left out, and so is a run whose leading `cd`
// leaves the tree of the first dir: it checked something else.
func (s *Service) Verification(ctx context.Context, args VerificationArgs) (Verification, error) {
	out := Verification{Runs: []CheckRun{}, Edits: []EditEvent{}}
	var dirs []string
	for _, d := range args.Dirs {
		if d != "" && !slices.Contains(dirs, d) {
			dirs = append(dirs, d)
		}
	}
	if len(dirs) == 0 {
		return out, nil
	}
	cwds, err := s.sessionsIn(ctx, dirs)
	if err != nil || len(cwds) == 0 {
		return out, err
	}
	ids := make([]string, 0, len(cwds))
	for id := range cwds {
		ids = append(ids, id)
	}
	slices.Sort(ids)

	var since time.Time
	if args.Since > 0 {
		since = s.now().Add(-args.Since)
	}
	q := session.ActivityQuery{AccountID: s.AccountID, SessionIDs: ids, Kinds: []string{"bash", "edit"}, Since: since, Limit: verifyCallLimit}
	calls, err := s.Store.Activities(ctx, q)
	if err != nil {
		return out, err
	}
	q.Kinds, q.Limit = []string{"result"}, verifyResultLimit
	resultLines, err := s.Store.Activities(ctx, q)
	if err != nil {
		return out, err
	}
	rejected, err := s.rejectedToolUses(ctx, ids, false)
	if err != nil {
		return out, err
	}
	results := map[string]callResult{}
	for _, l := range resultLines {
		if id := toolUseIDOf(l); id != "" {
			res := results[id]
			res.add(l)
			results[id] = res
		}
	}

	var runs []CheckRun
	var edits []EditEvent
	for _, l := range calls {
		e := l.Map("enrichments").Map("activity-kind")
		kind, _ := e.String("kind")
		detail, _ := e.String("detail")
		toolUseID, _ := e.String("tool_use_id")
		id, _ := l.String("session_id")
		if rejected[toolUseID] {
			continue
		}
		at := lineTime(l)
		switch kind {
		case "edit":
			call := activityOf(l)
			if res := results[toolUseID]; call.OtherAgent && (call.IsError || res.failed) {
				continue // the patch changed nothing
			}
			files := call.Files
			if len(files) == 0 {
				files = []string{detail}
			}
			for _, f := range files {
				edits = append(edits, EditEvent{File: f, At: at, SessionID: id})
			}
		case "bash":
			p := parseCommand(detail)
			if !p.ok {
				continue
			}
			res := results[toolUseID] // none for a call without an id
			if l.Map("enrichments").Map("tool-result-detail") != nil {
				res.add(l) // the call holds its result
			}
			// The line's cwd is the shell's directory when the call was
			// made (a cd in an earlier call moves it); the session's cwd is
			// the fallback for lines stored without one. A line of another
			// agent names it in its record, that of the call or, when the
			// call did not say, that of a result.
			dir, fromLine := cwds[id], false
			lineCwd, _ := l.Line().String("cwd")
			for _, c := range []string{recordCwd(l), res.cwd, lineCwd} {
				if filepath.IsAbs(c) {
					dir, fromLine = c, true
					break
				}
			}
			cd, inside := runDir(dir, dirs[0], p.cds, !fromLine)
			if !inside {
				continue
			}
			run := CheckRun{Command: p.label, Status: CheckUnknown, At: at, SessionID: id, ToolUseID: toolUseID, Cd: cd}
			if res.known() {
				run.ExitCode, run.Status = checkStatus(res.Activity, p.masked)
			}
			runs = append(runs, run)
		}
	}

	slices.SortStableFunc(runs, func(a, b CheckRun) int { return b.At.Compare(a.At) })
	type key struct{ cd, label string }
	seen := map[key]bool{}
	for _, r := range runs {
		if k := (key{r.Cd, r.Command}); !seen[k] && len(out.Runs) < maxCheckRuns {
			seen[k] = true
			out.Runs = append(out.Runs, r)
		}
	}
	if len(out.Runs) == 0 {
		return out, nil
	}
	oldest := out.Runs[len(out.Runs)-1].At
	slices.SortStableFunc(edits, func(a, b EditEvent) int { return b.At.Compare(a.At) })
	for _, e := range edits {
		if e.At.After(oldest) && len(out.Edits) < maxCheckEdits {
			out.Edits = append(out.Edits, e)
		}
	}
	return out, nil
}

// callResult is what the lines of one call say of how it ended.
type callResult struct {
	// Activity is the line that says most: see add.
	Activity
	// cwd is the folder the newest record that has one names.
	cwd  string
	seen bool
	// failed says one of the lines is an error.
	failed bool
	// other says the lines are of another agent than Claude Code.
	other bool
}

// add reads one more line with a result of the call; the newest comes first.
// Claude Code writes one result, and of copies the newest counts. Another
// agent can write several: one with the exit code, one with the output, one
// from when the command still ran. The newest with an exit code counts, else
// the newest that says the call failed, else the newest.
func (c *callResult) add(l session.Doc) {
	a := activityOf(l)
	if c.cwd == "" {
		c.cwd = recordCwd(l)
	}
	c.other = ofOtherAgent(l)
	c.failed = c.failed || a.IsError
	if !c.seen || c.other && says(a) > says(c.Activity) {
		c.Activity = a
	}
	c.seen = true
}

// says ranks a result by what it says of how the call ended.
func says(a Activity) int {
	switch {
	case a.Result["exit_code"] != nil:
		return 2
	case a.IsError:
		return 1
	}
	return 0
}

// known reports whether the lines say how the call ended. Any result of
// Claude Code does. One of another agent with neither an exit code nor an
// error does not: the command still ran when it was written.
func (c *callResult) known() bool {
	return c.seen && (!c.other || says(c.Activity) > 0)
}

// recordCwd is the folder the line's neutral record names, "" when the store
// returned none.
func recordCwd(l session.Doc) string {
	cwd, _ := l.Map("agent_line").String("cwd")
	return cwd
}

func toolUseIDOf(l session.Doc) string {
	id, _ := l.Map("enrichments").Map("activity-kind").String("tool_use_id")
	return id
}

// sessionsIn returns the cwd (the project path when it has none) of each of
// the account's sessions whose cwd or project path is exactly one of dirs.
// The store's regexes are case-insensitive, so the anchored match is
// checked again exactly here.
func (s *Service) sessionsIn(ctx context.Context, dirs []string) (map[string]string, error) {
	quoted := make([]string, len(dirs))
	for i, d := range dirs {
		quoted[i] = regexp.QuoteMeta(d)
	}
	found, err := s.Store.FindSessions(ctx, session.SessionQuery{
		AccountID: s.AccountID, QueryRe: "^(?:" + strings.Join(quoted, "|") + ")$", Limit: maxLimit,
	})
	if err != nil {
		return nil, err
	}
	cwds := map[string]string{}
	for _, d := range found {
		id, _ := d.String("session_id")
		project, _ := d.String("project_path")
		cwd, _ := d.String("cwd")
		if id == "" || !slices.Contains(dirs, cwd) && !slices.Contains(dirs, project) {
			continue
		}
		if cwd == "" {
			cwd = project
		}
		cwds[id] = cwd
	}
	return cwds, nil
}

// exitCodeText is how Claude Code's Bash tool reports a command that
// exited non-zero: the tool_result is an error whose text starts "Exit
// code N", kept by the tool-result-detail summary as "Error: Exit code N".
var exitCodeText = regexp.MustCompile(`^(?:Error: )?Exit code (\d+)\b`)

// checkStatus reads a check's result: its exit code, if recorded, and its
// status. Masking wins over the result, since a pipe's or `|| true`'s exit
// status is not the check's own. Claude Code's Bash result records no exit
// code, so a failed one takes it from its text (the result's Detail).
func checkStatus(res Activity, masked bool) (*int, string) {
	var exit *int
	if v, ok := res.Result["exit_code"]; ok && v != nil {
		n := toInt(v)
		exit = &n
	} else if m := exitCodeText.FindStringSubmatch(res.Detail); res.IsError && m != nil {
		if n, err := strconv.Atoi(m[1]); err == nil {
			exit = &n
		}
	}
	interrupted, _ := res.Result["interrupted"].(bool)
	stopped := res.Stopped()
	if stopped {
		exit = nil // the code is not the command's
	}
	switch {
	case masked:
		return exit, CheckMasked
	case stopped:
		return exit, CheckInterrupted
	case res.IsError || exit != nil && *exit != 0:
		return exit, CheckFailed
	case interrupted:
		return exit, CheckInterrupted
	}
	return exit, CheckPassed
}

// lineTime is when a line was written: its transcript timestamp, or when it
// was stored when it carries none.
func lineTime(l session.Doc) time.Time {
	if ts, ok := l.Line().String("timestamp"); ok {
		if at, err := time.Parse(time.RFC3339Nano, ts); err == nil {
			return at
		}
	}
	at, _ := l["created_at"].(time.Time)
	return at
}

// runDir resolves the leading cd targets of a run against the directory
// its shell was in and reports where it ran, relative to root, and whether
// that is inside root. A run with no cd in a directory outside root counts
// as inside only when lenient: the directory is then the session's cwd, not
// the line's, and the session was matched to root by its project path. A target the shell would expand (~, $VAR, -) cannot be
// resolved here and counts as outside. A run with no cd ran in its
// session's directory, which is in scope by how the session was found.
func runDir(cwd, root string, cds []string, lenient bool) (string, bool) {
	dir := cwd
	if dir == "" {
		dir = root
	}
	for _, t := range cds {
		if t == "" || t == "-" || strings.HasPrefix(t, "~") || strings.ContainsAny(t, "$`") {
			return "", false
		}
		if filepath.IsAbs(t) {
			dir = filepath.Clean(t)
		} else {
			dir = filepath.Join(dir, t)
		}
	}
	rel, err := filepath.Rel(root, dir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", len(cds) == 0 && lenient
	}
	if rel == "." {
		rel = ""
	}
	return filepath.ToSlash(rel), true
}

// CheckCommand reports whether a shell command runs a build or test check.
// label is the command's check stages joined with " && ", without the
// leading cd stages, environment assignments and wrappers (mise x … --,
// env, time, nice), whitespace collapsed, at most 120 runes. masked is true
// when a check's output is piped onward or the command ends in `|| true`,
// `; true` or `|| :`, so its exit status is not the check's.
func CheckCommand(cmd string) (label string, masked bool, ok bool) {
	p := parseCommand(cmd)
	return p.label, p.masked, p.ok
}

// parsedCommand is CheckCommand's reading of a command plus the targets of
// the cd stages before its first check, in order.
type parsedCommand struct {
	label  string
	masked bool
	ok     bool
	cds    []string
}

func parseCommand(cmd string) parsedCommand {
	var p parsedCommand
	stages := splitCollapsedCd(splitStages(cmd))
	var labels []string
	for _, st := range stages {
		if st.words[0].text == "cd" {
			if len(labels) == 0 {
				p.cds = append(p.cds, cdTarget(st.words[1:]))
			}
			continue
		}
		words := commandWords(st.words)
		if len(words) == 0 || !isCheck(words) {
			continue
		}
		labels = append(labels, cmd[words[0].start:st.end])
		if st.sep == "|" {
			p.masked = true
		}
	}
	if len(labels) == 0 {
		return parsedCommand{}
	}
	if n := len(stages); n >= 2 {
		last, sep := stages[n-1].words, stages[n-2].sep
		if len(last) == 1 && (last[0].text == "true" || last[0].text == ":") && (sep == "||" || sep == ";" || sep == "\n") {
			p.masked = true
		}
	}
	label := strings.Join(strings.Fields(strings.ReplaceAll(strings.Join(labels, " && "), "\\\n", " ")), " ")
	if utf8.RuneCountInString(label) > maxCheckLabel {
		label = string([]rune(label)[:maxCheckLabel-1]) + "…"
	}
	p.label, p.ok = label, true
	return p
}

// shellWord is one word of a command with its quotes and escapes removed,
// and the offset in the command where it starts.
type shellWord struct {
	text  string
	start int
}

// shellStage is one simple command of a command line: its words, the
// offset where its text ends (its separator, or a comment) and the
// operator after it ("&&", "||", ";", "\n", "|", "&", or "" at the end).
type shellStage struct {
	words []shellWord
	end   int
	sep   string
}

// splitStages splits a command line into its simple commands on &&, ||,
// ;, |, & and newlines outside quotes, the way a shell would, so that
// `echo 'go test'` is one echo and `2>&1` is a redirection, not a
// separator. Subshells and command substitutions are not parsed: their
// text reads as words. Stages with no words are dropped.
func splitStages(cmd string) []shellStage {
	var (
		stages    []shellStage
		cur       shellStage
		word      strings.Builder
		inWord    bool
		wordStart int
		comment   = -1
	)
	startWord := func(i int) {
		if !inWord {
			inWord, wordStart = true, i
		}
	}
	endWord := func() {
		if inWord {
			cur.words = append(cur.words, shellWord{text: word.String(), start: wordStart})
			word.Reset()
			inWord = false
		}
	}
	endStage := func(at int, sep string) {
		endWord()
		cur.end, cur.sep = at, sep
		if comment >= 0 {
			cur.end = comment
		}
		if len(cur.words) > 0 {
			stages = append(stages, cur)
		}
		cur, comment = shellStage{}, -1
	}
	for i := 0; i < len(cmd); {
		c := cmd[i]
		next := byte(0)
		if i+1 < len(cmd) {
			next = cmd[i+1]
		}
		switch {
		case c == '\'':
			startWord(i)
			j := strings.IndexByte(cmd[i+1:], '\'')
			if j < 0 {
				word.WriteString(cmd[i+1:])
				i = len(cmd)
				continue
			}
			word.WriteString(cmd[i+1 : i+1+j])
			i += j + 2
		case c == '"':
			startWord(i)
			for i++; i < len(cmd) && cmd[i] != '"'; i++ {
				if cmd[i] == '\\' && i+1 < len(cmd) && strings.IndexByte("\"\\$`\n", cmd[i+1]) >= 0 {
					i++
				}
				word.WriteByte(cmd[i])
			}
			i++
		case c == '\\':
			if next == '\n' {
				i += 2 // a line continuation
				continue
			}
			startWord(i)
			if next != 0 {
				word.WriteByte(next)
			}
			i += 2
		case c == ' ' || c == '\t' || c == '\r':
			endWord()
			i++
		case c == '#' && !inWord:
			endWord()
			comment = i
			if j := strings.IndexByte(cmd[i:], '\n'); j >= 0 {
				i += j
			} else {
				i = len(cmd)
			}
		case c == '\n' || c == ';':
			endStage(i, string(c))
			i++
		case c == '&' && next == '&':
			endStage(i, "&&")
			i += 2
		case c == '&' && (next == '>' || inWord && i > 0 && (cmd[i-1] == '>' || cmd[i-1] == '<')):
			// A redirection (&>file, 2>&1, <&3), not a background job.
			startWord(i)
			word.WriteByte(c)
			i++
		case c == '&':
			endStage(i, "&")
			i++
		case c == '|' && next == '|':
			endStage(i, "||")
			i += 2
		case c == '|':
			endStage(i, "|")
			i++
			if next == '&' {
				i++ // |& pipes stderr too
			}
		default:
			startWord(i)
			word.WriteByte(c)
			i++
		}
	}
	endStage(len(cmd), "")
	return stages
}

// splitCollapsedCd splits a cd stage with more words than cd takes into the
// cd and the command after it. The activity timeline stores a command
// collapsed to one line, so `cd dir⏎go test` arrives as `cd dir go test`;
// a shell would refuse the extra arguments, so reading them as the next
// command loses nothing.
func splitCollapsedCd(stages []shellStage) []shellStage {
	out := make([]shellStage, 0, len(stages))
	for _, st := range stages {
		if st.words[0].text != "cd" {
			out = append(out, st)
			continue
		}
		args := cdArgs(st.words[1:])
		if len(args) <= 1 {
			out = append(out, st)
			continue
		}
		cd := shellStage{words: st.words[:len(st.words)-len(args)+1], end: args[1].start, sep: "\n"}
		out = append(out, cd, shellStage{words: args[1:], end: st.end, sep: st.sep})
	}
	return out
}

// cdArgs drops cd's options from its arguments.
func cdArgs(words []shellWord) []shellWord {
	for len(words) > 0 {
		switch words[0].text {
		case "-L", "-P", "-e", "-@":
			words = words[1:]
		case "--":
			return words[1:]
		default:
			return words
		}
	}
	return words
}

// cdTarget is the directory a cd stage changes to; with no argument, cd
// goes home.
func cdTarget(args []shellWord) string {
	if args = cdArgs(args); len(args) == 0 {
		return "~"
	}
	return args[0].text
}

// envAssignment matches a NAME=value word before a command.
var envAssignment = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)

// commandWords drops what runs a command without being it: environment
// assignments and the wrappers env, time, nice and mise x|exec … --. A mise
// stage with no -- names no command and yields nothing.
func commandWords(words []shellWord) []shellWord {
	for len(words) > 0 {
		w := words[0].text
		switch {
		case envAssignment.MatchString(w):
			words = words[1:]
		case w == "env":
			words = skipFlags(words[1:], "-u", "--unset", "-C", "--chdir", "-S", "--split-string")
		case w == "time":
			words = skipFlags(words[1:])
		case w == "nice":
			words = skipFlags(words[1:], "-n", "--adjustment")
		case w == "mise" && len(words) > 1 && (words[1].text == "x" || words[1].text == "exec"):
			i := slices.IndexFunc(words, func(w shellWord) bool { return w.text == "--" })
			if i < 0 {
				return nil
			}
			words = words[i+1:]
		default:
			return words
		}
	}
	return words
}

// skipFlags drops the leading options of a wrapper, and the value of each
// of withValue given as a separate word.
func skipFlags(words []shellWord, withValue ...string) []shellWord {
	for len(words) > 0 && strings.HasPrefix(words[0].text, "-") {
		if words[0].text == "--" {
			return words[1:]
		}
		if slices.Contains(withValue, words[0].text) && len(words) > 1 {
			words = words[1:]
		}
		words = words[1:]
	}
	return words
}

// isCheck reports whether a command (wrappers dropped) is a build or test
// check, by the rule of its program's name.
func isCheck(words []shellWord) bool {
	args := make([]string, len(words)-1)
	for i, w := range words[1:] {
		args[i] = w.text
	}
	rule, ok := checkRules[path.Base(words[0].text)]
	return ok && rule(args)
}

// checkRules are the built-in checks: for each program, the rule its
// arguments must meet for a run to be a build, test, lint or type check.
var checkRules = map[string]func(args []string) bool{
	"go":            subcommandIn("test", "build", "vet"),
	"gofmt":         func(args []string) bool { return slices.Contains(args, "-l") },
	"golangci-lint": subcommandIn("run"),

	"npm":    packageScript,
	"pnpm":   packageScript,
	"yarn":   packageScript,
	"bun":    packageScript,
	"npx":    runsTool,
	"pnpx":   runsTool,
	"bunx":   runsTool,
	"vitest": always,
	"jest":   always,
	"tsc":    always,
	"eslint": always,

	"pytest":  always,
	"python":  pythonModule,
	"python3": pythonModule,
	"tox":     always,
	"ruff":    subcommandIn("check"),
	"mypy":    always,

	"cargo": subcommandIn("test", "build", "check", "clippy"),
	"make":  targetAmong(map[string]bool{"-C": true, "-f": true, "-I": true, "-o": true, "-W": true, "--directory": true, "--file": true}, true, "test", "check", "build", "lint", "all"),

	"mvn":     mavenGoals,
	"mvnw":    mavenGoals,
	"gradle":  gradleTasks,
	"gradlew": gradleTasks,

	"rspec": always,
	"bundle": func(args []string) bool {
		return len(args) > 1 && args[0] == "exec" && (path.Base(args[1]) == "rspec" || path.Base(args[1]) == "rake")
	},
}

var (
	mavenGoals  = targetAmong(map[string]bool{"-pl": true, "-P": true, "-f": true, "-s": true, "-T": true}, false, "test", "verify", "package")
	gradleTasks = targetAmong(map[string]bool{"-x": true, "--exclude-task": true, "-p": true, "--project-dir": true}, false, "test", "build", "check")
)

func always([]string) bool { return true }

// subcommandIn is the rule of a program whose first non-option argument
// (options start with - or, for cargo's toolchain, +) names what it does.
func subcommandIn(subcommands ...string) func([]string) bool {
	return func(args []string) bool {
		for _, a := range args {
			if !strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "+") {
				return slices.Contains(subcommands, a)
			}
		}
		return false
	}
}

// packageManagerValueFlags are the npm, pnpm, yarn and bun options that
// take the next word as their value.
var packageManagerValueFlags = map[string]bool{"--prefix": true, "-C": true, "--dir": true, "--filter": true, "-F": true, "--workspace": true, "-w": true, "--cwd": true}

// packageScript is the rule of npm, pnpm, yarn and bun: their test command,
// or a script run whose name says it tests, builds, type checks, lints or
// checks.
func packageScript(args []string) bool {
	args = dropOptions(args, packageManagerValueFlags)
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case "test":
		return true
	case "run", "run-script":
		rest := dropOptions(args[1:], nil)
		if len(rest) == 0 {
			return false
		}
		script := strings.ToLower(rest[0])
		for _, k := range []string{"test", "build", "typecheck", "lint", "check"} {
			if strings.Contains(script, k) {
				return true
			}
		}
	}
	return false
}

// runsTool is the rule of npx, pnpx and bunx: the tool they run is one of
// the checkers.
func runsTool(args []string) bool {
	args = dropOptions(args, map[string]bool{"-p": true, "--package": true})
	return len(args) > 0 && slices.Contains([]string{"vitest", "jest", "tsc", "eslint"}, path.Base(args[0]))
}

// pythonModule is the rule of python: `-m pytest`.
func pythonModule(args []string) bool {
	i := slices.Index(args, "-m")
	return i >= 0 && i+1 < len(args) && args[i+1] == "pytest"
}

// targetAmong is the rule of a build tool that takes several targets
// (make), goals (mvn) or tasks (gradle, whose task paths :a:test count by
// their last part): one of them is a check. valueFlags are the options
// that take the next word; with noneOK, no target at all (make's default)
// is a check too.
func targetAmong(valueFlags map[string]bool, noneOK bool, checks ...string) func([]string) bool {
	return func(args []string) bool {
		var targets []string
		for i := 0; i < len(args); i++ {
			a := args[i]
			switch {
			case valueFlags[a]:
				i++
			case a == "-j" && i+1 < len(args) && isNumber(args[i+1]):
				i++
			case strings.HasPrefix(a, "-") || strings.Contains(a, "="):
			default:
				targets = append(targets, a[strings.LastIndexByte(a, ':')+1:])
			}
		}
		if len(targets) == 0 {
			return noneOK
		}
		return slices.ContainsFunc(targets, func(t string) bool { return slices.Contains(checks, t) })
	}
}

// dropOptions drops leading options, and the value of each of valueFlags
// given as a separate word.
func dropOptions(args []string, valueFlags map[string]bool) []string {
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		if valueFlags[args[0]] && len(args) > 1 {
			args = args[1:]
		}
		args = args[1:]
	}
	return args
}

func isNumber(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
