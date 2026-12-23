package mongosession_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/mongosession"
)

// TestViewIsReplacedWithoutTheRightToModifyIt: the readWrite role may not run
// collMod. The view is then created again; a collection of its name stays.
func TestViewIsReplacedWithoutTheRightToModifyIt(t *testing.T) {
	uri, dbName, client := testDB(t)
	ctx, db := context.Background(), client.Database(dbName)
	logs := &bytes.Buffer{}
	s := mongosession.New(session.Config{MongoURL: uri, DBName: dbName})
	s.Logger = slog.New(slog.NewTextHandler(logs, nil))
	t.Cleanup(func() { _ = s.Close(ctx) })
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.Connect(ctx))
	refused := func() error { return mongo.CommandError{Code: 13, Message: "not authorized"} }

	must(db.RunCommand(ctx, bson.D{{Key: "collMod", Value: "session_full"}, {Key: "viewOn", Value: "sessions"}, {Key: "pipeline", Value: bson.A{}}}).Err())
	must(mongosession.UpdateView(s, ctx, refused))
	views, err := db.ListCollectionSpecifications(ctx, bson.D{{Key: "name", Value: "session_full"}, {Key: "type", Value: "view"}})
	must(err)
	if len(views) != 1 {
		t.Fatalf("%d views, want 1", len(views))
	}
	var opts struct{ Pipeline []bson.Raw }
	must(bson.Unmarshal(views[0].Options, &opts))
	if len(opts.Pipeline) != 4 {
		t.Errorf("the view has %d stages, want 4", len(opts.Pipeline))
	}

	full := db.Collection("session_full")
	must(full.Drop(ctx))
	_, err = full.InsertOne(ctx, bson.D{{Key: "kept", Value: true}})
	must(err)
	must(mongosession.UpdateView(s, ctx, refused))
	if n, err := full.CountDocuments(ctx, bson.D{}); err != nil || n != 1 {
		t.Errorf("the collection holds %d documents (%v), want its 1", n, err)
	}

	other := errors.New("no connection")
	if err := mongosession.UpdateView(s, ctx, func() error { return other }); !errors.Is(err, other) {
		t.Errorf("another error became %v", err)
	}
	if logs.Len() != 0 {
		t.Errorf("log = %s", logs)
	}
}
