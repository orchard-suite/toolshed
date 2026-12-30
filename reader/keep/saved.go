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
	// Marketplace is the plugin's old one, which is switched off.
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
// machine holds and has in place is on from Market and off everywhere
// else, and one its person does not hold is off everywhere. A held
// plugin that is not in place yet is left out, so an older copy goes on
// working until then.
func (s Saved) Plugins(l *List) map[string]bool {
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
		if t.Marketplace != "" {
			on[t.Name+"@"+t.Marketplace] = false
		}
	}
	return on
}

// Policy is the Claude Code settings a machine starts with: base, the
// estate's own managed settings, with this machine's plugins on it. It
// fails when nothing is saved, or when the saved list is not signed by
// the estate's key, and then the estate's own settings apply as they are.
func Policy(dir string, base map[string]any, keys []*ecdsa.PublicKey) (map[string]any, error) {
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
	for k, on := range s.Plugins(l) {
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
