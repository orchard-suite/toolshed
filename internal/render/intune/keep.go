package intune

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/orchard-suite/toolshed/internal/shed"
)

// keptPack is the name the keeper's own marks go under, beside the packs'.
const keptPack = "Kept by Tender"

// helper is the name Tender answers Claude Code's policy helper under.
const helper = "claude-policy"

// How often a running Claude Code asks its helper again, and how long it
// waits for one answer, in milliseconds.
const (
	helperEvery   = 60_000
	helperTimeout = 10_000
)

func windowsHelper(in shed.Intune) string {
	return strings.TrimRight(in.WindowsBin, `\`) + `\` + helper + ".exe"
}

func macHelper(in shed.Intune) string { return strings.TrimRight(in.MacBin, "/") + "/" + helper }

// starter is the managed setting that has Claude Code start with the
// helper.
func starter(path string) map[string]any {
	return map[string]any{"policyHelper": map[string]any{"path": path, "timeoutMs": helperTimeout, "refreshIntervalMs": helperEvery}}
}

// packsOf keeps the packs from the laptops Tender keeps alone. The rings
// that are alone come first (the shed's check holds them to it), so what
// they leave is everyone else's. A profile that lets a service run is no
// pack: Tender needs it too.
func packsOf(in shed.Intune, objects []Object) []Object {
	if in.Keep == shed.Alone {
		return slices.DeleteFunc(objects, func(o Object) bool { return o.Collection != Configurations })
	}
	var kept []string
	for _, r := range in.SettingsRings {
		if r.Keep == shed.Alone {
			kept = append(kept, r.Groups...)
		}
	}
	for i := range objects {
		if len(kept) > 0 && objects[i].Collection != Configurations {
			objects[i].Exclude = unique(kept)
		}
	}
	return objects
}

// kept is what a ring's laptops need for Tender to keep their tools: the
// packs' own script for Tender alone, with the helper and the settings
// Claude Code starts with, and an end to what the packs left. settings are
// the ring's on a Mac; its Windows policy carries that system's.
func kept(s *shed.Shed, in shed.Intune, mode string, settings []byte, name func(what, os string) string) ([]Object, error) {
	t, err := s.KeeperTool()
	if err != nil {
		return nil, err
	}
	conf, err := yaml.Marshal(t.Service.Settings)
	if err != nil {
		return nil, fmt.Errorf("tool %s: settings: %w", t.Name, err)
	}
	start, err := json.Marshal(starter(macHelper(in)))
	if err != nil {
		return nil, err
	}
	alone := "no"
	if mode == shed.Alone {
		alone = "yes"
	}
	tools, services := []string{t.Name + "=" + t.Version}, []string{t.Name + "=" + base64.StdEncoding.EncodeToString(conf)}
	vars := map[string]string{"PACK": keptPack, "SERVED": strings.TrimRight(in.Served, "/"), "KEEPER": t.Name, "ALONE": alone}
	script := func(file, more string, quote func(string) string, vars map[string]string) (string, error) {
		b, err := scripts.ReadFile("scripts/" + more)
		if err != nil {
			return "", err
		}
		return fill(file, quote, with(vars, "KEEP", string(b)))
	}
	mac := with(vars, "BIN", in.MacBin)
	mac["TOOLS"], mac["SERVICES"], mac["HELPER"] = shellList(tools), shellList(services), macHelper(in)
	mac["POLICY"], mac["STARTER"] = base64.StdEncoding.EncodeToString(settings), base64.StdEncoding.EncodeToString(start)
	sh, err := script("tools-macos.sh", "keep-macos.sh", shellQuote, mac)
	if err != nil {
		return nil, err
	}
	win := with(vars, "BIN", in.WindowsBin)
	win["TOOLS"], win["SERVICES"], win["HELPER"] = psList(tools), psList(services), helper+".exe"
	win["PLUGINS"], win["SKILLS"], win["MARKETS"] = "", "", ""
	ps, err := script("pack-windows.ps1", "keep-windows.ps1", powershell, win)
	if err != nil {
		return nil, err
	}
	return []Object{
		shell(name(keptPack, "macOS"), "toolshed-keep.sh", "system", sh, nil),
		health(in, name(keptPack, "Windows"), ps, nil),
	}, nil
}
