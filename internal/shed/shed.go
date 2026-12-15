// Package shed is the shed file: the estate's desired state for its
// machines. It lists every admitted tool with its source and version, the
// marketplaces plugins may come from, and the packs: which tools each
// kind of machine holds, and for whom.
package shed

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/orchard-suite/toolshed/reader"
)

// Kinds of tool a shed admits.
const (
	Plugin    = "plugin"
	Skill     = "skill"
	Agent     = "agent"
	MCPServer = "mcp_server"
	CLI       = "cli"
	App       = "app"
	Image     = "image"
)

// Kinds is every kind, in the order a machine's view lists them.
var Kinds = []string{App, CLI, Plugin, Skill, Agent, MCPServer, Image}

// Targets a pack names: the kinds of machine it is for. A sandbox pack's
// tools go into the sandbox base image when it is built, never when a
// sandbox starts.
const (
	Laptop  = "laptop"
	Host    = "host"
	Sandbox = "sandbox"
)

// Targets is every target.
var Targets = []string{Laptop, Host, Sandbox}

// Harnesses a plugin, skill, agent, or MCP server belongs to: the ones a
// machine's report names.
const (
	ClaudeCode = reader.ClaudeCode
	Codex      = reader.Codex
)

// Shed is one shed file.
type Shed struct {
	Version      int           `yaml:"version" json:"version"`
	Marketplaces []Marketplace `yaml:"marketplaces" json:"marketplaces"`
	Tools        []Tool        `yaml:"tools" json:"tools"`
	Packs        []Pack        `yaml:"packs" json:"packs"`
	// Installers holds what a renderer needs to hand a pack to one of
	// the estate's installers.
	Installers Installers `yaml:"installers,omitempty" json:"installers"`
	// Digest is sha256:<hex> of the file's bytes, so a reader can tell
	// which shed a comparison used.
	Digest string `yaml:"-" json:"digest"`
}

// Marketplace is a marketplace plugins may come from.
type Marketplace struct {
	Name string `yaml:"name" json:"name"`
	// Source is where it is served from, as the reader names it:
	// github:<owner>/<repo>, git:<host>/<path>, or url:<host>.
	Source string `yaml:"source" json:"source"`
	// Address is the full address a harness is told to read it from,
	// for a url: or git: source: https://<host>/<path>. A renderer needs
	// it; the comparison does not.
	Address string `yaml:"address,omitempty" json:"address,omitempty"`
}

// Tool is one admitted tool.
type Tool struct {
	Name string `yaml:"name" json:"name"`
	Kind string `yaml:"kind" json:"kind"`
	// Harness is the harness a plugin, skill, agent, or MCP server
	// belongs to. Empty is claude_code for those kinds.
	Harness string `yaml:"harness,omitempty" json:"harness,omitempty"`
	// Marketplace is where a plugin comes from: a marketplace's name.
	Marketplace string `yaml:"marketplace,omitempty" json:"marketplace,omitempty"`
	// Source is the tool's forge project or upstream.
	Source string `yaml:"source" json:"source"`
	// Signer is who must have signed a release, where its source signs.
	Signer string `yaml:"signer,omitempty" json:"signer,omitempty"`
	// Version is the admitted version.
	Version string `yaml:"version,omitempty" json:"version,omitempty"`
	// Digest pins a skill or an agent by sha256:<hex> of its file, where
	// it has no version.
	Digest string `yaml:"digest,omitempty" json:"digest,omitempty"`
	// Host is the host an MCP server must point at: a hosted server's
	// host, or a local server's command name.
	Host string `yaml:"host,omitempty" json:"host,omitempty"`
	// Service makes a command line run for every person on the machine,
	// with the estate's settings. Only a cli has one.
	Service *Service `yaml:"service,omitempty" json:"service,omitempty"`
}

// Service is how a command line runs as each person's service. The tool
// keeps a contract: it reads the machine's settings from
// <system settings>/<name>/<name>.yaml, and `<name> install --all-users`
// and `<name> uninstall --all-users`, run as an administrator, start and
// stop it for every person.
type Service struct {
	// Settings are the estate's settings, written as that YAML file.
	Settings map[string]any `yaml:"settings,omitempty" json:"settings,omitempty"`
}

// Pack is the tools one kind of machine holds, for the people its rings
// name.
type Pack struct {
	Name    string   `yaml:"name" json:"name"`
	Targets []string `yaml:"targets" json:"targets"`
	// Tools names admitted tools: a name, or kind/name where two kinds
	// share it.
	Tools []string `yaml:"tools" json:"tools"`
	// Rings say who the pack is for, canary first. A ring with no people
	// is everyone.
	Rings []Ring `yaml:"rings" json:"rings"`
}

// Ring is one step of a pack's rollout.
type Ring struct {
	Name string `yaml:"name" json:"name"`
	// People are email addresses, or *@<domain> for everyone there.
	People []string `yaml:"people,omitempty" json:"people,omitempty"`
	// Groups are the installer's group ids that hold the ring's
	// machines, for a renderer.
	Groups []string `yaml:"groups,omitempty" json:"groups,omitempty"`
}

// Issue is one thing wrong with a shed file.
type Issue struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

// Invalid is every issue a shed file has.
type Invalid []Issue

func (v Invalid) Error() string {
	parts := make([]string, len(v))
	for i, is := range v {
		parts[i] = is.Path + ": " + is.Message
	}
	return "the shed file is not valid: " + strings.Join(parts, "; ")
}

// Empty is the shed of an estate that has not given one: nothing is
// admitted, so every tool on a machine is unapproved.
func Empty() *Shed {
	return &Shed{Version: 1, Marketplaces: []Marketplace{}, Tools: []Tool{}, Packs: []Pack{}}
}

// Parse reads and checks a shed file.
func Parse(b []byte) (*Shed, error) {
	var s Shed
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&s); err != nil {
		return nil, Invalid{{Path: "", Message: err.Error()}}
	}
	sum := sha256.Sum256(b)
	s.Digest = "sha256:" + hex.EncodeToString(sum[:])
	for i := range s.Tools {
		t := &s.Tools[i]
		if t.Harness == "" && t.harnessed() {
			t.Harness = ClaudeCode
		}
	}
	if s.Marketplaces == nil {
		s.Marketplaces = []Marketplace{}
	}
	if s.Tools == nil {
		s.Tools = []Tool{}
	}
	if s.Packs == nil {
		s.Packs = []Pack{}
	}
	issues := s.check()
	issues = append(issues, s.checkInstallers()...)
	if len(issues) > 0 {
		return nil, issues
	}
	return &s, nil
}

func (t Tool) harnessed() bool {
	return t.Kind == Plugin || t.Kind == Skill || t.Kind == Agent || t.Kind == MCPServer
}

// ID is how a pack names the tool when its name alone is not enough.
func (t Tool) ID() string { return t.Kind + "/" + t.Name }

func (s *Shed) check() Invalid {
	var out Invalid
	add := func(path, format string, a ...any) {
		out = append(out, Issue{Path: path, Message: fmt.Sprintf(format, a...)})
	}
	if s.Version != 1 {
		add("version", "must be 1")
	}
	markets := map[string]bool{}
	for i, m := range s.Marketplaces {
		p := fmt.Sprintf("marketplaces[%d]", i)
		if m.Name == "" {
			add(p+".name", "is required")
		}
		if markets[m.Name] {
			add(p+".name", "%q is listed twice", m.Name)
		}
		markets[m.Name] = true
		if !validSource(m.Source) {
			add(p+".source", "must be github:<owner>/<repo>, git:<host>/<path>, or url:<host>")
		}
	}
	ids := map[string]bool{}
	for i, t := range s.Tools {
		p := fmt.Sprintf("tools[%d]", i)
		if t.Name == "" {
			add(p+".name", "is required")
		}
		if !slices.Contains(Kinds, t.Kind) {
			add(p+".kind", "must be one of %s", strings.Join(Kinds, ", "))
		}
		if ids[t.ID()] {
			add(p+".name", "%s is listed twice", t.ID())
		}
		ids[t.ID()] = true
		if t.Source == "" {
			add(p+".source", "is required: the tool's forge project or upstream")
		}
		if t.harnessed() && !slices.Contains(reader.Harnesses, t.Harness) {
			add(p+".harness", "must be one of %s", strings.Join(reader.Harnesses, ", "))
		}
		if !t.harnessed() && t.Harness != "" {
			add(p+".harness", "is only for plugins, skills, agents, and MCP servers")
		}
		if t.Kind == Plugin && !markets[t.Marketplace] {
			add(p+".marketplace", "a plugin names a marketplace the shed lists")
		}
		if t.Kind != Plugin && t.Marketplace != "" {
			add(p+".marketplace", "is only for plugins")
		}
		switch {
		case t.Kind == MCPServer && t.Host == "":
			add(p+".host", "an MCP server names the host it must point at")
		case t.Kind != MCPServer && t.Host != "":
			add(p+".host", "is only for MCP servers")
		case t.Kind != MCPServer && t.Version == "" && t.Digest == "":
			add(p+".version", "a tool names its version, or a digest")
		}
		if t.Service != nil && t.Kind != CLI {
			add(p+".service", "is only for command lines")
		}
		if t.Digest != "" && !strings.HasPrefix(t.Digest, "sha256:") {
			add(p+".digest", "must be sha256:<hex>")
		}
	}
	packs := map[string]bool{}
	for i, pk := range s.Packs {
		p := fmt.Sprintf("packs[%d]", i)
		if pk.Name == "" {
			add(p+".name", "is required")
		}
		if packs[pk.Name] {
			add(p+".name", "%q is listed twice", pk.Name)
		}
		packs[pk.Name] = true
		if len(pk.Targets) == 0 {
			add(p+".targets", "a pack names the machines it is for: %s", strings.Join(Targets, ", "))
		}
		for j, t := range pk.Targets {
			if !slices.Contains(Targets, t) {
				add(fmt.Sprintf("%s.targets[%d]", p, j), "must be one of %s", strings.Join(Targets, ", "))
			}
		}
		for j, name := range pk.Tools {
			if _, err := s.Tool(name); err != nil {
				add(fmt.Sprintf("%s.tools[%d]", p, j), "%s", err)
			}
		}
		if len(pk.Rings) == 0 {
			add(p+".rings", "a pack has at least one ring")
		}
		for j, r := range pk.Rings {
			rp := fmt.Sprintf("%s.rings[%d]", p, j)
			if r.Name == "" {
				add(rp+".name", "is required")
			}
			for k, who := range r.People {
				if !strings.Contains(who, "@") {
					add(fmt.Sprintf("%s.people[%d]", rp, k), "must be an email address or *@<domain>")
				}
			}
		}
	}
	return out
}

func validSource(s string) bool {
	kind, rest, ok := strings.Cut(s, ":")
	return ok && rest != "" && (kind == "github" || kind == "git" || kind == "url")
}

// Tool finds the tool a pack names: by kind/name, or by a name only one
// kind uses.
func (s *Shed) Tool(ref string) (Tool, error) {
	var found []Tool
	for _, t := range s.Tools {
		if t.ID() == ref || t.Name == ref {
			found = append(found, t)
		}
	}
	switch {
	case len(found) == 1:
		return found[0], nil
	case len(found) == 0:
		return Tool{}, fmt.Errorf("names %q, which the shed does not admit", ref)
	}
	for _, t := range found {
		if t.ID() == ref {
			return t, nil
		}
	}
	return Tool{}, errors.New("names " + ref + ", which two kinds share: write it as kind/name")
}

// For is each pack a machine of target holds for person, with the first
// ring that names them.
func (s *Shed) For(target, person string) []Assigned {
	var out []Assigned
	for _, pk := range s.Packs {
		if !slices.Contains(pk.Targets, target) {
			continue
		}
		for _, r := range pk.Rings {
			if r.includes(person) {
				out = append(out, Assigned{Pack: pk.Name, Ring: r.Name})
				break
			}
		}
	}
	return out
}

// Assigned is a pack a machine holds, and the ring it holds it in.
type Assigned struct {
	Pack string `json:"pack"`
	Ring string `json:"ring"`
}

func (r Ring) includes(person string) bool {
	if len(r.People) == 0 {
		return true
	}
	person = strings.ToLower(person)
	for _, who := range r.People {
		who = strings.ToLower(who)
		if who == person {
			return true
		}
		if domain, ok := strings.CutPrefix(who, "*@"); ok && strings.HasSuffix(person, "@"+domain) {
			return true
		}
	}
	return false
}

// Pack finds a pack by name.
func (s *Shed) Pack(name string) (Pack, bool) {
	for _, p := range s.Packs {
		if p.Name == name {
			return p, true
		}
	}
	return Pack{}, false
}
