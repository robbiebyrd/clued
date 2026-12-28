package planreview

import (
	"cmp"
	"context"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
)

// destination is where the text of a reviewer goes when that is not its
// company's own address. The zero value is the company itself.
type destination struct {
	// provider is who gets the text in place of the company, as shown to the
	// user.
	provider string
	// address holds the names and the whole values of the variables that give
	// the CLI another address for its provider. It can hold a secret: it goes
	// into the digest, and only gateway is ever shown.
	address string
	// gateway is what the user is shown of address.
	gateway string
}

// redirectable is a Reviewer whose text can go to somebody else than its
// company, as the environment of this machine has it. It contacts nobody, and
// may run a status command of its CLI. What it can not find out is empty.
type redirectable interface {
	destination(ctx context.Context) destination
}

// destinations asks each reviewer once where its text goes, also when it is
// named with several models.
func destinations(ctx context.Context, reviewers []Reviewer) []destination {
	known := map[string]destination{}
	all := make([]destination, len(reviewers))
	for i, r := range reviewers {
		if m, ok := r.(withModel); ok {
			r = m.Reviewer
		}
		asked, ok := r.(redirectable)
		if !ok {
			continue
		}
		if _, ok := known[r.Name()]; !ok {
			known[r.Name()] = asked.destination(ctx)
		}
		all[i] = known[r.Name()]
	}
	return all
}

// childVariable is the value of a variable as a CLI gets it from childEnv, ""
// when it does not get it.
func childVariable(name string) string {
	value := ""
	for _, kv := range childEnv(os.Environ()) {
		if n, v, _ := strings.Cut(kv, "="); n == name || runtime.GOOS == "windows" && strings.EqualFold(n, name) {
			value = v
		}
	}
	return value
}

// addressedBy is a destination at the address that the named variables give
// the CLI, those of them that it gets.
func addressedBy(names ...string) destination {
	var parts, shown []string
	for _, name := range names {
		value := childVariable(name)
		if value == "" {
			continue
		}
		parts = append(parts, name, value)
		show := gatewayHost(value)
		if name == foundryResource {
			show = resourceName(value)
		}
		if !slices.Contains(shown, show) {
			shown = append(shown, show)
		}
	}
	return destination{address: joinParts(parts...), gateway: strings.Join(shown, ", ")}
}

// foundryResource names a resource of Microsoft Foundry, from which Claude
// Code makes the address.
const foundryResource = "ANTHROPIC_FOUNDRY_RESOURCE"

// resourceForm is what Claude Code takes for the name of a resource.
var resourceForm = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,62}[A-Za-z0-9]$`)

// resourceName is what the user is shown of a resource: its name, unless it
// is none. One that the masking rules know never gets here (childEnv).
func resourceName(value string) string {
	if resourceForm.MatchString(value) {
		return value
	}
	return "a resource whose name is not valid"
}

// gatewayHost is what the user is shown of a base address: the host, with the
// port when there is one. The rest can hold a token.
func gatewayHost(baseURL string) string {
	if u, err := url.Parse(strings.TrimSpace(baseURL)); err == nil && u.Host != "" {
		return u.Host
	}
	return "an address without a host that can be read"
}

// resolvedFolder is the absolute path of dir with its links followed, "" for
// "".
func resolvedFolder(dir string) string {
	if dir == "" {
		return ""
	}
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		return resolved
	}
	return filepath.Clean(dir)
}

// repositoryMark stands in an answer where a reviewer named the folder of the
// repository.
const repositoryMark = "<repository>"

// folderSpellings are the ways a reviewer can write the folders: as they are,
// with slashes, and as in a JSON string. The longest is first.
func folderSpellings(folders ...string) []string {
	var all []string
	for _, folder := range folders {
		if len(folder) > 1 { // not "/"
			all = append(all, folder, filepath.ToSlash(folder), strings.ReplaceAll(folder, `\`, `\\`))
		}
	}
	slices.SortFunc(all, func(a, b string) int { return cmp.Or(cmp.Compare(len(b), len(a)), strings.Compare(a, b)) })
	return slices.Compact(all)
}

// hideFolders puts repositoryMark in the place of the repository's folder.
// Only a whole path counts: with the folder /app, src/app and /apple stay.
func (p Prompt) hideFolders(s string) string {
	inName := func(c byte) bool {
		return c == '_' || c == '-' || '0' <= c && c <= '9' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
	}
	for _, folder := range p.folders {
		var b strings.Builder
		rest, before := s, byte(' ')
		for {
			i := strings.Index(rest, folder)
			if i < 0 {
				break
			}
			if i > 0 {
				before = rest[i-1]
			}
			end := i + len(folder)
			whole := !inName(before) && before != '.' && before != '~' && (end == len(rest) || !inName(rest[end]))
			b.WriteString(rest[:i])
			if whole {
				b.WriteString(repositoryMark)
			} else {
				b.WriteString(folder)
			}
			before, rest = folder[len(folder)-1], rest[end:]
		}
		s = b.String() + rest
	}
	return s
}
