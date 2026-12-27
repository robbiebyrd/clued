package links

import (
	"net/url"
	"regexp"
	"strings"
)

// address is one form of address that is recognised. host is a suffix of the
// host name on a label boundary, "" for any host, as companies run their own
// Jira, Confluence, GitHub and GitLab.
type address struct {
	kind, provider, host string
	path                 *regexp.Regexp // groups are the $1… of id
	id                   string
	title                int // the group with the title, 0 for none
}

var addresses = []address{
	{KindTicket, "jira", "", regexp.MustCompile(`^(?:/.*)?/browse/([A-Z][A-Z0-9]{1,9}-[1-9][0-9]*)/?$`), "$1", 0},
	{KindTicket, "jira", "atlassian.net", regexp.MustCompile(`/issues/([A-Z][A-Z0-9]{1,9}-[1-9][0-9]*)/?$`), "$1", 0},
	{KindTicket, "linear", "linear.app", regexp.MustCompile(`^/[^/]+/issue/([A-Z][A-Z0-9]{0,9}-[1-9][0-9]*)(?:/([^/]*))?/?$`), "$1", 2},
	{KindPullRequest, "gitlab", "", regexp.MustCompile(`^/(.+)/-/merge_requests/([1-9][0-9]*)(?:/.*)?$`), "$1!$2", 0},
	{KindTicket, "gitlab", "", regexp.MustCompile(`^/(.+)/-/(?:issues|work_items)/([1-9][0-9]*)(?:/.*)?$`), "$1#$2", 0},
	{KindPullRequest, "bitbucket", "bitbucket.org", regexp.MustCompile(`^/([^/]+/[^/]+)/pull-requests/([1-9][0-9]*)(?:/.*)?$`), "$1#$2", 0},
	{KindPullRequest, "github", "", regexp.MustCompile(`^/([^/]+/[^/]+)/pull/([1-9][0-9]*)(?:/.*)?$`), "$1#$2", 0},
	{KindTicket, "github", "github.com", regexp.MustCompile(`^/([^/]+/[^/]+)/issues/([1-9][0-9]*)/?$`), "$1#$2", 0},
	{KindDocument, "confluence", "", regexp.MustCompile(`^(?:/wiki)?/spaces/[^/]+/pages/(?:edit-v2/)?([0-9]+)(?:/([^/]*))?/?$`), "", 2},
	{KindDocument, "confluence", "atlassian.net", regexp.MustCompile(`^/wiki/x/[\w-]+/?$`), "", 0},
	{KindDocument, "google-docs", "docs.google.com", regexp.MustCompile(`^/(?:document|spreadsheets|presentation)/(?:u/[0-9]+/)?d/[\w-]+(?:/.*)?$`), "", 0},
	{KindDocument, "notion", "notion.so", notionPage, "", 1},
	{KindDocument, "notion", "notion.site", notionPage, "", 1},
	{KindDesign, "figma", "figma.com", regexp.MustCompile(`^/(?:file|design|board|proto)/[\w-]+(?:/([^/]*))?(?:/.*)?$`), "", 1},
}

var (
	notionPage = regexp.MustCompile(`^/(?:[^/]+/)?(?:([^/]+)-)?[0-9a-f]{32}/?$`)
	// lastParts is what follows the artifact's own address: the tab of a pull
	// request, the editor of a document.
	lastParts = regexp.MustCompile(`^(.*?/(?:pull|pull-requests|merge_requests|issues|work_items|d)/[\w-]+)/.*$`)
)

// FromURL recognises the address of a ticket, a pull request, a document or
// a design. The link has the address without login, query and fragment, so
// that one artifact has one address. It has no Source.
func FromURL(s string) (Link, bool) {
	u := webURL(s)
	if u == nil {
		return Link{}, false
	}
	host := strings.ToLower(u.Hostname())
	if key := strings.ToUpper(u.Query().Get("selectedIssue")); underHost(host, "atlassian.net") && ticketKey.MatchString(key) {
		// A board or a backlog with the ticket open beside it.
		return Link{Kind: KindTicket, Provider: "jira", ID: key, URL: u.Scheme + "://" + strings.ToLower(u.Host) + "/browse/" + key}, true
	}
	if page := u.Query().Get("pageId"); strings.HasSuffix(u.Path, "/pages/viewpage.action") && page != "" && strings.Trim(page, "0123456789") == "" {
		return Link{Kind: KindDocument, Provider: "confluence", URL: u.Scheme + "://" + strings.ToLower(u.Host) + u.EscapedPath() + "?pageId=" + page}, true
	}
	for _, a := range addresses {
		if a.host != "" && !underHost(host, a.host) {
			continue
		}
		m := a.path.FindStringSubmatchIndex(u.Path)
		if m == nil {
			continue
		}
		l := Link{Kind: a.kind, Provider: a.provider, ID: string(a.path.ExpandString(nil, a.id, u.Path, m))}
		if a.title > 0 && m[2*a.title] >= 0 {
			l.Title = slugTitle(u.Path[m[2*a.title]:m[2*a.title+1]])
		}
		path := strings.TrimSuffix(u.EscapedPath(), "/")
		if own := lastParts.FindStringSubmatch(path); own != nil {
			path = own[1]
		}
		if a.provider == "confluence" && a.title > 0 && m[2*a.title] >= 0 {
			path = path[:strings.LastIndex(path, "/")] // the page is found by its number; its title can change
		}
		l.URL = (&url.URL{Scheme: u.Scheme, Host: strings.ToLower(u.Host)}).String() + path
		return l, true
	}
	return Link{}, false
}

func underHost(host, suffix string) bool {
	return host == suffix || strings.HasSuffix(host, "."+suffix)
}

// slugTitle is the title an address carries in its last part.
func slugTitle(slug string) string {
	return clean(strings.NewReplacer("+", " ", "-", " ", "_", " ").Replace(slug))
}
