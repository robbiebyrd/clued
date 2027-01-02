package wal

import (
	"maps"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

// FolderField is clued's own field of an event in the log that names no folder (cwd): the
// one that the agent ran the hook in. It is never stored.
const FolderField = "clued_folder"

// AsCalled is a waiting event as its call saw it: without FolderField, and with that as
// its cwd when it names none. Whoever asks what folder an event is from takes this; what
// is stored is the event without either.
func AsCalled(event session.Doc) session.Doc {
	folder, _ := event.String(FolderField)
	return From(event, folder)
}

// From is the event with folder as its cwd when it names none, and without FolderField.
// The event itself stays as it is.
func From(event session.Doc, folder string) session.Doc {
	_, kept := event[FolderField]
	cwd, _ := event.String("cwd")
	if !kept && (cwd != "" || folder == "") {
		return event
	}
	event = maps.Clone(event)
	delete(event, FolderField)
	if cwd == "" && folder != "" {
		event["cwd"] = folder
	}
	return event
}
