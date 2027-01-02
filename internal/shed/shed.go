// Package shed is the shed file: the estate's desired state for its
// machines. It lists every admitted tool with its source and version, the
// marketplaces plugins may come from, and the packs: which tools each
// kind of machine holds, and for whom.
package shed

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/orchard-suite/toolshed/reader"
	"github.com/orchard-suite/toolshed/reader/keep"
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
// sandbox starts. A session pack's plugins, skills, agents, and MCP
// servers load into a hosted agent session as it starts, beside its shelf
// tools (ORC-0080).
const (
	Laptop  = "laptop"
	Host    = "host"
	Sandbox = "sandbox"
	Session = "session"
)

// Targets is every target.
var Targets = []string{Laptop, Host, Sandbox, Session}

// Harnesses a plugin, skill, agent, or MCP server belongs to: the ones a
// machine's report names.
const (
	ClaudeCode = reader.ClaudeCode
	Codex      = reader.Codex
)

// Shed is one shed file.
type Shed struct {
	Version int `yaml:"version" json:"version"`
	// Pins names the pins file beside the shed: the version or digest
	// each tool is held at, written apart from the reviewed shed.
	Pins string `yaml:"pins,omitempty" json:"pins,omitempty"`
	// ChartFile names the estate's org chart, a file beside the shed: each
	// unit and the one it is under. An entry under Chart sits where it says.
	ChartFile    string        `yaml:"chart,omitempty" json:"chart,omitempty"`
	Marketplaces []Marketplace `yaml:"marketplaces" json:"marketplaces"`
	Tools        []Tool        `yaml:"tools" json:"tools"`
	Packs        []Pack        `yaml:"packs" json:"packs"`
	// Installers holds what a renderer needs to hand a pack to one of
	// the estate's installers.
	Installers Installers `yaml:"installers,omitempty" json:"installers"`
	// Shelf says who each shelf tool is for, and at what level it is given,
	// where the packs do not say.
	Shelf []ShelfRule `yaml:"shelf,omitempty" json:"shelf,omitempty"`
	// Words are what people read for the tools, in place of their ids.
	Words []Words `yaml:"words,omitempty" json:"words,omitempty"`
	// Grants are what was given and taken one at a time, which Toolshed's
	// database keeps. The given ones are among Packs too (With).
	Grants Grants `yaml:"-" json:"grants"`
	// Digest is sha256:<hex> of the file's bytes, so a reader can tell
	// which shed a comparison used.
	Digest string `yaml:"-" json:"digest"`
	// reviewed are the packs people wrote, before the grants joined them.
	reviewed []Pack
	// fileDigest is the digest of the files alone.
	fileDigest string
	// units is the org chart, by unit.
	units map[string]Unit
}

// Kept is the marketplace Tender keeps on a machine, a folder holding the
// plugins its person is given: a plugin from it came from the shed.
const Kept = keep.Market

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
	// Signer is who must have signed a release, where its source signs: the
	// whole address of the workflow, as the signature's certificate has it.
	Signer string `yaml:"signer,omitempty" json:"signer,omitempty"`
	// Artifact is where a signed release is published: an OCI reference
	// with {version} where the admitted version goes.
	Artifact string `yaml:"artifact,omitempty" json:"artifact,omitempty"`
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
	// Aliases are other names a cli or an app is installed under, which
	// Tender's reader finds it by: more commands for a cli; for an app,
	// the names of its bundle, its entry among Windows' installed
	// programs, or its MSIX package.
	Aliases []string `yaml:"aliases,omitempty" json:"aliases,omitempty"`
	// For is who the tool is meant for: everyone, or directory group ids.
	// Left out, it is the people its packs already name. An admin gives
	// one of them the tool with a press; anyone else waits for a second
	// yes.
	For []string `yaml:"for,omitempty,flow" json:"for,omitempty"`
	// OwnKey marks a tool that signs in with a key of its own, not as the
	// person who runs it. Giving one always waits for a second yes.
	OwnKey bool `yaml:"ownKey,omitempty" json:"ownKey,omitempty"`
}

// Service is how a command line runs as each person's service. The tool
// keeps a contract: it reads the machine's settings from
// <system settings>/<name>/<name>.yaml, and `<name> install --all-users`
// and `<name> uninstall --all-users`, run as an administrator, start and
// stop it for every person.
type Service struct {
	// Settings are the estate's settings, written as that YAML file.
	Settings map[string]any `yaml:"settings,omitempty" json:"settings,omitempty"`
	// Mac names the service to macOS, so device management can approve
	// it as a background item: newer macOS will not start an all-users
	// LaunchAgent that device management has not approved.
	Mac *MacService `yaml:"mac,omitempty" json:"mac,omitempty"`
}

// MacService is how macOS knows a service: the label of its LaunchAgent
// and the Team ID that signs its program.
type MacService struct {
	Label string `yaml:"label" json:"label"`
	Team  string `yaml:"team" json:"team"`
}

// Pack is one entry of the shed: everything it hands the people its rings
// name, and the people of every entry under it. Its tools go to the kinds
// of machine its targets name; its layer, its persona, and its builders
// hold wherever its people work (under.go).
type Pack struct {
	Name string `yaml:"name" json:"name"`
	// Title is what people read for the entry where its name is an id; empty
	// leaves the hub to say it from the name or the unit.
	Title   string   `yaml:"title,omitempty" json:"title,omitempty"`
	Targets []string `yaml:"targets,omitempty" json:"targets"`
	// Tools names admitted tools: a name, or kind/name where two kinds
	// share it.
	Tools []string `yaml:"tools,omitempty" json:"tools"`
	// Rings say who the pack is for, canary first. A ring with no people
	// is everyone. An entry whose people all come from entries under it
	// names none; read back, theirs are here too, each saying through which.
	Rings []Ring `yaml:"rings,omitempty" json:"rings"`
	// Under is what the entry sits under: another entry, Organization (as
	// when it is left out), or Chart, as the org chart has it.
	Under string `yaml:"under,omitempty" json:"under,omitempty"`
	// Unit is the entry's unit in the org chart; its own name where absent.
	Unit string `yaml:"unit,omitempty" json:"unit,omitempty"`
	// Above is the entry it sits under, worked out; empty is the
	// organization.
	Above string `yaml:"-" json:"above,omitempty"`
	// Layer names the text its people's agents read, which the hub holds at
	// instructions/domain/<layer>.
	Layer string `yaml:"layer,omitempty" json:"layer,omitempty"`
	// Persona is how its people's agents speak unless a person picks.
	Persona string `yaml:"persona,omitempty" json:"persona,omitempty"`
	// Builders are the agents its people may start on work.
	Builders []Builder `yaml:"builders,omitempty" json:"builders,omitempty"`
	// Shelf are the runtime's shelf tools a session on this pack holds,
	// each at one level (ORC-1023, ORC-0080). Only a session pack has them.
	Shelf []ShelfTool `yaml:"shelf,omitempty" json:"shelf,omitempty"`
	// Person makes this the one pack of a person's own tools (ORC-0080):
	// its one ring names that person alone.
	Person string `yaml:"person,omitempty" json:"person,omitempty"`
	// Given marks a pack made of grants alone, not one people wrote.
	Given bool `yaml:"-" json:"given,omitempty"`
	// depth is how many entries it sits under.
	depth int
}

// ShelfTool is a tool on the runtime's shelf, by its name there, and the
// level a session holds it at.
type ShelfTool struct {
	Tool  string `yaml:"tool" json:"tool"`
	Level string `yaml:"level" json:"level"`
}

// Ring is one step of a pack's rollout.
type Ring struct {
	Name string `yaml:"name" json:"name"`
	// People are email addresses, or *@<domain> for everyone there.
	People []string `yaml:"people,omitempty" json:"people,omitempty"`
	// Groups are directory group ids. A laptop renderer assigns the ring
	// to them; a session or sandbox holds the ring for their members.
	Groups []string `yaml:"groups,omitempty" json:"groups,omitempty"`
	// Through is the entry under this one whose ring it is; empty is its own.
	Through string `yaml:"-" json:"through,omitempty"`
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

// Parse reads and checks a shed file that names no pins file; ParseFile
// reads one that does.
func Parse(b []byte) (*Shed, error) { return parse(b, nil) }

// ParseWith reads and checks a shed file that is not on disk. read
// answers a file beside it by its name.
func ParseWith(b []byte, read func(name string) ([]byte, error)) (*Shed, error) {
	return parse(b, read)
}

// parse reads and checks a shed file, and the pins file it names through
// read.
func parse(b []byte, read func(string) ([]byte, error)) (*Shed, error) {
	var s Shed
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&s); err != nil {
		return nil, Invalid{{Path: "", Message: err.Error()}}
	}
	pins, bad := s.applyPins(read)
	if len(bad) > 0 {
		return nil, bad
	}
	chart, bad := s.readChart(read)
	if len(bad) > 0 {
		return nil, bad
	}
	s.fileDigest = digest(b, pins, chart)
	s.Digest = s.fileDigest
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
	for i := range s.Packs {
		if s.Packs[i].Targets == nil {
			s.Packs[i].Targets = []string{}
		}
		if s.Packs[i].Tools == nil {
			s.Packs[i].Tools = []string{}
		}
	}
	issues := s.check()
	issues = append(issues, s.checkFor()...)
	issues = append(issues, s.checkWords()...)
	issues = append(issues, s.checkInstallers()...)
	if len(issues) > 0 {
		return nil, issues
	}
	if issues := s.settle(); len(issues) > 0 {
		return nil, issues
	}
	// A pack may name a tool by its name alone. From here on each is its id,
	// so what a person was given or lost matches what their packs hold.
	for i := range s.Packs {
		tools := make([]string, 0, len(s.Packs[i].Tools))
		for _, ref := range s.Packs[i].Tools {
			t, err := s.Tool(ref)
			if err != nil {
				return nil, Invalid{{Path: fmt.Sprintf("packs[%d].tools", i), Message: err.Error()}}
			}
			tools = append(tools, t.ID())
		}
		s.Packs[i].Tools = tools
	}
	s.reviewed = slices.Clone(s.Packs)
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
		if m.Name == Kept {
			add(p+".name", "%s is the marketplace Tender keeps on each machine, so the shed cannot name one that", Kept)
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
		if m := t.Service; m != nil && m.Mac != nil && (m.Mac.Label == "" || m.Mac.Team == "") {
			add(p+".service.mac", "names both the label and the team")
		}
		if len(t.Aliases) > 0 && t.Kind != CLI && t.Kind != App {
			add(p+".aliases", "is only for command lines and apps")
		}
		if t.Digest != "" && !strings.HasPrefix(t.Digest, "sha256:") {
			add(p+".digest", "must be sha256:<hex>")
		}
		out = append(out, t.checkProof(p)...)
	}
	packs, persons := map[string]bool{}, map[string]string{}
	for i, pk := range s.Packs {
		p := fmt.Sprintf("packs[%d]", i)
		if pk.Name == "" {
			add(p+".name", "is required")
		}
		if packs[pk.Name] {
			add(p+".name", "%q is listed twice", pk.Name)
		}
		packs[pk.Name] = true
		if strings.TrimSpace(pk.Title) != pk.Title || strings.ContainsAny(pk.Title, "\r\n") || len(pk.Title) > 80 {
			add(p+".title", "must be one line of 80 characters or fewer, with no space at its ends")
		}
		if len(pk.Targets) == 0 && len(pk.Tools)+len(pk.Shelf) > 0 {
			add(p+".targets", "a pack with tools names the machines they are for: %s", strings.Join(Targets, ", "))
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
		out = append(out, pk.checkShelf(p)...)
		out = append(out, pk.checkPerson(p, persons)...)
		// One that something may sit under is held through that; settle says
		// where nothing does.
		if len(pk.Rings) == 0 && !slices.ContainsFunc(s.Packs, func(o Pack) bool { return o.Under == pk.Name || o.Under == Chart }) {
			add(p+".rings", noRings)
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
			for k, g := range r.Groups {
				if !guid.MatchString(g) {
					add(fmt.Sprintf("%s.groups[%d]", rp, k), "must be a group id")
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

// Pack finds a pack by name.
func (s *Shed) Pack(name string) (Pack, bool) {
	for _, p := range s.Packs {
		if p.Name == name {
			return p, true
		}
	}
	return Pack{}, false
}

// checkShelf names what is wrong with a pack's shelf tools.
func (pk Pack) checkShelf(p string) Invalid {
	var out Invalid
	if len(pk.Shelf) > 0 && !slices.Contains(pk.Targets, Session) {
		out = append(out, Issue{Path: p + ".shelf", Message: "only a pack for sessions holds shelf tools: add session to its targets"})
	}
	seen := map[string]bool{}
	for i, st := range pk.Shelf {
		sp := fmt.Sprintf("%s.shelf[%d]", p, i)
		if st.Tool == "" || st.Level == "" {
			out = append(out, Issue{Path: sp, Message: "a shelf tool names its tool and its level"})
		}
		if seen[st.Tool] {
			out = append(out, Issue{Path: sp + ".tool", Message: fmt.Sprintf("%q is listed twice: a pack holds a tool at one level", st.Tool)})
		}
		seen[st.Tool] = true
	}
	return out
}

// checkPerson names what is wrong with a person's own pack: one per
// person, and its one ring names that person alone. persons holds the
// packs seen so far, by person.
func (pk Pack) checkPerson(p string, persons map[string]string) Invalid {
	if pk.Person == "" {
		return nil
	}
	var out Invalid
	who := strings.ToLower(pk.Person)
	if !strings.Contains(who, "@") || strings.HasPrefix(who, "*@") {
		out = append(out, Issue{Path: p + ".person", Message: "is one person's email address"})
	}
	if other, ok := persons[who]; ok {
		out = append(out, Issue{Path: p + ".person", Message: fmt.Sprintf("%s already has a pack of their own, %q", pk.Person, other)})
	}
	persons[who] = pk.Name
	if len(pk.Rings) != 1 || len(pk.Rings[0].People) != 1 || strings.ToLower(pk.Rings[0].People[0]) != who {
		out = append(out, Issue{Path: p + ".rings", Message: "a person's pack has one ring, and it names that person alone"})
	}
	return out
}
