// Package mongosession is the MongoDB session.Store. Collection names, the
// index set and the session_full view match the clued Node daemon so both
// can share one database.
package mongosession

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/robbiebyrd/clued/mind-palace/server/projects"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/record"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/value"
	"github.com/robbiebyrd/clued/mind-palace/session/gitinfo"
)

const (
	sessions        = "sessions"
	hookEvents      = "hook_events"
	transcriptLines = "transcript_lines"
	subagentLines   = "subagent_lines"
	blobs           = "blobs"
	otelEvents      = "otel_events"
	sessionFull     = "session_full"

	maxSessions = 500

	// namespaceExists is the server error code for creating a collection that exists.
	namespaceExists = 48
	// unauthorized is the server error code for a command the user has no right to.
	unauthorized = 13
	// objectTooLarge and updateTooLarge are the server error codes for a
	// document above maxDocument; the second is for an update that would make
	// one only just above it.
	objectTooLarge = 10334
	updateTooLarge = 17419

	// The codes for a document that is nested too deep, and, before MongoDB
	// 5.0, for one with a key such as "$ref" or "$schema".
	nestedTooDeep = 15
	dollarKey     = 52
	invalidDBRef  = 55

	// maxDocument is the largest document MongoDB stores, in bytes, and
	// maxDepth how many documents and arrays it can have in one another, the
	// document itself included.
	maxDocument = session.MaxDocument
	maxDepth    = 180
)

// Store is a MongoDB-backed session.Store. Connect must be called before use.
type Store struct {
	// Logger receives index warnings; nil means slog.Default().
	Logger *slog.Logger

	url       string
	dbName    string
	retention int
	failFast  bool
	// restamp is WithRestamp's.
	restamp bool
	client  *mongo.Client
	db      *mongo.Database
}

var _ session.Store = (*Store)(nil)

// Option changes what a store does from New's defaults.
type Option func(*Store)

// WithRestamp makes the store one person's: an upsert matches a document
// whatever account it is stored under and stamps it with the writer's, so a
// session begun before the account was known ("unknown"), or under an
// earlier login, follows its owner. Only a store whose every writer is the
// same person may use it (the local daemon and the local commands). Without
// it an upsert never changes a document stored under another account, or
// under none.
func WithRestamp() Option { return func(s *Store) { s.restamp = true } }

// New prepares a store for cfg.MongoURL and cfg.DBName, keeping documents
// cfg.RetentionDays days when it is positive; the connection is made by
// Connect.
func New(cfg session.Config, opts ...Option) *Store {
	s := &Store{url: cfg.MongoURL, dbName: cfg.DBName, retention: cfg.RetentionDays, failFast: cfg.MongoFailFast}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// retentionIndex names the TTL index of each collection.
const retentionIndex = "retention_ttl"

// retentionFields are the times the TTL indexes expire documents by.
var retentionFields = []struct{ collection, field string }{
	{sessions, "last_seen"}, {hookEvents, "created_at"}, {transcriptLines, "created_at"},
	{subagentLines, "created_at"}, {blobs, "created_at"}, {otelEvents, "created_at"},
}

// applyRetention creates the TTL indexes for the retention days, changes
// their expiry when it moved, or drops them when retention is off.
func (s *Store) applyRetention(ctx context.Context) {
	for _, r := range retentionFields {
		ix := s.db.Collection(r.collection).Indexes()
		if s.retention <= 0 {
			_ = ix.DropOne(ctx, retentionIndex) // absent: nothing to drop
			continue
		}
		secs := int32(min(s.retention, 20000) * 86400)
		model := mongo.IndexModel{Keys: key(r.field, 1), Options: options.Index().SetName(retentionIndex).SetExpireAfterSeconds(secs)}
		if _, err := ix.CreateOne(ctx, model); err == nil {
			continue
		}
		err := s.db.RunCommand(ctx, key("collMod", r.collection, "index", key("name", retentionIndex, "expireAfterSeconds", secs))).Err()
		if err != nil {
			s.logger().Warn("clued: retention index", "collection", r.collection, "error", err)
		}
	}
}

func (s *Store) logger() *slog.Logger {
	if s.Logger != nil {
		return s.Logger
	}
	return slog.Default()
}

type index struct {
	collection string
	keys       bson.D
	unique     bool
}

func key(fields ...any) bson.D {
	d := make(bson.D, 0, len(fields)/2)
	for i := 0; i < len(fields); i += 2 {
		d = append(d, bson.E{Key: fields[i].(string), Value: fields[i+1]})
	}
	return d
}

// oldFileTrackerIndex is the generated name of the index on the removed
// file-tracker enricher's file_path.
const oldFileTrackerIndex = "account_id_1_enrichments.file-tracker.file_path_1"

var indexes = []index{
	{sessions, key("session_id", 1), true},
	{sessions, key("git_origin", 1), false},
	{hookEvents, key("session_id", 1), false},
	{hookEvents, key("created_at", -1), false},
	{transcriptLines, key("session_id", 1, "seq", 1), true},
	{sessions, key("account_id", 1, "last_seen", -1), false},
	{sessions, key("account_id", 1, "git_origin", 1), false},
	{sessions, key("account_id", 1, "project_slug", 1, "last_seen", -1), false},
	{sessions, key("account_id", 1, "git_origin", 1, "git_branch", 1), false},
	{hookEvents, key("account_id", 1, "session_id", 1, "created_at", -1), false},
	{transcriptLines, key("account_id", 1, "session_id", 1, "seq", 1), false},
	{subagentLines, key("session_id", 1, "subagent_id", 1, "seq", 1), true},
	{subagentLines, key("account_id", 1, "session_id", 1, "subagent_id", 1, "seq", 1), false},
	{blobs, key("session_id", 1, "blob_type", 1, "name", 1), true},
	{blobs, key("account_id", 1, "session_id", 1, "blob_type", 1), false},
	{hookEvents, key("account_id", 1, "memory.project", 1, "memory.kind", 1, "created_at", 1), false},
	{hookEvents, key("account_id", 1, "memory.id", 1), false},
	{transcriptLines, key("account_id", 1, "enrichments.error-flag.is_error", 1, "created_at", -1), false},
	{transcriptLines, key("account_id", 1, "enrichments.usage.day", 1), false},
	{transcriptLines, key("account_id", 1, "enrichments.embedding.model", 1, "created_at", 1), false},
	{transcriptLines, key("account_id", 1, "created_at", 1), false},
	{hookEvents, key("account_id", 1, "hook_event_name", 1, "created_at", 1), false},
	{otelEvents, key("account_id", 1, "session_id", 1, "name", 1, "sequence", 1, "timestamp", 1), true},
	{otelEvents, key("account_id", 1, "session_id", 1, "timestamp", -1), false},
	{otelEvents, key("account_id", 1, "timestamp", 1), false},
	// The agent_event fill scans {"agent_event.v": null} by _id; a partial
	// index cannot say "field missing", a null equality on this one does.
	{hookEvents, key("agent_event.v", 1, "_id", 1), false},
	{hookEvents, key("account_id", 1, "agent_event.kind", 1, "created_at", 1), false},
	{hookEvents, key("account_id", 1, "agent_event.tool.files.path", 1), false},
	// BashEvents sorts by created_at desc, then _id: the last key lets the
	// index serve that sort.
	{hookEvents, key("account_id", 1, "agent_event.tool.kind", 1, "created_at", -1, "_id", 1), false},
}

// partialIndexes are unique indexes limited to the documents matching a
// filter: one MemorySaved event per account and record hash.
var partialIndexes = []struct {
	collection    string
	keys, partial bson.D
}{
	{hookEvents, key("account_id", 1, "memory.hash", 1), key("memory.hash", key("$type", "string"))},
}

// joinLookup joins a sub-collection onto a session by session_id.
func joinLookup(from string, sort bson.D, unset ...string) bson.D {
	return key("$lookup", key(
		"from", from,
		"let", key("sid", "$session_id"),
		"pipeline", bson.A{
			key("$match", key("$expr", key("$eq", bson.A{"$session_id", "$$sid"}))),
			key("$sort", sort),
			key("$unset", unset),
		},
		"as", from,
	))
}

var strippedLineFields = append([]string{"_id", "session_id", "account_id", "host"}, hiddenLineFields...)

// Joins every sub-collection of a session into one document. Blob content is
// excluded to avoid multi-MB payloads; session_id / account_id / host are
// stripped from the sub-arrays because the parent already carries them, and
// the hidden fields of a line as in every read of whole lines.
var sessionFullPipeline = bson.A{
	joinLookup(transcriptLines, key("seq", 1), strippedLineFields...),
	joinLookup(subagentLines, key("subagent_id", 1, "seq", 1), strippedLineFields...),
	joinLookup(blobs, key("blob_type", 1, "name", 1), "_id", "session_id", "account_id", "content"),
	joinLookup(hookEvents, key("created_at", 1), "_id", "session_id", "account_id"),
}

// Connect connects, pings, creates the indexes and creates or updates the
// session_full view. Index failures (for example an older non-unique index)
// are logged as warnings because queries still work. Calling it again
// re-applies the indexes and the view pipeline.
func (s *Store) Connect(ctx context.Context) error {
	if s.client == nil {
		opts := options.Client().ApplyURI(s.url)
		pingCtx, giveUp := context.WithCancelCause(ctx)
		defer giveUp(nil)
		if s.failFast {
			opts.SetDialer(&refusalDialer{hosts: len(opts.Hosts), giveUp: giveUp, refused: map[string]bool{}})
		}
		client, err := mongo.Connect(opts)
		if err != nil {
			return err
		}
		if err := client.Ping(pingCtx, nil); err != nil {
			_ = client.Disconnect(pingCtx)
			var refused *refusedError
			if errors.As(context.Cause(pingCtx), &refused) {
				return refused
			}
			return err
		}
		s.client, s.db = client, client.Database(s.dbName)
	}

	// The index of the removed file-tracker enricher; absent: nothing to drop.
	_ = s.db.Collection(hookEvents).Indexes().DropOne(ctx, oldFileTrackerIndex)

	for _, ix := range indexes {
		model := mongo.IndexModel{Keys: ix.keys}
		if ix.unique {
			model.Options = options.Index().SetUnique(true)
		}
		if _, err := s.db.Collection(ix.collection).Indexes().CreateOne(ctx, model); err != nil {
			s.logger().Warn("clued: index warning", "collection", ix.collection, "keys", fmt.Sprint(ix.keys), "error", err)
		}
	}
	// The one text index of transcript_lines; its account_id prefix
	// scopes every search to an account, which $text then requires.
	textIndex := mongo.IndexModel{Keys: key("account_id", 1, "enrichments.search-text", "text"),
		Options: options.Index().SetName("transcript_text").SetDefaultLanguage("none")}
	if _, err := s.db.Collection(transcriptLines).Indexes().CreateOne(ctx, textIndex); err != nil {
		s.logger().Warn("clued: index warning", "collection", transcriptLines, "keys", "text", "error", err)
	}
	for _, ix := range partialIndexes {
		model := mongo.IndexModel{Keys: ix.keys, Options: options.Index().SetUnique(true).SetPartialFilterExpression(ix.partial)}
		if _, err := s.db.Collection(ix.collection).Indexes().CreateOne(ctx, model); err != nil {
			s.logger().Warn("clued: index warning", "collection", ix.collection, "keys", fmt.Sprint(ix.keys), "error", err)
		}
	}

	s.applyRetention(ctx)

	err := s.db.CreateView(ctx, sessionFull, sessions, sessionFullPipeline)
	if hasCode(err, namespaceExists) {
		err = s.updateView(ctx, func() error {
			return s.db.RunCommand(ctx, key("collMod", sessionFull, "viewOn", sessions, "pipeline", sessionFullPipeline)).Err()
		})
	}
	return err
}

// originWithLogin selects the sessions whose git_origin gitinfo.WithoutLogin
// may change: strings (an array that holds one is not) with an address in them,
// but not an ssh address with only a user name.
var originWithLogin = key("git_origin", key(
	"$regex", `://.*[@?#]`,
	"$not", key("$type", "array"),
	"$nin", bson.A{bson.Regex{Pattern: `^[a-z0-9+.-]*ssh[a-z0-9+.-]*://[^:/?#@]*@[^?#@]*$`, Options: "i"}},
))

// CleanOrigins takes the login out of each git_origin that an earlier version
// stored with one, and out of the project_slug where that is what the earlier
// version made of the address. It is for a start: the daemon and `server run`
// call it in the background. A record that MongoDB refuses to change is passed
// over and counted in the error, which never holds an address.
func (s *Store) CleanOrigins(ctx context.Context) error {
	col := s.db.Collection(sessions)
	groups, err := col.Aggregate(ctx, bson.A{
		key("$match", originWithLogin),
		key("$group", key("_id", "$git_origin")),
	}, options.Aggregate().SetAllowDiskUse(true))
	if err != nil {
		return withoutValues(err)
	}
	defer groups.Close(ctx)
	kept, why := 0, error(nil)
	for groups.Next(ctx) {
		origin, ok := groups.Current.Lookup("_id").StringValueOK()
		clean := gitinfo.WithoutLogin(origin)
		if !ok || clean == origin {
			continue
		}
		of, change := key("git_origin", key("$eq", origin, "$not", key("$type", "array"))), cleanOrigin(origin, clean)
		_, err := col.UpdateMany(ctx, of, change)
		if refused(err) {
			// It stopped at that record: the rest one by one.
			var n int
			n, err = updateEach(ctx, col, of, change)
			if kept += n; refused(err) {
				why, err = err, nil
			}
		}
		if err != nil {
			return withoutValues(err)
		}
	}
	if err := groups.Err(); err != nil {
		return withoutValues(err)
	}
	if kept > 0 {
		return fmt.Errorf("%d records not changed: %w", kept, withoutValues(why))
	}
	return nil
}

// cleanOrigin is the update that puts clean in the place of origin.
func cleanOrigin(origin, clean string) mongo.Pipeline {
	set := key("git_origin", key("$literal", clean))
	before, now := projects.SlugWithLogin(origin), projects.Slug(clean)
	if before != "" && before != now {
		var slug any = "$$REMOVE"
		if now != "" {
			slug = key("$literal", now)
		}
		set = append(set, bson.E{Key: "project_slug", Value: key("$cond", bson.A{
			key("$eq", bson.A{"$project_slug", key("$literal", before)}), slug, "$project_slug"})})
	}
	return mongo.Pipeline{key("$set", set)}
}

// updateEach makes change to each document that filter selects. It passes over
// one that MongoDB refuses to change and returns how many those are, with the
// error of the last; any other error ends it.
func updateEach(ctx context.Context, col *mongo.Collection, filter bson.D, change mongo.Pipeline) (kept int, why error) {
	docs, err := col.Find(ctx, filter, options.Find().SetProjection(key("_id", 1)))
	if err != nil {
		return 0, err
	}
	defer docs.Close(ctx)
	for docs.Next(ctx) {
		_, err := col.UpdateOne(ctx, append(key("_id", docs.Current.Lookup("_id")), filter...), change)
		switch {
		case refused(err):
			kept, why = kept+1, err
		case err != nil:
			return kept, err
		}
	}
	if err := docs.Err(); err != nil {
		return kept, err
	}
	return kept, why
}

// refused reports that MongoDB took the command and would not change one of
// its documents.
func refused(err error) bool {
	var we mongo.WriteException
	return errors.As(err, &we) && len(we.WriteErrors) > 0
}

// withoutValues is err without MongoDB's message, which can quote a document.
func withoutValues(err error) error {
	if codes := mongo.ErrorCodes(err); len(codes) > 0 {
		return fmt.Errorf("MongoDB error %v", codes)
	}
	return err
}

// updateView gives an existing session_full view this version's pipeline.
// modify does it in one command, which the readWrite role does not allow; the
// view is then dropped and created again, which that role does. Nothing in
// clued reads the view, so a user who may do neither keeps the old one.
func (s *Store) updateView(ctx context.Context, modify func() error) error {
	err := modify()
	if !hasCode(err, unauthorized) {
		return err
	}
	// Only ever drop a view: a collection of this name would hold data.
	views, err := s.db.ListCollectionNames(ctx, key("name", sessionFull, "type", "view"))
	if err == nil && len(views) == 1 {
		err = s.db.Collection(sessionFull).Drop(ctx)
	}
	if err == nil {
		err = s.db.CreateView(ctx, sessionFull, sessions, sessionFullPipeline)
	}
	if err != nil && !hasCode(err, namespaceExists) { // exists: another process was faster
		s.logger().Warn("clued: the session_full view keeps its old pipeline", "error", err)
	}
	return nil
}

func hasCode(err error, code int32) bool {
	var cmdErr mongo.CommandError
	return errors.As(err, &cmdErr) && cmdErr.Code == code
}

// Close disconnects from MongoDB.
func (s *Store) Close(ctx context.Context) error {
	if s.client == nil {
		return nil
	}
	client := s.client
	s.client, s.db = nil, nil
	return client.Disconnect(ctx)
}

// --- shaping ---

// normalize converts driver types to plain Go: documents to map[string]any,
// arrays to []any and datetimes to time.Time. ObjectIDs are left as they are.
func normalize(v any) any {
	switch x := v.(type) {
	case bson.D:
		return normalizeDoc(x)
	case bson.M:
		return normalizeMap(x)
	case map[string]any:
		return normalizeMap(x)
	case bson.A:
		return normalizeList(x)
	case []any:
		return normalizeList(x)
	case bson.DateTime:
		return x.Time().UTC()
	}
	return v
}

func normalizeMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, e := range m {
		out[k] = normalize(e)
	}
	return out
}

func normalizeDoc(d bson.D) map[string]any {
	out := make(map[string]any, len(d))
	for _, e := range d {
		out[e.Key] = normalize(e.Value)
	}
	return out
}

func normalizeList(l []any) []any {
	out := make([]any, len(l))
	for i, e := range l {
		out[i] = normalize(e)
	}
	return out
}

func toDocs(raw []bson.D) []session.Doc {
	out := make([]session.Doc, len(raw))
	for i, d := range raw {
		out[i] = normalizeDoc(d)
	}
	return out
}

// regexFilter matches case-insensitively; the pattern is validated first so
// a bad one is rejected here rather than by the server.
func regexFilter(pattern string) (bson.D, error) {
	if _, err := regexp.Compile(pattern); err != nil {
		return nil, err
	}
	return key("$regex", pattern, "$options", "i"), nil
}

// objectID accepts an ObjectID or its hex form; anything else is used as is.
func objectID(id any) any {
	if hex, ok := id.(string); ok {
		if oid, err := bson.ObjectIDFromHex(hex); err == nil {
			return oid
		}
	}
	return id
}

// --- queries ---

func (s *Store) coll(name string) *mongo.Collection { return s.db.Collection(name) }

// DeleteAccount deletes the account's documents from every collection the
// store writes (session_full is a view over them).
func (s *Store) DeleteAccount(ctx context.Context, accountID string) (int64, error) {
	if accountID == "" {
		return 0, session.ErrNoAccount
	}
	var n int64
	for _, name := range []string{hookEvents, transcriptLines, subagentLines, blobs, otelEvents, sessions} {
		res, err := s.coll(name).DeleteMany(ctx, bson.M{"account_id": accountID})
		if err != nil {
			return n, fmt.Errorf("delete account from %s: %w", name, err)
		}
		n += res.DeletedCount
	}
	return n, nil
}

// DeleteSessions deletes the sessions the query selects with their
// documents, oldest last_seen first under a limit, and orphaned captures
// when asked.
func (s *Store) DeleteSessions(ctx context.Context, q session.ForgetQuery) (session.Forgotten, error) {
	out := session.Forgotten{Sessions: []string{}}
	if q.AccountID == "" {
		return out, session.ErrNoAccount
	}
	if q.Empty() {
		return out, nil
	}
	ids := q.SessionIDs
	if q.ProjectPathRe != "" || !q.Before.IsZero() {
		filter := key("account_id", q.AccountID)
		if len(q.SessionIDs) > 0 {
			filter = append(filter, bson.E{Key: "session_id", Value: key("$in", q.SessionIDs)})
		}
		if q.ProjectPathRe != "" {
			re, err := regexFilter(q.ProjectPathRe)
			if err != nil {
				return out, err
			}
			filter = append(filter, bson.E{Key: "project_path", Value: re})
		}
		if !q.Before.IsZero() {
			filter = append(filter, bson.E{Key: "last_seen", Value: key("$lt", q.Before)})
		}
		limit := 0
		if q.Limit > 0 {
			limit = q.Limit + 1
		}
		docs, err := s.find(ctx, sessions, filter, key("_id", 0, "session_id", 1), key("last_seen", 1, "_id", 1), 0, limit)
		if err != nil {
			return out, err
		}
		if q.Limit > 0 && len(docs) > q.Limit {
			docs, out.More = docs[:q.Limit], true
		}
		ids = make([]string, 0, len(docs))
		for _, d := range docs {
			if sid, _ := d.String("session_id"); sid != "" {
				ids = append(ids, sid)
			}
		}
		if q.Orphans && q.ProjectPathRe == "" {
			orphans, more, err := s.orphans(ctx, q)
			if err != nil {
				return out, err
			}
			ids = append(ids, orphans...)
			out.More = out.More || more
		}
	}
	ids = uniqueSorted(ids)
	if len(ids) == 0 {
		return out, nil
	}
	for _, name := range []string{hookEvents, transcriptLines, subagentLines, blobs, otelEvents, sessions} {
		res, err := s.coll(name).DeleteMany(ctx, key("account_id", q.AccountID, "session_id", key("$in", ids)))
		if err != nil {
			return out, fmt.Errorf("forget sessions in %s: %w", name, err)
		}
		out.Documents += res.DeletedCount
	}
	out.Sessions = ids
	return out, nil
}

// orphans returns, per capture collection, up to q.Limit session ids (all
// with no limit) of the account's documents created before q.Before
// (timestamp for OpenTelemetry events) whose session has no record in the
// account, oldest first; only of q.SessionIDs when given. It reports
// whether a collection held more.
func (s *Store) orphans(ctx context.Context, q session.ForgetQuery) ([]string, bool, error) {
	var ids []string
	more := false
	for _, col := range []string{hookEvents, transcriptLines, subagentLines, blobs, otelEvents} {
		field := "created_at"
		if col == otelEvents {
			field = "timestamp"
		}
		sid := key("$type", "string", "$ne", "")
		if len(q.SessionIDs) > 0 {
			sid = append(sid, bson.E{Key: "$in", Value: q.SessionIDs})
		}
		pipeline := bson.A{
			key("$match", key("account_id", q.AccountID, field, key("$lt", q.Before), "session_id", sid)),
			key("$group", key("_id", "$session_id", "first", key("$min", "$"+field))),
			key("$lookup", key("from", sessions, "let", key("sid", "$_id"), "as", "record", "pipeline", bson.A{
				key("$match", key("account_id", q.AccountID, "$expr", key("$eq", bson.A{"$session_id", "$$sid"}))),
				key("$limit", 1),
				key("$project", key("_id", 1)),
			})),
			key("$match", key("record", key("$size", 0))),
			key("$sort", key("first", 1, "_id", 1)),
		}
		if q.Limit > 0 {
			pipeline = append(pipeline, key("$limit", q.Limit+1))
		}
		pipeline = append(pipeline, key("$project", key("_id", 1)))
		cur, err := s.coll(col).Aggregate(ctx, pipeline)
		if err != nil {
			return nil, false, fmt.Errorf("find orphans in %s: %w", col, err)
		}
		var rows []struct {
			ID string `bson:"_id"`
		}
		if err := cur.All(ctx, &rows); err != nil {
			return nil, false, fmt.Errorf("find orphans in %s: %w", col, err)
		}
		if q.Limit > 0 && len(rows) > q.Limit {
			rows, more = rows[:q.Limit], true
		}
		for _, r := range rows {
			ids = append(ids, r.ID)
		}
	}
	return ids, more, nil
}

// uniqueSorted sorts the ids and drops repeats.
func uniqueSorted(ids []string) []string {
	out := append([]string(nil), ids...)
	sort.Strings(out)
	n := 0
	for i, id := range out {
		if i == 0 || id != out[n-1] {
			out[n] = id
			n++
		}
	}
	return out[:n]
}

// PurgeContent deletes the selected sessions' lines and blobs and strips
// their hook events with an update pipeline that does what
// session.WithoutContent does, matching only events that still carry
// content (so a second run modifies nothing).
func (s *Store) PurgeContent(ctx context.Context, accountID string, sessionIDs []string) (session.ContentPurged, error) {
	var out session.ContentPurged
	if accountID == "" {
		return out, session.ErrNoAccount
	}
	scope := key("account_id", accountID)
	if len(sessionIDs) > 0 {
		scope = append(scope, bson.E{Key: "session_id", Value: key("$in", sessionIDs)})
	}
	for _, name := range []string{transcriptLines, subagentLines, blobs} {
		res, err := s.coll(name).DeleteMany(ctx, scope)
		if err != nil {
			return out, fmt.Errorf("purge content in %s: %w", name, err)
		}
		out.Deleted += res.DeletedCount
	}
	typeOf := func(path string) bson.D { return key("$type", path) }
	isObject := func(path string) bson.D { return key("$eq", bson.A{typeOf(path), "object"}) }
	present := func(path string) bson.D { return key("$ne", bson.A{typeOf(path), "missing"}) }
	// tool_input carries content unless it is an object holding file_path alone.
	toolInputContent := key("$cond", bson.A{
		isObject("$tool_input"),
		key("$gt", bson.A{key("$size", key("$filter", key(
			"input", key("$objectToArray", "$tool_input"),
			"cond", key("$ne", bson.A{"$$this.k", "file_path"}),
		))), 0}),
		present("$tool_input"),
	})
	carries := bson.A{
		key("$expr", toolInputContent),
		key("memory.text", key("$exists", true, "$ne", "")),
		key("agent_event.tool.command", key("$exists", true)),
	}
	unset := bson.A{"agent_event.tool.command"}
	for _, f := range session.HookContentFields {
		carries = append(carries, key(f, key("$exists", true)))
		unset = append(unset, f)
	}
	for _, e := range session.HookContentEnrichments {
		carries = append(carries, key("enrichments."+e, key("$exists", true)))
		unset = append(unset, "enrichments."+e)
	}
	filter := append(append(bson.D{}, scope...), bson.E{Key: "$or", Value: carries})
	pipeline := bson.A{
		key("$set", key(
			"tool_input", key("$cond", bson.A{
				key("$and", bson.A{isObject("$tool_input"), present("$tool_input.file_path")}),
				key("file_path", "$tool_input.file_path"),
				"$$REMOVE",
			}),
			"memory", key("$cond", bson.A{
				key("$and", bson.A{isObject("$memory"), present("$memory.text")}),
				key("$mergeObjects", bson.A{"$memory", key("text", "")}),
				"$memory",
			}),
		)),
		key("$unset", unset),
	}
	res, err := s.coll(hookEvents).UpdateMany(ctx, filter, pipeline)
	if err != nil {
		return out, fmt.Errorf("purge content of hook events: %w", err)
	}
	out.Stripped = res.ModifiedCount
	titled, unsetTitle := bson.A{}, bson.D{}
	for _, f := range session.SessionContentFields {
		titled = append(titled, key(f, key("$exists", true)))
		unsetTitle = append(unsetTitle, bson.E{Key: f, Value: ""})
	}
	filter = append(append(bson.D{}, scope...), bson.E{Key: "$or", Value: titled})
	res, err = s.coll(sessions).UpdateMany(ctx, filter, key("$unset", unsetTitle))
	if err != nil {
		return out, fmt.Errorf("purge content of sessions: %w", err)
	}
	out.Sessions = res.ModifiedCount
	return out, nil
}

// find runs a query and returns the documents; a limit of zero or less means no limit.
func (s *Store) find(ctx context.Context, col string, filter bson.D, projection, sort bson.D, skip, limit int) ([]session.Doc, error) {
	opts := options.Find()
	if projection != nil {
		opts.SetProjection(projection)
	}
	if sort != nil {
		opts.SetSort(sort)
	}
	if skip > 0 {
		opts.SetSkip(int64(skip))
	}
	if limit > 0 {
		opts.SetLimit(int64(limit))
	}
	cur, err := s.coll(col).Find(ctx, filter, opts)
	if err != nil {
		return nil, err
	}
	var raw []bson.D
	if err := cur.All(ctx, &raw); err != nil {
		return nil, err
	}
	return toDocs(raw), nil
}

// mine narrows the filter of a write to the writing account's document,
// unless the store restamps. Where another account holds the key of an
// upsert nothing matches, the insert follows and the unique index refuses it, so
// whose document it is and the write are one atomic step.
func (s *Store) mine(filter bson.D, accountID string) bson.D {
	if s.restamp {
		return filter
	}
	return append(filter, bson.E{Key: "account_id", Value: accountOrNone(accountID)})
}

// upsert is one of bulkUpsert.
func (s *Store) upsert(ctx context.Context, col string, ref session.SessionRef, filter, set, onInsert bson.D) error {
	return s.bulkUpsert(ctx, col, []session.SessionRef{ref}, []mongo.WriteModel{upsertModel(s.mine(filter, ref.AccountID), key("$set", set, "$setOnInsert", onInsert))})
}

func upsertModel(filter, update any) mongo.WriteModel {
	return mongo.NewUpdateOneModel().SetFilter(filter).SetUpdate(update).SetUpsert(true)
}

// bulkUpsert makes the upserts in one unordered write; refs[i] names the
// account and session of models[i]. An upsert is left out and logged, and is
// no error, so the caller does not send it again, when
//   - the session's record is another account's (heldSessions): a line or
//     blob its owner has not written yet would take the key from the owner; or
//   - another account's document holds the key: the unique index refuses the
//     insert.
//
// A refused upsert is tried once more first: it may have lost the insert to
// another write of the same account, whose document it then matches (MongoDB
// retries that itself only when the filter is the unique key alone). The
// other upserts are stored either way.
func (s *Store) bulkUpsert(ctx context.Context, col string, refs []session.SessionRef, models []mongo.WriteModel) error {
	write := func(models []mongo.WriteModel) error {
		_, err := s.coll(col).BulkWrite(ctx, models, options.BulkWrite().SetOrdered(false))
		return err
	}
	if s.restamp {
		return write(models)
	}
	var leftOut []session.SessionRef
	defer func() { session.LogRefused(s.logger(), col, leftOut) }()
	if col != sessions {
		held, err := s.heldSessions(ctx, refs)
		if err != nil {
			return fmt.Errorf("look up the owners of the sessions: %w", err)
		}
		if len(held) > 0 {
			var freeRefs []session.SessionRef
			var free []mongo.WriteModel
			for i, ref := range refs {
				if held[ref] {
					leftOut = append(leftOut, ref)
					continue
				}
				freeRefs, free = append(freeRefs, ref), append(free, models[i])
			}
			if refs, models = freeRefs, free; len(models) == 0 {
				return nil
			}
		}
	}
	err := write(models)
	if err == nil {
		return nil
	}
	dup, failed := duplicates(err)
	if len(dup) == 0 {
		return err
	}
	again := make([]mongo.WriteModel, len(dup))
	for i, at := range dup {
		again[i] = models[at]
	}
	dup2, failed2 := duplicates(write(again))
	for _, at := range dup2 {
		leftOut = append(leftOut, refs[dup[at]])
	}
	return errors.Join(failed, failed2)
}

// heldSessions returns the refs whose session has a record, and only of
// another account (or of none, for a writer with one). It is read before the
// write, not with it: a session's record never changes its account, so once
// the owner has one, every write of another account that begins later finds
// it. Only writes that began before the owner's first session upsert was
// stored can hold a key.
func (s *Store) heldSessions(ctx context.Context, refs []session.SessionRef) (map[session.SessionRef]bool, error) {
	distinct := map[session.SessionRef]bool{}
	var ids []string
	for _, r := range refs {
		if !distinct[r] {
			distinct[r] = true
			ids = append(ids, r.SessionID)
		}
	}
	docs, err := s.find(ctx, sessions, key("session_id", key("$in", uniqueSorted(ids))), key("_id", 0, "session_id", 1, "account_id", 1), nil, 0, 0)
	if err != nil {
		return nil, err
	}
	recorded, own := map[string]bool{}, map[session.SessionRef]bool{}
	for _, d := range docs {
		sid, _ := d.String("session_id")
		account, _ := d.String("account_id")
		recorded[sid], own[session.SessionRef{AccountID: account, SessionID: sid}] = true, true
	}
	held := map[session.SessionRef]bool{}
	for r := range distinct {
		if recorded[r.SessionID] && !own[r] {
			held[r] = true
		}
	}
	return held, nil
}

// duplicates splits the error of a bulk write into the positions of the
// models a unique index refused and what else failed.
func duplicates(err error) (dup []int, rest error) {
	var bulk mongo.BulkWriteException
	if !errors.As(err, &bulk) {
		return nil, err
	}
	other := mongo.BulkWriteException{WriteConcernError: bulk.WriteConcernError, Labels: bulk.Labels}
	for _, we := range bulk.WriteErrors {
		if mongo.IsDuplicateKeyError(we) {
			dup = append(dup, we.Index)
		} else {
			other.WriteErrors = append(other.WriteErrors, we)
		}
	}
	if other.WriteConcernError == nil && len(other.WriteErrors) == 0 {
		return dup, nil
	}
	return dup, other
}

func (s *Store) update(ctx context.Context, col string, filter, set bson.D) error {
	_, err := s.coll(col).UpdateOne(ctx, filter, key("$set", set))
	return err
}

// setPresent appends the string fields whose value is not empty.
func setPresent(d bson.D, fields ...string) bson.D {
	for i := 0; i < len(fields); i += 2 {
		if fields[i+1] != "" {
			d = append(d, bson.E{Key: fields[i], Value: fields[i+1]})
		}
	}
	return d
}

// withRedacted records the redaction rules that fired.
func withRedacted(d bson.D, rules []string) bson.D {
	if len(rules) > 0 {
		d = append(d, bson.E{Key: "redacted", Value: rules})
	}
	return d
}

func withHost(d bson.D, h *session.HostInfo) bson.D {
	if h != nil {
		d = append(d, bson.E{Key: "host", Value: h})
	}
	return d
}

// --- sessions ---

func (s *Store) UpsertSession(ctx context.Context, in session.Session) error {
	in.GitOrigin = gitinfo.WithoutLogin(in.GitOrigin)
	set := setPresent(key("session_id", in.SessionID, "last_seen", in.LastSeen),
		"transcript_path", in.TranscriptPath, "cwd", in.Cwd, "project_path", in.ProjectPath,
		"git_origin", in.GitOrigin, "git_branch", in.GitBranch, "agent", in.Agent, "project_slug", session.ProjectSlugOf(in))
	account := setPresent(bson.D{}, "account_id", in.AccountID)
	if len(in.RolloutFiles) > 0 {
		set = append(set, bson.E{Key: "rollout_files", Value: in.RolloutFiles})
	}
	ref := session.SessionRef{AccountID: in.AccountID, SessionID: in.SessionID}
	set, onInsert := withHost(set, in.Host), key("started_at", in.LastSeen)
	if !in.IfMissing {
		return s.upsert(ctx, sessions, ref, key("session_id", in.SessionID), append(set, account...), onInsert)
	}
	onInsert = append(set, onInsert...)
	if in.KeepAccount || len(account) == 0 { // MongoDB 4 takes no empty $set
		return s.bulkUpsert(ctx, sessions, []session.SessionRef{ref}, []mongo.WriteModel{upsertModel(s.mine(key("session_id", in.SessionID), in.AccountID), key("$setOnInsert", append(onInsert, account...)))})
	}
	return s.upsert(ctx, sessions, ref, key("session_id", in.SessionID), account, onInsert)
}

func (s *Store) TouchSession(ctx context.Context, accountID, sessionID string, at time.Time) error {
	_, err := s.coll(sessions).UpdateOne(ctx, key("session_id", sessionID, "account_id", accountID), key("$max", key("last_seen", at)))
	return err
}

func (s *Store) SetGitInfoIfMissing(ctx context.Context, accountID, sessionID, origin, branch string) error {
	origin = gitinfo.WithoutLogin(origin)
	set := setPresent(key("git_origin", origin), "git_branch", branch, "project_slug", session.ProjectSlugOf(session.Session{GitOrigin: origin}))
	return s.update(ctx, sessions, s.mine(key("session_id", sessionID, "git_origin", key("$exists", false)), accountID), set)
}

func (s *Store) SetModel(ctx context.Context, accountID, sessionID, model string, at time.Time) (string, bool, error) {
	// The same model is written only to say that it did not come late.
	return s.setModel(ctx, accountID, sessionID, model, at, bson.A{
		key("model", key("$ne", model)),
		key("model_late_at", key("$exists", true)),
	}, key("$unset", "model_late_at"))
}

func (s *Store) SetModelIfNewest(ctx context.Context, accountID, sessionID, model string, at time.Time) (string, bool, error) {
	notAfter := key("$not", key("$gt", at)) // a missing time is not after at
	return s.setModel(ctx, accountID, sessionID, model, at, bson.A{
		key("model", key("$in", bson.A{nil, ""})), // nil matches a missing model
		// A live model that the event names too stays a live one.
		key("model", key("$ne", model), "model_changed_at", notAfter, "last_seen", notAfter, "model_late_at", key("$exists", false)),
		key("model_changed_at", notAfter, "model_late_at", key("$lte", at)),
	}, key("$set", key("model_late_at", key("$literal", at))))
}

// setModel sets the model of a session that meets one of the conditions, and
// then runs the last stage on it. The first stage reads the record as it was:
// the same model keeps its time. The values are $literal so that a model is
// never a field path. Pipeline updates need MongoDB 4.2+.
func (s *Store) setModel(ctx context.Context, accountID, sessionID, model string, at time.Time, conditions bson.A, last bson.D) (string, bool, error) {
	if model == "" {
		return "", false, nil
	}
	filter := key("session_id", sessionID, "account_id", accountID, "$or", conditions)
	same := key("$eq", bson.A{"$model", key("$literal", model)})
	update := bson.A{key("$set", key(
		"model", key("$literal", model),
		"model_changed_at", key("$cond", bson.A{same, "$model_changed_at", key("$literal", at)}),
	)), last}
	var before bson.D
	err := s.coll(sessions).FindOneAndUpdate(ctx, filter, update, options.FindOneAndUpdate().SetProjection(key("_id", 0, "model", 1))).Decode(&before)
	if errors.Is(err, mongo.ErrNoDocuments) {
		// No such session, or the stored model stays.
		doc, gerr := s.GetSession(ctx, accountID, sessionID)
		if gerr != nil {
			return "", false, gerr
		}
		stored, _ := doc.String("model")
		return stored, false, nil
	}
	if err != nil {
		return "", false, err
	}
	previous, _ := session.Doc(normalizeDoc(before)).String("model")
	return previous, previous != model, nil
}

func (s *Store) SetSessionMeta(ctx context.Context, accountID, sessionID string, fields session.Doc) error {
	if len(fields) == 0 {
		return nil
	}
	set := bson.D{}
	session.EachMetaPath(fields, func(path []string, v any) {
		set = append(set, bson.E{Key: strings.Join(path, "."), Value: v})
	})
	if len(set) == 0 {
		return nil
	}
	res, err := s.coll(sessions).UpdateOne(ctx, key("session_id", sessionID, "account_id", accountID), key("$set", set))
	if err != nil {
		return err
	}
	if res.MatchedCount == 0 {
		return session.ErrNotFound
	}
	return nil
}

func (s *Store) SetLiveState(ctx context.Context, accountID, sessionID, state, reason string, at time.Time) (string, bool, error) {
	if state == "" {
		return "", false, nil
	}
	// The ordering key is live_state_seen_ns, the write's at in Unix
	// nanoseconds: BSON dates hold milliseconds, so two writes inside one
	// millisecond are told apart only by it (memsession keeps nanoseconds
	// too). A record written before the key existed is ordered by its
	// latest date, live_state_seen_at or else live_state_at (null when
	// neither is set, which sorts before every date), against at truncated
	// to the millisecond those dates hold.
	ns := at.UnixNano()
	latest := key("$ifNull", bson.A{"$live_state_seen_at", key("$ifNull", bson.A{"$live_state_at", nil})})
	filter := key("session_id", sessionID, "account_id", accountID, "$or", bson.A{
		key("live_state_seen_ns", key("$lte", ns)),
		key("live_state_seen_ns", key("$exists", false), "$expr", key("$lte", bson.A{latest, at.Truncate(time.Millisecond)})),
	})
	// One pipeline stage reads the record as it was: the same state only
	// moves the ordering key and live_state_seen_at, another sets the
	// state, its time and reason. The values are $literal so a reason is
	// never a field path. Pipeline updates and $expr need MongoDB 4.2+.
	same := key("$eq", bson.A{"$live_state", key("$literal", state)})
	update := bson.A{key("$set", key(
		"live_state_at", key("$cond", bson.A{same, "$live_state_at", key("$literal", at)}),
		"live_state_reason", key("$cond", bson.A{same, "$live_state_reason", key("$literal", reason)}),
		"live_state", key("$literal", state),
		"live_state_seen_at", key("$literal", at),
		"live_state_seen_ns", key("$literal", ns),
	))}
	var before bson.D
	err := s.coll(sessions).FindOneAndUpdate(ctx, filter, update, options.FindOneAndUpdate().SetProjection(key("_id", 0, "live_state", 1))).Decode(&before)
	if errors.Is(err, mongo.ErrNoDocuments) {
		// No such session, or a stale write: report the stored state.
		doc, gerr := s.GetSession(ctx, accountID, sessionID)
		if gerr != nil {
			return "", false, gerr
		}
		stored, _ := doc.String("live_state")
		return stored, false, nil
	}
	if err != nil {
		return "", false, err
	}
	previous, _ := session.Doc(normalizeDoc(before)).String("live_state")
	return previous, previous != state, nil
}

func (s *Store) StateChanges(ctx context.Context, q session.ActivityQuery) ([]session.Doc, error) {
	filter := key("hook_event_name", session.StateChangedEventName, "account_id", q.AccountID)
	if len(q.SessionIDs) > 0 {
		filter = append(filter, bson.E{Key: "session_id", Value: key("$in", q.SessionIDs)})
	}
	if !q.Since.IsZero() {
		filter = append(filter, bson.E{Key: "created_at", Value: key("$gte", q.Since)})
	}
	projection := key("_id", 0, "session_id", 1, "from", 1, "to", 1, "reason", 1, "at", 1, "created_at", 1)
	return s.find(ctx, hookEvents, filter, projection, key("created_at", -1), 0, q.Limit)
}

func (s *Store) RejectedToolUses(ctx context.Context, q session.ActivityQuery) ([]session.Doc, error) {
	filter := key("account_id", q.AccountID, "enrichments.error-flag.rejected", true)
	if len(q.SessionIDs) > 0 {
		filter = append(filter, bson.E{Key: "session_id", Value: key("$in", q.SessionIDs)})
	}
	if !q.Since.IsZero() {
		filter = append(filter, bson.E{Key: "created_at", Value: key("$gte", q.Since)})
	}
	projection := key("_id", 0, "session_id", 1, "seq", 1, "enrichments.error-flag", 1, "created_at", 1)
	return s.find(ctx, transcriptLines, filter, projection, key("created_at", -1, "seq", -1), 0, q.Limit)
}

func (s *Store) LastModelBefore(ctx context.Context, accountID, sessionID string, seq int, at time.Time) (string, error) {
	filter := key("account_id", accountOrNone(accountID), "session_id", sessionID, "$or", bson.A{
		// A copied fork holds usage records of its parent, which name that
		// thread; the stored record leaves the thread out.
		key("agent_line.model", key("$gt", ""), "line.payload.thread_id", key("$in", bson.A{nil, "", sessionID})),
		// A line stored before there were records names its model itself.
		key("agent_line", key("$exists", false), "agent", key("$exists", false), "line.type", "assistant",
			"line.message.model", key("$exists", true, "$nin", bson.A{"", session.SyntheticModel})),
	})
	if seq >= 0 {
		filter = append(filter, bson.E{Key: "seq", Value: key("$lt", seq)})
	}
	if !at.IsZero() {
		filter = append(filter, bson.E{Key: "created_at", Value: key("$lte", at)})
	}
	docs, err := s.find(ctx, transcriptLines, filter, key("_id", 0, "agent_line.model", 1, "line.message.model", 1), key("seq", -1), 0, 1)
	if err != nil || len(docs) == 0 {
		return "", err
	}
	if model, ok := docs[0].Map("agent_line").String("model"); ok {
		return model, nil
	}
	model, _ := docs[0].Message().String("model")
	return model, nil
}

func (s *Store) GetSession(ctx context.Context, accountID, sessionID string) (session.Doc, error) {
	return s.findOne(ctx, sessions, key("session_id", sessionID, "account_id", accountID))
}

// FullSession assembles the session_full document from one query per
// collection. It does not read the session_full view, whose result is a single
// document and so fails past the 16 MB document limit on long sessions, and
// which joins by session id alone: here only the account's documents join.
func (s *Store) FullSession(ctx context.Context, accountID, sessionID string, lists ...string) (session.Doc, error) {
	full, err := s.findOne(ctx, sessions, key("session_id", sessionID, "account_id", accountID))
	if err != nil {
		return nil, err
	}
	for _, part := range fullParts {
		if len(lists) > 0 && !slices.Contains(lists, part.collection) {
			continue
		}
		docs, err := s.find(ctx, part.collection, key("account_id", accountID, "session_id", sessionID), leaveOut(joined(), part.stripped), part.sort, 0, 0)
		if err != nil {
			return nil, err
		}
		list := make([]any, len(docs))
		for i, d := range docs {
			list[i] = map[string]any(d)
		}
		full[part.collection] = list
	}
	return full, nil
}

// fullParts are the lists of a full session: the order of each and what is left
// out of its documents, beside what the session has (joined).
var fullParts = []struct {
	collection string
	sort       bson.D
	stripped   []string
}{
	{transcriptLines, key("seq", 1), append([]string{"host"}, hiddenLineFields...)},
	{subagentLines, key("subagent_id", 1, "seq", 1), append([]string{"host"}, hiddenLineFields...)},
	{blobs, key("blob_type", 1, "name", 1), []string{"content"}},
	{hookEvents, key("created_at", 1), nil},
}

// joined leaves out of a document in a list what the session itself has.
func joined() bson.D { return key("_id", 0, "session_id", 0, "account_id", 0) }

// EachPart reads one cursor, document by document.
func (s *Store) EachPart(ctx context.Context, accountID, sessionID, list string, fn func(at int, docs []session.Doc) error) error {
	for _, part := range fullParts {
		if part.collection != list {
			continue
		}
		projection := key("_id", 0) // Blobs gives a blob as it is stored
		if list != blobs {
			projection = leaveOut(joined(), part.stripped)
		}
		cur, err := s.coll(list).Find(ctx, key("account_id", accountID, "session_id", sessionID), options.Find().SetProjection(projection).SetSort(part.sort))
		if err != nil {
			return err
		}
		defer cur.Close(ctx)
		parts := session.NewParts(fn)
		for cur.Next(ctx) {
			var raw bson.D
			if err := cur.Decode(&raw); err != nil {
				return err
			}
			if err := parts.Add(normalizeDoc(raw), len(cur.Current)); err != nil {
				return err
			}
		}
		if err := cur.Err(); err != nil {
			return err
		}
		return parts.Flush()
	}
	return fmt.Errorf("%q is no list of a session", list)
}

// eventPlace is a place in the hook events of a session by created_at, whose
// order leaves events of the same time open: the time of the last event given
// and the ids of the events given that are not before it. An event stored
// without a time sorts before all others and compares with none, so the ids of
// all of those are kept. After an Offset, whose events are not read, the place
// is a number of events after the others.
type eventPlace struct {
	At     *time.Time `json:"at,omitempty"`
	IDs    []any      `json:"ids,omitempty"`
	Offset int        `json:"offset,omitempty"`
}

// HookEvents sorts as FullSession does, so that the same index serves it. It
// reads event by event, to stop at the size of a page.
func (s *Store) HookEvents(ctx context.Context, q session.HookEventQuery) (session.HookEventPage, error) {
	filter, place := key("account_id", q.AccountID, "session_id", q.SessionID), eventPlace{}
	if q.After != "" {
		raw, err := base64.RawURLEncoding.DecodeString(q.After)
		if err != nil || json.Unmarshal(raw, &place) != nil || place.Offset < 0 {
			return session.HookEventPage{}, session.ErrBadAfter
		}
		given := make(bson.A, len(place.IDs))
		for i, id := range place.IDs {
			switch id.(type) {
			case string, float64:
				given[i] = objectID(id)
			default:
				return session.HookEventPage{}, session.ErrBadAfter
			}
		}
		filter = append(filter, bson.E{Key: "_id", Value: key("$nin", given)})
		if place.At != nil {
			filter = append(filter, bson.E{Key: "created_at", Value: key("$gte", *place.At)})
		}
	}
	if place.Offset > math.MaxInt32 || q.Offset > math.MaxInt32 {
		return session.HookEventPage{Events: []session.Doc{}}, nil // no session has as many
	}
	skip := int64(place.Offset) + int64(max(q.Offset, 0))
	byOffset := skip > 0
	// One more than the page holds tells whether there is a next one.
	opts := options.Find().SetSort(key("created_at", 1)).SetSkip(skip).SetLimit(int64(q.Events()) + 1).
		SetProjection(key("session_id", 0, "account_id", 0))
	cur, err := s.coll(hookEvents).Find(ctx, filter, opts)
	if err != nil {
		return session.HookEventPage{}, err
	}
	defer cur.Close(ctx)
	page, size := session.HookEventPage{Events: []session.Doc{}}, 0
	for cur.Next(ctx) {
		if size += len(cur.Current); len(page.Events) == q.Events() || len(page.Events) > 0 && size > session.MaxHookEventBytes {
			if byOffset {
				place.Offset = int(skip) + len(page.Events)
			}
			raw, err := json.Marshal(place)
			page.Next = base64.RawURLEncoding.EncodeToString(raw)
			return page, err
		}
		var raw bson.D
		if err := cur.Decode(&raw); err != nil {
			return session.HookEventPage{}, err
		}
		d := session.Doc(normalizeDoc(raw))
		if !byOffset {
			if at, ok := d["created_at"].(time.Time); ok && (place.At == nil || !at.Equal(*place.At)) {
				place = eventPlace{At: &at}
			}
			place.IDs = append(place.IDs, d["_id"])
		}
		delete(d, "_id")
		page.Events = append(page.Events, d)
	}
	return page, cur.Err()
}

func (s *Store) findOne(ctx context.Context, col string, filter bson.D) (session.Doc, error) {
	var raw bson.D
	// live_state_seen_ns is SetLiveState's ordering key, not session data.
	err := s.coll(col).FindOne(ctx, filter, options.FindOne().SetProjection(key("_id", 0, "live_state_seen_ns", 0))).Decode(&raw)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, session.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return normalizeDoc(raw), nil
}

func (s *Store) FindSessions(ctx context.Context, q session.SessionQuery) ([]session.Doc, error) {
	filter := key("account_id", q.AccountID)
	for _, f := range []struct{ field, pattern string }{{"project_path", q.ProjectPathRe}, {"git_origin", q.GitOriginRe}, {"title", q.TitleRe}} {
		if f.pattern == "" {
			continue
		}
		re, err := regexFilter(f.pattern)
		if err != nil {
			return nil, err
		}
		filter = append(filter, bson.E{Key: f.field, Value: re})
	}
	if q.QueryRe != "" {
		re, err := regexFilter(q.QueryRe)
		if err != nil {
			return nil, err
		}
		filter = append(filter, bson.E{Key: "$or", Value: bson.A{key("project_path", re), key("cwd", re)}})
	}
	if len(q.LiveStates) > 0 {
		filter = append(filter, bson.E{Key: "live_state", Value: key("$in", q.LiveStates)})
	}
	if len(q.Agents) > 0 {
		// A $in with null also matches a missing key: Claude Code's sessions
		// carry no agent.
		agents := bson.A{}
		for _, a := range q.Agents {
			agents = append(agents, a)
			if a == session.AgentClaudeCode {
				agents = append(agents, nil)
			}
		}
		filter = append(filter, bson.E{Key: "agent", Value: key("$in", agents)})
	}
	if len(q.ProjectSlugs) > 0 {
		filter = append(filter, bson.E{Key: "project_slug", Value: key("$in", q.ProjectSlugs)})
	}
	if !q.LastSeenFrom.IsZero() || !q.LastSeenBefore.IsZero() {
		bounds := bson.D{}
		if !q.LastSeenFrom.IsZero() {
			bounds = append(bounds, bson.E{Key: "$gte", Value: q.LastSeenFrom})
		}
		if !q.LastSeenBefore.IsZero() {
			bounds = append(bounds, bson.E{Key: "$lt", Value: q.LastSeenBefore})
		}
		filter = append(filter, bson.E{Key: "last_seen", Value: bounds})
	}
	limit := q.Limit
	if limit <= 0 || limit > maxSessions {
		limit = maxSessions
	}
	projection := key("_id", 0, "session_id", 1, "project_path", 1, "git_origin", 1, "git_branch", 1, "agent", 1, "project_slug", 1, "cwd", 1, "model", 1, "live_state", 1, "live_state_at", 1, "live_state_reason", 1,
		"host.hostname", 1, "title", 1, "title_kind", 1, "slug", 1, "permission_mode", 1, "pr_link", 1, "worktree", 1, "entrypoint", 1, "claude_version", 1, session.LinksField, 1, session.UserLinksField, 1, "started_at", 1, "last_seen", 1)
	return s.find(ctx, sessions, filter, projection, key("last_seen", -1), 0, limit)
}

// --- hook events ---

func (s *Store) InsertHookEvent(ctx context.Context, ev session.Doc) error {
	doc, err := eventDocument(ev)
	if err != nil {
		return err
	}
	_, err = s.coll(hookEvents).InsertOne(ctx, doc)
	if err != nil && mongo.IsDuplicateKeyError(err) && isMemoryEvent(ev) {
		return nil
	}
	if refusesDocument(err) {
		return fmt.Errorf("%w: %w", session.ErrTooLarge, err)
	}
	return err
}

// eventDocument is ev as its document, or a session.ErrTooLarge when no
// document can hold it, as lineModel has it for a line.
func eventDocument(ev session.Doc) (bson.Raw, error) {
	doc, err := bson.Marshal(ev)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", session.ErrTooLarge, err)
	}
	size := len(doc)
	if _, has := ev["_id"]; !has {
		size += len("\x07_id\x00") + len(bson.ObjectID{}) // the driver adds it
	}
	if size > maxDocument {
		return nil, session.ErrTooLarge
	}
	if deeper(doc, maxDepth) {
		return nil, fmt.Errorf("%w: nested deeper than %d levels", session.ErrTooLarge, maxDepth)
	}
	return doc, nil
}

// isMemoryEvent reports whether ev is a MemorySaved event with a record hash.
func isMemoryEvent(ev session.Doc) bool {
	name, _ := ev.String("hook_event_name")
	hash, _ := ev.Map("memory").String("hash")
	return name == session.MemoryEventName && hash != ""
}

func (s *Store) MemoryEvents(ctx context.Context, q session.MemoryQuery) ([]session.Doc, error) {
	text := key("$type", "string")
	if q.PatternRe != "" {
		re, err := regexFilter(q.PatternRe)
		if err != nil {
			return nil, err
		}
		text = re
	}
	filter := key("hook_event_name", session.MemoryEventName, "memory.text", text, "account_id", q.AccountID)
	if len(q.Kinds) > 0 {
		filter = append(filter, bson.E{Key: "memory.kind", Value: key("$in", q.Kinds)})
	}
	if len(q.SessionIDs) > 0 {
		filter = append(filter, bson.E{Key: "session_id", Value: key("$in", q.SessionIDs)})
	}
	if len(q.Projects) > 0 {
		filter = append(filter, bson.E{Key: "memory.project", Value: key("$in", q.Projects)})
	}
	if len(q.IDs) > 0 {
		filter = append(filter, bson.E{Key: "memory.id", Value: key("$in", q.IDs)})
	}
	if !q.IncludePrivate {
		filter = append(filter, bson.E{Key: "memory.private", Value: key("$ne", true)})
	}
	created := bson.D{}
	if !q.Since.IsZero() {
		created = append(created, bson.E{Key: "$gte", Value: q.Since})
	}
	if !q.Until.IsZero() {
		created = append(created, bson.E{Key: "$lt", Value: q.Until})
	}
	if len(created) > 0 {
		filter = append(filter, bson.E{Key: "created_at", Value: created})
	}
	projection := key("_id", 0, "session_id", 1, "cwd", 1, "memory", 1, "created_at", 1)
	return s.find(ctx, hookEvents, filter, projection, key("created_at", -1), 0, q.Limit)
}

func (s *Store) DeleteMemory(ctx context.Context, q session.MemoryDelete) (int, error) {
	if q.AccountID == "" {
		return 0, session.ErrNoAccount
	}
	if q.Empty() {
		return 0, nil
	}
	var or bson.A
	if len(q.IDs) > 0 {
		or = append(or, key("memory.id", key("$in", q.IDs)))
	}
	if len(q.Hashes) > 0 {
		or = append(or, key("memory.hash", key("$in", q.Hashes)))
	}
	res, err := s.coll(hookEvents).DeleteMany(ctx, key("hook_event_name", session.MemoryEventName, "account_id", q.AccountID, "$or", or))
	if err != nil {
		return 0, err
	}
	return int(res.DeletedCount), nil
}

func (s *Store) LimitSamples(ctx context.Context, q session.LimitQuery) ([]session.Doc, error) {
	filter := key("hook_event_name", session.LimitsEventName, "account_id", q.AccountID)
	if len(q.SessionIDs) > 0 {
		filter = append(filter, bson.E{Key: "session_id", Value: key("$in", q.SessionIDs)})
	}
	if !q.Since.IsZero() {
		filter = append(filter, bson.E{Key: "created_at", Value: key("$gte", q.Since)})
	}
	projection := key("_id", 0, "session_id", 1, "cwd", 1, "model", 1, "version", 1, "context_window", 1, "rate_limits", 1, "cost", 1, "live_state", 1, "sampled_at", 1, "created_at", 1)
	return s.find(ctx, hookEvents, filter, projection, key("created_at", -1), 0, q.Limit)
}

// accountValue is the account to match: a missing account_id when empty.
func accountValue(accountID string) any {
	if accountID == "" {
		return nil
	}
	return accountID
}

// accountOrNone is the condition on account_id of a Lookup read, of
// OriginalLines and of the writes that keep to their account (mine). Without a
// local account id hook events carry an empty account_id while transcript
// lines, and so the accountID of a line, have none: empty matches both forms.
func accountOrNone(accountID string) any {
	if accountID == "" {
		return key("$in", bson.A{nil, ""})
	}
	return accountID
}

// InsertOtelEvents upserts each event on its account, session, name,
// sequence and timestamp, writing only on insert, so a resent event changes
// nothing; the new ones are the upserts.
func (s *Store) InsertOtelEvents(ctx context.Context, events []session.OtelEvent) (int, error) {
	if len(events) == 0 {
		return 0, nil
	}
	now := time.Now()
	models := make([]mongo.WriteModel, len(events))
	for i, e := range events {
		at := e.Timestamp.UTC()
		filter := key("account_id", accountValue(e.AccountID), "session_id", e.SessionID, "name", e.Name, "sequence", e.Sequence, "timestamp", at)
		attrs := e.Attributes
		if attrs == nil {
			attrs = session.Doc{}
		}
		insert := withRedacted(setPresent(key("attributes", attrs, "created_at", now), "prompt_id", e.PromptID), e.Redacted)
		models[i] = mongo.NewUpdateOneModel().SetFilter(filter).SetUpdate(key("$setOnInsert", insert)).SetUpsert(true)
	}
	res, err := s.coll(otelEvents).BulkWrite(ctx, models, options.BulkWrite().SetOrdered(false))
	if res == nil {
		return 0, err
	}
	return int(res.UpsertedCount), err
}

func (s *Store) OtelEvents(ctx context.Context, q session.OtelQuery) ([]session.Doc, error) {
	filter := key("account_id", accountValue(q.AccountID))
	if len(q.SessionIDs) > 0 {
		filter = append(filter, bson.E{Key: "session_id", Value: key("$in", q.SessionIDs)})
	}
	if len(q.Names) > 0 {
		filter = append(filter, bson.E{Key: "name", Value: key("$in", q.Names)})
	}
	if q.PromptID != "" {
		filter = append(filter, bson.E{Key: "prompt_id", Value: q.PromptID})
	}
	if !q.Since.IsZero() {
		filter = append(filter, bson.E{Key: "timestamp", Value: key("$gte", q.Since)})
	}
	projection := key("_id", 0, "session_id", 1, "prompt_id", 1, "name", 1, "sequence", 1, "timestamp", 1, "attributes", 1, "redacted", 1, "created_at", 1)
	return s.find(ctx, otelEvents, filter, projection, key("timestamp", -1, "sequence", -1), 0, q.Limit)
}

func (s *Store) HookEventIDsByToolUse(ctx context.Context, accountID, sessionID string, toolUseIDs []string) ([]string, error) {
	ids := []string{}
	if len(toolUseIDs) == 0 {
		return ids, nil
	}
	filter := key("account_id", accountOrNone(accountID), "agent_event.tool.call_id", key("$in", toolUseIDs))
	if sessionID != "" {
		filter = append(filter, bson.E{Key: "session_id", Value: sessionID})
	}
	docs, err := s.find(ctx, hookEvents, filter, key("_id", 1), nil, 0, 0)
	if err != nil {
		return nil, err
	}
	for _, d := range docs {
		if oid, ok := d["_id"].(bson.ObjectID); ok {
			ids = append(ids, oid.Hex())
		} else {
			ids = append(ids, fmt.Sprint(d["_id"]))
		}
	}
	return ids, nil
}

func (s *Store) HookEventsWithout(ctx context.Context, field string, after any, limit int) ([]session.Doc, error) {
	if err := session.CheckHookEventFillField(field); err != nil {
		return nil, err
	}
	// A null equality on agent_event.v finds the missing field and is served
	// by the {agent_event.v, _id} index.
	filter := key(field+".v", nil)
	if after != nil {
		filter = append(filter, bson.E{Key: "_id", Value: key("$gt", objectID(after))})
	}
	return s.find(ctx, hookEvents, filter, nil, key("_id", 1), 0, limit)
}

func (s *Store) SetHookEventFieldIfAbsent(ctx context.Context, id any, field string, value any) (bool, error) {
	if err := session.CheckHookEventFillField(field); err != nil {
		return false, err
	}
	// The guard is the scan's predicate (field.v null or missing), so a
	// malformed projection without v is repaired instead of rescanned forever.
	filter := key("_id", objectID(id))
	filter = append(filter, bson.E{Key: "$or", Value: bson.A{key(field, key("$exists", false)), key(field+".v", nil)}})
	res, err := s.coll(hookEvents).UpdateOne(ctx, filter, key("$set", key(field, value)))
	if err != nil {
		return false, err
	}
	return res.ModifiedCount > 0, nil
}

func (s *Store) HasHookEvent(ctx context.Context, accountID, sessionID, agent string) (bool, error) {
	filter := key("session_id", sessionID, "clued_agent", agent, "account_id", key("$in", bson.A{accountID, nil, ""}),
		"hook_event_name", key("$nin", session.CluedRecordNames))
	found, err := s.find(ctx, hookEvents, filter, key("_id", 1), nil, 0, 1)
	return len(found) > 0, err
}

func (s *Store) AgentEventSessions(ctx context.Context, agent string) ([]session.SessionRef, error) {
	// No index serves agent_event.agent or clued_agent: a one-off
	// migration scans.
	pipeline := bson.A{
		key("$match", key("$or", bson.A{key("agent_event.agent", agent), key("clued_agent", agent)}, "session_id", key("$nin", bson.A{nil, ""}))),
		key("$group", key("_id", key("account_id", "$account_id", "session_id", "$session_id"))),
		key("$sort", key("_id.account_id", 1, "_id.session_id", 1)),
	}
	cur, err := s.coll(hookEvents).Aggregate(ctx, pipeline, options.Aggregate().SetAllowDiskUse(true))
	if err != nil {
		return nil, err
	}
	var found []struct {
		ID struct {
			AccountID any `bson:"account_id"`
			SessionID any `bson:"session_id"`
		} `bson:"_id"`
	}
	if err := cur.All(ctx, &found); err != nil {
		return nil, err
	}
	out := make([]session.SessionRef, 0, len(found))
	for _, f := range found {
		account, _ := f.ID.AccountID.(string)
		sid, ok := f.ID.SessionID.(string)
		if !ok {
			continue // a session id that is not a string names no session record
		}
		out = append(out, session.SessionRef{AccountID: account, SessionID: sid})
	}
	return out, nil
}

func (s *Store) BashEvents(ctx context.Context, q session.CommandQuery) ([]session.CommandRow, error) {
	command := key("$type", "string")
	if q.PatternRe != "" {
		re, err := regexFilter(q.PatternRe)
		if err != nil {
			return nil, err
		}
		command = re
	}
	filter := key("account_id", q.AccountID, "agent_event.tool.kind", "shell", "agent_event.tool.command", command)
	if len(q.SessionIDs) > 0 {
		filter = append(filter, bson.E{Key: "session_id", Value: key("$in", q.SessionIDs)})
	}
	opts := options.Find().SetSort(key("created_at", -1, "_id", 1)).SetProjection(key("_id", 0, "session_id", 1,
		"agent_event.agent", 1, "agent_event.tool.call_id", 1, "agent_event.tool.command", 1, "created_at", 1))
	if q.Limit > 0 {
		opts.SetLimit(int64(q.Limit))
	}
	cur, err := s.coll(hookEvents).Find(ctx, filter, opts)
	if err != nil {
		return nil, err
	}
	var found []struct {
		SessionID  string `bson:"session_id"`
		AgentEvent struct {
			Agent string `bson:"agent"`
			Tool  struct {
				CallID  string `bson:"call_id"`
				Command string `bson:"command"`
			} `bson:"tool"`
		} `bson:"agent_event"`
		CreatedAt time.Time `bson:"created_at"`
	}
	if err := cur.All(ctx, &found); err != nil {
		return nil, err
	}
	out := make([]session.CommandRow, 0, len(found))
	for _, f := range found {
		out = append(out, session.CommandRow{SessionID: f.SessionID, Agent: f.AgentEvent.Agent, CallID: f.AgentEvent.Tool.CallID,
			Command: f.AgentEvent.Tool.Command, CreatedAt: f.CreatedAt})
	}
	return out, nil
}

// enrichedEntry is the pipeline expression for the entry of an enrichment's
// files list whose file_path is the unwound file's path: a $filter over the
// list ($ifNull so an absent list filters to nothing), its first element.
func enrichedEntry(enrichment string) bson.D {
	list := key("$ifNull", bson.A{"$enrichments." + enrichment + ".files", bson.A{}})
	return key("$arrayElemAt", bson.A{key("$filter", key("input", list, "as", "f",
		"cond", key("$eq", bson.A{"$$f.file_path", "$agent_event.tool.files.path"}))), 0})
}

// fileStats is the part of an edit-diff-stats-v2 entry a FileRow takes.
type fileStats struct {
	LinesAdded   int64  `bson:"lines_added"`
	LinesRemoved int64  `bson:"lines_removed"`
	Span         string `bson:"span"`
}

func (s *Store) FileEvents(ctx context.Context, q session.FileQuery) ([]session.FileRow, error) {
	path := key("$type", "string")
	if q.PathRe != "" {
		re, err := regexFilter(q.PathRe)
		if err != nil {
			return nil, err
		}
		path = re
	}
	// The first match is what the {account_id, agent_event.tool.files.path}
	// index serves; the second keeps only the unwound file's own entry.
	first := key("account_id", q.AccountID, "agent_event.kind", key("$in", bson.A{"tool.pre", "tool.post"}),
		"agent_event.tool.files.path", path)
	if len(q.SessionIDs) > 0 {
		first = append(first, bson.E{Key: "session_id", Value: key("$in", q.SessionIDs)})
	}
	// A change is a row whether or not edit-diff-stats-v2 has measured it
	// yet; unmeasured, its stats entry is missing and it has no lines.
	own := key("agent_event.tool.files.path", path, "$or", bson.A{
		key("agent_event.kind", "tool.pre", "agent_event.tool.files.op", key("$in", bson.A{"read", "list"})),
		key("agent_event.kind", "tool.post", "agent_event.tool.files.op", key("$in", bson.A{"write", "edit", "delete", "move"})),
	})
	pipeline := bson.A{
		key("$match", first),
		// The paths of the event's files, to keep each path's first op only.
		key("$addFields", key("file_paths", key("$map", key("input", "$agent_event.tool.files", "as", "f", "in", "$$f.path")))),
		key("$unwind", key("path", "$agent_event.tool.files", "includeArrayIndex", "file_index")),
		key("$match", key("$expr", key("$eq", bson.A{"$file_index", key("$indexOfArray", bson.A{"$file_paths", "$agent_event.tool.files.path"})}))),
		key("$match", own),
		key("$sort", key("created_at", -1, "_id", 1, "file_index", 1)),
	}
	if q.Limit > 0 {
		pipeline = append(pipeline, key("$limit", q.Limit))
	}
	pipeline = append(pipeline,
		key("$addFields", key("stats", enrichedEntry("edit-diff-stats-v2"), "tracked", enrichedEntry("file-tracker-v2"))),
		key("$project", key("_id", 0, "session_id", 1, "created_at", 1, "agent_event", key("agent", 1, "kind", 1, "subagent", 1,
			"tool", key("name", 1, "call_id", 1, "files", 1)), "stats", 1, "tracked", 1)),
	)
	cur, err := s.coll(hookEvents).Aggregate(ctx, pipeline)
	if err != nil {
		return nil, err
	}
	var found []struct {
		SessionID  string `bson:"session_id"`
		AgentEvent struct {
			Agent    string `bson:"agent"`
			Kind     string `bson:"kind"`
			Subagent struct {
				ID   string `bson:"id"`
				Type string `bson:"type"`
			} `bson:"subagent"`
			Tool struct {
				Name   string `bson:"name"`
				CallID string `bson:"call_id"`
				Files  struct {
					Path string `bson:"path"`
					Op   string `bson:"op"`
					From string `bson:"from"`
				} `bson:"files"`
			} `bson:"tool"`
		} `bson:"agent_event"`
		Stats   fileStats `bson:"stats"`
		Tracked struct {
			Language     string `bson:"language"`
			ArtifactType string `bson:"artifact_type"`
		} `bson:"tracked"`
		CreatedAt time.Time `bson:"created_at"`
	}
	if err := cur.All(ctx, &found); err != nil {
		return nil, err
	}
	out := make([]session.FileRow, 0, len(found))
	for _, f := range found {
		ev, file := f.AgentEvent, f.AgentEvent.Tool.Files
		row := session.FileRow{SessionID: f.SessionID, AgentID: ev.Subagent.ID, AgentType: ev.Subagent.Type, Agent: ev.Agent, Kind: ev.Kind,
			Tool: ev.Tool.Name, CallID: ev.Tool.CallID, Path: file.Path, Op: file.Op, From: file.From,
			Language: f.Tracked.Language, ArtifactType: f.Tracked.ArtifactType, CreatedAt: f.CreatedAt}
		if ev.Kind == "tool.post" {
			row.LinesAdded, row.LinesRemoved, row.Span = int(f.Stats.LinesAdded), int(f.Stats.LinesRemoved), f.Stats.Span
		}
		out = append(out, row)
	}
	return out, nil
}

func (s *Store) SearchTranscripts(ctx context.Context, q session.TextQuery) ([]session.Doc, error) {
	if strings.TrimSpace(q.Query) == "" {
		return []session.Doc{}, nil
	}
	filter := key("account_id", q.AccountID, "$text", key("$search", q.Query))
	if len(q.SessionIDs) > 0 {
		filter = append(filter, bson.E{Key: "session_id", Value: key("$in", q.SessionIDs)})
	}
	score := key("$meta", "textScore")
	projection := key("_id", 0, "session_id", 1, "seq", 1, "score", score, "enrichments.search-text", 1, "created_at", 1)
	return s.find(ctx, transcriptLines, filter, projection, key("score", score, "created_at", -1), 0, q.Limit)
}

// usageCounters are the counters of the usage enrichment a total sums.
var usageCounters = []string{"input_tokens", "cache_creation_input_tokens", "cache_creation_1h_tokens", "cache_read_input_tokens", "output_tokens"}

// UsageTotals groups the lines of each message (session and message id)
// into one, keeping the largest value of each counter, then sums the
// messages by group, model and (with LongPromptTokens) prompt length.
func (s *Store) UsageTotals(ctx context.Context, q session.UsageQuery) ([]session.UsageTotal, error) {
	match := key("account_id", q.AccountID, "enrichments.usage.message_id", key("$type", "string"))
	if len(q.SessionIDs) > 0 {
		match = append(match, bson.E{Key: "session_id", Value: key("$in", q.SessionIDs)})
	}
	if q.Since != "" || q.Until != "" {
		day := bson.D{}
		if q.Since != "" {
			day = append(day, bson.E{Key: "$gte", Value: q.Since})
		}
		if q.Until != "" {
			day = append(day, bson.E{Key: "$lte", Value: q.Until})
		}
		match = append(match, bson.E{Key: "enrichments.usage.day", Value: day})
	}
	perMessage := key("_id", key("s", "$session_id", "m", "$enrichments.usage.message_id"),
		"model", key("$max", "$enrichments.usage.model"),
		"day", key("$min", "$enrichments.usage.day"),
		"context_tokens", key("$max", "$enrichments.usage.context_tokens"))
	// A bare false would read as projection syntax inside the _id document.
	long := any(key("$literal", false))
	if q.LongPromptTokens > 0 {
		long = key("$gt", bson.A{key("$ifNull", bson.A{"$context_tokens", 0}), q.LongPromptTokens})
	}
	perGroup := key("_id", key("k", "$_id.s", "model", "$model", "long", long),
		"messages", key("$sum", 1),
		"peak_context_tokens", key("$max", "$context_tokens"))
	switch q.GroupBy {
	case session.UsageByModel:
		perGroup[0].Value = key("k", "$model", "model", "$model", "long", long)
	case session.UsageByDay:
		perGroup[0].Value = key("k", "$day", "model", "$model", "long", long)
	}
	out := key("_id", 0, "key", key("$ifNull", bson.A{"$_id.k", ""}), "model", key("$ifNull", bson.A{"$_id.model", ""}),
		"messages", 1, "peak_context_tokens", key("$ifNull", bson.A{"$peak_context_tokens", 0}), "long_prompt", "$_id.long")
	for _, c := range usageCounters {
		perMessage = append(perMessage, bson.E{Key: c, Value: key("$max", "$enrichments.usage."+c)})
		perGroup = append(perGroup, bson.E{Key: c, Value: key("$sum", "$"+c)})
		out = append(out, bson.E{Key: c, Value: 1})
	}
	pipeline := bson.A{
		key("$match", match),
		key("$group", perMessage),
		key("$group", perGroup),
		key("$project", out),
		key("$sort", key("key", 1, "model", 1, "long_prompt", 1)),
	}
	cur, err := s.coll(transcriptLines).Aggregate(ctx, pipeline)
	if err != nil {
		return nil, err
	}
	var rows []struct {
		Key                      string `bson:"key"`
		Model                    string `bson:"model"`
		Messages                 int64  `bson:"messages"`
		InputTokens              int64  `bson:"input_tokens"`
		CacheCreationInputTokens int64  `bson:"cache_creation_input_tokens"`
		CacheCreation1hTokens    int64  `bson:"cache_creation_1h_tokens"`
		CacheReadInputTokens     int64  `bson:"cache_read_input_tokens"`
		OutputTokens             int64  `bson:"output_tokens"`
		PeakContextTokens        int64  `bson:"peak_context_tokens"`
		LongPrompt               bool   `bson:"long_prompt"`
	}
	if err := cur.All(ctx, &rows); err != nil {
		return nil, err
	}
	totals := make([]session.UsageTotal, len(rows))
	for i, r := range rows {
		totals[i] = session.UsageTotal(r)
	}
	return totals, nil
}

func (s *Store) ErrorLines(ctx context.Context, q session.ErrorQuery) ([]session.Doc, error) {
	filter := key("account_id", q.AccountID, "enrichments.error-flag.is_error", true)
	if len(q.Types) > 0 {
		filter = append(filter, bson.E{Key: "enrichments.error-flag.error_type", Value: key("$in", q.Types)})
	}
	if len(q.SessionIDs) > 0 {
		filter = append(filter, bson.E{Key: "session_id", Value: key("$in", q.SessionIDs)})
	}
	projection := key("_id", 0, "session_id", 1, "seq", 1, "line", 1, "agent", 1, "enrichments.error-flag", 1, "created_at", 1)
	return s.find(ctx, transcriptLines, filter, projection, key("created_at", -1, "seq", -1), 0, q.Limit)
}

func (s *Store) Activities(ctx context.Context, q session.ActivityQuery) ([]session.Doc, error) {
	filter := key("account_id", q.AccountID, "enrichments.activity-kind", key("$exists", true))
	if len(q.Kinds) > 0 {
		filter = append(filter, bson.E{Key: "enrichments.activity-kind.kind", Value: key("$in", q.Kinds)})
	}
	if len(q.SessionIDs) > 0 {
		filter = append(filter, bson.E{Key: "session_id", Value: key("$in", q.SessionIDs)})
	}
	if !q.Since.IsZero() {
		filter = append(filter, bson.E{Key: "created_at", Value: key("$gte", q.Since)})
	}
	// The folder of the record is for a line that names its agent: a Claude
	// Code line has it in line.cwd.
	recordCwd := key("$cond", bson.A{
		key("$and", bson.A{key("$gt", bson.A{"$agent", ""}), key("$gt", bson.A{"$agent_line.cwd", ""})}),
		key("cwd", "$agent_line.cwd"), "$$REMOVE",
	})
	projection := key("_id", 0, "session_id", 1, "seq", 1, "line.timestamp", 1, "line.cwd", 1, "agent", 1, "agent_line", recordCwd, "enrichments.activity-kind", 1, "enrichments.tool-result-detail", 1, "enrichments.system-record", 1, "created_at", 1)
	return s.find(ctx, transcriptLines, filter, projection, key("created_at", -1, "seq", -1), 0, q.Limit)
}

// --- transcript, subagent lines and blobs ---

// lineUnit names the fields that are one unit with "line", which every write
// has: a write sets those present and removes those absent.
var lineUnit = []string{"agent", "agent_line", "original", "original_bytes"}

// originalFields are the exact text of a line, which only OriginalLines
// returns: not even the enrichment reads have it.
var originalFields = []string{"original", "original_bytes"}

// hiddenLineFields are left out of every read that returns whole lines.
var hiddenLineFields = append([]string{"agent_line"}, originalFields...)

// leaveOut adds fields to a projection of what a read leaves out.
func leaveOut(projection bson.D, fields []string) bson.D {
	for _, name := range fields {
		projection = append(projection, bson.E{Key: name, Value: 0})
	}
	return projection
}

// wholeLine is the projection of the reads that return whole lines.
func wholeLine() bson.D { return leaveOut(key("_id", 0), hiddenLineFields) }

// lineUpdate is the update that upserts a line: set holds its fields but
// those of lineUnit, which come from the other arguments.
func lineUpdate(set bson.D, agent string, r *record.Record, original string, originalBytes int, now time.Time) bson.D {
	unit := setPresent(setPresent(nil, "agent", agent), "original", original)
	if r != nil {
		unit = append(unit, bson.E{Key: "agent_line", Value: r})
	}
	if originalBytes != 0 {
		unit = append(unit, bson.E{Key: "original_bytes", Value: originalBytes})
	}
	update := key("$set", append(set, unit...), "$setOnInsert", key("created_at", now))
	var absent bson.D
	for _, name := range lineUnit {
		if !slices.ContainsFunc(unit, func(e bson.E) bool { return e.Key == name }) {
			absent = append(absent, bson.E{Key: name, Value: ""})
		}
	}
	if len(absent) > 0 {
		update = append(update, bson.E{Key: "$unset", Value: absent})
	}
	return update
}

// subagentUpsert is the filter, by the unique key alone (see mine), and the
// update that upsert one subagent line.
func subagentUpsert(l session.SubagentLine, now time.Time) (filter, update bson.D) {
	set := withRedacted(setPresent(key("session_id", l.SessionID, "subagent_id", l.SubagentID, "seq", l.Seq, "line", l.Line), "account_id", l.AccountID), l.Redacted)
	return key("session_id", l.SessionID, "subagent_id", l.SubagentID, "seq", l.Seq), lineUpdate(withHost(set, l.Host), l.Agent, l.AgentLine, l.Original, l.OriginalBytes, now)
}

// lineModel is upsertModel for a line, or a session.ErrTooLarge for one that no
// document can hold: it is too long, nested too deep, or has a key with a NUL.
// That is judged here, by the line alone and before anything of the write is
// looked up, so that an account gets the same answer whoever holds the session
// it names. Filter and update together are always longer than the document
// they insert.
func lineModel(filter, update bson.D) (mongo.WriteModel, error) {
	f, err := bson.Marshal(filter)
	if err != nil {
		return nil, err
	}
	u, err := bson.Marshal(update)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", session.ErrTooLarge, err)
	}
	if len(f)+len(u) > maxDocument {
		return nil, session.ErrTooLarge
	}
	if deeper(u, maxDepth+1) { // the update has the document in its $set
		return nil, fmt.Errorf("%w: nested deeper than %d levels", session.ErrTooLarge, maxDepth)
	}
	return upsertModel(bson.Raw(f), bson.Raw(u)), nil
}

// deeper reports whether doc, a document or an array, has more than most of
// them in one another, itself included.
func deeper(doc bson.Raw, most int) bool {
	if most == 0 {
		return true
	}
	if len(doc) < 7*most { // a level takes a type, a key, a length and an end
		return false
	}
	elements, _ := doc.Elements() // bson.Marshal wrote it, so there is no error
	return slices.ContainsFunc(elements, func(e bson.RawElement) bool {
		v := e.Value()
		return (v.Type == bson.TypeEmbeddedDocument || v.Type == bson.TypeArray) && deeper(v.Value, most-1)
	})
}

// upsertLines is bulkUpsert for lines. The server can still refuse a line: its
// document has more in it than the line, from an enricher, or the server is of
// a version that takes fewer keys. That is the writer's own document, since no
// other one matches its filter.
func (s *Store) upsertLines(ctx context.Context, col string, refs []session.SessionRef, models []mongo.WriteModel) error {
	err := s.bulkUpsert(ctx, col, refs, models)
	if refusesDocument(err) {
		return fmt.Errorf("%w: %w", session.ErrTooLarge, err)
	}
	return err
}

// refusesDocument reports whether the server refused a document for what is in
// it, so that it would do so again. A server that cannot write now is not that.
func refusesDocument(err error) bool {
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		return slices.ContainsFunc(joined.Unwrap(), refusesDocument)
	}
	var refused mongo.ServerError
	return errors.As(err, &refused) && slices.ContainsFunc([]int{objectTooLarge, updateTooLarge, nestedTooDeep, dollarKey, invalidDBRef}, refused.HasErrorCode)
}

func (s *Store) UpsertTranscriptLines(ctx context.Context, lines []session.TranscriptLine) error {
	if len(lines) == 0 {
		return nil
	}
	now := time.Now()
	var err error
	models, refs := make([]mongo.WriteModel, len(lines)), make([]session.SessionRef, len(lines))
	for i, l := range lines {
		set := withRedacted(setPresent(key("session_id", l.SessionID, "seq", l.Seq, "line", l.Line), "account_id", l.AccountID), l.Redacted)
		refs[i] = session.SessionRef{AccountID: l.AccountID, SessionID: l.SessionID}
		models[i], err = lineModel(s.mine(key("session_id", l.SessionID, "seq", l.Seq), l.AccountID), lineUpdate(withHost(set, l.Host), l.Agent, l.AgentLine, l.Original, l.OriginalBytes, now))
		if err != nil {
			return err
		}
	}
	return s.upsertLines(ctx, transcriptLines, refs, models)
}

func (s *Store) CountTranscriptLines(ctx context.Context, accountID, sessionID string) (int, error) {
	n, err := s.coll(transcriptLines).CountDocuments(ctx, key("session_id", sessionID, "account_id", accountID))
	return int(n), err
}

func (s *Store) TranscriptLines(ctx context.Context, q session.LineQuery) ([]session.Doc, error) {
	filter := key("session_id", q.SessionID)
	if q.AccountID != "" {
		filter = append(filter, bson.E{Key: "account_id", Value: q.AccountID})
	}
	order := 1
	if q.Descending {
		order = -1
	}
	return s.find(ctx, transcriptLines, filter, wholeLine(), key("seq", order), q.Offset, q.Limit)
}

// OriginalLines reads line by line, so that it can stop at the size of an
// answer instead of fetching a whole page of long lines. It reads the line
// beside the text, to leave out one that is not the line's (value.OwnOriginal).
func (s *Store) OriginalLines(ctx context.Context, q session.OriginalQuery) ([]session.OriginalLine, error) {
	col, filter := transcriptLines, key("account_id", accountOrNone(q.AccountID), "session_id", q.SessionID, "seq", key("$gte", q.FromSeq))
	if q.SubagentID != "" {
		col, filter = subagentLines, append(filter, bson.E{Key: "subagent_id", Value: q.SubagentID})
	}
	cur, err := s.coll(col).Find(ctx, filter, options.Find().SetSort(key("seq", 1)).SetLimit(int64(q.Lines())).
		SetProjection(key("_id", 0, "seq", 1, "line", 1, "original", 1, "original_bytes", 1)))
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)
	out, size := []session.OriginalLine{}, 0
	for cur.Next(ctx) {
		var d struct {
			session.OriginalLine `bson:",inline"`
			Line                 bson.RawValue `bson:"line"`
		}
		if err := cur.Decode(&d); err != nil {
			return nil, err
		}
		l := d.OriginalLine
		if l.Original != "" { // the line is decoded only to compare it
			var line any
			if !d.Line.IsZero() {
				if err := d.Line.Unmarshal(&line); err != nil {
					return nil, err
				}
			}
			l = value.OwnOriginal(l, normalize(line))
		}
		if size += len(l.Original); len(out) > 0 && size > session.MaxOriginalBytes {
			break
		}
		out = append(out, l)
	}
	return out, cur.Err()
}

func (s *Store) UpsertSubagentLine(ctx context.Context, l session.SubagentLine) error {
	return s.UpsertSubagentLines(ctx, []session.SubagentLine{l})
}

// UpsertSubagentLines is one unordered BulkWrite of upserts, as
// UpsertTranscriptLines is.
func (s *Store) UpsertSubagentLines(ctx context.Context, lines []session.SubagentLine) error {
	if len(lines) == 0 {
		return nil
	}
	now := time.Now()
	var err error
	models, refs := make([]mongo.WriteModel, len(lines)), make([]session.SessionRef, len(lines))
	for i, l := range lines {
		refs[i] = session.SessionRef{AccountID: l.AccountID, SessionID: l.SessionID}
		filter, update := subagentUpsert(l, now)
		if models[i], err = lineModel(s.mine(filter, l.AccountID), update); err != nil {
			return err
		}
	}
	return s.upsertLines(ctx, subagentLines, refs, models)
}

func (s *Store) SubagentIDs(ctx context.Context, accountID, sessionID string) ([]string, error) {
	ids := []string{}
	err := s.coll(subagentLines).Distinct(ctx, "subagent_id", key("session_id", sessionID, "account_id", accountID)).Decode(&ids)
	sort.Strings(ids)
	return ids, err
}

func (s *Store) SubagentLines(ctx context.Context, accountID, sessionID, subagentID string) ([]session.Doc, error) {
	filter := key("session_id", sessionID, "subagent_id", subagentID, "account_id", accountID)
	return s.find(ctx, subagentLines, filter, wholeLine(), key("seq", 1), 0, 0)
}

func (s *Store) UpsertBlob(ctx context.Context, b session.Blob) error {
	set := withRedacted(setPresent(key("session_id", b.SessionID, "blob_type", b.BlobType, "name", b.Name, "content", b.Content, "encoding", b.Encoding),
		"account_id", b.AccountID), b.Redacted)
	filter := key("session_id", b.SessionID, "blob_type", b.BlobType, "name", b.Name)
	ref := session.SessionRef{AccountID: b.AccountID, SessionID: b.SessionID}
	return s.upsert(ctx, blobs, ref, filter, set, key("created_at", time.Now()))
}

func (s *Store) Blobs(ctx context.Context, accountID, sessionID string) ([]session.Doc, error) {
	return s.find(ctx, blobs, key("session_id", sessionID, "account_id", accountID), key("_id", 0), key("blob_type", 1, "name", 1), 0, 0)
}

// BlobsOfType is served by the unique {session_id, blob_type, name} index:
// equality on its first two keys, sorted by the third.
func (s *Store) BlobsOfType(ctx context.Context, accountID, sessionID, blobType string) ([]session.Doc, error) {
	return s.find(ctx, blobs, key("session_id", sessionID, "blob_type", blobType, "account_id", accountID), key("_id", 0), key("name", 1), 0, 0)
}

// --- enrichment ---

func (s *Store) Unenriched(ctx context.Context, collection, enricher string, limit int) ([]session.Doc, error) {
	return s.find(ctx, collection, pendingFilter(enricher), notEnriched(collection), nil, 0, limit)
}

// UnenrichedSince bounds _id from below by the ObjectID of since, so the
// _id index serves the query and only documents stored from then on are
// read; no index can answer the $exists: false conditions alone, which
// make Unenriched read the whole collection. Every document the store
// writes gets an ObjectID _id (InsertOne from the driver, upserts from
// the server), whose timestamp is when it was stored. The sort on _id only
// keeps the planner on that index; it is not a time order (ObjectIDs from
// different writers in the same second order by their random bytes).
func (s *Store) UnenrichedSince(ctx context.Context, collection, enricher string, since time.Time, limit int) ([]session.Doc, error) {
	if since.IsZero() {
		return s.Unenriched(ctx, collection, enricher, limit)
	}
	filter := append(key("_id", key("$gte", bson.NewObjectIDFromTimestamp(since))), pendingFilter(enricher)...)
	return s.find(ctx, collection, filter, notEnriched(collection), key("_id", 1), 0, limit)
}

// UnenrichedAfter walks the _id index from after up to the ObjectID of
// before. Every _id the store writes is an ObjectID, and $gt and $lt only
// match _ids of their operand's BSON type, so a page reads ObjectIDs only
// once either bound is set. A page reads the index from after up to its
// limit-th pending document, so the pages of one sweep together read the
// collection once.
func (s *Store) UnenrichedAfter(ctx context.Context, collection, enricher string, after any, before time.Time, limit int) ([]session.Doc, error) {
	var bounds bson.D
	if after != nil {
		bounds = append(bounds, bson.E{Key: "$gt", Value: objectID(after)})
	}
	if !before.IsZero() {
		bounds = append(bounds, bson.E{Key: "$lt", Value: bson.NewObjectIDFromTimestamp(before)})
	}
	filter := pendingFilter(enricher)
	if bounds != nil {
		filter = append(key("_id", bounds), filter...)
	}
	return s.find(ctx, collection, filter, notEnriched(collection), key("_id", 1), 0, limit)
}

// notEnriched is the projection of the enrichment reads: a line without its
// original text, any other document whole.
func notEnriched(collection string) bson.D {
	if collection == transcriptLines || collection == subagentLines {
		return leaveOut(nil, originalFields)
	}
	return nil
}

// pendingFilter selects the documents enricher has neither enriched,
// failed nor skipped.
func pendingFilter(enricher string) bson.D {
	return key("enrichments."+enricher, key("$exists", false), "enrichments."+enricher+"_failed", key("$exists", false), "enrichments."+enricher+"_skipped", key("$exists", false))
}

func (s *Store) SetEnrichment(ctx context.Context, collection string, id any, enricher string, result any) error {
	switch e := result.(type) {
	case session.Embedding:
		result = embeddingDoc(e)
	case *session.Embedding:
		result = embeddingDoc(*e)
	}
	return s.update(ctx, collection, key("_id", objectID(id)), key("enrichments."+enricher, result))
}

// lineTime is the aggregation expression of session.LineTime: the line's
// timestamp when it parses as a date, else created_at.
var lineTime = key("$ifNull", bson.A{
	key("$dateFromString", key("dateString", "$line.timestamp", "onError", "$created_at", "onNull", "$created_at")),
	"$created_at",
})

// rangeOf is a $gte/$lt condition for the query's bounds; nil when it has none.
func rangeOf(q session.CountQuery) bson.D {
	var r bson.D
	if !q.Since.IsZero() {
		r = append(r, bson.E{Key: "$gte", Value: q.Since})
	}
	if !q.Until.IsZero() {
		r = append(r, bson.E{Key: "$lt", Value: q.Until})
	}
	return r
}

// hourCounts groups the account's transcript lines matching match by UTC
// hour of their line time and the kind expression. Lines created before
// Since minus session.LineTimeSlack are not read (index account_id,
// created_at). Lines with the same value of the expression once count as
// one, the earliest; a nil once counts every line.
func (s *Store) hourCounts(ctx context.Context, q session.CountQuery, match bson.D, kind, once any) ([]session.HourCount, error) {
	match = append(key("account_id", q.AccountID), match...)
	if !q.Since.IsZero() {
		match = append(match, bson.E{Key: "created_at", Value: key("$gte", q.Since.Add(-session.LineTimeSlack))})
	}
	id := once
	if id == nil {
		id = 0
	}
	pipeline := bson.A{
		key("$match", match),
		key("$project", key("_id", id, "k", kind, "t", lineTime)),
	}
	if once != nil {
		// A document compares by its fields in order: the time, then the kind.
		pipeline = append(pipeline,
			key("$group", key("_id", "$_id", "first", key("$min", key("t", "$t", "k", "$k")))),
			key("$replaceWith", "$first"))
	}
	if r := rangeOf(q); r != nil {
		pipeline = append(pipeline, key("$match", key("t", r)))
	}
	pipeline = append(pipeline,
		key("$group", key("_id", key("h", key("$dateTrunc", key("date", "$t", "unit", "hour", "timezone", "UTC")), "k", "$k"), "n", key("$sum", 1))),
		key("$sort", key("_id.h", 1, "_id.k", 1)),
	)
	cur, err := s.coll(transcriptLines).Aggregate(ctx, pipeline, options.Aggregate().SetAllowDiskUse(true))
	if err != nil {
		return nil, err
	}
	var rows []struct {
		ID struct {
			H time.Time `bson:"h"`
			K string    `bson:"k"`
		} `bson:"_id"`
		N int64 `bson:"n"`
	}
	if err := cur.All(ctx, &rows); err != nil {
		return nil, err
	}
	out := make([]session.HourCount, len(rows))
	for i, r := range rows {
		out[i] = session.HourCount{Hour: r.ID.H.UTC(), Kind: r.ID.K, Count: r.N}
	}
	session.SortHourCounts(out)
	return out, nil
}

func (s *Store) ActivityCounts(ctx context.Context, q session.CountQuery) ([]session.HourCount, error) {
	return s.hourCounts(ctx, q, key("enrichments.activity-kind.kind", key("$type", "string")), "$enrichments.activity-kind.kind", nil)
}

func (s *Store) ErrorCounts(ctx context.Context, q session.CountQuery) ([]session.HourCount, error) {
	const action = "$enrichments.error-flag.tool_use_id"
	once := key("$cond", bson.A{
		key("$and", bson.A{key("$gt", bson.A{"$agent", ""}), key("$gt", bson.A{action, ""})}),
		key("session", "$session_id", "action", action), "$_id",
	})
	return s.hourCounts(ctx, q, key("enrichments.error-flag.is_error", true), key("$ifNull", bson.A{"$enrichments.error-flag.error_type", ""}), once)
}

// numberOrNull keeps a numeric field for $max, which ignores nulls.
func numberOrNull(field string) bson.D {
	return key("$cond", bson.A{key("$isNumber", field), field, nil})
}

func (s *Store) LimitBuckets(ctx context.Context, q session.CountQuery) ([]session.LimitBucket, error) {
	match := key("account_id", q.AccountID, "hook_event_name", session.LimitsEventName)
	if r := rangeOf(q); r != nil {
		match = append(match, bson.E{Key: "created_at", Value: r})
	}
	pipeline := bson.A{
		key("$match", match),
		key("$group", key("_id", key("$dateTrunc", key("date", "$created_at", "unit", "hour", "timezone", "UTC")),
			"five", key("$max", numberOrNull("$rate_limits.five_hour.used_percentage")),
			"seven", key("$max", numberOrNull("$rate_limits.seven_day.used_percentage")),
			"context", key("$max", numberOrNull("$context_window.used_percentage")),
			"cost", key("$max", numberOrNull("$cost.total_cost_usd")),
			"n", key("$sum", 1))),
		key("$project", key("five", key("$ifNull", bson.A{"$five", -1}), "seven", key("$ifNull", bson.A{"$seven", -1}),
			"context", key("$ifNull", bson.A{"$context", -1}), "cost", key("$ifNull", bson.A{"$cost", -1}), "n", 1)),
		key("$sort", key("_id", 1)),
	}
	cur, err := s.coll(hookEvents).Aggregate(ctx, pipeline)
	if err != nil {
		return nil, err
	}
	var rows []struct {
		H       time.Time `bson:"_id"`
		Five    float64   `bson:"five"`
		Seven   float64   `bson:"seven"`
		Context float64   `bson:"context"`
		Cost    float64   `bson:"cost"`
		N       int64     `bson:"n"`
	}
	if err := cur.All(ctx, &rows); err != nil {
		return nil, err
	}
	out := make([]session.LimitBucket, len(rows))
	for i, r := range rows {
		out[i] = session.LimitBucket{Hour: r.H.UTC(), FiveHourMax: r.Five, SevenDayMax: r.Seven, ContextMax: r.Context, CostUSDMax: r.Cost, Samples: r.N}
	}
	return out, nil
}

// embeddingDoc stores the vector as a BSON int8 binary vector (subtype 9).
func embeddingDoc(e session.Embedding) bson.D {
	return key("model", e.Model, "dim", e.Dim, "v", bson.NewVector(e.V), "scale", float64(e.Scale))
}

// SearchVectors reads the account's lines with an embedding of the
// query's model and length through a cursor (index account_id,
// enrichments.embedding.model, created_at) and keeps the best by cosine
// similarity in a top-k heap, so one line is in memory beyond the k kept.
func (s *Store) SearchVectors(ctx context.Context, q session.VectorQuery) ([]session.Doc, error) {
	if len(q.Vector) == 0 {
		return []session.Doc{}, nil
	}
	filter := key("account_id", q.AccountID, "enrichments.embedding.model", q.Model, "enrichments.embedding.dim", len(q.Vector))
	if !q.Since.IsZero() {
		filter = append(filter, bson.E{Key: "created_at", Value: key("$gte", q.Since)})
	}
	if len(q.SessionIDs) > 0 {
		filter = append(filter, bson.E{Key: "session_id", Value: key("$in", q.SessionIDs)})
	}
	projection := key("_id", 0, "session_id", 1, "seq", 1, "created_at", 1, "enrichments.search-text", 1, "enrichments.embedding.v", 1)
	cur, err := s.coll(transcriptLines).Find(ctx, filter, options.Find().SetProjection(projection))
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)
	top := session.NewTopK(session.VectorLimit(q.Limit))
	for cur.Next(ctx) {
		var row struct {
			SessionID   string    `bson:"session_id"`
			Seq         int       `bson:"seq"`
			CreatedAt   time.Time `bson:"created_at"`
			Enrichments struct {
				SearchText *string `bson:"search-text"`
				Embedding  struct {
					V bson.Vector `bson:"v"`
				} `bson:"embedding"`
			} `bson:"enrichments"`
		}
		if err := cur.Decode(&row); err != nil {
			continue // a vector of another type: not this model's
		}
		v, ok := row.Enrichments.Embedding.V.Int8OK()
		if !ok || len(v) != len(q.Vector) {
			continue
		}
		d := session.Doc{"session_id": row.SessionID, "seq": row.Seq, "created_at": row.CreatedAt.UTC()}
		if row.Enrichments.SearchText != nil {
			d["enrichments"] = session.Doc{"search-text": *row.Enrichments.SearchText}
		}
		top.Push(session.CosineInt8(q.Vector, v), d)
	}
	if err := cur.Err(); err != nil {
		return nil, err
	}
	return top.Sorted(), nil
}

func (s *Store) SetEnrichmentSkipped(ctx context.Context, collection string, id any, enricher string) error {
	return s.update(ctx, collection, key("_id", objectID(id)), key("enrichments."+enricher+"_skipped", true))
}

func (s *Store) RequeueSkipped(ctx context.Context, collection, accountID, enricher string) (int64, error) {
	if accountID == "" {
		return 0, session.ErrNoAccount
	}
	field := "enrichments." + enricher + "_skipped"
	res, err := s.coll(collection).UpdateMany(ctx, key("account_id", accountID, field, key("$exists", true)), key("$unset", key(field, "")))
	if err != nil {
		return 0, err
	}
	return res.ModifiedCount, nil
}

func (s *Store) SetEnrichmentFailure(ctx context.Context, collection string, id any, enricher, message string, at time.Time) error {
	failure := key("message", message, "at", at)
	return s.update(ctx, collection, key("_id", objectID(id)), key("enrichments."+enricher+"_failed", failure))
}
