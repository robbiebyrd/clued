package links

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
)

const (
	// maxFound is the most links one event gives: a pasted list of a hundred
	// tickets says nothing about the session.
	maxFound = 20
	// maxScan is how much of a text is read, in bytes.
	maxScan = 64 << 10
)

// Scanner finds the artifacts that a hook event names. It reads what tells
// that the session is about one, and not all that passes by: the prompts, the
// shell commands and MCP and fetch calls that ran, and the answer of a call
// that created something. Files, search results and pages read are left out,
// and so are the private spans of every text: they are removed before the text
// is clipped or searched.
type Scanner struct {
	// Projects are the ticket projects (ACME of ACME-123) whose keys count.
	// Without any, every key counts that is not a known other name (UTF-8).
	Projects []string
}

// ScannerFor is the scanner of a configuration, nil when it detects none.
func ScannerFor(cfg session.Config) *Scanner {
	if !cfg.CapturesLinks() {
		return nil
	}
	return &Scanner{Projects: cfg.TicketProjects}
}

// Event returns the links the event names, each once; nil for none.
func (s *Scanner) Event(ev *agenthook.Event) []Link {
	if ev == nil {
		return nil
	}
	var found []Link
	switch {
	case ev.Kind == agenthook.KindPromptSubmitted:
		text := clip(redact.StripPrivate(ev.Prompt))
		found = append(addressesIn(text, SourcePrompt), s.tickets(withoutAddresses(text), SourcePrompt)...)
	case ev.Kind == agenthook.KindToolPost && ev.Tool != nil:
		found = s.tool(ev.Tool)
	}
	return firstOfEach(found)
}

var (
	// aboutWork matches the commands whose text names the ticket worked on:
	// a branch, a commit or a pull request.
	aboutWork = regexp.MustCompile(`\b(?:git\s+(?:-C\s+\S+\s+)?(?:checkout|switch|branch|commit|worktree|push)|gh\s+pr|glab\s+mr|jira|acli)\b`)
	// creates matches the commands that print the address of what they made.
	creates    = regexp.MustCompile(`\b(?:gh\s+(?:pr|issue)|glab\s+(?:mr|issue))\s+(?:create|new)\b`)
	createTool = regexp.MustCompile(`(?i)create|(?:^|_)(?:new|open)(?:_|$)`)
	ticketArg  = regexp.MustCompile(`(?i)issue|ticket`)
	createdKey = regexp.MustCompile(`\\?"(?:key|identifier)\\?"\s*:\s*\\?"([A-Z][A-Z0-9]{1,9}-[1-9][0-9]{0,6})\\?"`)
)

func (s *Scanner) tool(t *agenthook.Tool) []Link {
	switch t.Kind {
	case agenthook.ToolShell:
		command := clip(redact.StripPrivate(t.Command))
		found := addressesIn(command, SourceCommand)
		if aboutWork.MatchString(command) {
			found = append(found, s.tickets(withoutAddresses(command), SourceCommand)...)
		}
		if creates.MatchString(command) {
			found = append(found, addressesIn(clip(texts(t.Output)), SourceCommand)...)
		}
		return found
	case agenthook.ToolFetch:
		return addressesIn(clip(texts(t.Input)), SourceTool)
	case agenthook.ToolMCP:
		found := addressesIn(clip(texts(t.Input)), SourceTool)
		var args map[string]any
		if json.Unmarshal(t.Input, &args) == nil {
			for name, v := range args {
				if text, ok := v.(string); ok && ticketArg.MatchString(name) {
					if key := redact.StripPrivate(text); ticketKey.MatchString(key) {
						found = append(found, s.tickets(key, SourceTool)...)
					}
				}
			}
		}
		name := t.Name
		if t.MCP != nil {
			name = t.MCP.Tool
		}
		if createTool.MatchString(name) {
			output := clip(texts(t.Output))
			found = append(found, addressesIn(output, SourceTool)...)
			for _, m := range createdKey.FindAllStringSubmatch(output, maxFound) {
				found = append(found, s.tickets(m[1], SourceTool)...)
			}
		}
		return found
	}
	return nil
}

// texts is a JSON value as text to look for addresses in: the strings of it,
// decoded and without their private spans, each on a line, a ticket's key with
// its name. As in masking, a span ends with its string. A value that is no JSON
// is one text.
func texts(raw json.RawMessage) string {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return redact.StripPrivate(string(raw))
	}
	var b strings.Builder
	var walk func(v any)
	walk = func(v any) {
		if b.Len() > maxScan {
			return
		}
		switch v := v.(type) {
		case string:
			b.WriteString(redact.StripPrivate(v))
			b.WriteByte('\n')
		case []any:
			for _, e := range v {
				walk(e)
			}
		case map[string]any:
			names := make([]string, 0, len(v))
			for name := range v {
				names = append(names, name)
			}
			slices.Sort(names)
			for _, name := range names {
				if s, ok := v[name].(string); ok && (name == "key" || name == "identifier") {
					b.WriteString(`"` + name + `":"` + redact.StripPrivate(s) + `"` + "\n")
					continue
				}
				walk(v[name])
			}
		}
	}
	walk(v)
	return b.String()
}

func clip(text string) string { return text[:min(len(text), maxScan)] }

var anyAddress = regexp.MustCompile("https?://[^\\s<>\"'`\\\\|]+")

// addressesIn are the recognised addresses of the text.
func addressesIn(text, source string) []Link {
	var out []Link
	for _, s := range anyAddress.FindAllString(text, -1) {
		if l, ok := FromURL(strings.TrimRight(s, ".,;:!?)]}*_")); ok {
			l.Source = source
			out = append(out, l)
		}
	}
	return out
}

func withoutAddresses(text string) string { return anyAddress.ReplaceAllString(text, " ") }

// notProjects are the names before a dash and a number that are no ticket
// project: standards, encodings, models and the parts of a text.
var notProjects = map[string]bool{}

func init() {
	for _, name := range strings.Fields(`
		AES ANSI ASCII BIP CP CVE CWE DIN DSA ECMA EIP EN ERC ES GMT GPT HTTP IEC IEEE IP IPV ISO JSR KB MD
		MP3 MP4 PCI PEP RFC RS RSA SHA SHA1 SHA2 SHA3 SOC SSL TLS UTC UTF WCAG WINDOWS X86
		CHAPTER DAY EXAMPLE FIGURE ITEM LEVEL MILESTONE OPTION PAGE PART PHASE PLAN SECTION SPRINT STEP TABLE
		VERSION WEEK`) {
		notProjects[name] = true
	}
}

var ticketLike = regexp.MustCompile(`[A-Z][A-Z0-9]{1,9}-[1-9][0-9]{0,6}`)

// tickets are the ticket keys that stand on their own in the text.
func (s *Scanner) tickets(text, source string) []Link {
	var out []Link
	for _, at := range ticketLike.FindAllStringIndex(text, -1) {
		if at[0] > 0 && wordOrJoin(text[at[0]-1]) || at[1] < len(text) && goesOn(text[at[1]:]) {
			continue
		}
		key := text[at[0]:at[1]]
		project, _, _ := strings.Cut(key, "-")
		if len(s.Projects) > 0 && !slices.Contains(s.Projects, project) || len(s.Projects) == 0 && notProjects[project] {
			continue
		}
		out = append(out, Link{Kind: KindTicket, ID: key, Source: source})
	}
	return out
}

// wordOrJoin reports a byte before a key that makes it part of another name.
func wordOrJoin(c byte) bool {
	return c == '-' || c == '.' || c == '$' || c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= 0x80
}

// goesOn reports a rest that makes the key before it part of another name: a
// further number (ISO-8601-1, V-2.1) or letters without a dash.
func goesOn(rest string) bool {
	digit := func(i int) bool { return len(rest) > i && rest[i] >= '0' && rest[i] <= '9' }
	c := rest[0]
	return digit(0) || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || (c == '-' || c == '.') && digit(1)
}

// firstOfEach leaves out repeats, an address standing before a bare key of the
// same ticket, and ends the list at maxFound.
func firstOfEach(found []Link) []Link {
	var out []Link
	seen := map[string]bool{}
	for _, l := range found {
		if key := l.Key(); !seen[key] && len(out) < maxFound {
			seen[key] = true
			out = append(out, l)
		}
	}
	return out
}
