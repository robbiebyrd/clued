// Package ctxdata holds the typed values of collected context: what each
// probe and source returns, and what the report templates render. Every
// value embeds Meta, which says whether the data is fresh.
package ctxdata

import (
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// State says how a value was obtained.
type State string

const (
	Fresh       State = "fresh"
	Unavailable State = "unavailable" // the source could not be read or refreshed; the value holds no data
	Disabled    State = "disabled"    // the source is switched off
)

// Meta is embedded in every value.
type Meta struct {
	State       State
	Error       string // short cause: "timeout", "unauthorized", "forbidden", else the error's first line
	Sentinel    string // the text the prime report prints for this source when it is not fresh
	CollectedAt time.Time
}

// Info returns the value's Meta so callers can read or set it through the
// Value interface.
func (m *Meta) Info() *Meta { return m }

// Value is any collected value.
type Value interface{ Info() *Meta }

// Env is the working directory and the account and host it belongs to.
type Env struct {
	Meta
	Cwd, ProjectPath, AccountID, Host string
	HasAccount, HasHost               bool
}

// Clued is the plugin's own configuration and health.
type Clued struct {
	Meta
	ConfigPath, Mode, Health, ServerURL string // Mode: "server", "daemon", "none"
	DaemonPort                          int
	DisabledEnrichers, EnabledEnrichers []string
	// Account and Token are what a healthy server said its token is (server
	// mode): the account writes are stamped with and the token's name, never
	// the secret. Both are empty otherwise.
	Account, Token string
	// CodexHooks is the state of clued's Codex hook entries (ok, missing,
	// outdated, untrusted, modified, foreign: the first that is not ok) and
	// CodexNext what to do about it; both are empty when clued installed
	// no Codex hooks.
	CodexHooks, CodexNext string
}

// File is one well-known file of the working tree.
type File struct {
	Meta
	Name        string
	Exists      bool
	Head        string
	Lines, More int
}

// Files is the well-known files plus the counts of plan and story files.
type Files struct {
	Meta
	Items                 []File
	PlanFiles, StoryFiles int
}

// Commit is one git commit.
type Commit struct {
	Meta
	SHA, Subject, Author string // SHA abbreviated as git does
	Time                 time.Time
}

// Git is the repository's branch state. BaseRef is the ref BaseLog and
// DiffStat read, short: "origin/main" when the remote-tracking default
// branch exists, else "main" for the local one, else "".
type Git struct {
	Meta
	Branch, DefaultBranch, Origin string // Branch "" is a detached HEAD
	BaseRef                       string
	BaseLog, HeadLog              []Commit
	DiffStat                      string
}

// FileChange is one file a branch changed against its base, with the lines
// it added and removed. A rename is its new Path with its OldPath ("" when
// not renamed); a binary file is Binary and counts no lines.
type FileChange struct {
	Path, OldPath  string
	Added, Removed int
	Binary         bool
}

// Changes is what the branch holds against its base: BaseRef is the base,
// short, as in Git ("origin/main"), MergeBase the abbreviated sha where the
// branch left it and MergeBaseTime that commit's time. Commits are the
// branch's own commits, newest first, and Files the files it changed, each
// list capped (MoreCommits and MoreFiles say there are others); Added and
// Removed count the lines of every changed file, not only the listed ones.
// Stories and Plans are the documents among the changed files, with the
// status they have now ("deleted" when the branch removed them).
type Changes struct {
	Meta
	BaseRef, MergeBase string
	MergeBaseTime      time.Time
	Commits            []Commit
	MoreCommits        bool
	Files              []FileChange
	MoreFiles          bool
	Added, Removed     int
	Stories, Plans     []DocSummary
}

// Touch is one captured session that edited files the branch changed:
// which of those files (repository-relative, at most ten), the lines its
// edits of them added and removed, and when it first and last touched
// them.
type Touch struct {
	SessionID                string
	FirstTouch, LastTouch    time.Time
	Files                    []string
	LinesAdded, LinesRemoved int
}

// Touches is the captured sessions, of every worktree of the repository's
// git origin, that edited the files the branch changed after it left its
// base: the one that touched them most recently first, at most ten.
type Touches struct {
	Meta
	Items []Touch
}

// Verify is what the captured sessions say about the build and test checks
// run here in the last Days days: the newest run of each check, newest
// first, each marked stale when the code may have changed since it ran.
type Verify struct {
	Meta
	Runs []CheckRun
	Days int
}

// CheckRun is the newest run of one check command. Command is its label
// (the check stages of the command line, without a leading cd); Cd is the
// directory it ran in, relative to the repository's top level ("" for the
// top level itself). Status is passed, failed, interrupted, masked (its
// exit status was hidden by a pipe or `|| true`) or unknown (no result was
// captured); ExitCode is the exit code when HasExitCode. At is when it was
// called, by SessionID. Stale says the code may have changed since: a file
// was edited (EditsSince distinct files, EditedSince the base names of at
// most five of them, newest first) or HEAD moved by something other than a
// commit; StaleReason says which. A status keeps its meaning when stale: a
// stale failure is still a failure.
type CheckRun struct {
	Command, Status string
	Cd              string
	ExitCode        int
	HasExitCode     bool
	At              time.Time
	SessionID       string
	Stale           bool
	StaleReason     string
	EditsSince      int
	EditedSince     []string
}

// Budget is how much of its budgets the current session and the account
// have used, from the status-line samples (statusLine: true), the
// transcript and the captured usage. When HasContext, the session's context
// holds ContextTokens tokens, ContextPct of a ContextSize-token window (both
// 0 when the size is unknown), as of ContextAt; ContextFrom is
// "status-line" (the session's newest sample) or "transcript" (its newest
// main-thread request, for a client without a status line, or when no
// sample is as new). Model is the session's model. SessionCostUSD is the
// session's cost when HasSessionCost: Claude Code's (SessionCostFrom
// "status-line") or the estimate of its priced usage ("usage"). FiveHour and
// SevenDay are the account's usage limits, each from its newest sample of
// the last six hours that has the window (nil when none has); LimitsAt is
// the newer of those samples. TodayCostUSD is the estimated cost of the
// account's messages today, on every machine, over TodayTokens tokens; it
// covers only the priced models, so TodayPriced is false when Unpriced
// names any. No sample and no transcript is a fresh value with HasContext
// false and no window.
type Budget struct {
	Meta
	Model           string
	ContextPct      int
	ContextSize     int
	ContextTokens   int
	HasContext      bool
	ContextAt       time.Time
	ContextFrom     string
	FiveHour        *LimitWindow
	SevenDay        *LimitWindow
	LimitsAt        time.Time
	SessionCostUSD  float64
	HasSessionCost  bool
	SessionCostFrom string
	TodayCostUSD    float64
	TodayPriced     bool
	TodayTokens     int64
	Unpriced        []string
}

// Peer is one other live agent of the repository: a session's main thread
// (AgentID empty) or a subagent of any live session, the current one's
// included. StartedOn is the branch its session started on, LiveState its
// session's live state ("working", "waiting"), LastSeen the session's
// last_seen for a main thread or the subagent's newest event, and Host the
// session's host name when it is not this machine. Cwd is the session's
// working directory and Dir the same with the home directory shown as "~".
// Files are the paths it wrote or edited in the window, newest first, at
// most ten, relative to its project path when under it (absolute ones
// shown with "~"); Edited counts every such path. Overlap is the Files
// that this agent also edited, or that `git status` reports changed in
// this worktree, matched by path-segment suffix.
type Peer struct {
	SessionID, AgentID, AgentType string
	Agent                         string // claude-code, codex; "" when unknown
	Cwd, Dir, ProjectPath         string
	StartedOn, LiveState, Host    string
	LastSeen                      time.Time
	Files                         []string
	Edited                        int
	Overlap                       []string
}

// Peers is the other agents working in the repository's git origin (every
// worktree and clone of the account) seen in the last Within minutes, the
// one seen most recently first. SelfUnknown says the current session could
// not be found, so its own main thread may be listed among them.
type Peers struct {
	Meta
	Items       []Peer
	Within      int
	SelfUnknown bool
	// Note says why no peers could be listed (a server without agent
	// events); "" when they were.
	Note string
}

// Link is one ticket, pull request, document or design that a session is
// linked to. Kind is ticket, pull_request, document, design or link; ID what
// people call it (ACME-123, owner/repo#7), "" without such a name; URL is ""
// for a ticket named by its key alone. Source is user when the user added it,
// else what named it (prompt, command, tool, session, branch).
type Link struct {
	Kind, Provider, ID, URL, Title, Source string
	SessionID                              string // the session it is from
	SeenAt                                 time.Time
}

// Links is what the current work is linked to, the user's own links first,
// then the ones named last, at most twenty. Branch is the branch whose
// sessions they are from; "" when they are the current session's and the
// newest other one's of the directory. Stories and Plans are clued's own
// documents that these sessions made, changed or were asked about, in any
// status and in the same order, at most twenty together; Items has none of
// them.
type Links struct {
	Meta
	Branch         string
	Items          []Link
	Stories, Plans []DocSummary
}

// CloudNote is a note that Clued Cloud holds for everyone who works in the repository. From is
// workspace or project, Name the line it stands under, and Text has a mark before each line,
// since other people wrote it.
type CloudNote struct{ From, Name, Text string }

// CloudChange is a setting that Clued Cloud changed for the repository: its value, where it is
// from (workspace, project, policy) and the machine's own value, as a message shows them. Held
// says that it does not apply yet, since the user is only being told of it.
type CloudChange struct {
	Key, Value, From, Own string
	Held                  bool
}

// Cloud is what Clued Cloud gives the repository on a linked machine; Disabled on any other.
// Author says who may have written the notes, Workspace is "" in the user's own account, and
// Line is Changed in one line. FetchedAt is when the server last gave or confirmed it, and
// Unreached says that it gave no answer since. Capture says what becomes of the data of the
// sessions here when it may not go out under these settings (the constants of repocall.Shown),
// and "" when it does or nothing is captured; Reason says why, and what ends it.
type Cloud struct {
	Meta
	Notes                   []CloudNote
	Changed                 []CloudChange
	Author, Workspace, Line string
	FetchedAt               time.Time
	Unreached               bool
	Capture, Reason         string
}

// LimitWindow is one usage limit: the share used and when it resets (zero
// when the sample did not say).
type LimitWindow struct {
	UsedPct  int
	ResetsAt time.Time
}

// FileRanges is one file the working tree changed against a base commit
// (gitprobe.DiffRanges). Path is its path now, relative to the repository's
// top level; OldPath the path at the base when the file was renamed ("" when
// not). Ranges are the changed lines of its new content, [start, end],
// 1-based and inclusive, in order; a pure deletion is the one line it
// happened at. OldRanges are the removed lines of the base's version, in the
// same form. A deleted file is Deleted, with no Ranges. RemovedLines is
// the text of the removed lines, in order, without their "-": at most 500
// of them, each cut to 1 KiB; RemovedCut says some were left out or cut.
type FileRanges struct {
	Path, OldPath string
	Ranges        [][2]int
	OldRanges     [][2]int
	Deleted       bool
	RemovedLines  []string
	RemovedCut    bool
}

// Removed reports whether name is on one of the file's removed lines as a
// whole word: not inside a longer identifier ("Put" is on "s.Put(x)", not on
// "s.PutAll(x)"). When the removed lines were cut and name is not on those
// kept, it reports true: the name may be on a line left out. An empty name
// is never removed.
func (f FileRanges) Removed(name string) bool {
	if name == "" {
		return false
	}
	for _, line := range f.RemovedLines {
		if hasWord(line, name) {
			return true
		}
	}
	return f.RemovedCut
}

// hasWord reports whether word occurs in s with no identifier character
// (letter, digit, underscore) right before or after it.
func hasWord(s, word string) bool {
	for i := 0; i+len(word) <= len(s); {
		j := strings.Index(s[i:], word)
		if j < 0 {
			return false
		}
		start, end := i+j, i+j+len(word)
		before, _ := utf8.DecodeLastRuneInString(s[:start])
		after, _ := utf8.DecodeRuneInString(s[end:])
		if (start == 0 || !identRune(before)) && (end == len(s) || !identRune(after)) {
			return true
		}
		_, size := utf8.DecodeRuneInString(s[start:])
		i = start + size
	}
	return false
}

func identRune(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }

// Impact is the symbols the branch changed against its base, with the
// callers each has outside the changed files, as the code graph answers
// for the current session's view (graph/impact). Base is the base, short
// ("origin/main"); View says what the answer reads ("session 398e2f1b",
// "branch feat/x", "the default branch"), and Note a fallback the reader
// must know about (the graph did not know the session). Status is the
// index's ("ready", "indexing", "empty"). Files counts the changed code and
// document files the graph was asked about; MoreFiles says the branch
// changed others, left out. Items are the changed symbols, and those the
// branch deleted (ImpactItem.Deleted), exported first, then by their
// callers outside the change, most first; Contained counts
// those of them with no caller outside the changed files. Unindexed are
// the paths the view has no file for; Truncated says the answer was cut
// (the token or symbol cap). No change against the base is a fresh value
// with Files 0.
type Impact struct {
	Meta
	Base, View, Note string
	Status           string
	Files            int
	MoreFiles        bool
	Items            []ImpactItem
	Contained        int
	Unindexed        []string
	Truncated        bool
}

// ImpactItem is one changed symbol: its kind, name and span (path:start-end),
// whether it is exported, and its callers outside the changed files (at most
// the request's limit; More counts the others). InChanged counts its
// callers inside the changed files, which are not listed. Deleted marks a
// symbol the branch removed: its span is the default branch's, and its
// callers are those still calling it from unchanged files.
type ImpactItem struct {
	Kind, Name, Location string
	Exported             bool
	Deleted              bool
	Callers              []ImpactCaller
	InChanged, More      int
}

// ImpactCaller is one symbol that depends on a changed one: Relation is the
// graph's ("callers", "references" or "implementations"), Name the
// caller's qualified name (its name when it has none) and Location the line
// of the reference (path:line).
type ImpactCaller struct {
	Relation, Name, Location string
}

// Edit is one captured file edit: the file's base name and when it was
// made.
type Edit struct {
	File string
	At   time.Time
}

// Worktree is the working tree's cleanliness.
type Worktree struct {
	Meta
	Clean   bool
	Changed []string
}

// PR is the pull request of the branch. Number, Title, URL, PRState and
// Draft are the open one (Number 0: none open). With none open, ClosedNumber,
// ClosedTitle and ClosedState ("MERGED" or "CLOSED") are the branch's latest
// merged or closed one (ClosedNumber 0: none). PRState is the pull request's
// own state; State is the source's.
type PR struct {
	Meta
	Number     int // 0 is no open pull request
	Title, URL string
	PRState    string
	Draft      bool

	ClosedNumber             int // 0 is none, or an open one exists
	ClosedTitle, ClosedState string
}

// Stories is the active stories.
type Stories struct {
	Meta
	Items []DocSummary
}

// Plans is the active plans and the full content of the top one.
type Plans struct {
	Meta
	Items             []DocSummary
	TopID, TopContent string
}

// Session is the most recent captured session of the working directory.
type Session struct {
	Meta
	Found bool
	SessionSnapshot
}

// Memory is the memory bundle injected into a session.
type Memory struct {
	Meta
	Items []MemoryNote
}

// Build is the detected build tool and its commands.
type Build struct {
	Meta
	Text string
}

// SessionSnapshot is what the SESSION section shows about the most recent
// captured session of a working directory.
type SessionSnapshot struct {
	SessionID   string
	Model       string    // the model last seen serving it; "" when unknown
	LiveState   string    // working, waiting or ended; "" when unknown
	Hotness     string    // hot, warm, cool or cold; "" when unknown
	StartedAt   time.Time // zero when unknown
	LastSeen    time.Time // zero when unknown
	TopCommands []string  // most recent distinct shell commands, newest first
	// CommandsNote says why TopCommands is left out (a server without
	// agent events); "" when it is not.
	CommandsNote string
}

// MemoryNote is one record of the MEMORY section: a native memory record
// (session/memory) or a claude-remember record captured before native
// memory (Legacy).
type MemoryNote struct {
	ID        string
	Kind      string // memory-pinned, memory-handoff, memory-recent, session-summary, …; entry, day, … for legacy records
	Day       string // YYYY-MM-DD when the record carries one
	Time      string // HH:MM for a legacy entry
	Branch    string
	Text      string
	Legacy    bool
	CreatedAt time.Time // when it was captured; zero when unknown
}

// DocSummary is one line of the STORIES or PLANS section.
type DocSummary struct {
	ID     string
	Type   string
	Status string
	Title  string
}
