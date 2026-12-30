package shed

import (
	"fmt"
	"slices"
	"strings"
)

// Everyone in a tool's For is every person of the estate.
const Everyone = "everyone"

// ShelfRule says who a shelf tool is meant for, as a tool's own For and
// OwnKey do, and the level it is given at.
type ShelfRule struct {
	Tool   string   `yaml:"tool" json:"tool"`
	Level  string   `yaml:"level,omitempty" json:"level,omitempty"`
	For    []string `yaml:"for,omitempty,flow" json:"for,omitempty"`
	OwnKey bool     `yaml:"ownKey,omitempty" json:"ownKey,omitempty"`
}

// checkFor names what is wrong with who the shed's tools are for.
func (s *Shed) checkFor() Invalid {
	var out Invalid
	groups := func(p string, list []string) {
		for i, g := range list {
			if g != Everyone && !guid.MatchString(g) {
				out = append(out, Issue{Path: fmt.Sprintf("%s.for[%d]", p, i), Message: "must be everyone, or a group id"})
			}
		}
	}
	for i, t := range s.Tools {
		groups(fmt.Sprintf("tools[%d]", i), t.For)
	}
	seen := map[string]bool{}
	for i, r := range s.Shelf {
		p := fmt.Sprintf("shelf[%d]", i)
		if r.Tool == "" {
			out = append(out, Issue{Path: p + ".tool", Message: "is required"})
		}
		if seen[r.Tool] {
			out = append(out, Issue{Path: p + ".tool", Message: fmt.Sprintf("%q is listed twice", r.Tool)})
		}
		seen[r.Tool] = true
		groups(p, r.For)
	}
	return out
}

// ForGroups is every group id a tool's For names, once each, lower case.
func (s *Shed) ForGroups() []string {
	var out []string
	add := func(list []string) {
		for _, g := range list {
			if g = strings.ToLower(g); g != Everyone && !slices.Contains(out, g) {
				out = append(out, g)
			}
		}
	}
	for _, t := range s.Tools {
		add(t.For)
	}
	for _, r := range s.Shelf {
		add(r.For)
	}
	return out
}

// SecondYes says why a change needs more than the admin's press, or
// nothing when the press is enough: a take always is, and a give is when
// the tool is let in, has no key of its own, and is meant for whom it is
// given to. in is the group ids, lower case, that person is in, or the
// group itself.
func (s *Shed) SecondYes(c Change, in map[string]bool) string {
	if !c.Give {
		return ""
	}
	if c.Tool != "" {
		if t, err := s.Tool(c.Tool); err == nil {
			if why := s.secondYes(t.Name, t.For, t.OwnKey, c.Person, in, func(pk Pack) bool { return s.has(pk.Tools, t.ID()) }); why != "" {
				return why
			}
		}
	}
	if c.Shelf != "" {
		var r ShelfRule
		if i := slices.IndexFunc(s.Shelf, func(r ShelfRule) bool { return r.Tool == c.Shelf }); i >= 0 {
			r = s.Shelf[i]
		}
		return s.secondYes(c.Shelf, r.For, r.OwnKey, c.Person, in, func(pk Pack) bool {
			return slices.ContainsFunc(pk.Shelf, func(x ShelfTool) bool { return x.Tool == c.Shelf })
		})
	}
	return ""
}

func (s *Shed) secondYes(name string, meant []string, ownKey bool, person string, in map[string]bool, holds func(Pack) bool) string {
	if ownKey {
		return name + " signs in with a key of its own, not as the person who runs it."
	}
	if len(meant) > 0 {
		if slices.ContainsFunc(meant, func(g string) bool { return g == Everyone || in[strings.ToLower(g)] }) {
			return ""
		}
		return name + " is meant for other people."
	}
	var packs []string
	for _, pk := range s.reviewed {
		if !holds(pk) {
			continue
		}
		if slices.ContainsFunc(pk.Rings, func(r Ring) bool { return r.includes(person, in) }) {
			return ""
		}
		packs = append(packs, pk.Name)
	}
	if len(packs) == 0 {
		return name + " is in the shed, and it says nobody it is for."
	}
	return name + " is meant for " + strings.Join(packs, " and ") + "."
}
