package reposettings

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
)

// The states of an Applied: what of the copy is used.
const (
	StateNone      = "none"      // there is no answer
	StateOther     = "other"     // nothing: the copy is of another server or account
	StateUndecided = "undecided" // nothing: the checkout has no yes
	StateFresh     = "fresh"     // all of it
	StateExpired   = "expired"   // its tightening values and joined lists
)

// Use is where and when the settings are used.
type Use struct {
	Allowed bool   // the checkout needs no yes, or has one
	Root    string // the repository's top folder, an absolute path
	Call    Call
	Now     time.Time
}

// Change is a key that the answer sets to another value than the machine has. Its
// values are as the configuration reads them, after the defaults: a bool, an int64, a
// string or a []string.
type Change struct {
	Key   string
	Value any // of a joined list the machine's entries and then those of the answer
	Own   any // the machine's
	// From is the source of Value; of a joined list, the source of each entry that the
	// answer added, in their order.
	From    []string
	Loosens bool // Value lets more be captured or sent than Own
	Held    bool // Value does not apply yet: it loosens and was not announced before this call (Call)
	// Skipped is the entries of excludePaths, as the answer has them, that are not in
	// Value, since the matcher drops them or reads them as a path outside the
	// repository. With nothing but skipped entries Value is Own.
	Skipped []string
	// Brings is what else starts on this machine once a Value that loosens applies, of
	// captureLinks and codeSync, with every other value that loosens.
	Brings []string

	announced bool // there is a mark for it, if only one that does not count in this call
}

// Applied is a machine's configuration with the settings of a repository over it.
type Applied struct {
	Config          session.Config // what applies
	Own             session.Config // the machine's alone
	Changes         []Change       // in the order of Keys, also those that are held
	Standings       []Standing     // in that order, every key that the answer sets; empty when nothing of it is used
	Notes, Guidance []Text         // empty unless the state is fresh
	Answer          Answer         // the copy's, whatever of it applies; empty when none or of another identity
	State           string

	excluded []string // the folders of excludePaths that the answer names (Excluded)
}

// setting is what Accept took of one key, with its value as Change has it. Of a joined
// list value is the entries to add.
type setting struct {
	key           Key
	value         any
	from, skipped []string
}

// Effective lays what applies of c, the copy of the repository's settings if has, over
// the configuration of the machine, whose identity is id. The order is the defaults,
// the file at configPath, the copy, the environment. A value that loosens does not
// apply before it was announced, and one of a policy never does.
func Effective(configPath string, c Copy, has bool, id Identity, use Use) Applied {
	own := session.LoadConfig(configPath)
	a := Applied{Config: own, Own: own, State: StateNone}
	if !has || c.LastAnswered.IsZero() {
		return a
	}
	if c.Identity != id {
		a.State = StateOther
		return a
	}
	a.Answer = c.Answer
	if !use.Allowed {
		a.State = StateUndecided
		return a
	}
	expired := use.Now.Before(c.LastAnswered) || use.Now.Sub(c.LastAnswered) > Lifetime
	if expired {
		a.State = StateExpired
	} else {
		a.State, a.Notes, a.Guidance = StateFresh, usable(c.Answer.Notes, MaxNotes), usable(c.Answer.Guidance, MaxGuidance)
	}

	settings := c.Answer.accepted(use.Root)
	for i, s := range settings {
		if s.key.Name == "excludePaths" {
			a.excluded, _ = s.value.([]string)
		}
		if s.key.Joined {
			settings[i] = s.without(valueOf(own, s.key.Name))
		}
	}
	full := session.LoadConfigAgain(configPath, layer(settings))
	var applied, all []setting // all is with those that are held
	for _, s := range settings {
		change := Change{
			Key: s.key.Name, Value: valueOf(full, s.key.Name), Own: valueOf(own, s.key.Name), From: s.from, Skipped: s.skipped,
		}
		if reflect.DeepEqual(change.Value, change.Own) && len(change.Skipped) == 0 {
			a.Standings = append(a.Standings, s.standing(change, ""))
			continue // the machine has it anyway, or a variable overrides it
		}
		why := ""
		if !s.key.Joined {
			change.Loosens = looser(s.key.Looser, change.Value, change.Own)
			tightens := s.key.Looser != NoDirection && !change.Loosens
			if expired && !tightens {
				why = whyExpired
			} else if change.Loosens && s.from[0] == FromPolicy {
				why = whyPolicy
			}
		}
		if why != "" {
			a.Standings = append(a.Standings, s.standing(change, why))
			continue
		}
		if change.Loosens {
			change.announced, change.Held = c.announced(change.Key, use.Call)
		}
		if !change.Held {
			applied = append(applied, s)
		}
		all = append(all, s)
		a.Changes = append(a.Changes, change)
		a.Standings = append(a.Standings, s.standing(change, ""))
	}
	a.Config = session.LoadConfigAgain(configPath, layer(applied))
	for i, c := range a.Changes {
		if c.Key == "captureContent" && c.Loosens {
			brings := starts(own, session.LoadConfigAgain(configPath, layer(all)))
			a.Changes[i].Brings = brings
			at := slices.IndexFunc(a.Standings, func(st Standing) bool { return st.Key == c.Key })
			a.Standings[at] = a.Standings[at].starting(brings)
		}
	}
	return a
}

// starts is which of the switches that do nothing without content is off in own and on in then.
func starts(own, then session.Config) []string {
	var names []string
	if then.CapturesLinks() && !own.CapturesLinks() {
		names = append(names, "captureLinks")
	}
	if then.CodeSyncEnabled() && !own.CodeSyncEnabled() {
		names = append(names, "codeSync")
	}
	return names
}

// without is s, a joined list, without the entries that are in own or before it in s.
func (s setting) without(own any) setting {
	has, _ := own.([]string)
	has = slices.Clip(has)
	values, _ := s.value.([]string)
	var add, from []string
	for i, v := range values {
		if !slices.Contains(has, v) {
			has, add, from = append(has, v), append(add, v), append(from, s.from[i])
		}
	}
	s.value, s.from = add, from
	return s
}

// Loosening is the changes that loosen, held or not.
func (a Applied) Loosening() []Change {
	var loosening []Change
	for _, c := range a.Changes {
		if c.Loosens {
			loosening = append(loosening, c)
		}
	}
	return loosening
}

// Unannounced is a mark, without its session and its Told, for each change that is held
// because it was never announced.
func (a Applied) Unannounced() []Mark {
	var marks []Mark
	for _, c := range a.Changes {
		if c.Held && !c.announced {
			s := a.Answer.Settings[c.Key]
			marks = append(marks, Mark{Key: c.Key, Value: s.Value, From: s.From})
		}
	}
	return marks
}

// announced reports whether a mark names key with the value and the source it has in
// the answer, and whether the value is held all the same, as without a mark, because
// one of them does not count in the call yet.
func (c Copy) announced(key string, call Call) (marked, held bool) {
	for _, m := range c.Announced {
		if m.Key == key && c.Answer.holds(m) {
			marked = true
			held = held || call.holds(m.Told)
		}
	}
	return marked, held || !marked
}

// accepted is the settings of a that Accept takes, in the order of Keys. A copy may be
// another version's, or changed by hand, so what is in it is checked again. root is the
// repository's top folder.
func (a Answer) accepted(root string) []setting {
	var settings []setting
	for _, key := range Keys {
		taken, ok := Accept(key.Name, a.Settings[key.Name])
		if !ok {
			continue
		}
		s := setting{key: key}
		if key.Joined {
			var add []string
			for _, e := range taken.Entries {
				text := e.Value
				if key.Name == "excludePaths" {
					if text, ok = excludePath(root, e); !ok {
						s.skipped = append(s.skipped, e.Value)
						continue
					}
				}
				add, s.from = append(add, text), append(s.from, e.From)
			}
			s.value = add
		} else {
			if s.value, ok = decode(key.Name, taken.Value); !ok {
				continue
			}
			s.from = []string{taken.From}
		}
		settings = append(settings, s)
	}
	return settings
}

// decode is the value of a key that is no joined list, in the type Change has for it.
func decode(name string, data json.RawMessage) (any, bool) {
	switch name {
	case "codeSyncMaxFileBytes", "memory.budgetTokens":
		return decodeAs[int64](data)
	case "primeTemplate":
		return decodeAs[string](data)
	case "ticketProjects":
		return decodeAs[[]string](data)
	}
	return decodeAs[bool](data) // every other key is a switch
}

func decodeAs[T any](data json.RawMessage) (any, bool) {
	var v T
	err := json.Unmarshal(data, &v)
	return v, err == nil
}

// excludePath is the pattern of an entry of excludePaths, and false when the matcher
// drops it or cannot use what it reads. An entry of a policy is used as it is written. Any other is below root, and
// false also when the matcher reads it as a path outside, or root is not absolute.
func excludePath(root string, e Entry) (string, bool) {
	if e.From == FromPolicy {
		read, _ := redact.NewPaths([]string{e.Value})
		return e.Value, len(read) == 1 && checkPathGlob(read[0]) == nil
	}
	if !filepath.IsAbs(root) {
		return "", false
	}
	top := literal(filepath.Clean(root))
	pattern := filepath.Join(top, filepath.FromSlash(strings.TrimSpace(e.Value)))
	read, _ := redact.NewPaths([]string{pattern})
	if len(read) != 1 || checkPathGlob(read[0]) != nil {
		return "", false
	}
	const sep = string(filepath.Separator)
	return pattern, read[0] == top || strings.HasPrefix(read[0], strings.TrimSuffix(top, sep)+sep)
}

// literal is the glob that matches path alone. A sign stands in brackets, since Windows
// has no escape for it; a backslash is a sign only elsewhere.
func literal(path string) string {
	signs := []string{"*", "[*]", "?", "[?]", "[", "[[]"}
	if filepath.Separator != '\\' {
		signs = append(signs, `\`, `\\`)
	}
	return strings.NewReplacer(signs...).Replace(path)
}

// unglob is the one path that glob matches, as literal wrote it, and false when it can
// match another.
func unglob(glob string) (string, bool) {
	var path strings.Builder
	for i := 0; i < len(glob); i++ {
		switch c := glob[i]; {
		case c == '[' && i+2 < len(glob) && strings.IndexByte("*?[", glob[i+1]) >= 0 && glob[i+2] == ']':
			path.WriteByte(glob[i+1])
			i += 2
		case c == '\\' && filepath.Separator != '\\' && i+1 < len(glob):
			path.WriteByte(glob[i+1])
			i++
		case strings.IndexByte("*?[", c) >= 0 || c == '\\' && filepath.Separator != '\\':
			return "", false
		default:
			path.WriteByte(c)
		}
	}
	return path.String(), true
}

// layer lays settings over a configuration, for LoadConfigWith.
func layer(settings []setting) func(*session.Config) {
	return func(cfg *session.Config) {
		for _, s := range settings {
			s.lay(cfg)
		}
	}
}

func (s setting) lay(cfg *session.Config) {
	switch v := s.value.(type) {
	case bool:
		switch s.key.Name {
		case "redactAtCapture":
			cfg.RedactAtCapture = &v
		case "captureContent":
			cfg.CaptureContent = &v
		case "captureLinks":
			cfg.CaptureLinks = &v
		case "codeSync":
			cfg.CodeSync = &v
		case "primeOnStart":
			cfg.PrimeOnStart = &v
		case "peerGuard":
			cfg.PeerGuard = &v
		}
	case int64:
		switch s.key.Name {
		case "codeSyncMaxFileBytes":
			cfg.CodeSyncMaxFileBytes = v
		case "memory.budgetTokens":
			cfg.Memory.BudgetTokens = int(v)
		}
	case string:
		cfg.PrimeTemplate = v
	case []string:
		switch s.key.Name {
		case "redactPatterns":
			cfg.RedactPatterns = append(slices.Clip(cfg.RedactPatterns), v...)
		case "excludePaths":
			cfg.ExcludePaths = append(slices.Clip(cfg.ExcludePaths), v...)
		case "codeSyncExclude":
			cfg.CodeSyncExclude = append(slices.Clip(cfg.CodeSyncExclude), v...)
		case "ticketProjects":
			cfg.TicketProjects = v
		}
	}
}

// valueOf is the value of a key in cfg, after the defaults. captureLinks and codeSync
// are read as if content were captured: without it neither does anything, and a value
// that differs would go unseen until captureContent changes.
func valueOf(cfg session.Config, name string) any {
	switch name {
	case "redactAtCapture":
		return cfg.RedactsAtCapture()
	case "redactPatterns":
		return cfg.RedactPatterns
	case "excludePaths":
		return cfg.ExcludePaths
	case "captureContent":
		return cfg.CapturesContent()
	case "captureLinks":
		cfg.CaptureContent = nil
		return cfg.CapturesLinks()
	case "codeSync":
		cfg.CaptureContent = nil
		return cfg.CodeSyncEnabled()
	case "codeSyncMaxFileBytes":
		return cfg.CodeSyncMaxFileBytes
	case "codeSyncExclude":
		return cfg.CodeSyncExclude
	case "ticketProjects":
		return cfg.TicketProjects
	case "primeOnStart":
		return cfg.PrimesOnStart()
	case "primeTemplate":
		return cfg.PrimeTemplateName()
	case "peerGuard":
		return cfg.PeerGuardEnabled()
	case "memory.budgetTokens":
		return int64(cfg.Memory.BudgetTokens)
	}
	return nil
}

// looser reports whether value, which is not own, is the looser of the two.
func looser(d Direction, value, own any) bool {
	switch d {
	case LooserTrue:
		return value == true
	case LooserFalse:
		return value == false
	case LooserLarger:
		v, _ := value.(int64)
		o, _ := own.(int64)
		return v > o
	}
	return false
}
