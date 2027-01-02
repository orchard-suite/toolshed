package keep

import (
	"crypto/ecdsa"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// Market is the marketplace Tender keeps on a machine: a folder that
// holds the plugins its person is given.
const Market = "toolshed"

const savedFile = "kept.json"

// Saved is what a machine knows between passes: Toolshed's last good
// answer, and what this machine put where. The policy a harness starts
// with is read from it, so a start needs no network.
type Saved struct {
	Answer
	// Serial is the newest list's.
	Serial int64 `json:"serial"`
	// Mark is what Toolshed called its answer, so the next ask can say
	// it has that one.
	Mark string    `json:"mark,omitempty"`
	At   time.Time `json:"at"`
	// Placed is what is in place, by tool id.
	Placed map[string]Placed `json:"placed"`
	// Left are folders nothing starts from any more, which go once open
	// conversations are done with them.
	Left []Left `json:"left,omitempty"`
}

// Placed is one tool in place.
type Placed struct {
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
	// Path is what is in the person's own folders; Folder is what this
	// package holds behind it, under its own folder.
	Path   string `json:"path,omitempty"`
	Folder string `json:"folder,omitempty"`
	// Marketplace is the plugin's old one; a copy from it is switched off.
	Marketplace string `json:"marketplace,omitempty"`
}

// Left is a folder to remove after a time.
type Left struct {
	Folder string    `json:"folder"`
	After  time.Time `json:"after"`
}

// Load reads what is saved in dir. Nothing saved is an empty Saved.
func Load(dir string) (Saved, error) {
	s := Saved{Placed: map[string]Placed{}}
	b, err := os.ReadFile(filepath.Join(dir, savedFile))
	if os.IsNotExist(err) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return Saved{Placed: map[string]Placed{}}, err
	}
	if s.Placed == nil {
		s.Placed = map[string]Placed{}
	}
	return s, nil
}

func (s Saved) save(dir string) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return write(filepath.Join(dir, savedFile), b, 0o600)
}

// Plugins says which of the list's Claude Code plugins are on: one this
// machine holds and has in place is on from Market, and its old copy is
// off where there is one, and one its person does not hold is off
// everywhere. A held plugin that is not in place yet is left out, so an
// older copy goes on working until then.
//
// old says whether the machine has a plugin's old copy. With none, the
// old name is left out: Claude Code takes a managed "off" from any
// marketplace as a ban on the plugin's name, and then tests no plugin of
// that name, not even one in its own repository.
func (s Saved) Plugins(l *List, old func(plugin string) bool) map[string]bool {
	on := map[string]bool{}
	for _, t := range l.Tools {
		if t.Kind != Plugin || t.Harness == Codex {
			continue
		}
		held := slices.Contains(s.Held, t.ID())
		_, placed := s.Placed[t.ID()]
		if held && !placed {
			continue
		}
		on[t.Name+"@"+Market] = held
		if was := t.Name + "@" + t.Marketplace; t.Marketplace != "" && (!held || old(was)) {
			on[was] = false
		}
	}
	return on
}

// Copies answers whether a plugin, as name@marketplace, can load from
// what the Claude Code folder claude (~/.claude) says: it is installed
// there for any project, or the person's settings turn it on. A file that
// cannot be read may name it, so the answer is then yes.
func Copies(claude string) func(plugin string) bool {
	var installed struct {
		Plugins map[string]json.RawMessage `json:"plugins"`
	}
	var settings struct {
		Enabled map[string]any `json:"enabledPlugins"`
	}
	known := readKnown(filepath.Join(claude, "plugins", "installed_plugins.json"), &installed) &&
		readKnown(filepath.Join(claude, "settings.json"), &settings)
	return func(plugin string) bool {
		_, is := installed.Plugins[plugin]
		on, set := settings.Enabled[plugin]
		return !known || is || set && on != false
	}
}

// readKnown reads a JSON file into v, and says whether what it holds is
// known: a file that is not there holds nothing.
func readKnown(path string, v any) bool {
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return true
	}
	return err == nil && json.Unmarshal(b, v) == nil
}

// Policy is the Claude Code settings a machine starts with: base, the
// estate's own managed settings, with this machine's plugins on it.
// claude is the person's Claude Code folder, read for old copies. It
// fails when nothing is saved, or when the saved list is not signed by
// the estate's key, and then the estate's own settings apply as they are.
func Policy(dir, claude string, base map[string]any, keys []*ecdsa.PublicKey) (map[string]any, error) {
	s, err := Load(dir)
	if err != nil {
		return nil, err
	}
	l, err := Open(s.List, s.Signature, keys)
	if err != nil {
		return nil, err
	}
	out := maps.Clone(base)
	if out == nil {
		out = map[string]any{}
	}
	delete(out, "policyHelper")
	plugins := object(out, "enabledPlugins")
	copies := Copies(claude)
	old := func(plugin string) bool {
		on, set := plugins[plugin]
		return set && on != false || copies(plugin)
	}
	for k, on := range s.Plugins(l, old) {
		plugins[k] = on
	}
	out["enabledPlugins"] = plugins
	markets := object(out, "extraKnownMarketplaces")
	markets[Market] = map[string]any{
		"source":     map[string]any{"source": "directory", "path": filepath.Join(dir, "marketplace")},
		"autoUpdate": true,
	}
	out["extraKnownMarketplaces"] = markets
	return out, nil
}

// object is a copy of the object at key, or an empty one.
func object(m map[string]any, key string) map[string]any {
	if o, ok := m[key].(map[string]any); ok {
		return maps.Clone(o)
	}
	return map[string]any{}
}
