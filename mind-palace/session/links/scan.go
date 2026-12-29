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
// that created something; of clued's stories and plans, those that a prompt
// names and a call makes or changes. What is only read is left out (files,
// stories and plans, search results, pages), and so are the private spans of every text: they are removed before the text
// is clipped or searched. A link is made from the text and then from what
// masking leaves of its place there (see masked).
type Scanner struct {
	// Projects are the ticket projects (ACME of ACME-123) whose keys count.
	// Without any, every key counts that is not a known other name (UTF-8).
	Projects []string
	// Masks is the redactor of what is stored, nil when nothing is masked.
	Masks *redact.Redactor
}

// ScannerFor is the scanner of a configuration, nil when it detects none. A
// redactPatterns entry that does not compile is reported where the store is
// opened.
func ScannerFor(cfg session.Config) *Scanner {
	if !cfg.CapturesLinks() {
		return nil
	}
	masks, _ := redact.AtCapture(cfg)
	return &Scanner{Projects: cfg.TicketProjects, Masks: masks}
}

// Event returns the links the event names, each once; nil for none.
func (s *Scanner) Event(ev *agenthook.Event) []Link {
	if ev == nil {
		return nil
	}
	var found []Link
	switch {
	case ev.Kind == agenthook.KindPromptSubmitted:
		t := s.textOf(ev.Prompt)
		found = append(addressesIn(t, SourcePrompt), s.tickets(t, SourcePrompt)...)
		found = append(found, s.documentsNamed(t)...)
	case ev.Kind == agenthook.KindToolPost && ev.Tool != nil:
		found = s.tool(ev.Tool)
	}
	return s.firstOfEach(found)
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
		command := s.textOf(t.Command)
		found := addressesIn(command, SourceCommand)
		if aboutWork.MatchString(command.string) {
			found = append(found, s.tickets(command, SourceCommand)...)
		}
		if creates.MatchString(command.string) {
			found = append(found, addressesIn(s.texts(t.Output), SourceCommand)...)
		}
		found = append(found, s.documentsOfCommand(command, t.Output)...)
		return append(found, s.documentsWritten(t.Files)...)
	case agenthook.ToolFileWrite, agenthook.ToolFileEdit:
		return s.documentsWritten(t.Files)
	case agenthook.ToolFetch:
		return addressesIn(s.texts(t.Input), SourceTool)
	case agenthook.ToolMCP:
		found := addressesIn(s.texts(t.Input), SourceTool)
		var args map[string]any
		if json.Unmarshal(t.Input, &args) == nil {
			for name, v := range args {
				if text, ok := v.(string); ok && ticketArg.MatchString(name) {
					if key := s.textOf(text); ticketKey.MatchString(key.string) {
						found = append(found, s.tickets(key, SourceTool)...)
					}
				}
			}
		}
		name := t.Name
		if t.MCP != nil {
			name = t.MCP.Tool
		}
		found = append(found, s.documentsOfTool(name, args, t.Output)...)
		if createTool.MatchString(name) {
			output := s.texts(t.Output)
			found = append(found, addressesIn(output, SourceTool)...)
			for _, m := range createdKey.FindAllStringSubmatchIndex(output.string, maxFound) {
				found = append(found, s.ticketsIn(output, m[2], m[3], SourceTool)...)
			}
		}
		return found
	}
	return nil
}

// texts is a JSON value as a text to look for addresses in: the strings of it,
// decoded and without their private spans, each on a line, a ticket's key with
// its name. A span runs on through a list as in masking (redact.Place). A value
// that is no JSON is one text.
func (s *Scanner) texts(raw json.RawMessage) *text {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return s.textOf(string(raw))
	}
	b := textBuilder{masks: s.Masks}
	var walk func(v any, at redact.Place)
	walk = func(v any, at redact.Place) {
		if b.Len() > maxScan {
			return
		}
		switch v := v.(type) {
		case string:
			b.add(at.Text(v))
			b.WriteByte('\n')
		case []any:
			items := at.Items()
			for _, e := range v {
				walk(e, items)
			}
		case map[string]any:
			names := make([]string, 0, len(v))
			for name := range v {
				names = append(names, name)
			}
			slices.Sort(names)
			for _, name := range names {
				if s, ok := v[name].(string); ok && (name == "key" || name == "identifier") {
					b.WriteString(`"` + name + `":"`)
					b.add(at.Field(v, name).Text(s))
					b.WriteString(`"` + "\n")
					continue
				}
				walk(v[name], at.Field(v, name))
			}
		}
	}
	walk(v, redact.Place{})
	return b.text()
}

func clip(text string) string { return text[:min(len(text), maxScan)] }

var anyAddress = regexp.MustCompile("https?://[^\\s<>\"'`\\\\|]+")

// addressesIn are the recognised addresses of the text.
func addressesIn(t *text, source string) []Link {
	var out []Link
	for _, at := range anyAddress.FindAllStringIndex(t.string, -1) {
		address := strings.TrimRight(t.string[at[0]:at[1]], ".,;:!?)]}*_")
		if _, ok := FromURL(address); !ok {
			continue
		}
		l, ok := masked(address, t.hidden(at[0], at[0]+len(address)), FromURL)
		if !ok {
			continue
		}
		if l, ok = maskedAlone(l, t.masks, FromURL); ok {
			l.Source = source
			out = append(out, l)
		}
	}
	return out
}

// withoutAddresses is the text with spaces in the place of its addresses.
func withoutAddresses(text string) string {
	return anyAddress.ReplaceAllStringFunc(text, func(s string) string { return strings.Repeat(" ", len(s)) })
}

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

// tickets are the ticket keys that stand on their own in the text, outside its
// addresses.
func (s *Scanner) tickets(t *text, source string) []Link {
	return s.ticketsOf(t, withoutAddresses(t.string), 0, source)
}

// ticketsIn are the ticket keys of t[from:to], read for itself.
func (s *Scanner) ticketsIn(t *text, from, to int, source string) []Link {
	return s.ticketsOf(t, t.string[from:to], from, source)
}

// ticketsOf are the ticket keys of searched, which is what is read of t from
// the place from on. One that masking hides, also in part, is left out.
func (s *Scanner) ticketsOf(t *text, searched string, from int, source string) []Link {
	var out []Link
	for _, at := range ticketLike.FindAllStringIndex(searched, -1) {
		if at[0] > 0 && wordOrJoin(searched[at[0]-1]) || at[1] < len(searched) && goesOn(searched[at[1]:]) {
			continue
		}
		key := searched[at[0]:at[1]]
		project, _, _ := strings.Cut(key, "-")
		if len(s.Projects) > 0 && !slices.Contains(s.Projects, project) || len(s.Projects) == 0 && notProjects[project] {
			continue
		}
		if len(t.hidden(from+at[0], from+at[1])) > 0 {
			continue
		}
		if l, ok := maskedAlone(Link{Kind: KindTicket, ID: key, Source: source}, t.masks, FromURL); ok {
			out = append(out, l)
		}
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
// same ticket, and ends the list at maxFound. With masking, a link gets from its
// repeats what is hidden where it was named first.
func (s *Scanner) firstOfEach(found []Link) []Link {
	var out []Link
	seen := map[string]int{}
	for _, l := range found {
		key := l.Key()
		if at, ok := seen[key]; ok {
			if s.Masks != nil {
				out[at] = Over(l, out[at])
			}
		} else if len(out) < maxFound {
			seen[key] = len(out)
			out = append(out, l)
		}
	}
	return out
}
