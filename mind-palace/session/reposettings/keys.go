package reposettings

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"regexp/syntax"
	"slices"
	"strings"
	"unicode/utf8"
)

// The limits of one scope: of the texts, of each entry of a joined list and of a
// name in characters, of the lists in entries, and of the two numbers. The last two
// are of an answer, in bytes: a client leaves out a longer path, and takes no answer
// with a longer workspace id.
const (
	MaxNotes        = 2000
	MaxGuidance     = 1500
	MaxPatterns     = 20
	MaxPatternChars = 200
	MaxPaths        = 50 // also of ticketProjects
	MaxNameChars    = 64 // of primeTemplate and of each of ticketProjects
	MaxFileBytes    = 1 << 30
	MaxBudgetTokens = 1_000_000
	MaxPathBytes    = 4096 // of an entry of excludePaths and codeSyncExclude
	MaxWorkspaceID  = 128
)

// templateRE is the name of a context template. session.Config reads any other
// name as the default template.
var templateRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// driveRE is a path that begins with a drive letter of Windows.
var driveRE = regexp.MustCompile(`^[A-Za-z]:`)

// Direction is the way in which a value of a key is looser than another one: it
// lets more be captured or sent.
type Direction int

// The directions.
const (
	NoDirection Direction = iota // neither value is looser
	LooserTrue
	LooserFalse
	LooserLarger
)

// Key is a configuration key that can be set for a repository.
type Key struct {
	Name   string // as in config.json; a dot leads into a block
	Joined bool   // a list that is added to the machine's
	Looser Direction
	Env    string // the variable that overrides the key; none for a joined list
}

// Keys is the allow-list: no other key is ever taken from an answer.
var Keys = []Key{
	{Name: "redactAtCapture", Looser: LooserFalse, Env: "CLUED_REDACT_AT_CAPTURE"},
	{Name: "redactPatterns", Joined: true},
	{Name: "excludePaths", Joined: true},
	{Name: "captureContent", Looser: LooserTrue, Env: "CLUED_CAPTURE_CONTENT"},
	{Name: "captureLinks", Looser: LooserTrue, Env: "CLUED_CAPTURE_LINKS"},
	{Name: "codeSync", Looser: LooserTrue, Env: "CLUED_CODE_SYNC"},
	{Name: "codeSyncMaxFileBytes", Looser: LooserLarger, Env: "CLUED_CODE_SYNC_MAX_FILE_BYTES"},
	{Name: "codeSyncExclude", Joined: true},
	{Name: "ticketProjects", Env: "CLUED_TICKET_PROJECTS"},
	{Name: "primeOnStart", Env: "CLUED_PRIME_ON_START"},
	{Name: "primeTemplate", Env: "CLUED_PRIME_TEMPLATE"},
	{Name: "peerGuard", Env: "CLUED_PEER_GUARD"},
	{Name: "memory.budgetTokens", Env: "CLUED_MEMORY_BUDGET"},
}

// Lookup is the key of the allow-list with this name.
func Lookup(name string) (Key, bool) {
	i := slices.IndexFunc(Keys, func(k Key) bool { return k.Name == name })
	if i < 0 {
		return Key{}, false
	}
	return Keys[i], true
}

// Plain is the setting of a Go value from one source: a bool, a whole number, a
// string or a []string. The []string of a joined key becomes its entries. It
// does not check the value; Check does.
func Plain(name, from string, v any) (Setting, error) {
	key, ok := Lookup(name)
	if !ok {
		return Setting{}, unknownKey(name)
	}
	if !key.Joined {
		data, err := json.Marshal(v)
		if err != nil {
			return Setting{}, fmt.Errorf("%s: %w", name, err)
		}
		return Setting{Value: data, From: from}, nil
	}
	list, ok := v.([]string)
	if !ok {
		return Setting{}, fmt.Errorf("%s: a %T is not a list of texts", name, v)
	}
	var s Setting
	for _, value := range list {
		s.Entries = append(s.Entries, Entry{Value: value, From: from})
	}
	return s, nil
}

// Check says what is wrong with s as the input of one scope: Clued Cloud asks it
// before it stores a value of a workspace or a project. It is strict and holds
// the limits of one scope. An answer joins several scopes, so a client asks
// Accept instead.
//
// An excludePaths entry of a workspace or a project is a path relative to the
// repository's top folder; one of a policy is an absolute path or begins with ~.
// A scope writes the folders of both path lists with slashes.
func Check(name string, s Setting) error {
	key, ok := Lookup(name)
	if !ok {
		return unknownKey(name)
	}
	check := checkValue
	if key.Joined {
		check = checkEntries
	}
	if err := check(name, s); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

// Accept is what a client takes of one setting of an answer. Of a joined list it
// keeps the entries that are valid alone, without a limit on their number, and on
// their length only that of a path (MaxPathBytes): each scope kept its limits on input. Nor does it drop a pattern
// for matching without a character, since a pattern protects. A value and a
// source beside the entries are left out. It is false when no entry is left.
// Every other key is taken unchanged when Check passes.
func Accept(name string, s Setting) (Setting, bool) {
	// A key outside the list is not joined, and Check refuses it.
	if key, _ := Lookup(name); !key.Joined {
		if Check(name, s) != nil {
			return Setting{}, false
		}
		return s, true
	}
	var kept []Entry
	for _, e := range s.Entries {
		if checkEntry(name, e) == nil {
			kept = append(kept, e)
		}
	}
	if len(kept) == 0 {
		return Setting{}, false
	}
	return Setting{Entries: kept}, true
}

// CheckText says what is wrong with the text of the field notes or guidance.
func CheckText(field, text string) error {
	var limit int
	switch field {
	case "notes":
		limit = MaxNotes
	case "guidance":
		limit = MaxGuidance
	default:
		return fmt.Errorf("%s: no such text", field)
	}
	if utf8.RuneCountInString(text) > limit {
		return fmt.Errorf("%s: more than %d characters", field, limit)
	}
	return nil
}

func unknownKey(name string) error {
	return fmt.Errorf("%s: not a key that can be set for a repository", name)
}

func checkSource(from string) error {
	switch from {
	case FromProject, FromWorkspace, FromPolicy:
		return nil
	}
	return fmt.Errorf("%q is not a source", from)
}

// checkValue checks the setting of a key that is no joined list.
func checkValue(name string, s Setting) error {
	if len(s.Entries) > 0 {
		return errors.New("only a joined list has entries")
	}
	if err := checkSource(s.From); err != nil {
		return err
	}
	// null decodes into each of these targets without an error, so each case
	// also refuses what null leaves there.
	switch name {
	case "codeSyncMaxFileBytes":
		return checkNumber(s.Value, MaxFileBytes)
	case "memory.budgetTokens":
		return checkNumber(s.Value, MaxBudgetTokens)
	case "primeTemplate":
		var t string
		if json.Unmarshal(s.Value, &t) != nil || !templateRE.MatchString(t) || len(t) > MaxNameChars {
			return fmt.Errorf("not the name of a template: at most %d of a-z, 0-9, _ and -, with a letter or a digit first", MaxNameChars)
		}
	case "ticketProjects":
		var list []*string
		if json.Unmarshal(s.Value, &list) != nil || list == nil || len(list) > MaxPaths || slices.Contains(list, nil) {
			return fmt.Errorf("not a list of at most %d texts", MaxPaths)
		}
		for i, project := range list {
			if strings.TrimSpace(*project) == "" || utf8.RuneCountInString(*project) > MaxNameChars {
				return fmt.Errorf("entry %d: blank, or more than %d characters", i+1, MaxNameChars)
			}
		}
	default: // every other key is a switch
		var b *bool
		if json.Unmarshal(s.Value, &b) != nil || b == nil {
			return errors.New("neither true nor false")
		}
	}
	return nil
}

// checkNumber refuses what is not a whole number from 1 to most.
func checkNumber(value json.RawMessage, most int64) error {
	var n int64
	if json.Unmarshal(value, &n) != nil || n < 1 || n > most {
		return fmt.Errorf("not a whole number from 1 to %d", most)
	}
	return nil
}

// checkEntries checks the input of one scope for a joined list.
func checkEntries(name string, s Setting) error {
	if len(s.Entries) == 0 {
		return errors.New("a joined list needs entries")
	}
	if len(s.Value) > 0 {
		return errors.New("a joined list has no value")
	}
	if s.From != "" { // each entry names its own
		if err := checkSource(s.From); err != nil {
			return err
		}
	}
	limit := MaxPaths
	if name == "redactPatterns" {
		limit = MaxPatterns
	}
	if len(s.Entries) > limit {
		return fmt.Errorf("more than %d entries", limit)
	}
	for i, e := range s.Entries {
		if err := checkInput(name, e); err != nil {
			return fmt.Errorf("entry %d: %w", i+1, err)
		}
	}
	return nil
}

// checkInput is checkEntry and what only the input of a scope is held to.
func checkInput(name string, e Entry) error {
	if utf8.RuneCountInString(e.Value) > MaxPatternChars {
		return fmt.Errorf("more than %d characters; write a shorter one", MaxPatternChars)
	}
	if name == "redactPatterns" {
		if err := checkEntry(name, e); err != nil {
			return err
		}
		return checkTakesText(e.Value)
	}
	// No more is asked of a policy's path, which keeps the meaning it had.
	if name == "excludePaths" && e.From == FromPolicy {
		return checkEntry(name, e)
	}
	// Every other path is below the repository's top folder, written with slashes
	// and without **, which the matchers do not know.
	trimmed := strings.TrimSpace(e.Value)
	// Ahead of the backslashes: with slashes, C:\x would still be no such path.
	if driveRE.MatchString(strings.TrimLeft(trimmed, "/")) {
		return errors.New("write a path relative to the repository's top folder, not one with a drive letter")
	}
	// Ahead of the glob's syntax, which a backslash at the end would fail.
	if strings.Contains(trimmed, `\`) {
		return errors.New("write folders with a slash, not with a backslash")
	}
	if err := checkEntry(name, e); err != nil {
		return err
	}
	if strings.Contains(trimmed, "**") {
		return errors.New("** is not understood; write the folder alone, as a match on a folder covers everything below it")
	}
	if name == "codeSyncExclude" {
		return checkExclude(trimmed)
	}
	return nil
}

// checkTakesText refuses a pattern that can match without taking a character. It
// goes by the parsed pattern, since no set of texts would show every such match.
func checkTakesText(pattern string) error {
	re, err := syntax.Parse(pattern, syntax.Perl) // as regexp.Compile does
	if err != nil {
		return err
	}
	if nullable(re) {
		return errors.New("the pattern can match without taking a character, so it would put a mark where nothing is; " +
			"write it so that every match takes at least one character, for example with + in place of *")
	}
	return nil
}

// nullable reports whether re can match without taking a character. What stands
// around such a match does not count: \b and ^ are nullable.
func nullable(re *syntax.Regexp) bool {
	switch re.Op {
	case syntax.OpEmptyMatch, syntax.OpStar, syntax.OpQuest,
		syntax.OpBeginLine, syntax.OpEndLine, syntax.OpBeginText, syntax.OpEndText,
		syntax.OpWordBoundary, syntax.OpNoWordBoundary:
		return true
	case syntax.OpRepeat:
		return re.Min == 0 || nullable(re.Sub[0])
	case syntax.OpCapture, syntax.OpPlus:
		return nullable(re.Sub[0])
	case syntax.OpConcat:
		return !slices.ContainsFunc(re.Sub, func(sub *syntax.Regexp) bool { return !nullable(sub) })
	case syntax.OpAlternate:
		return slices.ContainsFunc(re.Sub, nullable)
	}
	return false // a literal, a class or any character; or OpNoMatch, which never matches
}

// checkExclude refuses a codeSyncExclude glob that can match no file. It reads
// the trimmed glob as codefilter.NewExcludes does, which takes one slash off each
// end, so that /build/*.js is from the top folder, and matches the rest against
// paths below that folder.
func checkExclude(glob string) error {
	rest := glob
	if rest != "/" {
		rest = strings.TrimSuffix(rest, "/")
	}
	rest = path.Clean(strings.TrimPrefix(rest, "/")) // "." when nothing is left
	if rest == "." || strings.HasPrefix(rest, "/") || strings.HasPrefix(rest, "~") || climbs(glob) {
		return errors.New("write a file or a folder below the repository's top folder, without ~ or .. and with at most one slash at its start")
	}
	return nil
}

// checkEntry is what both sides ask of one entry of a joined list: a source, and
// a text that the reader of the list can use.
func checkEntry(name string, e Entry) error {
	if err := checkSource(e.From); err != nil {
		return err
	}
	// The readers of the path lists trim an entry before they use it.
	trimmed := strings.TrimSpace(e.Value)
	if trimmed == "" {
		return errors.New("blank; remove it or write what to match")
	}
	if name != "redactPatterns" && len(e.Value) > MaxPathBytes {
		return fmt.Errorf("more than %d bytes; write a shorter one", MaxPathBytes)
	}
	switch name {
	case "redactPatterns":
		_, err := regexp.Compile(e.Value)
		return err
	case "excludePaths":
		if e.From != FromPolicy && (strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, "~") || climbs(trimmed)) {
			return errors.New("write a path below the repository's top folder, without a leading / or ~ and without ..")
		}
		return globError(checkPathGlob(trimmed))
	default: // codeSyncExclude
		_, err := path.Match(trimmed, "")
		return globError(err)
	}
}

// globError is err, what is wrong with a glob, with what to look at.
func globError(err error) error {
	if err != nil {
		return fmt.Errorf("%w; check its brackets and backslashes", err)
	}
	return nil
}

// checkPathGlob says whether filepath.Match, which reads excludePaths, can use
// glob. Against an empty name it does not look through a whole pattern: x*[
// passes it, and then never matches. path.Match looks through all of it.
func checkPathGlob(glob string) error {
	if _, err := filepath.Match(glob, ""); err != nil {
		return err
	}
	_, err := path.Match(filepath.ToSlash(glob), "")
	return err
}

// climbs reports whether p has a .. element, with either slash between elements.
// Spaces around one do not hide it: joined with the top folder "x/.. /" loses its
// last slash, and redact.NewPaths then trims the space and resolves the "..".
func climbs(p string) bool {
	elements := strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == '\\' })
	return slices.ContainsFunc(elements, func(element string) bool { return strings.TrimSpace(element) == ".." })
}
