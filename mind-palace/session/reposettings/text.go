package reposettings

import (
	"cmp"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/robbiebyrd/clued/mind-palace/server/projects"
)

// Every string of an answer is data that a server sent, and an agent reads these texts.
// So none can pose as a part of the message it is set into: a name that people choose
// stands in quotes that it cannot close, a project is shown only when it is a slug, and
// each line of a text has a mark.

// maxFreed is the most folders that one FreedNotice names.
const maxFreed = 10

// Show is a value of a Change as a message has it.
func Show(v any) string {
	switch v := v.(type) {
	case bool:
		if v {
			return "on"
		}
		return "off"
	case string:
		return CleanName(v)
	case []string:
		if len(v) == 1 {
			return "1 entry"
		}
		return fmt.Sprintf("%d entries", len(v))
	}
	return fmt.Sprint(v)
}

// Notice is the line that tells what Clued Cloud loosens in this repository, held or not,
// and the variables that override it. It is empty when it loosens nothing.
func Notice(a Applied) string {
	var values, variables []string
	for _, c := range byKey(a.Loosening()) {
		about := "machine: " + Show(c.Own)
		if len(c.Brings) > 0 {
			about += ", " + alsoStarts(c.Brings)
		}
		values = append(values, fmt.Sprintf("%s %s (%s, %s)", c.Key, Show(c.Value), a.Answer.source(c.From), about))
		key, _ := Lookup(c.Key)
		variables = append(variables, key.Env)
	}
	if len(values) == 0 {
		return ""
	}
	verb := "override"
	if len(variables) == 1 {
		verb = "overrides"
	}
	return fmt.Sprintf("clued cloud changed what leaves this machine in this repository: %s. %s %s it.",
		strings.Join(values, "; "), list(variables), verb)
}

// alsoStarts is Change.Brings in a sentence, with codeSync first, which sends whole files.
func alsoStarts(brings []string) string {
	return "also starts " + list(slices.SortedFunc(slices.Values(brings), func(x, y string) int { return cmp.Compare(y, x) }))
}

// Question asks whether the settings of the answer may apply in a checkout whose slug,
// project, is not from its git origin.
func Question(a Applied, project string) string {
	from := "your own account"
	if !a.Answer.personal() {
		from = named(a.Answer.Workspace)
	}
	return fmt.Sprintf("clued cloud has settings for %s from %s. The git origin of this folder does not name that project, "+
		"so nothing of them applies here until you decide. To use them, run `mind-palace session repo-settings --allow` in this folder; "+
		"to refuse them, run `mind-palace session repo-settings --deny`.", origin(project), from)
}

// GuidanceBlock is the guidance under a line that says who wrote it and when it last
// changed. changed says that it is not what this machine showed last. It is empty without
// guidance; a text of another source than a workspace or a project is left out.
func GuidanceBlock(a Applied, changed bool) string {
	var parts []string
	var last Text
	for _, text := range a.Guidance {
		body := strings.Trim(CleanText(text.Text), "\n")
		heading := a.Answer.Heading(text)
		if strings.TrimSpace(body) == "" || heading == "" {
			continue
		}
		parts = append(parts, heading+":\n"+SetIn(body))
		if text.UpdatedAt.After(last.UpdatedAt) {
			last = text
		}
	}
	if len(parts) == 0 {
		return ""
	}
	by := "written in your own account"
	if !a.Answer.personal() {
		by = "written by the admins of " + named(a.Answer.Workspace)
	}
	first := "Guidance for this repository from clued cloud, " + by
	if !last.UpdatedAt.IsZero() {
		first += " (changed " + last.UpdatedAt.UTC().Format("2006-01-02")
		if author := quoted(last.UpdatedBy); author != "" {
			first += " by " + author
		}
		first += ")"
	}
	first += "."
	if len(parts) > 1 {
		first += " Where the two parts disagree, the workspace's holds."
	}
	if changed {
		first += " It changed since the last session here."
	}
	return first + "\n\n" + strings.Join(parts, "\n\n")
}

// Heading is what a text of a stands under, and empty for an unknown source. It quotes the name
// of a workspace, so that none can pose as something else.
func (a Answer) Heading(text Text) string {
	switch text.From {
	case FromWorkspace:
		return capital(named(cmp.Or(CleanName(text.Name), a.Workspace)))
	case FromProject:
		return capital(origin(a.Project))
	}
	return ""
}

// Author is the first line of the notes: who may have written them.
func Author(a Answer) string {
	if a.personal() {
		return "written in your own account"
	}
	return "written in clued cloud by members of " + named(a.Workspace)
}

// SetIn is text with a mark before each of its lines, so that none can pose as a heading
// or as the start of another message.
func SetIn(text string) string {
	const mark = "  | "
	return mark + strings.ReplaceAll(CleanText(text), "\n", "\n"+mark)
}

// Differing is the changes of a whose value is not the machine's own, held back or not, in the
// order of their keys' names. One whose entries were all skipped changes nothing.
func Differing(a Applied) []Change {
	return slices.DeleteFunc(byKey(a.Changes), func(c Change) bool { return reflect.DeepEqual(c.Value, c.Own) })
}

// Sources is where c is from, each source once.
func (c Change) Sources() []string {
	var from []string
	for _, source := range []string{FromWorkspace, FromProject, FromPolicy} {
		if slices.Contains(c.From, source) {
			from = append(from, source)
		}
	}
	return from
}

// SourcesOf is where a has the value of a key from, or its entries, each source once.
func (a Answer) SourcesOf(key string) []string {
	s := a.Settings[key]
	from := []string{s.From}
	for _, e := range s.Entries {
		from = append(from, e.From)
	}
	return Change{From: from}.Sources()
}

// SettingsLine is one line with every setting that Clued Cloud changed here and its
// source, and empty when it changed none.
func SettingsLine(a Applied) string {
	var settings []string
	for _, c := range Differing(a) {
		from := c.Sources()
		if c.Held {
			from = append(from, "held back")
		}
		settings = append(settings, fmt.Sprintf("%s %s (%s)", c.Key, Show(c.Value), strings.Join(from, ", ")))
	}
	if len(settings) == 0 {
		return ""
	}
	return "cloud settings: " + strings.Join(settings, "; ")
}

// FreedNotice is the line that says which of retired, the folders that Clued Cloud no
// longer excludes, are captured again. excludes, of StillExcludes, reports whether
// something else excludes a folder. free is the entries for FreeFolders: those of the
// folders that the line names, and those that something else excludes, for which nothing
// changes and which it does not name. It names ten at most and counts the others, which
// stay excluded until a later line names them.
func FreedNotice(retired []RetiredFolder, excludes func(folder string) bool) (text string, free []RetiredFolder) {
	return freedNotice(retired, excludes, "at the next session start")
}

// FreedByCommand is FreedNotice for a command, which names the others when it is run again.
func FreedByCommand(retired []RetiredFolder, excludes func(folder string) bool) (text string, free []RetiredFolder) {
	return freedNotice(retired, excludes, "when the command is run again")
}

func freedNotice(retired []RetiredFolder, excludes func(folder string) bool, later string) (text string, free []RetiredFolder) {
	still := map[string]bool{}
	var folders []string // to name, each once, as two projects can have excluded the same
	for _, r := range retired {
		if _, asked := still[r.Folder]; asked {
			continue
		}
		still[r.Folder] = r.StillExcluded || excludes(r.Folder)
		if !still[r.Folder] {
			folders = append(folders, r.Folder)
		}
	}
	// A folder comes before those below it: while it is left for later they are excluded too.
	slices.Sort(folders)
	told := folders[:min(len(folders), maxFreed)]
	for _, r := range retired {
		if still[r.Folder] || slices.Contains(told, r.Folder) {
			free = append(free, r)
		}
	}
	if len(told) == 0 {
		return "", free
	}
	var names []string
	for _, folder := range told {
		names = append(names, strconv.Quote(folder)) // exactly, so that no two look the same
	}
	them := "it"
	if len(told) > 1 {
		them = "them"
	}
	text = fmt.Sprintf("clued cloud no longer excludes %s on this machine; "+
		"sessions there are captured from now on, also those that were in %s before.", list(names), them)
	switch more := len(folders) - len(told); more {
	case 0:
	case 1:
		text += " 1 more is named " + later + "."
	default:
		text += fmt.Sprintf(" %d more are named %s.", more, later)
	}
	return text, free
}

// personal reports whether a is of the user's own project and names no workspace.
func (a Answer) personal() bool { return a.WorkspaceID == "" && a.Workspace == "" }

// source is where a value that loosens comes from, which is never a policy.
func (a Answer) source(from []string) string {
	if slices.Contains(from, FromWorkspace) {
		return named(a.Workspace)
	}
	return origin(a.Project)
}

// named is a workspace in a sentence.
func named(workspace string) string {
	if name := quoted(workspace); name != "" {
		return "workspace " + name
	}
	return "a workspace"
}

// origin is the project of a slug in a sentence, whole, by the git origin that the slug
// was made of: project github.com/acme/shop. What is no slug is not shown.
func origin(slug string) string {
	if !projects.ValidSlug(slug) {
		return "this project"
	}
	return "project " + strings.ReplaceAll(slug, "__", "/")
}

// capital is s, which begins with an ASCII letter, as the start of a line.
func capital(s string) string { return strings.ToUpper(s[:1]) + s[1:] }

// quoted is a name that people chose, in quotes, and empty when nothing of it is left.
func quoted(name string) string {
	if name = CleanName(withoutQuotes(name)); name == "" {
		return ""
	}
	return `"` + name + `"`
}

// withoutQuotes is s with an apostrophe for each quotation mark of any script.
func withoutQuotes(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Quotation_Mark, r) {
			return '\''
		}
		return r
	}, s)
}

// list joins items with commas and an "and" before the last.
func list(items []string) string {
	if len(items) < 2 {
		return strings.Join(items, "")
	}
	last := len(items) - 1
	return strings.Join(items[:last], ", ") + " and " + items[last]
}

// byKey is changes in the order of their keys' names.
func byKey(changes []Change) []Change {
	return slices.SortedStableFunc(slices.Values(changes), func(x, y Change) int { return cmp.Compare(x.Key, y.Key) })
}
