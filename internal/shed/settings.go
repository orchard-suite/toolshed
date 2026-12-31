package shed

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// SettingsRing gives the people in its groups managed settings beyond
// what every laptop gets: Claude Code settings layered onto the Intune
// settings, and a Codex managed config. Rings are read in order, and a
// person in two gets only the first that lists them.
type SettingsRing struct {
	Name string `yaml:"name" json:"name"`
	// Groups are the directory group ids of the ring's people or
	// laptops. A ring has no people: an installer assigns by group.
	Groups []string `yaml:"groups" json:"groups"`
	// Settings are Claude Code managed settings layered onto the
	// estate's (see Layer).
	Settings map[string]any `yaml:"settings,omitempty" json:"settings,omitempty"`
	// Codex is Codex's managed config: a TOML document, or a map
	// written as one.
	Codex any `yaml:"codex,omitempty" json:"codex,omitempty"`
	// What the ring's people get on one system alone, on top of Settings
	// and Codex, for a value that differs by system, such as a path.
	MacSettings     map[string]any `yaml:"macSettings,omitempty" json:"macSettings,omitempty"`
	WindowsSettings map[string]any `yaml:"windowsSettings,omitempty" json:"windowsSettings,omitempty"`
	MacCodex        any            `yaml:"macCodex,omitempty" json:"macCodex,omitempty"`
	WindowsCodex    any            `yaml:"windowsCodex,omitempty" json:"windowsCodex,omitempty"`
	// Keep is how the ring's laptops get their tools: empty from the
	// packs, beside, or alone.
	Keep string `yaml:"keep,omitempty" json:"keep,omitempty"`
}

// wholeKeys are Claude Code settings it never merges across sources: the
// highest source's value applies whole, so a ring's replaces the base's.
var wholeKeys = []string{"fallbackModel", "modelPicker", "availableModels"}

// Layer is the settings a ring's people get: base with add on top, as
// Claude Code would combine two sources. Objects merge key by key, a
// list adds the entries it lacks, and any other value replaces the
// base's, except the keys Claude Code takes whole from one source, and
// modelSettings, which it resolves one model at a time. base is not
// changed.
func Layer(base, add map[string]any) map[string]any {
	out := deepCopy(base).(map[string]any)
	for k, v := range add {
		switch {
		case slices.Contains(wholeKeys, k):
			out[k] = deepCopy(v)
		case k == "modelSettings":
			b, _ := out[k].(map[string]any)
			a, ok := v.(map[string]any)
			if !ok || b == nil {
				out[k] = deepCopy(v)
				continue
			}
			m := maps.Clone(b)
			for model, s := range a {
				m[model] = deepCopy(s)
			}
			out[k] = m
		default:
			out[k] = merge(out[k], v)
		}
	}
	return out
}

func merge(base, add any) any {
	switch a := add.(type) {
	case map[string]any:
		b, ok := base.(map[string]any)
		if !ok {
			return deepCopy(a)
		}
		out := maps.Clone(b)
		for k, v := range a {
			out[k] = merge(b[k], v)
		}
		return out
	case []any:
		b, ok := base.([]any)
		if !ok {
			return deepCopy(a)
		}
		out := slices.Clone(b)
		for _, v := range a {
			if !slices.ContainsFunc(out, func(e any) bool { return same(e, v) }) {
				out = append(out, deepCopy(v))
			}
		}
		return out
	default:
		return add
	}
}

func same(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}

func deepCopy(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, e := range t {
			out[k] = deepCopy(e)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = deepCopy(e)
		}
		return out
	default:
		return t
	}
}

// checkSettingsRings names what is wrong with the settings rings under
// path p.
func checkSettingsRings(p string, rings []SettingsRing) Invalid {
	var out Invalid
	add := func(path, format string, a ...any) {
		out = append(out, Issue{Path: path, Message: fmt.Sprintf(format, a...)})
	}
	names, holder := map[string]bool{}, map[string]string{}
	for i, r := range rings {
		rp := fmt.Sprintf("%s.settingsRings[%d]", p, i)
		switch {
		case strings.TrimSpace(r.Name) == "":
			add(rp+".name", "is required")
		case strings.Contains(r.Name, "|"):
			add(rp+".name", "may not hold a bar: it names the ring's Intune objects")
		case names[strings.ToLower(r.Name)]:
			add(rp+".name", "%q is listed twice", r.Name)
		}
		names[strings.ToLower(r.Name)] = true
		if len(r.Groups) == 0 {
			add(rp+".groups", "is required: the groups whose people get the ring")
		}
		for j, g := range r.Groups {
			gp := fmt.Sprintf("%s.groups[%d]", rp, j)
			if !guid.MatchString(g) {
				add(gp, "must be a group id")
				continue
			}
			if was, ok := holder[strings.ToLower(g)]; ok {
				add(gp, "is in ring %q already, which its people get first", was)
				continue
			}
			holder[strings.ToLower(g)] = r.Name
		}
		if len(r.Settings)+len(r.MacSettings)+len(r.WindowsSettings) == 0 &&
			r.Codex == nil && r.MacCodex == nil && r.WindowsCodex == nil && r.Keep == "" {
			add(rp, "names settings, a codex config, or how its laptops are kept")
		}
		out = append(out, checkSettings(rp+".settings", r.Settings)...)
		out = append(out, checkSettings(rp+".macSettings", r.MacSettings)...)
		out = append(out, checkSettings(rp+".windowsSettings", r.WindowsSettings)...)
		for _, c := range []struct {
			key    string
			config any
		}{{"codex", r.Codex}, {"macCodex", r.MacCodex}, {"windowsCodex", r.WindowsCodex}} {
			if _, err := codexTOML(c.config); err != nil {
				add(rp+"."+c.key, "%s", err)
			}
		}
	}
	return out
}

// checkSettings names the managed settings the shed writes itself, and
// each value a preference profile cannot hold.
func checkSettings(p string, settings map[string]any) Invalid {
	var out Invalid
	for _, k := range ownKeys {
		if _, ok := settings[k]; ok {
			out = append(out, Issue{Path: p + "." + k, Message: "is written by Toolshed from the rest of the shed"})
		}
	}
	for _, k := range slices.Sorted(maps.Keys(settings)) {
		out = append(out, checkValue(p+"."+k, settings[k])...)
	}
	return out
}

func checkValue(p string, v any) Invalid {
	switch t := v.(type) {
	case string, bool, int, float64:
		return nil
	case []any:
		var out Invalid
		for i, e := range t {
			out = append(out, checkValue(fmt.Sprintf("%s[%d]", p, i), e)...)
		}
		return out
	case map[string]any:
		var out Invalid
		for _, k := range slices.Sorted(maps.Keys(t)) {
			out = append(out, checkValue(p+"."+k, t[k])...)
		}
		return out
	case nil:
		return Invalid{{Path: p, Message: "has no value: to blank an environment variable, give it \"\""}}
	default:
		return Invalid{{Path: p, Message: fmt.Sprintf("a %T has no place in managed settings", v)}}
	}
}
