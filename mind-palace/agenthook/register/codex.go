package register

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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

func codexGroupFor(event, command string) codexGroup {
	h := codexHandler{Type: "command", Command: command, Timeout: codexTimeout(event)}
	if event == "SessionStart" {
		h.AdditionalContextLimit = codex.ContextLimit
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
		idx := -1
		if r, ok := findRecord(rec, ev); ok && r.Group < len(groups) {
			if cmds := groupCommands(groups[r.Group]); len(cmds) == 1 && cmds[0] == r.Command {
				idx = r.Group
			} else {
				entries = append(entries, r) // edited by the user: left as it is
				continue
			}
		}
		g, err := json.Marshal(codexGroupFor(ev, command))
		if err != nil {
			return err
		}
		if idx >= 0 {
			groups[idx] = g
		} else {
			groups = append(groups, g)
			idx = len(groups) - 1
		}
		doc.hooks[ev] = groups
		entries = append(entries, recordEntry{
			Event: ev, Group: idx, Handler: 0, Command: command,
			Hash: codex.DefinitionHash(ev, "", command, codexTimeout(ev)),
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
	if err := WriteFileSafely(o.HooksFile, hb); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(o.RecordFile), 0o700); err != nil {
		return fmt.Errorf("write %s: %w", o.RecordFile, err)
	}
	return writeFileMode(o.RecordFile, append(rb, '\n'), 0o600)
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
// clued's unedited one (at its index, or wherever the same command stands).
func removeGroup(groups []json.RawMessage, r recordEntry) []json.RawMessage {
	match := func(i int) bool {
		cmds := groupCommands(groups[i])
		return len(cmds) == 1 && cmds[0] == r.Command
	}
	if r.Group < len(groups) && match(r.Group) {
		return slices.Delete(groups, r.Group, r.Group+1)
	}
	for i := range groups {
		if match(i) {
			return slices.Delete(groups, i, i+1)
		}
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
	for _, ev := range codexEvents(reg) {
		r, ok := findRecord(rec, ev)
		if !ok {
			out = append(out, CheckResult{ev, CheckMissing, "no entry of clued's is recorded for " + ev, install})
			continue
		}
		owned[fmt.Sprintf("%s:%d", ev, r.Group)] = true
		groups := doc.hooks[ev]
		if r.Group >= len(groups) {
			out = append(out, CheckResult{ev, CheckMissing, "the recorded entry is gone from " + o.HooksFile, install})
			continue
		}
		cmds := groupCommands(groups[r.Group])
		switch {
		case len(cmds) != 1 || cmds[0] != r.Command:
			out = append(out, CheckResult{ev, CheckModified, "the entry was edited after clued wrote it", "restore it, or remove it and " + install})
		case r.Command != command || r.Hash != codex.DefinitionHash(ev, "", command, codexTimeout(ev)):
			out = append(out, CheckResult{ev, CheckOutdated, "the entry differs from what an install writes now", install})
		default:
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
