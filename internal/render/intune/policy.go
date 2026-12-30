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
		o, err := policy(s, in, shed.SettingsRing{Keep: in.Keep, Groups: laptops}, base, "", unique(ringed))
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
		o, err := policy(s, in, r, shed.Layer(base, r.Settings), codex, unique(out))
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
// remediation keeps both harnesses: it writes the Codex config into each
// person's profile, or removes the one it wrote. The base is a ring with
// no name.
func policy(s *shed.Shed, in shed.Intune, r shed.SettingsRing, settings map[string]any, codex string, exclude []string) ([]Object, error) {
	groups := unique(r.Groups)
	js, err := json.Marshal(settings)
	if err != nil {
		return nil, err
	}
	keys, err := plistKeys(settings)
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
		"CODEX":    base64.StdEncoding.EncodeToString([]byte(codex)),
		"HELPER":   "",
		"STARTED":  "",
	}
	var out []Object
	if r.Keep == shed.Alone {
		// A Mac's profile would win over the settings that name the
		// helper, which the keeper's script writes on the machine itself.
		started, err := json.Marshal(shed.Layer(settings, starter(windowsHelper(in))))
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
	windows := health(in, name("Claude Code policy", "Windows"), ps, groups)
	windows.Exclude = exclude
	out = append(out, windows)
	if codex != "" {
		keys := "<key>config_toml_base64</key><string>" + base64.StdEncoding.EncodeToString([]byte(codex)) + "</string>"
		out = append(out, preferences(name("Codex config", "macOS"), CodexMacBundle, "codex.xml", keys, groups, exclude))
	}
	if r.Keep == "" {
		return out, nil
	}
	kept, err := kept(s, in, r.Keep, js, name)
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
