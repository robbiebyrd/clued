package session

import (
	"encoding/json"
	"log"
	"log/slog"
	"os"
)

const unknownAccount = "unknown"

// ReadAccountID returns lastKnownAccountUuid from the Claude app config at
// path. It returns "unknown", and warns, when the file is absent or
// unparsable, or the key is missing or empty.
func ReadAccountID(path string) string {
	return readAccountID(path, true)
}

// AccountIDFor is ReadAccountID for cfg's Claude app config, but it warns
// only in local mode: in remote mode the server stamps every write with the
// token's account, so a missing local id does not degrade isolation.
func AccountIDFor(cfg Config) string {
	return readAccountID(cfg.ClaudeAppConfigPath, !cfg.Remote())
}

func readAccountID(path string, warn bool) string {
	var data struct {
		LastKnownAccountUUID string `json:"lastKnownAccountUuid"`
	}
	raw, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(raw, &data)
	}
	if err != nil || data.LastKnownAccountUUID == "" || data.LastKnownAccountUUID == unknownAccount {
		if warn {
			log.Println("clued: account ID unavailable — isolation is degraded")
		}
		return unknownAccount
	}
	return data.LastKnownAccountUUID
}

// LogRefused logs, in one line, the documents of a collection that were not
// written because another account holds them or their session: refs names the
// writing account and the session of each. Nothing of their content, nor of
// who holds them, is logged. No refs, no line.
func LogRefused(l *slog.Logger, collection string, refs []SessionRef) {
	if len(refs) == 0 {
		return
	}
	distinct := map[SessionRef]bool{}
	for _, r := range refs {
		distinct[r] = true
	}
	l.Warn("clued: write left out: the session or the documents are another account's", "collection", collection,
		"account_id", refs[0].AccountID, "session_id", refs[0].SessionID, "documents", len(refs), "sessions", len(distinct))
}
