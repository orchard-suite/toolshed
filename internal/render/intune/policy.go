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

// Settings are the Claude Code managed settings every laptop gets: the
// estate's, and each marketplace the shed names, kept up to date.
func Settings(s *shed.Shed, in shed.Intune) map[string]any {
	out := map[string]any{}
	for k, v := range in.Settings {
		out[k] = v
	}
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
	base := Settings(s, in)
	var out, ringed []string
	var objs []Object
	for _, r := range in.SettingsRings {
		ringed = append(ringed, r.Groups...)
	}
	if len(laptops) > 0 {
		o, err := policy(in, "", base, "", laptops, unique(ringed))
		if err != nil {
			return nil, err
		}
		objs = append(objs, o...)
	}
	for _, r := range in.SettingsRings {
		codex, err := r.CodexTOML()
		if err != nil {
			return nil, fmt.Errorf("settings ring %s: codex: %w", r.Name, err)
		}
		o, err := policy(in, r.Name, shed.Layer(base, r.Settings), codex, unique(r.Groups), unique(out))
		if err != nil {
			return nil, fmt.Errorf("settings ring %s: %w", r.Name, err)
		}
		objs = append(objs, o...)
		out = append(out, r.Groups...)
	}
	return objs, nil
}

// policy is one Claude Code policy as a macOS profile and a Windows
// remediation, and a Codex config's macOS profile when it has one. The
// Windows remediation keeps both harnesses: it writes the Codex config
// into each person's profile, or removes the one it wrote.
func policy(in shed.Intune, ring string, settings map[string]any, codex string, groups, exclude []string) ([]Object, error) {
	js, err := json.Marshal(settings)
	if err != nil {
		return nil, err
	}
	keys, err := plistKeys(settings)
	if err != nil {
		return nil, err
	}
	ps, err := fill("policy-windows.ps1", powershell, map[string]string{
		"SETTINGS": base64.StdEncoding.EncodeToString(js),
		"CODEX":    base64.StdEncoding.EncodeToString([]byte(codex)),
	})
	if err != nil {
		return nil, err
	}
	name := func(what, os string) string {
		if ring == "" {
			return in.Prefix + " | " + what + " (" + os + ")"
		}
		return in.Prefix + " | " + what + " | " + ring + " (" + os + ")"
	}
	out := []Object{
		preferences(name("Claude Code policy", "macOS"), MacBundle, "claude-code.xml", keys, groups, exclude),
		health(in, name("Claude Code policy", "Windows"), ps, groups),
	}
	out[1].Exclude = exclude
	if codex != "" {
		keys := "<key>config_toml_base64</key><string>" + base64.StdEncoding.EncodeToString([]byte(codex)) + "</string>"
		out = append(out, preferences(name("Codex config", "macOS"), CodexMacBundle, "codex.xml", keys, groups, exclude))
	}
	return out, nil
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
