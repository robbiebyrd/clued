package clientcfg

import (
	"path/filepath"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/config"
	"github.com/robbiebyrd/clued/mind-palace/session"
)

const testSession = "352f2a42-91c8-4af2-a448-4a4af0bcfac6"

// elsewhere is a remote nobody can be asked about: its visibility is unknown.
const elsewhere = "https://git.example.com/acme/thing.git"

// creditedIn opens the client from dir with the documents under docs.
func creditedIn(t *testing.T, dir, docs, sessionIDs string, sc session.Config) *Opened {
	t.Helper()
	cfg := config.Default()
	cfg.SessionIDs = sessionIDs
	cfg.Plans.Dir = filepath.Join(docs, "docs", "plans")
	cfg.Stories.Dir = filepath.Join(docs, "docs", "stories")
	cfg.Remote.Project = "team/thing"
	o, err := Open(ctx, dir, cfg, sc, Options{Probe: true, StateDir: t.TempDir(), VisibilityDir: t.TempDir(), Session: testSession})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = o.Close() })
	return o
}

// The repository that decides is the one the files are committed to, which
// need not be the working directory's.
func TestSessionIDsFollowTheFilesRepository(t *testing.T) {
	remote, alone := gitRepo(t, elsewhere), gitRepo(t, "")
	for _, tc := range []struct {
		dir, docs string
		want      int
	}{{remote, alone, 1}, {alone, remote, 0}} {
		o := creditedIn(t, tc.dir, tc.docs, "", session.Config{})
		d, err := o.Palace.Plans().Create(ctx, planInput(t), "")
		if err != nil {
			t.Fatal(err)
		}
		if len(d.FrontMatter.Sessions) != tc.want {
			t.Errorf("files in %s: sessions = %v, want %d", tc.docs, d.FrontMatter.Sessions, tc.want)
		}
	}
}

// The server's copy is the file's copy: the setting decides for both, also
// when the server is the primary store.
func TestSessionIDsOnAServerMatchTheFile(t *testing.T) {
	for _, workspaces := range []string{`{"workspaces":[]}`, `{"workspaces":[{"id":"w1","projects":["team__thing"]}]}`} {
		for setting, want := range map[string]int{config.SessionIDsAuto: 0, config.SessionIDsAlways: 1} {
			s := newSharedServer(t, workspaces)
			root := gitRepo(t, elsewhere)
			o := creditedIn(t, root, root, setting, session.Config{ServerURL: s.srv.URL, ServerToken: "tok"})
			d, err := o.Palace.Plans().Create(ctx, planInput(t), "")
			if err != nil {
				t.Fatal(err)
			}
			if len(o.Store.Stores()) != 2 {
				t.Fatalf("%d stores, want the files and the server", len(o.Store.Stores()))
			}
			for _, st := range o.Store.Stores() {
				got, err := st.Get(ctx, "plan", d.ID())
				if err != nil || len(got.FrontMatter.Sessions) != want {
					t.Errorf("%s, %s: sessions = %+v (%v), want %d", setting, st.Name(), got, err, want)
				}
			}
		}
	}
}
