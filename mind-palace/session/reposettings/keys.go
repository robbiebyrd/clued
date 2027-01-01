package reposettings

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// The limits of the texts, in characters, and of the lists, in entries.
const (
	MaxNotes        = 2000
	MaxGuidance     = 1500
	MaxPatterns     = 20
	MaxPatternChars = 200
	MaxPaths        = 50 // also of ticketProjects
)

// maxTemplateChars is the longest name of a context template that can be set.
const maxTemplateChars = 64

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

// Check says what is wrong with s as a setting of the key name.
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
	case "codeSyncMaxFileBytes", "memory.budgetTokens":
		var n int64
		if json.Unmarshal(s.Value, &n) != nil || n <= 0 {
			return errors.New("not a whole number above 0")
		}
	case "primeTemplate":
		var t string
		if json.Unmarshal(s.Value, &t) != nil || t == "" || utf8.RuneCountInString(t) > maxTemplateChars ||
			strings.ContainsAny(t, `/\`) || strings.Contains(t, "..") {
			return fmt.Errorf("not the name of a template, of at most %d characters", maxTemplateChars)
		}
	case "ticketProjects":
		var list []*string
		if json.Unmarshal(s.Value, &list) != nil || list == nil || len(list) > MaxPaths || slices.Contains(list, nil) {
			return fmt.Errorf("not a list of at most %d texts", MaxPaths)
		}
	default: // every other key is a switch
		var b *bool
		if json.Unmarshal(s.Value, &b) != nil || b == nil {
			return errors.New("neither true nor false")
		}
	}
	return nil
}

// checkEntries checks the setting of a joined list.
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
	patterns := name == "redactPatterns"
	limit := MaxPaths
	if patterns {
		limit = MaxPatterns
	}
	if len(s.Entries) > limit {
		return fmt.Errorf("more than %d entries", limit)
	}
	for i, e := range s.Entries {
		if err := checkSource(e.From); err != nil {
			return fmt.Errorf("entry %d: %w", i+1, err)
		}
		if !patterns {
			continue
		}
		if utf8.RuneCountInString(e.Value) > MaxPatternChars {
			return fmt.Errorf("entry %d: more than %d characters", i+1, MaxPatternChars)
		}
		if _, err := regexp.Compile(e.Value); err != nil {
			return fmt.Errorf("entry %d: %w", i+1, err)
		}
	}
	return nil
}
