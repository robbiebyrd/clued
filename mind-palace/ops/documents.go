package ops

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/robbiebyrd/clued/mind-palace/kind"
	"github.com/robbiebyrd/clued/mind-palace/markdown"
	"github.com/robbiebyrd/clued/mind-palace/service"
)

// Parameter structs. The `jsonschema` tag becomes the property description;
// a field the tool's name and description already explain has none, since
// every byte of a tool's schema is in front of the model on every turn
// (and Codex caps the plugin's tools; plugin/codex_budget_test.go).
// The `document` field is exposed under the kind's name ("plan", "story");
// `section` is exposed as "step" for stories.

type DocParams struct {
	Document string `json:"document"`
}

type CreateParams struct {
	Input    json.RawMessage `json:"input" jsonschema:"{slug?, frontMatter, body} per the creation schema"`
	Template string          `json:"template,omitempty" jsonschema:"Default: default"`
}

type ListParams struct {
	Type            string `json:"type,omitempty"`
	Status          string `json:"status,omitempty" jsonschema:"Synonyms accepted"`
	Priority        string `json:"priority,omitempty" jsonschema:"Number or label"`
	Plan            string `json:"plan,omitempty" jsonschema:"Linked plan id"`
	Story           string `json:"story,omitempty" jsonschema:"Linked story id"`
	Tag             string `json:"tag,omitempty"`
	Milestone       string `json:"milestone,omitempty"`
	Assignee        string `json:"assignee,omitempty" jsonschema:"provider:handle"`
	IncludeArchived bool   `json:"includeArchived,omitempty" jsonschema:"Else hidden unless status asks"`
}

type UpdateParams struct {
	Document string `json:"document"`
	Content  string `json:"content" jsonschema:"Markdown; its H1 is set to the title"`
	// ExpectedUpdated is a pointer so that an empty value is refused, not
	// taken for none.
	ExpectedUpdated *string `json:"expectedUpdated,omitempty" jsonschema:"updated as read; Conflict if changed since"`
}

type DeleteParams struct {
	Document string `json:"document"`
	Force    bool   `json:"force,omitempty" jsonschema:"Delete even when linked"`
}

type TemplateParams struct {
	Template string `json:"template,omitempty" jsonschema:"Default: default"`
}

type TemplateContentParams struct {
	Template string `json:"template"`
	Content  string `json:"content" jsonschema:"A Go text/template over the body"`
}

type SetTitleParams struct {
	Document   string `json:"document"`
	Title      string `json:"title"`
	RenameFile bool   `json:"renameFile,omitempty"`
}

type SetPurposeParams struct {
	Document string `json:"document"`
	Purpose  string `json:"purpose" jsonschema:"One sentence: why it exists"`
}

type SetTypeParams struct {
	Document string `json:"document"`
	Type     string `json:"type"`
}

type SetStatusParams struct {
	Document string `json:"document"`
	Status   string `json:"status" jsonschema:"Synonyms accepted (approved → ready)"`
	Force    bool   `json:"force,omitempty"`
}

type SetPriorityParams struct {
	Document string `json:"document"`
	Priority string `json:"priority"`
}

type SetEffortParams struct {
	Document string `json:"document"`
	Effort   string `json:"effort"`
}

type SetTagsParams struct {
	Document string   `json:"document"`
	Tags     []string `json:"tags"`
}

type TagParams struct {
	Document string `json:"document"`
	Tag      string `json:"tag"`
}

type SetMilestoneParams struct {
	Document  string `json:"document"`
	Milestone string `json:"milestone"`
}

type SetDueDateParams struct {
	Document string `json:"document"`
	Date     string `json:"date"`
}

type SetPlannedDatesParams struct {
	Document string `json:"document"`
	Start    string `json:"start,omitempty"`
	End      string `json:"end,omitempty"`
}

type SetOrderParams struct {
	Document string `json:"document"`
	Order    int    `json:"order"`
}

type ReadyParams struct {
	Tag        string `json:"tag,omitempty"`
	Milestone  string `json:"milestone,omitempty"`
	Unassigned bool   `json:"unassigned,omitempty"`
	Limit      int    `json:"limit,omitempty" jsonschema:"Default: all"`
}

type ClaimParams struct {
	Document string `json:"document"`
	Assignee string `json:"assignee" jsonschema:"provider:handle (github:octocat)"`
	Force    bool   `json:"force,omitempty" jsonschema:"Also skips the workflow and dependency rules"`
}

type SetAssigneeParams struct {
	Document string `json:"document"`
	Assignee string `json:"assignee"`
}

type PatchParams struct {
	Document string         `json:"document"`
	Patch    map[string]any `json:"patch" jsonschema:"Fields to set: title, purpose (stories), type, status, priority, effort (null clears), tags (list; null clears), milestone, due_date, planned_start, planned_end (YYYY-MM-DD; empty clears), order (integer), assignee (stories; empty clears), progress, links (merged per kind; null clears a kind), plans (= links.plans)"`
	Force    bool           `json:"force,omitempty" jsonschema:"Skip the workflow check for status"`
}

type PlanLinkParams struct {
	Document string `json:"document"`
	Target   string `json:"target" jsonschema:"Plan id"`
	Relation string `json:"relation,omitempty" jsonschema:"Optional on remove: every relation"`
}

type StoryPlanLinkParams struct {
	Document string   `json:"document"`
	Target   string   `json:"target" jsonschema:"Plan id"`
	Relation string   `json:"relation,omitempty"`
	Sections []string `json:"sections,omitempty" jsonschema:"Plan sections this story implements"`
}

type PlanSectionsParams struct {
	Document string   `json:"document"`
	Target   string   `json:"target" jsonschema:"Plan id"`
	Sections []string `json:"sections"`
}

type StoryLinkParams struct {
	Document string `json:"document"`
	Target   string `json:"target" jsonschema:"Story id"`
	Relation string `json:"relation,omitempty" jsonschema:"Optional on remove: every relation"`
}

type SpecParams struct {
	Document string `json:"document"`
	Spec     string `json:"spec"`
}

type WebLinkParams struct {
	Document string `json:"document"`
	Label    string `json:"label" jsonschema:"e.g. jira"`
	URL      string `json:"url,omitempty" jsonschema:"http(s); required on set"`
}

type RepoParams struct {
	Document string `json:"document"`
	Remote   string `json:"remote,omitempty" jsonschema:"Git remote URL"`
	Local    string `json:"local,omitempty" jsonschema:"Local checkout folder"`
}

type StoryRepoParams struct {
	Document    string `json:"document"`
	Remote      string `json:"remote,omitempty" jsonschema:"Git remote URL"`
	Local       string `json:"local,omitempty" jsonschema:"Local checkout folder"`
	PullRequest string `json:"pullRequest,omitempty" jsonschema:"Pull request URL"`
}

type FileParams struct {
	Document string `json:"document"`
	Path     string `json:"path"`
}

type ProgressParams struct {
	Document string `json:"document"`
	Section  string `json:"section"`
	Status   string `json:"status,omitempty" jsonschema:"Synonyms accepted"`
}

type ProgressStoryParams struct {
	Document string `json:"document"`
	Section  string `json:"section" jsonschema:"\"2\" or \"1.1\""`
	Story    string `json:"story"`
}

type CriterionParams struct {
	Document string `json:"document"`
	Position int    `json:"position" jsonschema:"1-based"`
	State    string `json:"state,omitempty" jsonschema:"open, done or not_applicable"`
}

type CheckboxParams struct {
	Document string  `json:"document"`
	Index    int     `json:"index" jsonschema:"1-based, in document order, outside code blocks"`
	State    string  `json:"state,omitempty" jsonschema:"open, done or not_applicable"`
	Text     *string `json:"text,omitempty" jsonschema:"As last read (empty too)"`
	Count    int     `json:"count,omitempty" jsonschema:"Checkboxes as last read"`
}

type AddCriterionParams struct {
	Document string `json:"document"`
	Text     string `json:"text" jsonschema:"An observable outcome"`
	Kind     string `json:"kind,omitempty" jsonschema:"verify (a command proves it) or manual (a person checks)"`
}

type WorkLogParams struct {
	Document string `json:"document"`
	Entry    string `json:"entry" jsonschema:"One line; the timestamp is added"`
}

type SyncParams struct {
	From       string `json:"from"`
	To         string `json:"to"`
	OnConflict string `json:"onConflict,omitempty" jsonschema:"error (stop; default), skip (report), overwrite (source wins) or newer (source wins unless older, else reported)"`
}

type Empty struct{}

// For builds the registry of a kind: the operations every kind shares plus
// the ones its flags enable.
func For(k *kind.Kind) *Registry {
	r := NewRegistry(k)
	T := k.Title // "Plan" / "Story"
	name := k.Name
	noun := k.ProgressKeyNoun

	// Documents
	createOp := Register(r, &Op{Name: "create", Group: "documents", Description: fmt.Sprintf("Create a %s (id, timestamps and status pending are set; body fills the content template) as <id>-<type>-<slug>.md.", T)},
		func(ctx context.Context, svc *service.Service, p CreateParams) (any, error) {
			return svc.Create(ctx, p.Input, p.Template)
		})
	createOp.schemaFn = createSchema
	Register(r, &Op{Name: "get", Group: "documents", ReadOnly: true, Description: fmt.Sprintf("Get a %s by id (0002-a3f) or file path: path, front matter and content.", T)},
		func(ctx context.Context, svc *service.Service, p DocParams) (any, error) {
			return svc.Get(ctx, p.Document)
		})
	Register(r, &Op{Name: "getFrontMatter", Group: "documents", ReadOnly: true, Description: fmt.Sprintf("Get a %s's front matter.", T)},
		func(ctx context.Context, svc *service.Service, p DocParams) (any, error) {
			return svc.GetFrontMatter(ctx, p.Document)
		})
	Register(r, &Op{Name: "getContent", Group: "documents", ReadOnly: true, Description: fmt.Sprintf("Get a %s's Markdown content.", T)},
		func(ctx context.Context, svc *service.Service, p DocParams) (any, error) {
			return svc.GetContent(ctx, p.Document)
		})
	Register(r, &Op{Name: "list", Group: "documents", ReadOnly: true, Description: fmt.Sprintf("List %s (path and front matter) matching every filter given.", k.Plural)},
		func(ctx context.Context, svc *service.Service, p ListParams) (any, error) {
			return svc.List(ctx, service.ListFilter{Type: p.Type, Status: p.Status, Priority: p.Priority, Plan: p.Plan, Story: p.Story, Tag: p.Tag, Milestone: p.Milestone, Assignee: p.Assignee, IncludeArchived: p.IncludeArchived})
		})
	updateDesc := fmt.Sprintf("Replace a %s's content (front matter kept).", T)
	if k.StrictProgressOnUpdate {
		updateDesc += fmt.Sprintf(" Progress keys must still match numbered %s headings.", noun)
	}
	Register(r, &Op{Name: "update", Group: "documents", Description: updateDesc},
		func(ctx context.Context, svc *service.Service, p UpdateParams) (any, error) {
			if p.ExpectedUpdated != nil {
				return svc.UpdateExpected(ctx, p.Document, p.Content, *p.ExpectedUpdated)
			}
			return svc.Update(ctx, p.Document, p.Content)
		})
	Register(r, &Op{Name: "delete", Group: "documents", Destructive: true, Description: fmt.Sprintf("Delete a %s file; fails while others link to it unless forced. To retire a %s, setStatus archived.", T, name)},
		func(ctx context.Context, svc *service.Service, p DeleteParams) (any, error) {
			return svc.Delete(ctx, p.Document, p.Force)
		})
	validateDesc := fmt.Sprintf("Check a %s without changing it (schema, filename, progress keys", T)
	if k.CriteriaGate {
		validateDesc += ", criteria checklist"
	}
	Register(r, &Op{Name: "validate", Group: "documents", ReadOnly: true, Description: validateDesc + "); returns the problems."},
		func(ctx context.Context, svc *service.Service, p DocParams) (any, error) {
			return svc.Validate(ctx, p.Document)
		})

	// Templates
	Register(r, &Op{Name: "getTemplate", Group: "templates", ReadOnly: true, Description: fmt.Sprintf("Get a %s content template: the Markdown layout to follow.", T)},
		func(ctx context.Context, svc *service.Service, p TemplateParams) (any, error) {
			return svc.GetTemplate(ctx, p.Template)
		})
	Register(r, &Op{Name: "listTemplates", Group: "templates", ReadOnly: true, Description: fmt.Sprintf("List the %s content templates.", T)},
		func(ctx context.Context, svc *service.Service, _ Empty) (any, error) { return svc.ListTemplates(ctx) })
	Register(r, &Op{Name: "createTemplate", Group: "templates", Description: fmt.Sprintf("Create a %s content template.", T)},
		func(ctx context.Context, svc *service.Service, p TemplateContentParams) (any, error) {
			return svc.CreateTemplate(ctx, p.Template, p.Content)
		})
	Register(r, &Op{Name: "updateTemplate", Group: "templates", Description: fmt.Sprintf("Update a %s content template (default overrides the built-in).", T)},
		func(ctx context.Context, svc *service.Service, p TemplateContentParams) (any, error) {
			return svc.UpdateTemplate(ctx, p.Template, p.Content)
		})
	deleteTmplDesc := fmt.Sprintf("Delete a %s content template.", T)
	if k.ProtectDefaultTemplate {
		deleteTmplDesc += " Not the default."
	}
	Register(r, &Op{Name: "deleteTemplate", Group: "templates", Destructive: true, Description: deleteTmplDesc},
		func(ctx context.Context, svc *service.Service, p TemplateParams) (any, error) {
			return map[string]any{"template": p.Template, "deleted": true}, svc.DeleteTemplate(ctx, p.Template)
		})

	// Front matter: fields
	Register(r, &Op{Name: "setTitle", Group: "fields", Description: "Set the title and the content H1; the file keeps its slug unless renameFile."},
		func(ctx context.Context, svc *service.Service, p SetTitleParams) (any, error) {
			return svc.SetTitle(ctx, p.Document, p.Title, p.RenameFile)
		})
	if k.HasPurpose {
		Register(r, &Op{Name: "setPurpose", Group: "fields", Description: "Set purpose."},
			func(ctx context.Context, svc *service.Service, p SetPurposeParams) (any, error) {
				return svc.SetPurpose(ctx, p.Document, p.Purpose)
			})
	}
	Register(r, &Op{Name: "setType", Group: "fields", Description: fmt.Sprintf("Set the %s type (name, label or synonym) and the file name's type part; id is kept.", name)},
		func(ctx context.Context, svc *service.Service, p SetTypeParams) (any, error) {
			return svc.SetType(ctx, p.Document, p.Type)
		})
	// The workflow rules live here, on the tool that applies them, not in
	// the server's instructions (repeated in every tool's spec by Codex).
	statusDesc := fmt.Sprintf("Move the %s to a status its workflow allows (getTransitions; force skips the check).", T)
	if k.CriteriaGate {
		statusDesc += " complete needs every acceptance criterion checked, even with force."
	}
	statusDesc += " in_progress needs its dependencies complete, rejected or archived; complete needs the same of the documents whose blocks link names it (force overrides)."
	if k.TracksStarted {
		statusDesc += " Reaching in_progress sets started, complete sets completed (again on a later return)."
	} else {
		statusDesc += " Reaching complete sets completed (again on a later return)."
	}
	statusDesc += " archived moves the file to archive/ (leaving moves it back)."
	Register(r, &Op{Name: "setStatus", Group: "fields", Description: statusDesc},
		func(ctx context.Context, svc *service.Service, p SetStatusParams) (any, error) {
			return svc.SetStatus(ctx, p.Document, p.Status, p.Force)
		})
	Register(r, &Op{Name: "getTransitions", Group: "fields", ReadOnly: true, Description: fmt.Sprintf("List the statuses the %s can move to.", T)},
		func(ctx context.Context, svc *service.Service, p DocParams) (any, error) {
			return svc.GetTransitions(ctx, p.Document)
		})
	Register(r, &Op{Name: "ready", Group: "fields", ReadOnly: true, Description: fmt.Sprintf("List the %s that can start now (in_progress allowed; dependencies complete, rejected or archived), by priority, order, id.", k.Plural)},
		func(ctx context.Context, svc *service.Service, p ReadyParams) (any, error) {
			return svc.Ready(ctx, service.ReadyFilter{Tag: p.Tag, Milestone: p.Milestone, Unassigned: p.Unassigned, Limit: p.Limit})
		})
	Register(r, &Op{Name: "dependencies", Group: "links", ReadOnly: true, Description: fmt.Sprintf("List what holds a %s up: unfinished documents it depends on (depends) and those whose blocks link names it (blocked_by).", name)},
		func(ctx context.Context, svc *service.Service, p DocParams) (any, error) {
			return svc.Dependencies(ctx, p.Document)
		})
	if k.HasAssignee {
		Register(r, &Op{Name: "claim", Group: "fields", Description: fmt.Sprintf("Take a %s so no two agents take the same work: set the assignee and move it to in_progress (workflow and dependency rules apply). Conflict when someone else holds it, unless force; your own again changes nothing.", name)},
			func(ctx context.Context, svc *service.Service, p ClaimParams) (any, error) {
				return svc.Claim(ctx, p.Document, p.Assignee, p.Force)
			})
	}
	Register(r, &Op{Name: "setPriority", Group: "fields", Description: "Set priority: 0–5 or a label (P1, Critical)."},
		func(ctx context.Context, svc *service.Service, p SetPriorityParams) (any, error) {
			return svc.SetPriority(ctx, p.Document, p.Priority)
		})
	Register(r, &Op{Name: "setEffort", Group: "fields", Description: "Set effort: XS–XL, a label (Medium) or points (5)."},
		func(ctx context.Context, svc *service.Service, p SetEffortParams) (any, error) {
			return svc.SetEffort(ctx, p.Document, p.Effort)
		})
	Register(r, &Op{Name: "clearEffort", Group: "fields", Description: "Remove effort."},
		func(ctx context.Context, svc *service.Service, p DocParams) (any, error) {
			return svc.ClearEffort(ctx, p.Document)
		})
	Register(r, &Op{Name: "setTags", Group: "fields", Description: "Replace the tags (empty clears); trimmed and de-duplicated."},
		func(ctx context.Context, svc *service.Service, p SetTagsParams) (any, error) {
			return svc.SetTags(ctx, p.Document, p.Tags)
		})
	Register(r, &Op{Name: "addTag", Group: "fields", Description: "Add a tag (no whitespace; kept once)."},
		func(ctx context.Context, svc *service.Service, p TagParams) (any, error) {
			return svc.AddTag(ctx, p.Document, p.Tag)
		})
	Register(r, &Op{Name: "removeTag", Group: "fields", Description: "Remove a tag."},
		func(ctx context.Context, svc *service.Service, p TagParams) (any, error) {
			return svc.RemoveTag(ctx, p.Document, p.Tag)
		})
	Register(r, &Op{Name: "setMilestone", Group: "fields", Description: "Set the milestone (empty clears)."},
		func(ctx context.Context, svc *service.Service, p SetMilestoneParams) (any, error) {
			return svc.SetMilestone(ctx, p.Document, p.Milestone)
		})
	Register(r, &Op{Name: "setDueDate", Group: "fields", Description: "Set due_date, YYYY-MM-DD (a timestamp keeps its UTC day; empty clears)."},
		func(ctx context.Context, svc *service.Service, p SetDueDateParams) (any, error) {
			return svc.SetDueDate(ctx, p.Document, p.Date)
		})
	Register(r, &Op{Name: "setPlannedDates", Group: "fields", Description: "Set planned_start and planned_end, YYYY-MM-DD (empty clears; end not before start)."},
		func(ctx context.Context, svc *service.Service, p SetPlannedDatesParams) (any, error) {
			return svc.SetPlannedDates(ctx, p.Document, p.Start, p.End)
		})
	Register(r, &Op{Name: "setOrder", Group: "fields", Description: "Set the sort position (lower first; default 0)."},
		func(ctx context.Context, svc *service.Service, p SetOrderParams) (any, error) {
			return svc.SetOrder(ctx, p.Document, p.Order)
		})
	if k.HasAssignee {
		Register(r, &Op{Name: "setAssignee", Group: "fields", Description: "Set the assignee, provider:handle such as github:octocat (empty clears)."},
			func(ctx context.Context, svc *service.Service, p SetAssigneeParams) (any, error) {
				return svc.SetAssignee(ctx, p.Document, p.Assignee)
			})
	}
	Register(r, &Op{Name: "patchFrontMatter", Group: "fields", Description: "Set several front matter fields in one write, under the setters' rules; " + joinWords(k.Immutable) + " are rejected."},
		func(ctx context.Context, svc *service.Service, p PatchParams) (any, error) {
			return svc.PatchFrontMatter(ctx, p.Document, p.Patch, p.Force)
		})

	// Front matter: links
	planRel := joinWords(k.PlanRelations)
	if k.PlanLinkSections {
		Register(r, &Op{Name: "addPlanLink", Group: "links", Description: "Add [planId, relation, sections?] to links.plans; relation: " + planRel + ". The plan and its sections must exist."},
			func(ctx context.Context, svc *service.Service, p StoryPlanLinkParams) (any, error) {
				return svc.AddPlanLink(ctx, p.Document, p.Target, p.Relation, p.Sections)
			})
		Register(r, &Op{Name: "setPlanSections", Group: "links", Description: "Replace the sections of a plan link (empty removes them)."},
			func(ctx context.Context, svc *service.Service, p PlanSectionsParams) (any, error) {
				return svc.SetPlanSections(ctx, p.Document, p.Target, p.Sections)
			})
	} else {
		Register(r, &Op{Name: "addPlanLink", Group: "links", Description: "Add [planId, relation] to links.plans; relation: " + planRel + ". The plan must exist."},
			func(ctx context.Context, svc *service.Service, p PlanLinkParams) (any, error) {
				return svc.AddPlanLink(ctx, p.Document, p.Target, p.Relation, nil)
			})
	}
	Register(r, &Op{Name: "removePlanLink", Group: "links", Description: "Remove a plan link (every relation when none is given)."},
		func(ctx context.Context, svc *service.Service, p PlanLinkParams) (any, error) {
			return svc.RemovePlanLink(ctx, p.Document, p.Target, p.Relation)
		})
	storyDesc := "Add [storyId, relation] to links.stories; relation: " + joinWords(k.StoryRelations) + "."
	if k.Name == kind.Story {
		storyDesc += " The story must exist."
	}
	Register(r, &Op{Name: "addStoryLink", Group: "links", Description: storyDesc},
		func(ctx context.Context, svc *service.Service, p StoryLinkParams) (any, error) {
			return svc.AddStoryLink(ctx, p.Document, p.Target, p.Relation)
		})
	Register(r, &Op{Name: "removeStoryLink", Group: "links", Description: "Remove a story link (every relation when none is given)."},
		func(ctx context.Context, svc *service.Service, p StoryLinkParams) (any, error) {
			return svc.RemoveStoryLink(ctx, p.Document, p.Target, p.Relation)
		})
	Register(r, &Op{Name: "addSpec", Group: "links", Description: "Add a spec path or URL to links.specs."},
		func(ctx context.Context, svc *service.Service, p SpecParams) (any, error) {
			return svc.AddSpec(ctx, p.Document, p.Spec)
		})
	Register(r, &Op{Name: "removeSpec", Group: "links", Description: "Remove an entry from links.specs."},
		func(ctx context.Context, svc *service.Service, p SpecParams) (any, error) {
			return svc.RemoveSpec(ctx, p.Document, p.Spec)
		})
	Register(r, &Op{Name: "setWebLink", Group: "links", Description: "Set the links.web link of a label (replaces it)."},
		func(ctx context.Context, svc *service.Service, p WebLinkParams) (any, error) {
			return svc.SetWebLink(ctx, p.Document, p.Label, p.URL)
		})
	Register(r, &Op{Name: "removeWebLink", Group: "links", Description: "Remove a web link by label."},
		func(ctx context.Context, svc *service.Service, p WebLinkParams) (any, error) {
			return svc.RemoveWebLink(ctx, p.Document, p.Label)
		})
	if k.RepoFiles {
		Register(r, &Op{Name: "setRepo", Group: "links", Description: "Set any of links.repo remote, local and pull_request."},
			func(ctx context.Context, svc *service.Service, p StoryRepoParams) (any, error) {
				return svc.SetRepo(ctx, p.Document, p.Remote, p.Local, p.PullRequest)
			})
		Register(r, &Op{Name: "clearRepo", Group: "links", Description: "Remove links.repo, including files."},
			func(ctx context.Context, svc *service.Service, p DocParams) (any, error) {
				return svc.ClearRepo(ctx, p.Document)
			})
		Register(r, &Op{Name: "addFile", Group: "links", Description: "Add a repository-relative path to links.repo.files (kept once)."},
			func(ctx context.Context, svc *service.Service, p FileParams) (any, error) {
				return svc.AddFile(ctx, p.Document, p.Path)
			})
		Register(r, &Op{Name: "removeFile", Group: "links", Description: "Remove a path from links.repo.files."},
			func(ctx context.Context, svc *service.Service, p FileParams) (any, error) {
				return svc.RemoveFile(ctx, p.Document, p.Path)
			})
	} else {
		Register(r, &Op{Name: "setRepo", Group: "links", Description: "Set links.repo remote, local or both."},
			func(ctx context.Context, svc *service.Service, p RepoParams) (any, error) {
				return svc.SetRepo(ctx, p.Document, p.Remote, p.Local, "")
			})
		Register(r, &Op{Name: "clearRepo", Group: "links", Description: "Remove links.repo."},
			func(ctx context.Context, svc *service.Service, p DocParams) (any, error) {
				return svc.ClearRepo(ctx, p.Document)
			})
	}

	// Front matter: progress
	Register(r, &Op{Name: "getProgress", Group: "progress", ReadOnly: true, Description: fmt.Sprintf("Get the status of every numbered %s.", noun)},
		func(ctx context.Context, svc *service.Service, p DocParams) (any, error) {
			return svc.GetProgress(ctx, p.Document)
		})
	progressDesc := fmt.Sprintf("Set the status of a numbered %s (\"2\", \"1.1\").", noun)
	if k.AutoComplete {
		progressDesc += fmt.Sprintf(" Finishing the last %s of an in_progress %s with all criteria checked completes it.", noun, name)
	}
	Register(r, &Op{Name: "setProgress", Group: "progress", Description: progressDesc},
		func(ctx context.Context, svc *service.Service, p ProgressParams) (any, error) {
			return svc.SetProgress(ctx, p.Document, p.Section, p.Status)
		})
	if k.ProgressStories {
		Register(r, &Op{Name: "addProgressStory", Group: "progress", Description: "Link a story to a phase or section."},
			func(ctx context.Context, svc *service.Service, p ProgressStoryParams) (any, error) {
				return svc.AddProgressStory(ctx, p.Document, p.Section, p.Story)
			})
		Register(r, &Op{Name: "removeProgressStory", Group: "progress", Description: "Unlink a story from a phase or section."},
			func(ctx context.Context, svc *service.Service, p ProgressStoryParams) (any, error) {
				return svc.RemoveProgressStory(ctx, p.Document, p.Section, p.Story)
			})
	}
	Register(r, &Op{Name: "removeProgress", Group: "progress", Description: fmt.Sprintf("Remove a %s's progress entry.", noun)},
		func(ctx context.Context, svc *service.Service, p ProgressParams) (any, error) {
			return svc.RemoveProgress(ctx, p.Document, p.Section)
		})

	// Content: checkboxes, acceptance criteria and work log
	Register(r, &Op{Name: "setCheckbox", Group: "content", Description: "Set any checkbox of the content (step, criterion, any [ ] item) by index. Given text or count that no longer match, it fails with Conflict."},
		func(ctx context.Context, svc *service.Service, p CheckboxParams) (any, error) {
			return svc.SetCheckbox(ctx, p.Document, p.Index, p.State, markdown.Guard{Text: p.Text, Count: p.Count})
		})
	if k.CriteriaGate {
		Register(r, &Op{Name: "getCriteria", Group: "criteria", ReadOnly: true, Description: "List the acceptance criteria: 1-based position, text, kind and state."},
			func(ctx context.Context, svc *service.Service, p DocParams) (any, error) {
				return svc.GetCriteria(ctx, p.Document)
			})
		Register(r, &Op{Name: "setCriterion", Group: "criteria", Description: "Set an acceptance criterion's state, shown as [ ], [x] or [~]."},
			func(ctx context.Context, svc *service.Service, p CriterionParams) (any, error) {
				return svc.SetCriterion(ctx, p.Document, p.Position, p.State)
			})
		Register(r, &Op{Name: "addCriterion", Group: "criteria", Description: "Append an acceptance criterion."},
			func(ctx context.Context, svc *service.Service, p AddCriterionParams) (any, error) {
				return svc.AddCriterion(ctx, p.Document, p.Text, p.Kind)
			})
		Register(r, &Op{Name: "removeCriterion", Group: "criteria", Description: "Remove an acceptance criterion."},
			func(ctx context.Context, svc *service.Service, p CriterionParams) (any, error) {
				return svc.RemoveCriterion(ctx, p.Document, p.Position)
			})
	}
	if k.WorkLog {
		Register(r, &Op{Name: "appendWorkLog", Group: "worklog", Description: "Append \"### <now> - <entry>\" under ## Work Log (append-only)."},
			func(ctx context.Context, svc *service.Service, p WorkLogParams) (any, error) {
				return svc.AppendWorkLog(ctx, p.Document, p.Entry)
			})
	}

	// Storage and introspection
	Register(r, &Op{Name: "sync", Group: "storage", Description: "Copy every plan, story and template from one configured store to another."},
		func(ctx context.Context, svc *service.Service, p SyncParams) (any, error) {
			return svc.Palace().Sync(ctx, p.From, p.To, p.OnConflict)
		})
	Register(r, &Op{Name: "getConfig", Group: "storage", ReadOnly: true, Description: "Get the configuration: types, statuses and synonyms, workflow, priorities, efforts and the stores writes go to."},
		func(ctx context.Context, svc *service.Service, _ Empty) (any, error) {
			return map[string]any{"config": svc.Config(), "stores": svc.StoreNames()}, nil
		})
	Register(r, &Op{Name: "getSchema", Group: "storage", ReadOnly: true, Description: fmt.Sprintf("Get the %s creation JSON Schema with the configured enums.", T)},
		func(ctx context.Context, svc *service.Service, _ Empty) (any, error) {
			return json.RawMessage(svc.Schema()), nil
		})
	return r
}

func joinWords(list []string) string {
	s := ""
	for i, w := range list {
		if i > 0 {
			s += ", "
		}
		s += w
	}
	return s
}

// createSchema builds the create parameters schema with the full kind schema inlined.
func createSchema(svc *service.Service) *jsonschema.Schema {
	var docSchema jsonschema.Schema
	if svc != nil {
		_ = json.Unmarshal(svc.Schema(), &docSchema)
	}
	docSchema.Schema = "" // nested schemas must not redeclare $schema
	docSchema.ID = ""
	return &jsonschema.Schema{
		Type:     "object",
		Required: []string{"input"},
		Properties: map[string]*jsonschema.Schema{
			"input":    &docSchema,
			"template": {Type: "string", Description: "Default: default"},
		},
		AdditionalProperties: &jsonschema.Schema{Not: &jsonschema.Schema{}},
	}
}
