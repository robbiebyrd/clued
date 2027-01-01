// Package reposettings is what Clued Cloud sets for a repository: the answer of
// its client-settings route, the allow-list of the configuration keys it may set
// and the check of their values. The client and Clued Cloud both import it, so
// that they have one definition.
package reposettings

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"time"
)

// The sources of a value, of an entry of a joined list and of a text.
const (
	FromProject   = "project"
	FromWorkspace = "workspace"
	FromPolicy    = "policy" // an enforced policy of the user
)

// Path is the route of a project's settings.
func Path(project string) string {
	return "/api/v1/projects/" + url.PathEscape(project) + "/client-settings"
}

// Answer is the body of GET Path.
type Answer struct {
	Project     string             `json:"project"`
	Workspace   string             `json:"workspace,omitempty"`    // none for a personal project
	WorkspaceID string             `json:"workspace_id,omitempty"` // as Workspace
	Revision    string             `json:"revision"`               // a hash of everything else
	Settings    map[string]Setting `json:"settings"`               // by the name of a Key
	Notes       []Text             `json:"notes"`                  // the workspace's first
	Guidance    []Text             `json:"guidance"`               // the workspace's first
}

// Setting is what one key is set to: Value from From, or for a joined list its
// Entries.
type Setting struct {
	Value   json.RawMessage `json:"value,omitempty"`
	From    string          `json:"from,omitempty"`
	Entries []Entry         `json:"entries,omitempty"`
}

// Entry is one entry of a joined list.
type Entry struct {
	Value string `json:"value"`
	From  string `json:"from"`
}

// UnmarshalJSON reads as much of a setting as it can and never fails, so that
// what a newer Clued Cloud sends under one key leaves the rest of the answer
// readable. What is no object, or has a from that is no text, is the empty
// Setting; an entry without a value and a from that are texts is left out.
func (s *Setting) UnmarshalJSON(data []byte) error {
	*s = Setting{}
	var setting struct {
		Value   json.RawMessage `json:"value"`
		From    string          `json:"from"`
		Entries json.RawMessage `json:"entries"`
	}
	if json.Unmarshal(data, &setting) != nil {
		return nil
	}
	s.Value, s.From = setting.Value, setting.From
	var entries []json.RawMessage
	if json.Unmarshal(setting.Entries, &entries) != nil {
		return nil // no list, or no entries at all
	}
	for _, data := range entries {
		var entry struct {
			Value *string `json:"value"`
			From  *string `json:"from"`
		}
		if json.Unmarshal(data, &entry) == nil && entry.Value != nil && entry.From != nil {
			s.Entries = append(s.Entries, Entry{Value: *entry.Value, From: *entry.From})
		}
	}
	return nil
}

// Text is the notes or the guidance of a workspace or a project.
type Text struct {
	From      string    `json:"from"`
	Name      string    `json:"name"` // of the workspace or the project
	Text      string    `json:"text"`
	UpdatedAt time.Time `json:"updated_at"`
	UpdatedBy string    `json:"updated_by,omitempty"`
}

// Authority names whose answer this is: the workspace's, or the user's own.
func (a Answer) Authority() string {
	if a.WorkspaceID != "" {
		return "workspace:" + a.WorkspaceID
	}
	return "personal"
}

// WithRevision is a with Revision set to a hash of everything else in it. An
// answer that cannot be encoded gets none, so a client asks for it again.
func (a Answer) WithRevision() Answer {
	a.Revision = ""
	data, err := json.Marshal(a)
	if err != nil {
		return a
	}
	sum := sha256.Sum256(data)
	a.Revision = hex.EncodeToString(sum[:8])
	return a
}
