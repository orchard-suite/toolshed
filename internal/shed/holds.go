package shed

import (
	"slices"
	"strings"
)

// Groups is every group id the rings of these targets' packs and what was
// taken name, once each; of every pack, where no target is named.
func (s *Shed) Groups(targets ...string) []string {
	var out []string
	for _, g := range s.Grants.Taken {
		if g := strings.ToLower(g.Group); g != "" && !slices.Contains(out, g) {
			out = append(out, g)
		}
	}
	for _, pk := range s.Packs {
		if len(targets) > 0 && !slices.ContainsFunc(targets, func(t string) bool { return slices.Contains(pk.Targets, t) }) {
			continue
		}
		for _, r := range pk.Rings {
			for _, g := range r.Groups {
				if g = strings.ToLower(g); !slices.Contains(out, g) {
					out = append(out, g)
				}
			}
		}
	}
	return out
}

// For is each pack a machine of target holds for person, with the first
// ring that names them. member is the group ids, lower case, that person
// is in; nil means membership was not read (a laptop's installer assigns
// by group), so a ring that names only groups counts every person.
func (s *Shed) For(target, person string, member map[string]bool) []Assigned {
	return s.held(func(pk Pack) bool { return slices.Contains(pk.Targets, target) }, person, member)
}

// held is each pack of those that are asked for which person holds, in the
// order they read them: broadest first.
func (s *Shed) held(asked func(Pack) bool, person string, member map[string]bool) []Assigned {
	var out []Assigned
	for _, pk := range s.Packs {
		if !asked(pk) {
			continue
		}
		// A pack given to a group is its members' alone, so it is nobody's
		// where membership was not read.
		if pk.Given && pk.Person == "" && member == nil {
			continue
		}
		for _, r := range pk.Rings {
			if r.includes(person, member) {
				out = append(out, Assigned{Pack: pk.Name, Ring: r.Name, Through: r.Through})
				break
			}
		}
	}
	return s.order(out)
}

// Assigned is a pack a machine holds, and the ring it holds it in.
type Assigned struct {
	Pack string `json:"pack"`
	Ring string `json:"ring"`
	// Through is the entry under the pack that brought it, where the person
	// is not in the pack's own rings.
	Through string `json:"through,omitempty"`
}

func (r Ring) includes(person string, member map[string]bool) bool {
	if len(r.People) == 0 && (len(r.Groups) == 0 || member == nil) {
		return true
	}
	for _, g := range r.Groups {
		if member[strings.ToLower(g)] {
			return true
		}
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

// Holding is a pack a person holds on one kind of machine, with what it
// hands out: its tools as the shed admits them, and its shelf tools.
type Holding struct {
	Assigned
	Person string      `json:"person,omitempty"`
	Tools  []Tool      `json:"tools"`
	Shelf  []ShelfTool `json:"shelf"`
}

// Holds is every pack a machine of target holds for person, each with
// its tools and shelf tools: what a session loads as it starts. member is
// as For takes it.
func (s *Shed) Holds(target, person string, member map[string]bool) []Holding {
	out := []Holding{}
	took, tookShelf := s.TakenFrom(person, member)
	for _, a := range s.For(target, person, member) {
		out = append(out, s.hold(a, took, tookShelf))
	}
	return out
}

// hold is one pack with what it hands out, less what was taken.
func (s *Shed) hold(a Assigned, took, tookShelf map[string]bool) Holding {
	pk, _ := s.Pack(a.Pack)
	h := Holding{Assigned: a, Person: pk.Person, Tools: []Tool{}, Shelf: []ShelfTool{}}
	for _, ref := range pk.Tools {
		if t, err := s.Tool(ref); err == nil && !took[t.ID()] {
			h.Tools = append(h.Tools, t)
		}
	}
	for _, st := range pk.Shelf {
		if !tookShelf[st.Tool] {
			h.Shelf = append(h.Shelf, st)
		}
	}
	return h
}
