package repocall

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
)

// What came from a folder goes by the settings of its repository, whatever those of the hook's
// own event are, and by the strictest ones where nothing will ever tell it.
func TestEachFolderHasTheSettingsOfItsRepository(t *testing.T) {
	shop, blog, plain := checkout(t, shopOrigin), checkout(t, blogOrigin), t.TempDir()
	m := newMachine(t, map[string]any{"redactPatterns": []string{"OWN"}})
	m.keeps(shopSlug, masks(shopSlug, "WORD"))
	m.answers[blogSlug] = masks(blogSlug, "OTHER") // asked for when the folder comes up
	p := m.hook(shop)
	for _, tc := range []struct{ name, folder, want string }{
		{"the event's own", shop, "OWN WORD"},
		{"no folder, before the other copy is known", "", "OWN WORD"},
		{"another repository", blog, "OWN OTHER"},
		{"another repository again", blog, "OWN OTHER"},
		{"no repository", plain, "OWN"},
		{"a folder that is gone", filepath.Join(plain, "gone"), "OWN WORD"},
		{"a masked folder", "/home/[REDACTED:pattern-1]/x", "OWN WORD"},
		{"a relative folder", "x", "OWN WORD"},
	} {
		if _, err := p.StoreFor(t.Context(), tc.folder); err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if cfg, err := p.ConfigFor(t.Context(), tc.folder); err != nil || patternsOf(cfg) != tc.want {
			t.Errorf("%s: patterns %q, %v; want %q", tc.name, patternsOf(cfg), err, tc.want)
		}
	}
	// One for blog, and one for the folder in no repository, which has the name of its project.
	if n := m.requests(); n != 2 || p.NothingMore() != nil {
		t.Errorf("%d requests, want one for each that had no answer; %v", n, p.NothingMore())
	}
}

// What cannot be told of one folder makes the data from there wait, and that of others not.
func TestTheDataOfOneFolderWaitsAlone(t *testing.T) {
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	m := newMachine(t, nil)
	m.keeps(shopSlug, nothing(shopSlug))
	m.damages("repositories/" + blogSlug + ".json")
	m.down = true
	p := m.hook(shop)
	for range 2 { // found once
		if _, err := p.StoreFor(t.Context(), blog); !errors.Is(err, ErrUntold) || strings.Contains(err.Error(), blog) {
			t.Errorf("err = %v, want ErrUntold without the folder", err)
		}
	}
	if p.LinksFor(t.Context(), blog) != nil {
		t.Error("links are looked for in what waits")
	}
	if _, err := p.StoreFor(t.Context(), shop); err != nil || p.NothingMore() != nil || p.HoldsBack() {
		t.Errorf("the event's own: %v, %v, holds back %v", err, p.NothingMore(), p.HoldsBack())
	}
}

// Once the login or the excluded folders are others than at the start of the call, nothing more
// of it goes out.
func TestNothingMoreGoesOutOnceTheCallIsOutOfDate(t *testing.T) {
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	for name, tc := range map[string]struct {
		changes func(m *machine)
		want    error
	}{
		"another login": {(*machine).swapLogin, ErrLoginChanged},
		"another excluded folder": {func(m *machine) {
			a := nothing(blogSlug)
			a.Settings["excludePaths"] = reposettings.Setting{Entries: []reposettings.Entry{{Value: "secrets", From: reposettings.FromProject}}}
			m.keeps(blogSlug, a.WithRevision())
		}, errFoldersMoved},
	} {
		t.Run(name, func(t *testing.T) {
			m := newMachine(t, nil)
			m.keeps(shopSlug, nothing(shopSlug))
			m.keeps(blogSlug, nothing(blogSlug))
			p := m.hook(shop)
			tc.changes(m)
			for _, folder := range []string{blog, shop} {
				if _, err := p.StoreFor(t.Context(), folder); !errors.Is(err, ErrUntold) || !errors.Is(err, tc.want) {
					t.Errorf("err = %v, want %v", err, tc.want)
				}
			}
			if !errors.Is(p.NothingMore(), tc.want) {
				t.Errorf("NothingMore = %v", p.NothingMore())
			}
		})
	}
}

// A command that loads the sessions of many folders stores those of which nothing tells the
// repository under the strictest settings, leaves out those that would wait, and says so.
func TestALoadLeavesOutWhatWouldWait(t *testing.T) {
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	const gone = "/gone/folder"
	m := newMachine(t, nil)
	m.keeps(shopSlug, masks(shopSlug, "CUSTOMER-[0-9]+"))
	p := m.call()
	if err := p.Settle(t.Context(), shop); err != nil {
		t.Fatal(err)
	}
	stores, refused := p.StoresByFolder()
	strict, err := stores(t.Context(), gone)
	if err != nil || refused() != nil {
		t.Fatal(err, refused())
	}
	m.damages("repositories/" + blogSlug + ".json") // each write looks anew
	m.down = true
	var untold settingsUntold
	event := session.Doc{"session_id": "s-1", "account_id": account, "cwd": gone, "event": "UserPromptSubmit", "prompt": "for CUSTOMER-123"}
	if err := strict.InsertHookEvent(t.Context(), event); !errors.As(err, &untold) || refused() == nil || !strings.Contains(refused().Error(), blogSlug+".json") {
		t.Errorf("with a copy that cannot be read: %v, refused: %v", err, refused())
	}
	remove(t, filepath.Join(m.folder(), "repositories", blogSlug+".json"))
	if err := strict.InsertHookEvent(t.Context(), event); err != nil {
		t.Errorf("once that is gone: %v", err)
	}
	kept, err := m.backing.HookEvents(t.Context(), session.HookEventQuery{AccountID: account, SessionID: "s-1"})
	if got := fmt.Sprint(kept.Events); err != nil || len(kept.Events) != 1 || !strings.Contains(got, "REDACTED") || strings.Contains(got, "CUSTOMER-123") {
		t.Errorf("stored: %s, %v; want it masked", got, err)
	}
	m.damages(reposettings.FoldersFile)
	if _, err := stores(t.Context(), blog); err == nil {
		t.Error("a folder whose settings cannot be told has a store")
	}
}

// Every method of a store that writes what a session holds looks up the settings of then,
// also one that is added later.
func TestEachWriteOfAStrictestStoreLooksUpTheSettings(t *testing.T) {
	untold := errors.New("untold")
	store := reflect.ValueOf(&strictestStore{now: func(context.Context) (session.Store, error) { return nil, untold }})
	methods, writes := reflect.TypeFor[session.Store](), 0
	for i := range methods.NumMethod() {
		m := methods.Method(i)
		if !slices.ContainsFunc([]string{"Upsert", "Insert", "Set", "Touch"}, func(verb string) bool { return strings.HasPrefix(m.Name, verb) }) {
			continue
		}
		writes++
		args := make([]reflect.Value, m.Type.NumIn())
		for i := range args {
			args[i] = reflect.Zero(m.Type.In(i))
		}
		func() {
			defer func() {
				if recover() != nil { // the store for reading, nil here, was asked
					t.Errorf("%s does not look them up", m.Name)
				}
			}()
			out := store.MethodByName(m.Name).Call(args)
			if err, _ := out[len(out)-1].Interface().(error); !errors.Is(err, untold) {
				t.Errorf("%s = %v, want the error of the look", m.Name, err)
			}
		}()
	}
	if writes < 10 {
		t.Errorf("%d writes, want those of the interface", writes)
	}
}
