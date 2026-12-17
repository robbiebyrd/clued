package service

import (
	"context"
	"strings"

	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/kind"
	"github.com/robbiebyrd/clued/mind-palace/model"
	"github.com/robbiebyrd/clued/mind-palace/store"
)

// This file is how writes that did not go through a Service reach the
// palace's bus: the clued server's store transport (a remote client's PUT)
// and the GitHub docs sync write straight to the store, and tell the palace
// afterwards so every subscriber of the bus, the event bridge included,
// sees them as it sees a service write.

// PublishStored publishes a document the store now holds: <kind>.created
// when created, else <kind>.updated, with operation as the operation.
func (p *Palace) PublishStored(d *model.Document, created bool, operation string) {
	if p == nil || p.bus == nil || d == nil {
		return
	}
	action := events.ActionUpdated
	if created {
		action = events.ActionCreated
	}
	k, ok := kind.Get(d.Kind)
	if !ok {
		return
	}
	p.bus.Publish(events.Event{Type: k.Event(action), Kind: k.Name, ID: d.ID(), Document: d.Clone(), Operation: operation, At: p.timestamp()})
}

// PublishRemoved publishes the deletion of a document.
func (p *Palace) PublishRemoved(kindName, id, operation string) {
	if p == nil || p.bus == nil {
		return
	}
	k, ok := kind.Get(kindName)
	if !ok {
		return
	}
	p.bus.Publish(events.Event{Type: k.Event(events.ActionDeleted), Kind: k.Name, ID: id, Operation: operation, At: p.timestamp()})
}

// PublishTemplate publishes a template written (or, when deleted, removed).
func (p *Palace) PublishTemplate(kindName, id string, deleted bool, operation string) {
	if p == nil || p.bus == nil {
		return
	}
	k, ok := kind.Get(kindName)
	if !ok {
		return
	}
	typ := events.TemplateUpdated
	if deleted {
		typ = events.TemplateDeleted
	}
	p.bus.Publish(events.Event{Type: typ, Kind: k.Name, TemplateID: id, Operation: operation, At: p.timestamp()})
}

// PublishSynced publishes what a store.Sync did: <kind>.created for each
// copied document, <kind>.updated for each overwritten one, and
// template.updated for each synced template. The documents are read from
// src, the source the sync copied from.
func (p *Palace) PublishSynced(src store.Store, rep *store.SyncReport, operation string) {
	if p == nil || rep == nil {
		return
	}
	ctx := context.Background()
	for _, k := range kind.Names() {
		ks := rep.Documents[k]
		if ks == nil {
			continue
		}
		for _, group := range []struct {
			ids     []string
			created bool
		}{{ks.Copied, true}, {ks.Overwritten, false}} {
			for _, id := range group.ids {
				d, err := src.Get(ctx, k, id)
				if err != nil {
					continue
				}
				p.PublishStored(d, group.created, operation)
			}
		}
	}
	for _, t := range rep.Templates {
		k, id, ok := strings.Cut(t, "/")
		if ok {
			p.PublishTemplate(k, id, false, operation)
		}
	}
}
