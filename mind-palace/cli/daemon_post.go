package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock"
	"github.com/robbiebyrd/clued/mind-palace/session/wal"
	"github.com/robbiebyrd/clued/mind-palace/timescale"
)

// daemonPostTimeout bounds one post to the daemon.
const daemonPostTimeout = 2 * time.Second * timescale.Factor

// postToDaemon delivers one event document to the local daemon's /event
// over its Unix socket (its TCP port on Windows only), falling back to the
// write-ahead log the daemon replays when it is not reachable (the path
// the hooks use), with the time it came, as the replay can be much later. It
// returns an error only when neither accepted it.
func postToDaemon(ctx context.Context, ep daemonsock.Endpoint, walPath string, doc session.Doc) error {
	came := time.Now()
	err := sendToDaemon(ctx, ep, doc)
	if err == nil {
		return nil
	}
	if walPath == "" {
		return err
	}
	waiting := maps.Clone(doc)
	waiting["created_at"] = came.UTC().Format(time.RFC3339Nano)
	if werr := wal.Append(walPath, waiting); werr != nil {
		return fmt.Errorf("daemon: %v; wal: %w", err, werr)
	}
	return nil
}

func sendToDaemon(ctx context.Context, ep daemonsock.Endpoint, doc session.Doc) error {
	client, base, err := ep.Client(daemonPostTimeout)
	if err != nil {
		return err
	}
	body, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, daemonPostTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/event", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("daemon answered %s", resp.Status)
	}
	return nil
}
