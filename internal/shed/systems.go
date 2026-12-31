package shed

import (
	"bytes"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
)

// System is an operating system a laptop runs.
type System string

// The systems managed settings are rendered for.
const (
	Mac     System = "macOS"
	Windows System = "Windows"
)

// of is the value of the two that is s's own.
func of[T any](s System, mac, windows T) T {
	if s == Windows {
		return windows
	}
	return mac
}

// SettingsOn are the managed settings every laptop on a system gets: the
// estate's, with the system's own on top.
func (i Intune) SettingsOn(s System) map[string]any {
	return Layer(i.Settings, of(s, i.MacSettings, i.WindowsSettings))
}

// SettingsOn are the managed settings the ring's people get on a system:
// base, the ring's, then the ring's own for the system.
func (r SettingsRing) SettingsOn(s System, base map[string]any) map[string]any {
	return Layer(Layer(base, r.Settings), of(s, r.MacSettings, r.WindowsSettings))
}

// CodexOn is the ring's Codex managed config on a system as a TOML
// document, or empty when it has none. The system's own is merged onto
// the ring's as Codex merges two configs: table by table, and any other
// value, a list too, replaces the ring's. A document with nothing to
// merge stays as it was written.
func (r SettingsRing) CodexOn(s System) (string, error) {
	own := of(s, r.MacCodex, r.WindowsCodex)
	switch {
	case own == nil:
		return codexTOML(r.Codex)
	case r.Codex == nil:
		return codexTOML(own)
	}
	base, err := codexTables(r.Codex)
	if err != nil {
		return "", err
	}
	add, err := codexTables(own)
	if err != nil {
		return "", err
	}
	return codexTOML(mergeTables(base, add))
}

// NamesWindowsCodex is whether any settings ring says anything of Codex on
// Windows, an empty config too: that one takes away what was written.
func (i Intune) NamesWindowsCodex() bool {
	return slices.ContainsFunc(i.SettingsRings, func(r SettingsRing) bool { return r.Codex != nil || r.WindowsCodex != nil })
}

// CodexRequired is the part of a Codex config that its requirements.toml
// takes and holds a person to: the model provider, and the definitions.
func CodexRequired(doc string) (string, error) {
	all, err := codexTables(doc)
	if err != nil {
		return "", err
	}
	required := map[string]any{}
	for _, k := range []string{"model_provider", "model_providers"} {
		if v, ok := all[k]; ok {
			required[k] = v
		}
	}
	return codexTOML(required)
}

func mergeTables(base, add map[string]any) map[string]any {
	out := maps.Clone(base)
	for k, v := range add {
		b, table := out[k].(map[string]any)
		a, tables := v.(map[string]any)
		if table && tables {
			out[k] = mergeTables(b, a)
		} else {
			out[k] = v
		}
	}
	return out
}

// codexTOML is a Codex config, a TOML document or a map, as a document.
func codexTOML(config any) (string, error) {
	switch c := config.(type) {
	case nil:
		return "", nil
	case string:
		if _, err := codexTables(c); err != nil {
			return "", err
		}
		if !strings.HasSuffix(c, "\n") {
			c += "\n"
		}
		return c, nil
	case map[string]any:
		var b bytes.Buffer
		if err := toml.NewEncoder(&b).Encode(c); err != nil {
			return "", err
		}
		return b.String(), nil
	default:
		return "", fmt.Errorf("is a TOML document or a map, not a %T", c)
	}
}

// codexTables is a Codex config, a TOML document or a map, as a map.
func codexTables(config any) (map[string]any, error) {
	switch c := config.(type) {
	case string:
		var out map[string]any
		_, err := toml.Decode(c, &out)
		return out, err
	case map[string]any:
		return c, nil
	default:
		return nil, fmt.Errorf("is a TOML document or a map, not a %T", c)
	}
}
