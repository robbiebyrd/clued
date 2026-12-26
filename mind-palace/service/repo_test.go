package service

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/kind"
	"github.com/robbiebyrd/clued/mind-palace/model"
)

// The repository address of a plan or a story goes into a file of the
// repository, so no way to set it may keep a login.
func TestTheRepositoryIsWrittenWithoutALogin(t *testing.T) {
	const address, clean = "https://me:hunter2@example.com/a.git?x", "https://example.com/a.git"
	plans, _, fs := newService(t)
	stories := plans.Palace().Stories()
	bodies := map[string]string{
		kind.Plan:  `{"frontMatter":{"title":"T","type":"drft","priority":"1"%s},"body":{"summary":{"goal":"g","problem":"p"},"design":{}}}`,
		kind.Story: storyInput,
	}
	for name, s := range map[string]*Service{kind.Plan: plans, kind.Story: stories} {
		made := func(links string) *model.Document {
			t.Helper()
			d, err := s.Create(ctx, json.RawMessage(strings.Replace(bodies[name], "%s", links, 1)), "")
			if err != nil {
				t.Fatal(err)
			}
			return d
		}
		written := func(how, id string, d *model.Document, err error) {
			t.Helper()
			if err != nil {
				t.Fatalf("%s, %s: %v", name, how, err)
			}
			raw, err := os.ReadFile(fs.AbsPath(name, d.Path))
			if err != nil {
				t.Fatal(err)
			}
			if text := string(raw); strings.Contains(text, "hunter2") || !strings.Contains(text, "remote: "+clean+"\n") || d.FrontMatter.Links.Repo.Remote != clean {
				t.Errorf("%s, %s, wrote\n%s", name, how, text)
			}
		}
		d := made(`,"links":{"repo":{"remote":"` + address + `"}}`)
		written("create", d.ID(), d, nil)

		id := made("").ID()
		d, err := s.SetRepo(ctx, id, address, "", "")
		written("setRepo", id, d, err)

		id = made("").ID()
		d, err = s.PatchFrontMatter(ctx, id, map[string]any{"links": map[string]any{"repo": map[string]any{"remote": address}}}, false)
		written("patchFrontMatter", id, d, err)

		// One that is there from before goes with the next write.
		d.FrontMatter.Links.Repo.Remote = address
		if err := s.Store().Put(ctx, d); err != nil {
			t.Fatal(err)
		}
		d, err = s.SetPriority(ctx, id, "2")
		written("another write", id, d, err)

		d, err = s.SetRepo(ctx, id, "ssh://git@example.com/a.git", "", "")
		if err != nil || d.FrontMatter.Links.Repo.Remote != "ssh://git@example.com/a.git" {
			t.Errorf("%s, an ssh address: %v, %v", name, d, err)
		}
	}
}
