package intune

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/orchard-suite/toolshed/internal/shed"
)

// Preference domains the harnesses read managed settings from on a Mac.
// Two profiles for one domain on one Mac conflict, so a person gets
// exactly one of each.
const (
	MacBundle      = "com.anthropic.claudecode"
	CodexMacBundle = "com.openai.codex"
)

// Settings are the Claude Code managed settings every laptop on a system
// gets: the estate's, and each marketplace the shed names, kept up to
// date.
func Settings(s *shed.Shed, in shed.Intune, sys shed.System) map[string]any {
	out := in.SettingsOn(sys)
	if len(s.Marketplaces) == 0 {
		return out
	}
	markets := map[string]any{}
	for _, m := range s.Marketplaces {
		kind, rest, _ := strings.Cut(m.Source, ":")
		src := map[string]any{"source": kind}
		switch kind {
		case "github":
			src["repo"] = rest
		default:
			src["url"] = m.Address
		}
		markets[m.Name] = map[string]any{"source": src, "autoUpdate": true}
	}
	out["extraKnownMarketplaces"] = markets
	return out
}

// policies are the harness policies: the base, for every laptop pack's
// groups but the settings rings', and each ring's whole policy, for its
// groups but those of the rings before it. A person in two rings gets
// the first, and never two profiles for one domain.
func policies(s *shed.Shed, in shed.Intune, laptops []string) ([]Object, error) {
	var out, ringed []string
	var objs []Object
	for _, r := range in.SettingsRings {
		ringed = append(ringed, r.Groups...)
	}
	if len(laptops) > 0 {
		o, err := policy(s, in, shed.SettingsRing{Keep: in.Keep, Groups: laptops}, unique(ringed))
		if err != nil {
			return nil, err
		}
		objs = append(objs, o...)
	}
	for _, r := range in.SettingsRings {
		o, err := policy(s, in, r, unique(out))
		if err != nil {
			return nil, fmt.Errorf("settings ring %s: %w", r.Name, err)
		}
		objs = append(objs, o...)
		out = append(out, r.Groups...)
	}
	return objs, nil
}

// policy is a ring's Claude Code policy as a macOS profile and a Windows
// remediation, a Codex config's macOS profile when it has one, and what
// Tender needs to keep the ring's laptops when it does. The Windows
// remediation keeps both harnesses. In a shed whose rings name a Codex
// config it writes the ring's for the whole machine, or removes the one it
// wrote. The base is a ring with no name.
func policy(s *shed.Shed, in shed.Intune, r shed.SettingsRing, exclude []string) ([]Object, error) {
	groups := unique(r.Groups)
	mac := r.SettingsOn(shed.Mac, Settings(s, in, shed.Mac))
	windows := r.SettingsOn(shed.Windows, Settings(s, in, shed.Windows))
	macCodex, err := r.CodexOn(shed.Mac)
	if err != nil {
		return nil, fmt.Errorf("codex: %w", err)
	}
	windowsCodex, err := r.CodexOn(shed.Windows)
	if err != nil {
		return nil, fmt.Errorf("codex: %w", err)
	}
	js, err := json.Marshal(windows)
	if err != nil {
		return nil, err
	}
	keys, err := plistKeys(mac)
	if err != nil {
		return nil, err
	}
	name := func(what, os string) string {
		if r.Name == "" {
			return in.Prefix + " | " + what + " (" + os + ")"
		}
		return in.Prefix + " | " + what + " | " + r.Name + " (" + os + ")"
	}
	vars := map[string]string{
		"SETTINGS": base64.StdEncoding.EncodeToString(js),
		"CODEX":    "",
		"HELPER":   "",
		"STARTED":  "",
	}
	if in.NamesWindowsCodex() {
		required, err := shed.CodexRequired(windowsCodex)
		if err != nil {
			return nil, fmt.Errorf("codex: %w", err)
		}
		more, err := scripts.ReadFile("scripts/codex-windows.ps1")
		if err != nil {
			return nil, err
		}
		vars["KEEP"] = string(more)
		vars["DEFAULTS"] = base64.StdEncoding.EncodeToString([]byte(windowsCodex))
		vars["REQUIRED"] = base64.StdEncoding.EncodeToString([]byte(required))
	}
	var out []Object
	if r.Keep == shed.Alone {
		// A Mac's profile would win over the settings that name the
		// helper, which the keeper's script writes on the machine itself.
		started, err := json.Marshal(shed.Layer(windows, starter(windowsHelper(in))))
		if err != nil {
			return nil, err
		}
		vars["HELPER"], vars["STARTED"] = windowsHelper(in), base64.StdEncoding.EncodeToString(started)
	} else {
		out = append(out, preferences(name("Claude Code policy", "macOS"), MacBundle, "claude-code.xml", keys, groups, exclude))
	}
	ps, err := fill("policy-windows.ps1", powershell, vars)
	if err != nil {
		return nil, err
	}
	fix := health(in, name("Claude Code policy", "Windows"), ps, groups)
	fix.Exclude = exclude
	out = append(out, fix)
	if macCodex != "" {
		keys := "<key>config_toml_base64</key><string>" + base64.StdEncoding.EncodeToString([]byte(macCodex)) + "</string>"
		out = append(out, preferences(name("Codex config", "macOS"), CodexMacBundle, "codex.xml", keys, groups, exclude))
	}
	if r.Keep == "" {
		return out, nil
	}
	macJS, err := json.Marshal(mac)
	if err != nil {
		return nil, err
	}
	kept, err := kept(s, in, r.Keep, macJS, name)
	for i := range kept {
		kept[i].Groups, kept[i].Exclude = groups, exclude
	}
	return append(out, kept...), err
}

// preferences is a macOS app configuration: keys for one preference
// domain.
func preferences(name, bundle, file, keys string, groups, exclude []string) Object {
	return Object{
		Collection: Configurations,
		Name:       name,
		Body: map[string]any{
			"@odata.type":      "#microsoft.graph.macOSCustomAppConfiguration",
			"bundleId":         bundle,
			"fileName":         file,
			"configurationXml": base64.StdEncoding.EncodeToString([]byte(keys)),
		},
		Groups:  groups,
		Exclude: exclude,
	}
}
