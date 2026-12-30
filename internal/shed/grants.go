package shed

import (
	"bytes"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// Grants are the tools an administrator gave or took one at a time, from
// a page of the estate's own. They are in a file beside the shed, which
// the shed names with `grants`. Only Toolshed writes it, so an estate can
// let that one file through where every other change is reviewed.
type Grants struct {
	Given []Grant `yaml:"given,omitempty" json:"given"`
	Taken []Grant `yaml:"taken,omitempty" json:"taken"`
}

// Grant is one person's or one directory group's tools. A given one is a
// pack of theirs alone. A taken one takes its tools out of every pack a
// session holds for them; a laptop's installer hands out whole packs by
// group, so nothing here takes a tool off a laptop.
type Grant struct {
	Person string `yaml:"person,omitempty" json:"person,omitempty"`
	Group  string `yaml:"group,omitempty" json:"group,omitempty"`
	// Name is the group's, for people who read the file and for the
	// installer's objects.
	Name  string      `yaml:"name,omitempty" json:"name,omitempty"`
	Tools []string    `yaml:"tools,omitempty,flow" json:"tools,omitempty"`
	Shelf []ShelfTool `yaml:"shelf,omitempty,flow" json:"shelf,omitempty"`
}

// key is who a grant is for.
func (g Grant) key() string { return strings.ToLower(g.Person + "|" + g.Group) }

func (g Grant) empty() bool { return len(g.Tools) == 0 && len(g.Shelf) == 0 }

type grantsFile struct {
	Version int `yaml:"version"`
	Grants  `yaml:",inline"`
}

// readGrants reads the grants file the shed names, and answers its bytes.
func (s *Shed) readGrants(read func(string) ([]byte, error)) ([]byte, Invalid) {
	issue := func(format string, a ...any) Invalid {
		return Invalid{{Path: "grants", Message: fmt.Sprintf(format, a...)}}
	}
	if s.GrantsFile == "" {
		return nil, nil
	}
	if read == nil {
		return nil, issue("a shed with grants is read from a file, beside its grants file")
	}
	if filepath.Base(s.GrantsFile) != s.GrantsFile || strings.HasPrefix(s.GrantsFile, ".") {
		return nil, issue("names a file beside the shed, by its name alone")
	}
	b, err := read(s.GrantsFile)
	if err != nil {
		return nil, issue("%s", err)
	}
	var gf grantsFile
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&gf); err != nil {
		return nil, issue("%s: %s", s.GrantsFile, err)
	}
	if gf.Version != 1 {
		return nil, issue("%s: version must be 1", s.GrantsFile)
	}
	s.Grants = gf.Grants
	return b, nil
}

// WithGrants is the same shed beside another version of its grants file.
func (s *Shed) WithGrants(file []byte) (*Shed, error) {
	return parse(s.file, func(name string) ([]byte, error) {
		if name == s.GrantsFile {
			return file, nil
		}
		return s.pins, nil
	})
}

// applyGrants makes the given grants packs. A person's joins the pack they
// already have, where the shed writes them one.
func (s *Shed) applyGrants() Invalid {
	var out Invalid
	seen := map[string]bool{}
	for kind, list := range map[string][]Grant{"given": s.Grants.Given, "taken": s.Grants.Taken} {
		for i, g := range list {
			p := fmt.Sprintf("grants.%s[%d]", kind, i)
			if (g.Person == "") == (g.Group == "") {
				out = append(out, Issue{Path: p, Message: "names one person or one group"})
			}
			if g.Person != "" && (!strings.Contains(g.Person, "@") || strings.HasPrefix(g.Person, "*")) {
				out = append(out, Issue{Path: p + ".person", Message: "is one person's email address"})
			}
			if g.Group != "" && (!guid.MatchString(g.Group) || g.Name == "") {
				out = append(out, Issue{Path: p + ".group", Message: "is a group id, with the group's name beside it"})
			}
			if seen[kind+g.key()] {
				out = append(out, Issue{Path: p, Message: "is listed twice"})
			}
			seen[kind+g.key()] = true
		}
	}
	if len(out) > 0 {
		return out
	}
	for _, g := range s.Grants.Given {
		// A tool the shed no longer admits is nobody's: taking one out
		// never waits on what was given.
		g.Tools = slices.DeleteFunc(slices.Clone(g.Tools), func(ref string) bool { _, err := s.Tool(ref); return err != nil })
		if g.empty() {
			continue
		}
		if g.Group != "" {
			targets := []string{Session}
			if len(g.Tools) > 0 {
				targets = []string{Laptop, Session}
			}
			name := "Given to " + g.Name
			if slices.ContainsFunc(s.Packs, func(pk Pack) bool { return pk.Name == name }) {
				name += " " + g.Group[:8]
			}
			s.Packs = append(s.Packs, Pack{Name: name, Targets: targets, Tools: g.Tools, Shelf: g.Shelf, Rings: []Ring{{Name: "group", Groups: []string{g.Group}}}, Given: true})
			continue
		}
		i := slices.IndexFunc(s.Packs, func(pk Pack) bool { return strings.EqualFold(pk.Person, g.Person) })
		if i < 0 {
			s.Packs = append(s.Packs, Pack{Name: g.Person, Person: g.Person, Targets: []string{Session}, Tools: g.Tools, Shelf: g.Shelf, Rings: []Ring{{Name: "person", People: []string{g.Person}}}, Given: true})
			continue
		}
		pk := &s.Packs[i]
		if !slices.Contains(pk.Targets, Session) {
			pk.Targets = append(slices.Clone(pk.Targets), Session)
		}
		for _, ref := range g.Tools {
			if !s.has(pk.Tools, ref) {
				pk.Tools = append(slices.Clone(pk.Tools), ref)
			}
		}
		for _, st := range g.Shelf {
			if !slices.ContainsFunc(pk.Shelf, func(x ShelfTool) bool { return x.Tool == st.Tool }) {
				pk.Shelf = append(slices.Clone(pk.Shelf), st)
			}
		}
	}
	return nil
}

// has says whether refs name the tool ref names.
func (s *Shed) has(refs []string, ref string) bool {
	return slices.ContainsFunc(refs, func(r string) bool { return s.same(r, ref) })
}

func (s *Shed) same(a, b string) bool {
	if a == b {
		return true
	}
	x, errX := s.Tool(a)
	y, errY := s.Tool(b)
	return errX == nil && errY == nil && x.ID() == y.ID()
}

// TakenFrom is what was taken from person, by tool id and shelf name, a
// group's they are in counted. member is as For takes it.
func (s *Shed) TakenFrom(person string, member map[string]bool) (tools, shelf map[string]bool) {
	tools, shelf = map[string]bool{}, map[string]bool{}
	for _, g := range s.Grants.Taken {
		if !strings.EqualFold(g.Person, person) && (g.Group == "" || !member[strings.ToLower(g.Group)]) {
			continue
		}
		for _, ref := range g.Tools {
			if t, err := s.Tool(ref); err == nil {
				tools[t.ID()] = true
			}
		}
		for _, st := range g.Shelf {
			shelf[st.Tool] = true
		}
	}
	return tools, shelf
}

// Change is one tool given to, or taken from, one person or one group.
type Change struct {
	Person string `json:"person,omitempty"`
	Group  string `json:"group,omitempty"`
	// Name is the group's.
	Name string `json:"name,omitempty"`
	// Tool is an admitted tool, by name or kind/name; Shelf is a shelf
	// tool. A change names one of them, or both when one product is both.
	Tool  string `json:"tool,omitempty"`
	Shelf string `json:"shelf,omitempty"`
	// Give is true to give, false to take.
	Give bool `json:"give"`
}

// Refused is a change the shed cannot hold, in words for the person who
// asked.
type Refused string

func (r Refused) Error() string { return string(r) }

// Apply answers the grants after changes, or why they cannot be made. A
// take first undoes what was given; only a tool a reviewed pack still
// hands over is written down as taken. A give undoes a take the same way.
// member answers the shed's group ids, lower case, a person is in.
func (s *Shed) Apply(changes []Change, member func(person string) (map[string]bool, error)) (Grants, error) {
	g := Grants{Given: slices.Clone(s.Grants.Given), Taken: slices.Clone(s.Grants.Taken)}
	for _, c := range changes {
		if (c.Person == "") == (c.Group == "") || (c.Tool == "" && c.Shelf == "") {
			return Grants{}, Refused("a change names one person or one group, and a tool")
		}
		who := Grant{Person: strings.ToLower(c.Person), Group: strings.ToLower(c.Group), Name: c.Name}
		in := map[string]bool{who.Group: who.Group != ""}
		if c.Person != "" {
			var err error
			if in, err = member(c.Person); err != nil {
				return Grants{}, err
			}
			if in == nil {
				in = map[string]bool{}
			}
		}
		if c.Tool != "" {
			t, err := s.Tool(c.Tool)
			if err != nil {
				return Grants{}, Refused("the shed " + strings.TrimPrefix(err.Error(), "names ") + ", so it cannot be given")
			}
			ref := t.ID()
			if c.Give && c.Person != "" && !t.harnessed() {
				return Grants{}, Refused(t.Name + " is a program on a computer, and those go to a directory group, not to one person")
			}
			if c.Give {
				g.Taken = s.drop(g.Taken, who, ref, "")
				if !s.standing(c.Person, in, ref, "") {
					g.Given = add(g.Given, who, ref, nil)
				}
			} else {
				g.Given = s.drop(g.Given, who, ref, "")
				if s.standing(c.Person, in, ref, "") {
					g.Taken = add(g.Taken, who, ref, nil)
				}
			}
		}
		if c.Shelf != "" {
			level := s.level(c.Shelf)
			if level == "" {
				return Grants{}, Refused("no pack holds the shelf tool " + c.Shelf + ", so its level is not known")
			}
			if c.Give {
				g.Taken = s.drop(g.Taken, who, "", c.Shelf)
				if !s.standing(c.Person, in, "", c.Shelf) {
					g.Given = add(g.Given, who, "", &ShelfTool{Tool: c.Shelf, Level: level})
				}
			} else {
				g.Given = s.drop(g.Given, who, "", c.Shelf)
				if s.standing(c.Person, in, "", c.Shelf) {
					g.Taken = add(g.Taken, who, "", &ShelfTool{Tool: c.Shelf, Level: level})
				}
			}
		}
	}
	return g, nil
}

// standing says whether a reviewed pack hands a session the tool, for a
// person in the groups in, or for the one group in holds.
func (s *Shed) standing(person string, in map[string]bool, ref, shelf string) bool {
	for _, pk := range s.reviewed {
		if !slices.Contains(pk.Targets, Session) {
			continue
		}
		holds := ref != "" && s.has(pk.Tools, ref) || shelf != "" && slices.ContainsFunc(pk.Shelf, func(x ShelfTool) bool { return x.Tool == shelf })
		if holds && slices.ContainsFunc(pk.Rings, func(r Ring) bool { return r.includes(person, in) }) {
			return true
		}
	}
	return false
}

func (s *Shed) level(shelf string) string {
	for _, pk := range s.Packs {
		for _, st := range pk.Shelf {
			if st.Tool == shelf {
				return st.Level
			}
		}
	}
	for _, g := range s.Grants.Taken {
		for _, st := range g.Shelf {
			if st.Tool == shelf {
				return st.Level
			}
		}
	}
	return ""
}

func (s *Shed) drop(list []Grant, who Grant, ref, shelf string) []Grant {
	out := []Grant{}
	for _, g := range list {
		if g.key() == who.key() {
			if ref != "" {
				g.Tools = slices.DeleteFunc(slices.Clone(g.Tools), func(r string) bool { return s.same(r, ref) })
			}
			if shelf != "" {
				g.Shelf = slices.DeleteFunc(slices.Clone(g.Shelf), func(x ShelfTool) bool { return x.Tool == shelf })
			}
			if g.empty() {
				continue
			}
		}
		out = append(out, g)
	}
	return out
}

func add(list []Grant, who Grant, ref string, st *ShelfTool) []Grant {
	out := slices.Clone(list)
	i := slices.IndexFunc(out, func(g Grant) bool { return g.key() == who.key() })
	if i < 0 {
		out = append(out, who)
		i = len(out) - 1
	}
	g := out[i]
	if g.Name = who.Name; g.Name == "" {
		g.Name = out[i].Name
	}
	if ref != "" && !slices.Contains(g.Tools, ref) {
		g.Tools = append(slices.Clone(g.Tools), ref)
	}
	if st != nil && !slices.ContainsFunc(g.Shelf, func(x ShelfTool) bool { return x.Tool == st.Tool }) {
		g.Shelf = append(slices.Clone(g.Shelf), *st)
	}
	out[i] = g
	return out
}

const grantsNote = "# Tools given or taken one at a time. Toolshed writes this file; change the packs in the shed by hand.\n"

// Encode is the grants file that holds g.
func (g Grants) Encode() ([]byte, error) {
	var b bytes.Buffer
	b.WriteString(grantsNote)
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(grantsFile{Version: 1, Grants: g}); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}
