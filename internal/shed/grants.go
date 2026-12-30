package shed

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// Grants are the tools an administrator gave or took one at a time.
// Toolshed keeps them in its own database, as presses that name who made
// each one; the shed file holds only what people reviewed.
type Grants struct {
	Given []Grant `json:"given"`
	Taken []Grant `json:"taken"`
}

// Grant is one person's or one directory group's tools. A given one is a
// pack of theirs alone. A taken one takes its tools out of every pack
// that would hand them over. A person's own grant wins over their group's.
type Grant struct {
	Person string `json:"person,omitempty"`
	Group  string `json:"group,omitempty"`
	// Name is the group's, for people who read it.
	Name  string      `json:"name,omitempty"`
	Tools []string    `json:"tools,omitempty"`
	Shelf []ShelfTool `json:"shelf,omitempty"`
}

// key is who a grant is for.
func (g Grant) key() string { return strings.ToLower(g.Person + "|" + g.Group) }

func (g Grant) empty() bool { return len(g.Tools) == 0 && len(g.Shelf) == 0 }

func (g Grants) empty() bool { return len(g.Given) == 0 && len(g.Taken) == 0 }

// With is the same reviewed shed beside grants: each given one is a pack
// too. A tool the shed no longer admits is nobody's, so taking one out of
// the shed never waits on what was given. The digest moves with the
// grants, so a reader can tell a shed from the one before a press.
func (s *Shed) With(g Grants) *Shed {
	out := *s
	out.Packs, out.Grants, out.Digest = slices.Clone(s.reviewed), g, s.fileDigest
	if g.empty() {
		return &out
	}
	b, _ := json.Marshal(g)
	sum := sha256.Sum256(append([]byte(s.fileDigest+"\x00grants\x00"), b...))
	out.Digest = "sha256:" + hex.EncodeToString(sum[:])
	for _, g := range g.Given {
		name, ring := g.Person, Ring{Name: "person", People: []string{g.Person}}
		if g.Group != "" {
			name, ring = "Given to "+cmp.Or(g.Name, g.Group), Ring{Name: "group", Groups: []string{g.Group}}
		}
		var loads, programs []string
		for _, ref := range g.Tools {
			t, err := s.Tool(ref)
			switch {
			case err != nil:
			case t.harnessed():
				loads = append(loads, ref)
			default:
				programs = append(programs, ref)
			}
		}
		if len(loads) > 0 || len(g.Shelf) > 0 {
			out.Packs = append(out.Packs, Pack{Name: out.free(name), Person: g.Person, Targets: []string{Laptop, Session}, Tools: loads, Shelf: g.Shelf, Rings: []Ring{ring}, Given: true})
		}
		if len(programs) > 0 {
			out.Packs = append(out.Packs, Pack{Name: out.free(name + ", programs"), Person: g.Person, Targets: []string{Laptop}, Tools: programs, Rings: []Ring{ring}, Given: true})
		}
	}
	return &out
}

// free is name, or name with a number after it where a pack has it.
func (s *Shed) free(name string) string {
	for try, n := name, 2; ; n++ {
		if _, taken := s.Pack(try); !taken {
			return try
		}
		try = fmt.Sprintf("%s %d", name, n)
	}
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
// group's they are in counted unless the tool was given back to them by
// name. member is as For takes it.
func (s *Shed) TakenFrom(person string, member map[string]bool) (tools, shelf map[string]bool) {
	tools, shelf = map[string]bool{}, map[string]bool{}
	for _, own := range []bool{false, true} {
		for _, list := range []struct {
			grants []Grant
			taken  bool
		}{{s.Grants.Given, false}, {s.Grants.Taken, true}} {
			if !own && !list.taken {
				continue
			}
			for _, g := range list.grants {
				if own != strings.EqualFold(g.Person, person) || (!own && !member[strings.ToLower(g.Group)]) {
					continue
				}
				for _, ref := range g.Tools {
					if t, err := s.Tool(ref); err == nil {
						tools[t.ID()] = list.taken
					}
				}
				for _, st := range g.Shelf {
					shelf[st.Tool] = list.taken
				}
			}
		}
	}
	for _, m := range []map[string]bool{tools, shelf} {
		for k, taken := range m {
			if !taken {
				delete(m, k)
			}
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
			if t.Kind == App || t.Kind == Image {
				return Grants{}, Refused(t.Name + " is installed with its whole pack, never given or taken by itself")
			}
			g = s.press(g, who, in, c.Give, t.ID(), nil, t.reaches())
		}
		if c.Shelf != "" {
			level := s.level(c.Shelf)
			if level == "" {
				return Grants{}, Refused("the shed does not name the shelf tool " + c.Shelf + ", so its level is not known")
			}
			g = s.press(g, who, in, c.Give, "", &ShelfTool{Tool: c.Shelf, Level: level}, []string{Session})
		}
	}
	return g, nil
}

// reaches is where a tool given by itself is held: a harness's tool on a
// laptop and in a session, a program on a laptop alone.
func (t Tool) reaches() []string {
	if t.harnessed() {
		return []string{Laptop, Session}
	}
	return []string{Laptop}
}

// press is g after one tool is given to who, or taken.
func (s *Shed) press(g Grants, who Grant, in map[string]bool, give bool, ref string, st *ShelfTool, targets []string) Grants {
	shelf := ""
	if st != nil {
		shelf = st.Tool
	}
	other, same := &g.Given, &g.Taken
	if give {
		other, same = same, other
	}
	*other = s.drop(*other, who, ref, shelf)
	held := 0
	for _, t := range targets {
		if s.standing(g, t, who.Person, in, ref, shelf) {
			held++
		}
	}
	if give && held < len(targets) || !give && held > 0 {
		*same = add(*same, who, ref, st)
	}
	return g
}

// standing says whether target's packs hand the tool to a person in the
// groups in, or to the one group in holds, a pack given to their group
// among them, and no group of theirs lost it. Their own grant is not
// counted.
func (s *Shed) standing(g Grants, target, person string, in map[string]bool, ref, shelf string) bool {
	now := s.With(g)
	if tools, shelves := now.TakenFrom("", in); ref != "" && tools[ref] || shelf != "" && shelves[shelf] {
		return false
	}
	return slices.ContainsFunc(now.Packs, func(pk Pack) bool {
		if !slices.Contains(pk.Targets, target) || pk.Given && pk.Person != "" {
			return false
		}
		holds := ref != "" && s.has(pk.Tools, ref) || shelf != "" && slices.ContainsFunc(pk.Shelf, func(x ShelfTool) bool { return x.Tool == shelf })
		return holds && slices.ContainsFunc(pk.Rings, func(r Ring) bool { return r.includes(person, in) })
	})
}

func (s *Shed) level(shelf string) string {
	for _, r := range s.Shelf {
		if r.Tool == shelf && r.Level != "" {
			return r.Level
		}
	}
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
