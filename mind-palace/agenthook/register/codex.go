package register

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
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

// CodexRecordName is the record of what an install wrote, in clued's config
// folder; LauncherName the hook launcher, in its bin folder.
const (
	CodexRecordName = "codex-hooks.json"
	LauncherName    = "clued-hook"
)

// CodexRecorded reports whether the record at path exists as a regular
// file, or a link to one (the installer writes through a link): Codex's
// hooks were installed by clued and not uninstalled since.
func CodexRecorded(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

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
	// CheckUnreachable: the entry is current but the launcher it runs cannot
	// reach clued (no launcher, or its plugin-root names no plugin root), so
	// Codex would run it as a silent no-op.
	CheckUnreachable CheckState = "unreachable"
	// CheckUntrusted: the entry is current but config.toml's trust table does
	// not hold the hash clued computes for it.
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
		// Always clued's own data folder, never $CLAUDE_PLUGIN_DATA: Claude
		// Code sets that to a folder per plugin id for hook processes only, so
		// the Codex launcher would move with whoever ran the install.
		h, err := os.UserHomeDir()
		if err != nil {
			return o, fmt.Errorf("codex hooks: no home directory: %w", err)
		}
		data := filepath.Join(h, ".claude", "plugins", "data", "clued")
		if o.RecordFile == "" {
			o.RecordFile = filepath.Join(data, CodexRecordName)
		}
		if o.Launcher == "" {
			o.Launcher = filepath.Join(data, "bin", LauncherName)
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

// codexTimeout is the timeout of an event's entry. Codex clamps SessionEnd
// and Interrupt to 1..3 s (default 1); 3, the top of the clamp, leaves the
// launcher, the shim, the binary's start and the detach of the background
// run the most time, and is written explicitly so the hash does not rest on
// how Codex fills a default.
func codexTimeout(event string) int {
	if event == "SessionEnd" || event == "Interrupt" {
		return 3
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

// codexHandler is the handler of an entry. It sets no
// additionalContextLimit: Codex's default (2500 tokens, design 0030) is what
// clued would write, and a key written adds a trust-hash input no recording
// has observed.
type codexHandler struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	Timeout int    `json:"timeout,omitempty"`
}

type codexGroup struct {
	Hooks []codexHandler `json:"hooks"`
}

// codexHash is Codex's hash of the entry codexGroupFor writes.
func codexHash(event, command string) string {
	h := codexGroupFor(event, command).Hooks[0]
	return codex.DefinitionHash(event, "", command, h.Timeout)
}

func codexGroupFor(event, command string) codexGroup {
	return codexGroup{Hooks: []codexHandler{{Type: "command", Command: command, Timeout: codexTimeout(event)}}}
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
// what was written is saved. It then writes Codex's trust table for each entry it wrote (not for an
// edited one, which the user must review) in config.toml, and removes the
// rows of positions its entries no longer stand at; a config.toml that does
// not parse stops the install before any file is written (ErrTomlUnparsable).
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
	var trust []TrustEntry
	keep := map[string]bool{} // keys of edited entries: their trust is the user's call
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
			if r != nil { // edited by the user: left as it is, still recorded, never trusted
				r.Group = idx
				r.Key = stateKey(o.HooksFile, ev, idx, 0)
				keep[r.Key] = true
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
		e := recordEntry{
			Event: ev, Group: idx, Handler: 0, Command: command,
			Hash: codexHash(ev, command),
			Key:  stateKey(o.HooksFile, ev, idx, 0),
		}
		entries = append(entries, e)
		trust = append(trust, TrustEntry{Key: e.Key, Hash: e.Hash})
	}
	// Keys an earlier install trusted that no entry of ours stands at now.
	var stale []TrustEntry
	for _, r := range rec.Entries {
		if r.Key == "" || keep[r.Key] || slices.ContainsFunc(trust, func(t TrustEntry) bool { return t.Key == r.Key }) {
			continue
		}
		stale = append(stale, TrustEntry{Key: r.Key, Hash: r.Hash})
	}
	// Computed before anything is written: a config.toml that does not parse
	// stops the install with every file as it was.
	var tomlOut []byte
	tomlIn, err := os.ReadFile(o.ConfigToml)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if tomlOut, err = removeTrustIf(tomlIn, stale); err == nil {
		tomlOut, err = setTrust(tomlOut, trust)
	}
	if err != nil {
		return fmt.Errorf("%s: %w", o.ConfigToml, err)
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
	if err := WriteFileSafely(o.HooksFile, hb); err != nil {
		return err
	}
	if bytes.Equal(tomlOut, tomlIn) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(o.ConfigToml), 0o755); err != nil {
		return fmt.Errorf("write %s: %w", o.ConfigToml, err)
	}
	return writeFileMode(o.ConfigToml, tomlOut, 0o600)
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

// launcherProblem says why the launcher cannot reach clued, "" when it can:
// it must exist, and the plugin-root file next to its bin folder must name a
// folder holding scripts/clued (the layout hooks/register-hooks writes).
func launcherProblem(launcher string) string {
	if fi, err := os.Stat(launcher); err != nil || fi.IsDir() {
		return "the launcher " + launcher + " is missing"
	}
	pr := pluginRootFile(launcher)
	b, err := os.ReadFile(pr)
	if err != nil {
		return "the launcher's " + pr + " is missing"
	}
	if root := launcherRoot(b); !holdsClued(root) {
		return "the launcher's plugin-root names " + root + ", which holds no clued plugin (an update removed it?)"
	}
	return ""
}

// pluginRootFile is the plugin-root file a launcher reads: next to its bin
// folder.
func pluginRootFile(launcher string) string {
	return filepath.Join(filepath.Dir(filepath.Dir(launcher)), "plugin-root")
}

// launcherRoot is the folder the launcher reads from a plugin-root file
// holding b: its $(cat) strips the trailing newlines and nothing else.
func launcherRoot(b []byte) string { return strings.TrimRight(string(b), "\n") }

// holdsClued reports whether root is a plugin folder of clued's: an absolute
// path (a relative one would be taken from the directory of whoever reads it)
// to a folder holding the scripts/clued the launcher runs.
func holdsClued(root string) bool {
	root = nativePath(runtime.GOOS, root)
	if !filepath.IsAbs(root) {
		return false
	}
	fi, err := os.Stat(filepath.Join(root, "scripts", "clued"))
	return err == nil && !fi.IsDir()
}

// nativePath is p as the OS names it. On Windows register-hooks runs in Git
// Bash and writes /c/Users/…, which is c:/Users/….
func nativePath(goos, p string) string {
	if goos != "windows" || len(p) < 2 || p[0] != '/' || !isLetter(p[1]) || (len(p) > 2 && p[2] != '/') {
		return p
	}
	if len(p) == 2 {
		return p[1:] + ":/"
	}
	return p[1:2] + ":" + p[2:]
}

func isLetter(c byte) bool { return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' }

// stalePluginRoot reports whether the plugin-root file at path is missing or
// names no clued plugin.
func stalePluginRoot(path string) (bool, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return !holdsClued(launcherRoot(b)), nil
}

// errRootRepaired stops a repair whose plugin-root became valid meanwhile.
var errRootRepaired = errors.New("plugin-root already names a clued plugin")

// RepairPluginRoot points the Codex launcher's plugin-root at pluginRoot, and
// reports whether it did. A Codex plugin update removes the old version's
// folder, and otherwise only hooks/register-hooks (a Claude Code session, or
// a run of it) writes plugin-root, so without this a Codex-only user's hooks
// stay silent no-ops. It writes only when pluginRoot holds clued, the install
// record exists and the current value is missing, empty or names no clued
// plugin; a value naming one is left byte-identical, whoever wrote it (Claude
// Code shares the file). A root holding a line break is refused: the file is
// one line.
//
// The value is read again just before the rename. register-hooks takes no
// lock, so a value it renames in between that read and the rename is still
// overwritten, with another clued root; the next Claude Code session start
// writes its own again.
func RepairPluginRoot(opts CodexOptions, pluginRoot string) (bool, error) {
	if !holdsClued(pluginRoot) {
		return false, nil
	}
	if strings.ContainsAny(pluginRoot, "\r\n") {
		return false, fmt.Errorf("the plugin folder %q holds a line break", pluginRoot)
	}
	o, err := opts.Resolve()
	if err != nil {
		return false, err
	}
	if _, err := os.Stat(o.RecordFile); errors.Is(err, os.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	pr := pluginRootFile(o.Launcher)
	if stale, err := stalePluginRoot(pr); err != nil || !stale {
		return false, err
	}
	err = writeFileChecked(pr, []byte(pluginRoot+"\n"), 0o644, func() error {
		stale, err := stalePluginRoot(pr)
		if err == nil && !stale {
			return errRootRepaired
		}
		return err
	})
	if errors.Is(err, errRootRepaired) {
		return false, nil
	}
	return err == nil, err
}

// CodexCheck reports the state of each entry: one result per event clued
// installs, then one per foreign entry. An entry that is current is
// `unreachable` when its launcher cannot reach clued, else `ok` when
// config.toml's trust table holds the hash clued computes for it, else
// `untrusted`. That hash is clued's own (codex.DefinitionHash), so the check
// catches a missing, stale or edited trust row, not a Codex that hashes the
// entry differently: only Codex's /hooks listing the entry Active without a
// review shows that.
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
	trusted, terr := readTrust(o.ConfigToml)
	command := codexCommand(o.Launcher)
	unreachable := launcherProblem(o.Launcher)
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
			continue
		}
		key := stateKey(o.HooksFile, ev, idx, 0)
		switch got, has := trusted[key]; {
		case unreachable != "":
			out = append(out, CheckResult{ev, CheckUnreachable, unreachable + ", so Codex runs the entry as a no-op", "start a Claude Code session (it rewrites the launcher and plugin-root) or a Codex session with the clued plugin (its MCP servers repair a stale plugin-root), or run `register-hooks --codex`"})
		case terr != nil:
			out = append(out, CheckResult{ev, CheckUntrusted, "Codex's config.toml does not parse, so trust cannot be read", "fix " + o.ConfigToml + ", then run `register-hooks --codex`"})
		case !has:
			out = append(out, CheckResult{ev, CheckUntrusted, "no trust row for the entry's position " + key, "run `register-hooks --codex`"})
		case got != codexHash(ev, command):
			out = append(out, CheckResult{ev, CheckUntrusted, "the trust row's hash is not the one clued computes for the entry", "review it in Codex with `/hooks`"})
		default:
			out = append(out, CheckResult{ev, CheckOK, "installed and trusted", ""})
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
// still as clued wrote them) and their rows from config.toml's trust table,
// leaving every other entry and byte; a hooks.json this run removed an entry
// from and left with nothing is removed. The record goes last. Without a
// record it does nothing. A config.toml that does not parse is left as it is
// and reported (ErrTomlUnparsable) after the rest is done.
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
		if !filepath.IsAbs(rec.HooksFile) || filepath.Clean(rec.HooksFile) != rec.HooksFile {
			return fmt.Errorf("codex hooks: %s names %q as the hooks file, which is not a clean absolute path; remove the record by hand", o.RecordFile, rec.HooksFile)
		}
		file = rec.HooksFile
	}
	doc, err := loadHooks(file)
	if err != nil {
		return err
	}
	removed := 0
	var keys []TrustEntry
	for _, r := range rec.Entries {
		groups := doc.hooks[r.Event]
		i, st := locate(groups, r.Event, &r, r.Command)
		switch st {
		case locOurs:
			doc.hooks[r.Event] = slices.Delete(groups, i, i+1)
			removed++
			keys = append(keys, TrustEntry{Key: r.Key, Hash: r.Hash}, TrustEntry{Key: stateKey(file, r.Event, i, 0), Hash: r.Hash})
		case locAbsent:
			keys = append(keys, TrustEntry{Key: r.Key, Hash: r.Hash})
		}
		if len(doc.hooks[r.Event]) == 0 {
			delete(doc.hooks, r.Event)
		}
	}
	if fi, err := os.Lstat(file); err == nil && removed > 0 {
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
	tomlErr := updateConfigToml(o.ConfigToml, func(b []byte) ([]byte, error) { return removeTrustIf(b, keys) })
	if err := os.Remove(o.RecordFile); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return tomlErr
}
