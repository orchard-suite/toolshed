// Package intune renders a shed's laptop packs into the Intune objects
// that keep them on each laptop (ORC-0078): the Claude Code policy, and
// per pack a macOS script for its command lines, a macOS script for its
// plugins and skills, and one Windows remediation. It only renders;
// apply.go makes Intune match.
package intune

import (
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/orchard-suite/toolshed/internal/shed"
	"gopkg.in/yaml.v3"
)

//go:embed scripts/*
var scripts embed.FS

// Collection is where in Intune an object lives, under deviceManagement.
type Collection string

const (
	ShellScripts   Collection = "deviceShellScripts"
	HealthScripts  Collection = "deviceHealthScripts"
	Configurations Collection = "deviceConfigurations"
)

// Object is one Intune object Toolshed owns.
type Object struct {
	Collection Collection `json:"collection"`
	Name       string     `json:"name"`
	// Body is the object as Graph takes it, without its name and
	// description.
	Body map[string]any `json:"body"`
	// Groups are the Entra groups it is assigned to.
	Groups []string `json:"groups"`
	// Time is when each day a health script runs, HH:MM local.
	Time string `json:"time,omitempty"`
}

// Hash says whether two renders of an object are the same.
func (o Object) Hash() string {
	b, _ := json.Marshal(o)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:12])
}

// Description is what Intune shows for an object Toolshed owns, with the
// hash apply reads back to tell a change.
func (o Object) Description() string {
	return "Rendered by Toolshed from the estate's shed file. A change made here is replaced. toolshed:" + o.Hash()
}

// Skipped is a tool a pack names that Intune does not install.
type Skipped struct {
	Pack string `json:"pack"`
	Tool string `json:"tool"`
	Why  string `json:"why"`
}

// Render is everything Intune should hold for a shed.
type Render struct {
	Objects []Object  `json:"objects"`
	Skipped []Skipped `json:"skipped"`
}

// MacBundle is the preference domain Claude Code reads its managed
// settings from on a Mac.
const MacBundle = "com.anthropic.claudecode"

// Of renders a shed. A shed with no Intune settings renders nothing.
func Of(s *shed.Shed) (Render, error) {
	r := Render{Objects: []Object{}, Skipped: []Skipped{}}
	if s.Installers.Intune == nil {
		return r, nil
	}
	in := s.Installers.Intune.WithDefaults()
	var all []string
	for _, p := range s.Packs {
		if !slices.Contains(p.Targets, shed.Laptop) {
			continue
		}
		groups := packGroups(p)
		all = append(all, groups...)
		objs, skipped, err := pack(s, in, p, groups)
		if err != nil {
			return Render{}, err
		}
		r.Objects = append(r.Objects, objs...)
		r.Skipped = append(r.Skipped, skipped...)
	}
	if all = unique(all); len(all) > 0 {
		policy, err := policy(s, in, all)
		if err != nil {
			return Render{}, err
		}
		r.Objects = append(policy, r.Objects...)
	}
	return r, nil
}

func packGroups(p shed.Pack) []string {
	var g []string
	for _, r := range p.Rings {
		g = append(g, r.Groups...)
	}
	return unique(g)
}

func unique(s []string) []string {
	s = slices.Clone(s)
	sort.Strings(s)
	return slices.Compact(s)
}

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

// addAddress is what `claude plugin marketplace add` takes to register a
// marketplace the shed names: owner/repo for a GitHub source, else its
// address. The managed settings declare it, but only an interactive
// session registers a declared marketplace, so the scripts add it.
func addAddress(s *shed.Shed, name string) string {
	for _, m := range s.Marketplaces {
		if m.Name != name {
			continue
		}
		if kind, rest, _ := strings.Cut(m.Source, ":"); kind == "github" {
			return rest
		}
		return m.Address
	}
	return ""
}

func policy(s *shed.Shed, in shed.Intune, groups []string) ([]Object, error) {
	settings := Settings(s, in)
	js, err := json.Marshal(settings)
	if err != nil {
		return nil, err
	}
	keys, err := plistKeys(settings)
	if err != nil {
		return nil, err
	}
	ps, err := fill("policy-windows.ps1", powershell, map[string]string{"SETTINGS": base64.StdEncoding.EncodeToString(js)})
	if err != nil {
		return nil, err
	}
	return []Object{
		{
			Collection: Configurations,
			Name:       in.Prefix + " | Claude Code policy (macOS)",
			Body: map[string]any{
				"@odata.type":      "#microsoft.graph.macOSCustomAppConfiguration",
				"bundleId":         MacBundle,
				"fileName":         "claude-code.xml",
				"configurationXml": base64.StdEncoding.EncodeToString([]byte(keys)),
			},
			Groups: groups,
		},
		health(in, in.Prefix+" | Claude Code policy (Windows)", ps, groups),
	}, nil
}

func pack(s *shed.Shed, in shed.Intune, p shed.Pack, groups []string) ([]Object, []Skipped, error) {
	var tools, plugins, skills, services, markets []string
	var macServices []shed.MacService
	var skipped []Skipped
	skip := func(t shed.Tool, why string) {
		skipped = append(skipped, Skipped{Pack: p.Name, Tool: t.ID(), Why: why})
	}
	for _, ref := range p.Tools {
		t, err := s.Tool(ref)
		if err != nil {
			return nil, nil, err
		}
		switch {
		case t.Kind == shed.CLI && t.Version != "":
			tools = append(tools, t.Name+"="+t.Version)
			if t.Service != nil {
				b, err := yaml.Marshal(t.Service.Settings)
				if err != nil {
					return nil, nil, fmt.Errorf("tool %s: settings: %w", t.Name, err)
				}
				services = append(services, t.Name+"="+base64.StdEncoding.EncodeToString(b))
				if t.Service.Mac != nil {
					macServices = append(macServices, *t.Service.Mac)
				}
			}
		case t.Kind == shed.Plugin && t.Harness == shed.ClaudeCode:
			plugins = append(plugins, t.Name+"@"+t.Marketplace)
			markets = append(markets, t.Marketplace+"="+addAddress(s, t.Marketplace))
		case t.Kind == shed.Skill && t.Harness == shed.ClaudeCode && t.Version != "":
			skills = append(skills, t.Name+"="+t.Version)
		case t.Kind == shed.CLI || t.Kind == shed.Skill:
			skip(t, "it has no version to serve")
		case t.Kind == shed.App:
			skip(t, "desktop apps stay with the estate's app catalog")
		case t.Kind == shed.MCPServer:
			skip(t, "an MCP server is wired through the managed settings, not installed")
		case t.Kind == shed.Image:
			skip(t, "images go into the sandbox base image")
		default:
			skip(t, fmt.Sprintf("Toolshed does not install a %s %s", t.Harness, t.Kind))
		}
	}
	if len(tools)+len(plugins)+len(skills) == 0 {
		return nil, skipped, nil
	}
	vars := map[string]string{"PACK": p.Name, "SERVED": strings.TrimRight(in.Served, "/")}
	var out []Object
	if len(tools) > 0 {
		v := with(vars, "BIN", in.MacBin)
		v["TOOLS"], v["SERVICES"] = shellList(tools), shellList(services)
		sh, err := fill("tools-macos.sh", shellQuote, v)
		if err != nil {
			return nil, nil, err
		}
		out = append(out, shell(in.Prefix+" | "+p.Name+" | command lines (macOS)", "toolshed-tools.sh", "system", sh, groups))
		if len(macServices) > 0 {
			out = append(out, backgroundServices(in.Prefix+" | "+p.Name+" | background services (macOS)", p.Name, macServices, groups))
		}
	}
	if len(plugins)+len(skills) > 0 {
		v := with(vars, "PLUGINS", shellList(plugins))
		v["SKILLS"], v["MARKETS"] = shellList(skills), shellList(unique(markets))
		sh, err := fill("agent-macos.sh", shellQuote, v)
		if err != nil {
			return nil, nil, err
		}
		out = append(out, shell(in.Prefix+" | "+p.Name+" | plugins and skills (macOS)", "toolshed-agent.sh", "user", sh, groups))
	}
	v := with(vars, "BIN", in.WindowsBin)
	v["TOOLS"], v["PLUGINS"], v["SKILLS"], v["SERVICES"] = psList(tools), psList(plugins), psList(skills), psList(services)
	v["MARKETS"] = psList(unique(markets))
	ps, err := fill("pack-windows.ps1", powershell, v)
	if err != nil {
		return nil, nil, err
	}
	out = append(out, health(in, in.Prefix+" | "+p.Name+" (Windows)", ps, groups))
	return out, skipped, nil
}

func with(m map[string]string, k, v string) map[string]string {
	out := map[string]string{k: v}
	for a, b := range m {
		out[a] = b
	}
	return out
}

func shell(name, file, runAs, script string, groups []string) Object {
	return Object{
		Collection: ShellScripts,
		Name:       name,
		Body: map[string]any{
			"@odata.type":                 "#microsoft.graph.deviceShellScript",
			"fileName":                    file,
			"runAsAccount":                runAs,
			"executionFrequency":          "P1D",
			"retryCount":                  2,
			"blockExecutionNotifications": true,
			"scriptContent":               base64.StdEncoding.EncodeToString([]byte(script)),
		},
		Groups: groups,
	}
}

// health is a Windows remediation: the same script as detection and as
// fix, told apart by its mode.
func health(in shed.Intune, name, script string, groups []string) Object {
	detect := strings.Replace(script, "'__MODE__'", "'detect'", 1)
	fix := strings.Replace(script, "'__MODE__'", "'fix'", 1)
	return Object{
		Collection: HealthScripts,
		Name:       name,
		Body: map[string]any{
			"@odata.type":              "#microsoft.graph.deviceHealthScript",
			"publisher":                in.Publisher,
			"runAsAccount":             "system",
			"runAs32Bit":               false,
			"enforceSignatureCheck":    false,
			"detectionScriptContent":   base64.StdEncoding.EncodeToString([]byte(detect)),
			"remediationScriptContent": base64.StdEncoding.EncodeToString([]byte(fix)),
		},
		Groups: groups,
		Time:   in.WindowsTime,
	}
}

// fill puts each value into a script's __NAME__ placeholders, escaped
// for the script's quotes. A list value is already its language's list.
func fill(file string, quote func(string) string, vars map[string]string) (string, error) {
	b, err := scripts.ReadFile("scripts/" + file)
	if err != nil {
		return "", err
	}
	s := string(b)
	for k, v := range vars {
		if k == "TOOLS" || k == "PLUGINS" || k == "SKILLS" || k == "SERVICES" || k == "MARKETS" {
			s = strings.ReplaceAll(s, "__"+k+"__", v)
			continue
		}
		s = strings.ReplaceAll(s, "__"+k+"__", quote(v))
	}
	return s, nil
}

// shellQuote escapes a value inside single quotes in bash.
func shellQuote(v string) string { return strings.ReplaceAll(v, "'", `'\''`) }

// powershell escapes a value inside single quotes in PowerShell.
func powershell(v string) string { return strings.ReplaceAll(v, "'", "''") }

func shellList(items []string) string {
	out := make([]string, len(items))
	for i, v := range items {
		out[i] = "'" + shellQuote(v) + "'"
	}
	return strings.Join(out, " ")
}

func psList(items []string) string {
	out := make([]string, len(items))
	for i, v := range items {
		out[i] = "'" + powershell(v) + "'"
	}
	return strings.Join(out, ",")
}
