// Package codex reads what the OpenAI Codex CLI records about a session (its
// rollout files) into clued's own shapes. The facts come from the recordings
// in testdata and from Codex's source at tag rust-v0.179.0.
//
// It also stores the files (Capture.Pull). The daemon and the backfill share
// that one rule, which PROTOCOL.md, section 4.3.1, has in full:
//
//   - A file belongs to the thread that its first line, a session_meta, names.
//     The file of a subagent goes under the session at its root, as the lines
//     of that subagent; every other file is the transcript of its thread.
//   - A thread can have several files: going back in a conversation begins a
//     new one and keeps the thread. They are taken in the order of the times
//     in their names. The record of the session lists each in rollout_files,
//     with the seq of its first line (first_seq) and that line's hash (head).
//     A line has the seq first_seq plus its number in the file, from 0.
//   - A new file begins at the seq after the last line of the file before it,
//     which is therefore stored to its end first. When that file cannot be
//     stored, neither is the new one.
//   - A file whose first line changed, or that is shorter than what is stored
//     of it, was written anew by Codex. Nothing more of it is stored, and what
//     is stored stays.
package codex

import (
	"strings"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/limits"
)

// accountLimit is the limit_id of the account's own usage windows. A model
// can have a meter of its own, which Codex reports under another id; a
// snapshot without an id is the account's.
const accountLimit = "codex"

// windowKeys names the usage windows clued keeps by their length in minutes.
// Codex's primary and secondary say nothing about the length: an account
// with only a weekly window has it as primary.
var windowKeys = map[float64]string{300: "five_hour", 10080: "seven_day"}

// LimitsInput maps a token_count record of a Codex rollout (type event_msg,
// payload.type token_count) to the status line input session/limits samples,
// with the keys and units Claude Code uses. ok is false when the record is
// another one or holds no usable value.
//
// The record names neither the session, its folder nor the model: the caller
// fills SessionID, Cwd and Model.
func LimitsInput(rec session.Doc) (in limits.Input, ok bool) {
	payload := rec.Map("payload")
	if rec["type"] != "event_msg" || payload["type"] != "token_count" {
		return limits.Input{}, false
	}
	in.ContextWindow = contextWindow(payload.Map("info"))
	in.RateLimits = rateLimits(payload.Map("rate_limits"))
	return in, in.ContextWindow != nil || in.RateLimits != nil
}

// contextWindow is the window's size and the share of it the last request
// filled, nil without a size.
//
// The share is not the number Codex shows. Codex first takes 12,000 tokens
// for its prompt and tools off both the use and the window, so a new session
// starts at 0% used (percent_of_context_window_remaining). Claude Code
// reports the plain share, and clued compares the two and turns the share
// back into tokens, so this is the plain share too.
func contextWindow(info session.Doc) map[string]any {
	size, ok := number(info["model_context_window"])
	if !ok || size <= 0 {
		return nil
	}
	cw := map[string]any{"context_window_size": size}
	// total_tokens, as Codex reads it: after a compaction it is an estimate
	// and the counters beside it are 0.
	used, ok := number(info.Map("last_token_usage")["total_tokens"])
	if overflowed(info, size) {
		used, ok = size, true
	}
	if ok && used > 0 {
		cw["used_percentage"] = min(used/size*100, 100)
	}
	return cw
}

// overflowed reports the record Codex writes when a request did not fit the
// window (fill_to_context_window): the session's total is set to the window,
// with no other counter, and the last request to what was missing from it,
// which is no context size.
func overflowed(info session.Doc, size float64) bool {
	total := info.Map("total_token_usage")
	sum, _ := number(total["total_tokens"])
	input, ok := number(total["input_tokens"])
	return ok && input == 0 && sum == size && info["last_usage_includes_reasoning"] == nil
}

// rateLimits is the account's five-hour and seven-day windows, nil when the
// snapshot has neither. A window of another length has no key to go under.
func rateLimits(snapshot session.Doc) map[string]any {
	if id, ok := snapshot.String("limit_id"); ok && !strings.EqualFold(id, accountLimit) {
		return nil
	}
	var out map[string]any
	for _, name := range []string{"primary", "secondary"} {
		w := snapshot.Map(name)
		minutes, _ := number(w["window_minutes"])
		key, known := windowKeys[minutes]
		used, ok := number(w["used_percent"])
		if !known || !ok || used < 0 {
			continue
		}
		window := map[string]any{"used_percentage": used}
		if at, ok := number(w["resets_at"]); ok && at > 0 {
			window["resets_at"] = at
		}
		if out == nil {
			out = map[string]any{}
		}
		out[key] = window
	}
	return out
}

// number reads a number of any type a decoded or stored record holds.
func number(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int32:
		return float64(n), true
	case int64:
		return float64(n), true
	}
	return 0, false
}
