package memory

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
	"github.com/robbiebyrd/clued/mind-palace/session/summary"
)

// contentOff is the service of a repository that stores no content, over the same store, as
// the commands open it.
func contentOff(st session.Store, c *clock) *Service {
	return newService(Watch(&redact.Store{Store: st, MetadataOnly: true}, func(bool) {}), c)
}

// textOf is the text of the record id, and "none" without one.
func textOf(t *testing.T, st session.Store, id string) string {
	t.Helper()
	events, err := st.MemoryEvents(ctx, session.MemoryQuery{AccountID: account, IDs: []string{id}, IncludePrivate: true})
	must(t, err)
	if len(events) == 0 {
		return "none"
	}
	if len(events) != 1 {
		t.Errorf("%d records of %s, want one", len(events), id)
	}
	return noteOf(events[0]).Text
}

// kept reports whether the run says of these records, and no others, that they stay.
func kept(rep RunReport, ids ...string) bool {
	return slices.EqualFunc(rep.Skipped, ids, func(said, id string) bool { return strings.Contains(said, id+" has text and stays") })
}

// A record that has text is never replaced by one without.
func TestARunWithoutContentKeepsTheTextThatIsThere(t *testing.T) {
	const day, recent, note1, note2 = "memory-day//w/alpha/2026-10-13", "memory-recent//w/alpha", "session-summary/s1", "session-summary/s2"
	st := memsession.New()
	c := &clock{t: day1.AddDate(0, 0, 1)}
	eng := &fakeEngine{}
	addSession(t, st, account, "s1", project, "", day1)
	_, err := newService(st, c).Run(ctx, project, eng, "")
	must(t, err)
	before := map[string]string{}
	for _, id := range []string{day, recent, note1} {
		if before[id] = textOf(t, st, id); before[id] == "" || before[id] == "none" {
			t.Fatalf("%s = %q, want a text", id, before[id])
		}
	}

	// Another session of the day, and one of the next, change what the roll-ups are made from.
	addSession(t, st, account, "s2", project, "", day1.Add(2*time.Hour))
	addSession(t, st, account, "s3", project, "", day1.AddDate(0, 0, 1))
	c.set(day1.AddDate(0, 0, 2))
	calls := eng.count()
	rep, err := contentOff(st, c).Run(ctx, project, eng, "")
	must(t, err)
	for id, text := range before {
		if got := textOf(t, st, id); got != text {
			t.Errorf("%s = %q, want %q", id, got, text)
		}
	}
	for _, id := range []string{note2, "memory-day//w/alpha/2026-10-14"} {
		if got := textOf(t, st, id); got != "" {
			t.Errorf("the new %s = %q, want it without text", id, got)
		}
	}
	if !kept(rep, day, recent) || rep.Days != 1 || rep.Recent != 0 || rep.Notes != 2 {
		t.Errorf("report = %+v, want the day and the recent record kept, two notes and a day", rep)
	}
	if n := eng.count() - calls; n != 3 {
		t.Errorf("%d engine runs, want those for the two notes and the new day", n)
	}

	// The session of the first note goes on.
	must(t, st.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: account, ProjectPath: project, LastSeen: day1.Add(3 * time.Hour)}))
	rep, err = contentOff(st, c).RunSession(ctx, "s1", eng, "")
	must(t, err)
	if got := textOf(t, st, note1); got != before[note1] || !kept(rep, note1, day, recent) {
		t.Errorf("the note = %q, skipped %q, want %q", got, rep.Skipped, before[note1])
	}

	rep, err = newService(st, c).Run(ctx, project, eng, "")
	must(t, err)
	if got := textOf(t, st, day); got == before[day] || got == "" || !kept(rep) || rep.Days != 1 {
		t.Errorf("with content the day = %q, %+v, want it replaced", got, rep)
	}
}

// The note of a session takes the place of its checkpoint.
func TestACheckpointWithTextStaysWithoutContent(t *testing.T) {
	st := memsession.New()
	c := &clock{t: day1.Add(5 * time.Minute)}
	addSession(t, st, account, "s1", project, "", day1)
	must(t, newService(st, c).Checkpoint(ctx, "s1", summary.ExtractEngine{}, ""))
	text := textOf(t, st, "memory-checkpoint/s1")
	off := contentOff(st, c)
	if err := off.Checkpoint(ctx, "s1", summary.ExtractEngine{}, ""); !errors.Is(err, summary.ErrSkipped) || !strings.Contains(err.Error(), "memory-checkpoint/s1") {
		t.Errorf("another checkpoint: %v, want it skipped with the record's name", err)
	}
	rep, err := off.RunSession(ctx, "s1", summary.ExtractEngine{}, "")
	must(t, err)
	if got := textOf(t, st, "memory-checkpoint/s1"); got != text || text == "" || !kept(rep, "memory-checkpoint/s1") {
		t.Errorf("the checkpoint = %q, skipped %q, want %q", got, rep.Skipped, text)
	}
}

func TestAnEditWithoutContentLeavesTheText(t *testing.T) {
	st := memsession.New()
	c := &clock{t: day1}
	on, off := newService(st, c), contentOff(st, c)
	old, err := on.Remember(ctx, project, "note", "the first words", false)
	must(t, err)
	gone, err := on.Remember(ctx, project, "note", "to be forgotten", false)
	must(t, err)
	empty, err := off.Remember(ctx, project, "note", "never stored", false)
	must(t, err)
	if got := textOf(t, st, empty.ID); got != "" {
		t.Errorf("a new note = %q, want it without text", got)
	}
	md, err := off.EditMarkdown(ctx, project)
	must(t, err)
	edited := strings.NewReplacer("the first words", "other words", "to be forgotten", "").Replace(md)
	rep, err := off.ApplyMarkdown(ctx, project, edited)
	must(t, err)
	if got := textOf(t, st, old.ID); got != "the first words" || !slices.Equal(rep.Kept, []string{old.ID}) || len(rep.Changed) != 0 {
		t.Errorf("the note = %q, %+v, want it kept", got, rep)
	}
	if got := textOf(t, st, gone.ID); got != "none" { // what someone deletes goes
		t.Errorf("the emptied note = %q, want it gone", got)
	}
	md, err = on.EditMarkdown(ctx, project)
	must(t, err)
	_, err = on.ApplyMarkdown(ctx, project, strings.Replace(md, "the first words", "other words", 1))
	must(t, err)
	if got := textOf(t, st, old.ID); got != "other words" {
		t.Errorf("with content the note = %q, want the edit", got)
	}
}

// A note that never had text is not forgotten for being empty in an edit of another one.
func TestAnEditKeepsTheRecordsWithoutText(t *testing.T) {
	st := memsession.New()
	c := &clock{t: day1}
	on, off := newService(st, c), contentOff(st, c)
	changed, err := on.Remember(ctx, project, "note", "the first words", false)
	must(t, err)
	emptied, err := on.Remember(ctx, project, "note", "to be forgotten", false)
	must(t, err)
	bare, err := off.Remember(ctx, project, "note", "never stored", false)
	must(t, err)
	md, err := on.EditMarkdown(ctx, project)
	must(t, err)
	rep, err := on.ApplyMarkdown(ctx, project, strings.NewReplacer("the first words", "other words", "to be forgotten", "").Replace(md))
	must(t, err)
	if textOf(t, st, changed.ID) != "other words" || textOf(t, st, emptied.ID) != "none" || textOf(t, st, bare.ID) != "" {
		t.Errorf("the notes = %q, %q, %q; want the edit, none, and the one without text", textOf(t, st, changed.ID), textOf(t, st, emptied.ID), textOf(t, st, bare.ID))
	}
	if !slices.Equal(rep.Removed, []string{emptied.ID}) || !slices.Equal(rep.Changed, []string{changed.ID}) || rep.Unchanged != 1 {
		t.Errorf("the report = %+v", rep)
	}
	// Without its block it goes, as any other.
	md, err = on.EditMarkdown(ctx, project)
	must(t, err)
	before, _, _ := strings.Cut(md, "\n<!-- memory id=")
	rep, err = on.ApplyMarkdown(ctx, project, before)
	must(t, err)
	if textOf(t, st, bare.ID) != "none" || len(rep.Removed) != 2 {
		t.Errorf("without the blocks %+v, want both gone", rep)
	}
}

func TestThePinnedNoteAndAnImportKeepTheText(t *testing.T) {
	st := memsession.New()
	c := &clock{t: day1}
	on, off := newService(st, c), contentOff(st, c)
	pinned, err := on.Remember(ctx, project, "pinned", "version one", false)
	must(t, err)
	if _, err := off.Remember(ctx, project, "pinned", "version two", false); err == nil || !strings.Contains(err.Error(), pinned.ID) {
		t.Errorf("another pinned note: %v, want an error with the record's name", err)
	}
	other := memsession.New()
	_, err = newService(other, &clock{t: day1.Add(time.Hour)}).Remember(ctx, project, "pinned", "version three", false)
	must(t, err)
	var out bytes.Buffer
	must(t, newService(other, c).Export(ctx, &out, project))
	rep, err := off.Import(ctx, bytes.NewReader(out.Bytes()))
	must(t, err)
	if got := textOf(t, st, pinned.ID); got != "version one" || rep.Imported != 0 || !slices.Equal(rep.Kept, []string{pinned.ID}) {
		t.Errorf("the pinned note = %q, %+v, want it kept", got, rep)
	}
	rep, err = on.Import(ctx, &out)
	must(t, err)
	if got := textOf(t, st, pinned.ID); got != "version three" || rep.Imported != 1 {
		t.Errorf("with content the pinned note = %q, %+v, want the imported one", got, rep)
	}
}
