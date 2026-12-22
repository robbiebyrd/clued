package register

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/codex"
)

// CodexEntryTimeout is the timeout, in seconds, of every Codex hook entry
// clued writes (SessionEnd and Interrupt excepted, see codexTimeout): the
// longest a hook run may take before Codex kills it.
const CodexEntryTimeout = int(codex.EntryTimeout / time.Second)

// codexRunArgs is what follows the quoted launcher in an entry's command.
const codexRunArgs = " hook run --agent codex"

// CodexOptions locates the files of a Codex install; an empty field takes its
// default.
type CodexOptions struct {
	// HooksFile is Codex's hooks.json ($CODEX_HOME or ~/.codex).
	HooksFile string
	// ConfigToml is Codex's config.toml, where the trust table lives (written
	// by the trust step, not by CodexInstall).
	ConfigToml string
	// RecordFile lists what clued wrote (<clued data dir>/codex-hooks.json).
	RecordFile string
	// Launcher is the hook launcher the entries run (<clued data dir>/bin/clued-hook).
	Launcher string
}

// CheckState is the state of one Codex hook entry.
type CheckState string

const (
	// CheckOK: installed, current and trusted.
	CheckOK CheckState = "ok"
	// CheckMissing: no entry of clued's for the event.
	CheckMissing CheckState = "missing"
	// CheckOutdated: the entry is clued's but differs from what an install writes now.
	CheckOutdated CheckState = "outdated"
	// CheckUntrusted: the entry is current but Codex has no trusted hash for it.
	CheckUntrusted CheckState = "untrusted"
	// CheckModified: an entry clued wrote was edited since.
	CheckModified CheckState = "modified"
	// CheckForeign: an entry that runs clued's launcher but is not in the record.
	CheckForeign CheckState = "foreign"
)

// CheckResult is the state of one entry, with why and what to do.
type CheckResult struct {
	Event  string
	State  CheckState
	Reason string
	Next   string
}

// Resolve fills the defaults and makes HooksFile absolute.
func (o CodexOptions) Resolve() (CodexOptions, error) {
	if o.HooksFile == "" || o.ConfigToml == "" {
		home := os.Getenv("CODEX_HOME")
		if home == "" {
			h, err := os.UserHomeDir()
			if err != nil {
				return o, fmt.Errorf("codex hooks: no home directory: %w", err)
			}
			home = filepath.Join(h, ".codex")
		}
		if o.HooksFile == "" {
			o.HooksFile = filepath.Join(home, "hooks.json")
		}
		if o.ConfigToml == "" {
			o.ConfigToml = filepath.Join(home, "config.toml")
		}
	}
	if o.RecordFile == "" || o.Launcher == "" {
		data := os.Getenv("CLAUDE_PLUGIN_DATA")
		if data == "" {
			h, err := os.UserHomeDir()
			if err != nil {
				return o, fmt.Errorf("codex hooks: no home directory: %w", err)
			}
			data = filepath.Join(h, ".claude", "plugins", "data", "clued")
		}
		if o.RecordFile == "" {
			o.RecordFile = filepath.Join(data, "codex-hooks.json")
		}
		if o.Launcher == "" {
			o.Launcher = filepath.Join(data, "bin", "clued-hook")
		}
	}
	abs, err := filepath.Abs(o.HooksFile)
	if err != nil {
		return o, err
	}
	o.HooksFile = abs
	return o, nil
}

// codexCommand is the command of every entry: the quoted launcher and the
// fixed arguments. It does not mention the plugin root (the launcher reads
// that itself), so a plugin update changes no command and loses no trust.
func codexCommand(launcher string) string { return Quote(launcher) + codexRunArgs }

// codexTimeout is the timeout of an event's entry. SessionEnd and Interrupt
// default to 1 s in Codex (clamped to 1..3 s); an explicit 1 keeps them there.
func codexTimeout(event string) int {
	if event == "SessionEnd" || event == "Interrupt" {
		return 1
	}
	return CodexEntryTimeout
}

// codexEvents are the native events that some listener selects, in the
// adapter's order.
func codexEvents(reg *agenthook.Registry) []string {
	ad := codex.New()
	var out []string
	for _, ev := range ad.NativeEvents() {
		e := &agenthook.Event{Agent: ad.Agent(), Kind: ad.KindOf(ev)}
		if len(reg.Select(e, agenthook.Sync, false)) > 0 || len(reg.Select(e, agenthook.Background, false)) > 0 {
			out = append(out, ev)
		}
	}
	return out
}

type codexHandler struct {
	Type                   string `json:"type"`
	Command                string `json:"command"`
	Timeout                int    `json:"timeout,omitempty"`
	AdditionalContextLimit int    `json:"additionalContextLimit,omitempty"`
}

type codexGroup struct {
	Hooks []codexHandler `json:"hooks"`
}

// codexHash is Codex's hash of the entry codexGroupFor writes.
func codexHash(event, command string) string {
	h := codexGroupFor(event, command).Hooks[0]
	return codex.DefinitionHashLimit(event, "", command, h.Timeout, h.AdditionalContextLimit)
}

func codexGroupFor(event, command string) codexGroup {
	h := codexHandler{Type: "command", Command: command, Timeout: codexTimeout(event)}
	if event == "SessionStart" {
		h.AdditionalContextLimit = codex.HookContextLimitTokens
	}
	return codexGroup{Hooks: []codexHandler{h}}
}

// recordEntry is one entry clued wrote.
type recordEntry struct {
	Event   string `json:"event"`
	Group   int    `json:"group"`
	Handler int    `json:"handler"`
	Hash    string `json:"hash"`
	Key     string `json:"key"`
	Command string `json:"command"`
}

type codexRecord struct {
	HooksFile string        `json:"hooksFile"`
	Entries   []recordEntry `json:"entries"`
}

func loadRecord(path string) (codexRecord, bool, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return codexRecord{}, false, nil
	}
	if err != nil {
		return codexRecord{}, false, err
	}
	var r codexRecord
	if err := json.Unmarshal(b, &r); err != nil {
		return codexRecord{}, false, fmt.Errorf("%s: %w", path, err)
	}
	return r, true, nil
}

// hooksDoc is a hooks.json with everything of the user's kept as it was.
type hooksDoc struct {
	top   map[string]json.RawMessage
	hooks map[string][]json.RawMessage
}

func loadHooks(path string) (*hooksDoc, error) {
	d := &hooksDoc{top: map[string]json.RawMessage{}, hooks: map[string][]json.RawMessage{}}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) || (err == nil && len(bytes.TrimSpace(b)) == 0) {
		return d, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &d.top); err != nil {
		return nil, fmt.Errorf("%s is not a JSON object: %w", path, err)
	}
	if raw, ok := d.top["hooks"]; ok {
		if err := json.Unmarshal(raw, &d.hooks); err != nil {
			return nil, fmt.Errorf("%s: \"hooks\": %w", path, err)
		}
	}
	return d, nil
}

func (d *hooksDoc) marshal() ([]byte, error) {
	if len(d.hooks) == 0 {
		delete(d.top, "hooks")
	} else {
		raw, err := json.Marshal(d.hooks)
		if err != nil {
			return nil, err
		}
		d.top["hooks"] = raw
	}
	b, err := json.MarshalIndent(d.top, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// commands lists the commands of a group's handlers (nil when it is not one).
func groupCommands(g json.RawMessage) []string {
	var v struct {
		Hooks []struct {
			Command string `json:"command"`
		} `json:"hooks"`
	}
	if json.Unmarshal(g, &v) != nil {
		return nil
	}
	var out []string
	for _, h := range v.Hooks {
		out = append(out, h.Command)
	}
	return out
}

func isCluedCommand(cmd string) bool {
	return strings.HasSuffix(cmd, codexRunArgs) && strings.Contains(cmd, "clued-hook")
}

func stateKey(hooksFile, event string, group, handler int) string {
	return fmt.Sprintf("%s:%s:%d:%d", hooksFile, codex.EventLabel(event), group, handler)
}

// CodexInstall writes clued's entries into Codex's hooks.json: for each event
// some listener selects, one group of one handler that runs the launcher's
// `hook run --agent codex`, after whatever groups the user has there. A group
// clued wrote before is replaced where it stands (so the order, which Codex's
// trust keys depend on, stays); one the user edited is left alone. The file
// is written safely, nothing but clued's entries changes, and the record of
// what was written is saved. It does not write the trust table.
func CodexInstall(reg *agenthook.Registry, opts CodexOptions) error {
	o, err := opts.Resolve()
	if err != nil {
		return err
	}
	rec, _, err := loadRecord(o.RecordFile)
	if err != nil {
		return err
	}
	if rec.HooksFile != "" && rec.HooksFile != o.HooksFile && len(rec.Entries) > 0 {
		return fmt.Errorf("codex hooks: %s records entries written to %s; run `hook uninstall --agent codex` first", o.RecordFile, rec.HooksFile)
	}
	doc, err := loadHooks(o.HooksFile)
	if err != nil {
		return err
	}
	command := codexCommand(o.Launcher)
	events := codexEvents(reg)
	var entries []recordEntry
	for _, r := range rec.Entries {
		if !slices.Contains(events, r.Event) {
			doc.hooks[r.Event] = removeGroup(doc.hooks[r.Event], r)
			if len(doc.hooks[r.Event]) == 0 {
				delete(doc.hooks, r.Event)
			}
		}
	}
	for _, ev := range events {
		groups := doc.hooks[ev]
		var r *recordEntry
		if e, ok := findRecord(rec, ev); ok {
			r = &e
		}
		idx, st := locate(groups, ev, r, command)
		if st == locEdited {
			if r != nil { // edited by the user: left as it is, still recorded
				r.Group = idx
				entries = append(entries, *r)
			}
			continue
		}
		g, err := json.Marshal(codexGroupFor(ev, command))
		if err != nil {
			return err
		}
		if st == locOurs {
			groups[idx] = g
		} else {
			groups = append(groups, g)
			idx = len(groups) - 1
		}
		doc.hooks[ev] = groups
		entries = append(entries, recordEntry{
			Event: ev, Group: idx, Handler: 0, Command: command,
			Hash: codexHash(ev, command),
			Key:  stateKey(o.HooksFile, ev, idx, 0),
		})
	}
	hb, err := doc.marshal()
	if err != nil {
		return err
	}
	rb, err := json.MarshalIndent(codexRecord{HooksFile: o.HooksFile, Entries: entries}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(o.HooksFile), 0o755); err != nil {
		return fmt.Errorf("write %s: %w", o.HooksFile, err)
	}
	// The record first: a failure between the two writes leaves a record of
	// entries that are not (yet) in the file, which a reinstall repairs; the
	// other order leaves groups no record knows, and the lookup by command
	// adopts them as well.
	if err := os.MkdirAll(filepath.Dir(o.RecordFile), 0o700); err != nil {
		return fmt.Errorf("write %s: %w", o.RecordFile, err)
	}
	if err := writeFileMode(o.RecordFile, append(rb, '\n'), 0o600); err != nil {
		return err
	}
	return WriteFileSafely(o.HooksFile, hb)
}

type location int

const (
	locAbsent location = iota // no group of clued's
	locOurs                   // a group exactly as clued writes it
	locEdited                 // a group of clued's that the user changed
)

// locate finds clued's group for an event: by the command the record names
// or the current one, wherever it stands, else the group at the recorded
// index when it still runs clued's launcher (a command edited).
func locate(groups []json.RawMessage, ev string, r *recordEntry, command string) (int, location) {
	cands := []string{command}
	if r != nil && r.Command != command {
		cands = append(cands, r.Command)
	}
	for i, g := range groups {
		if cmds := groupCommands(g); len(cmds) == 1 && slices.Contains(cands, cmds[0]) {
			if sameGroup(g, codexGroupFor(ev, cmds[0])) {
				return i, locOurs
			}
			return i, locEdited
		}
	}
	if r != nil && r.Group < len(groups) {
		for _, c := range groupCommands(groups[r.Group]) {
			if strings.Contains(c, "clued-hook") {
				return r.Group, locEdited
			}
		}
	}
	return -1, locAbsent
}

// sameGroup reports whether the raw group is the one codexGroup describes,
// field for field.
func sameGroup(raw json.RawMessage, want codexGroup) bool {
	b, err := json.Marshal(want)
	if err != nil {
		return false
	}
	var x, y any
	if json.Unmarshal(raw, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	return reflect.DeepEqual(x, y)
}

func findRecord(rec codexRecord, event string) (recordEntry, bool) {
	for _, r := range rec.Entries {
		if r.Event == event {
			return r, true
		}
	}
	return recordEntry{}, false
}

// removeGroup drops the group the record entry describes, if it is still
// exactly clued's (wherever it stands now).
func removeGroup(groups []json.RawMessage, r recordEntry) []json.RawMessage {
	if i, st := locate(groups, r.Event, &r, r.Command); st == locOurs {
		return slices.Delete(groups, i, i+1)
	}
	return groups
}

// CodexCheck reports the state of each entry: one result per event clued
// installs, then one per foreign entry. Until the trust table is written,
// an entry that is current is `untrusted`.
func CodexCheck(reg *agenthook.Registry, opts CodexOptions) ([]CheckResult, error) {
	o, err := opts.Resolve()
	if err != nil {
		return nil, err
	}
	rec, _, err := loadRecord(o.RecordFile)
	if err != nil {
		return nil, err
	}
	doc, err := loadHooks(o.HooksFile)
	if err != nil {
		return nil, err
	}
	install := "run `mind-palace hook install --agent codex`"
	command := codexCommand(o.Launcher)
	var out []CheckResult
	owned := map[string]bool{} // event:group of recorded entries
	if rec.HooksFile != "" && rec.HooksFile != o.HooksFile {
		rec = codexRecord{} // another file's record says nothing about this one
	}
	for _, ev := range codexEvents(reg) {
		var r *recordEntry
		if e, ok := findRecord(rec, ev); ok {
			r = &e
		}
		idx, st := locate(doc.hooks[ev], ev, r, command)
		switch {
		case r == nil || st == locAbsent:
			reason := "no entry of clued's is recorded for " + ev
			if r != nil {
				reason = "the recorded entry is gone from " + o.HooksFile
			}
			out = append(out, CheckResult{ev, CheckMissing, reason, install})
			continue
		case st == locEdited:
			owned[fmt.Sprintf("%s:%d", ev, idx)] = true
			out = append(out, CheckResult{ev, CheckModified, "the entry was edited after clued wrote it", "restore it, or remove it and " + install})
			continue
		}
		owned[fmt.Sprintf("%s:%d", ev, idx)] = true
		if r.Command != command || r.Hash != codexHash(ev, command) {
			out = append(out, CheckResult{ev, CheckOutdated, "the entry differs from what an install writes now", install})
		} else {
			out = append(out, CheckResult{ev, CheckUntrusted, "trust state not checked yet: the trust table is not read", install})
		}
	}
	events := make([]string, 0, len(doc.hooks))
	for ev := range doc.hooks {
		events = append(events, ev)
	}
	slices.Sort(events)
	for _, ev := range events {
		for gi, g := range doc.hooks[ev] {
			if owned[fmt.Sprintf("%s:%d", ev, gi)] {
				continue
			}
			for _, c := range groupCommands(g) {
				if isCluedCommand(c) {
					out = append(out, CheckResult{ev, CheckForeign, "an entry runs clued's launcher but clued did not write it", "remove it, or " + install})
				}
			}
		}
	}
	return out, nil
}

// CodexUninstall removes the entries the record lists from hooks.json (those
// still as clued wrote them), leaving every other entry; a hooks.json left
// with nothing is removed. The record goes last. Without a record it does
// nothing.
func CodexUninstall(opts CodexOptions) error {
	o, err := opts.Resolve()
	if err != nil {
		return err
	}
	rec, ok, err := loadRecord(o.RecordFile)
	if err != nil || !ok {
		return err
	}
	file := o.HooksFile
	if rec.HooksFile != "" {
		file = rec.HooksFile
	}
	doc, err := loadHooks(file)
	if err != nil {
		return err
	}
	for _, r := range rec.Entries {
		doc.hooks[r.Event] = removeGroup(doc.hooks[r.Event], r)
		if len(doc.hooks[r.Event]) == 0 {
			delete(doc.hooks, r.Event)
		}
	}
	if fi, err := os.Lstat(file); err == nil {
		// A symlink (a dotfiles checkout) is written through, never removed.
		if len(doc.hooks) == 0 && len(doc.top) <= 1 && fi.Mode()&os.ModeSymlink == 0 {
			if err := os.Remove(file); err != nil {
				return fmt.Errorf("remove %s: %w", file, err)
			}
		} else {
			b, err := doc.marshal()
			if err != nil {
				return err
			}
			if err := WriteFileSafely(file, b); err != nil {
				return err
			}
		}
	}
	if err := os.Remove(o.RecordFile); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
