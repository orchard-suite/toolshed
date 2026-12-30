package shed

import (
	"strings"
	"testing"
)

const design = "0a4b82ad-0000-4000-8000-000000000002"

// members says ada is in design and nobody else is in a group.
func members(person string) (map[string]bool, error) {
	return map[string]bool{design: person == "ada@example.com"}, nil
}

// remake makes changes on s.
func remake(t *testing.T, s *Shed, changes ...Change) *Shed {
	t.Helper()
	g, err := s.Apply(changes, members)
	if err != nil {
		t.Fatal(err)
	}
	return s.With(g)
}

func reviewed(t *testing.T, file string) *Shed {
	t.Helper()
	s, err := Parse([]byte(file))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func session(s *Shed, person string, groups ...string) string {
	member := map[string]bool{}
	for _, g := range groups {
		member[g] = true
	}
	var out []string
	for _, h := range s.Holds(Session, person, member) {
		for _, t := range h.Tools {
			out = append(out, t.ID())
		}
		for _, st := range h.Shelf {
			out = append(out, st.Tool+":"+st.Level)
		}
	}
	return strings.Join(out, " ")
}

// A give or a take reaches the person or the group it names and nobody
// else.
func TestAGiveOrATakeReachesOnlyWhoItNames(t *testing.T) {
	for name, c := range map[string]struct {
		changes []Change
		person  string
		group   string
		want    string
	}{
		"give a person a plugin":              {[]Change{{Person: "Ada@example.com", Tool: "plugin/orders", Give: true}}, "ada@example.com", "", "mcp_server/orders orders:read plugin/orders"},
		"give a person a shelf tool":          {[]Change{{Person: "ada@example.com", Shelf: "hunting", Give: true}}, "ada@example.com", "", "mcp_server/orders orders:read hunting:read"},
		"give joins a person's own pack":      {[]Change{{Person: "lead@example.com", Shelf: "orders", Give: true}, {Person: "lead@example.com", Shelf: "hunting"}}, "lead@example.com", "", "mcp_server/orders orders:read plugin/orders"},
		"take what everyone's pack hands out": {[]Change{{Person: "ada@example.com", Shelf: "orders", Tool: "mcp_server/orders"}}, "ada@example.com", "", ""},
		"a take undone is as it was":          {[]Change{{Person: "ada@example.com", Shelf: "orders"}, {Person: "ada@example.com", Shelf: "orders", Give: true}}, "ada@example.com", "", "mcp_server/orders orders:read"},
		"give a group":                        {[]Change{{Group: design, Name: "Design", Tool: "plugin/orders", Shelf: "hunting", Give: true}}, "ada@example.com", design, "mcp_server/orders orders:read plugin/orders hunting:read"},
		"take from a group":                   {[]Change{{Group: design, Name: "Design", Shelf: "orders", Tool: "mcp_server/orders"}}, "ada@example.com", design, ""},
	} {
		t.Run(name, func(t *testing.T) {
			s := remake(t, reviewed(t, good), c.changes...)
			groups := []string{}
			if c.group != "" {
				groups = append(groups, c.group)
			}
			if got := session(s, c.person, groups...); got != c.want {
				t.Errorf("holds %q, want %q", got, c.want)
			}
			if got := session(s, "bob@example.com"); got != "mcp_server/orders orders:read" {
				t.Errorf("somebody else now holds %q", got)
			}
		})
	}
}

// A later change keeps the ones before it, and moves the shed's digest.
func TestALaterChangeKeepsTheOnesBefore(t *testing.T) {
	first := remake(t, reviewed(t, good), Change{Person: "ada@example.com", Shelf: "hunting", Give: true})
	both := remake(t, first, Change{Person: "bob@example.com", Shelf: "hunting", Give: true})
	for _, person := range []string{"ada@example.com", "bob@example.com"} {
		if got := session(both, person); !strings.Contains(got, "hunting:read") {
			t.Errorf("%s holds %q", person, got)
		}
	}
	if first.Digest == both.Digest {
		t.Error("the digest did not move")
	}
}

// A press reaches a person's laptop as it reaches their sessions, a
// program too, and their own press wins over their group's.
func TestAPressReachesALaptop(t *testing.T) {
	holds := func(s *Shed, person string, in ...string) string {
		member := map[string]bool{}
		for _, g := range in {
			member[g] = true
		}
		var out []string
		for _, h := range s.Holds(Laptop, person, member) {
			for _, tool := range h.Tools {
				out = append(out, tool.Name)
			}
		}
		return strings.Join(out, " ")
	}
	narrow := reviewed(t, strings.Replace(good, "      - name: everyone\n  - name: sandbox", "  - name: sandbox", 1))
	for name, c := range map[string]struct {
		changes []Change
		want    string
	}{
		"a program given":             {[]Change{{Person: "ada@example.com", Tool: "claude", Give: true}}, "claude"},
		"a plugin given":              {[]Change{{Person: "ada@example.com", Tool: "plugin/orders", Give: true}}, "orders"},
		"given, then taken":           {[]Change{{Person: "ada@example.com", Tool: "claude", Give: true}, {Person: "ada@example.com", Tool: "claude"}}, ""},
		"their group's":               {[]Change{{Group: design, Name: "Design", Tool: "claude", Give: true}}, "claude"},
		"their group's, not for them": {[]Change{{Group: design, Name: "Design", Tool: "claude", Give: true}, {Person: "ada@example.com", Tool: "claude"}}, ""},
		"taken from their group, given to them": {[]Change{{Group: design, Name: "Design", Tool: "claude", Give: true}, {Group: design, Name: "Design", Tool: "claude"},
			{Person: "ada@example.com", Tool: "claude", Give: true}}, "claude"},
	} {
		if got := holds(remake(t, narrow, c.changes...), "ada@example.com", design); got != c.want {
			t.Errorf("%s: holds %q, want %q", name, got, c.want)
		}
	}
	if got := holds(remake(t, reviewed(t, good), Change{Person: "ada@example.com", Tool: "claude"}), "ada@example.com"); got != "orders orders" {
		t.Errorf("claude taken: holds %q", got)
	}
}

// A give needs a second yes when the tool has a key of its own or is
// meant for somebody else, and a take never does.
func TestWhatNeedsASecondYes(t *testing.T) {
	s := reviewed(t, strings.Replace(strings.Replace(good, "host: orders.example.com", "host: orders.example.com\n    ownKey: true\n    for: [everyone]", 1),
		"version: 1\n", "version: 1\nshelf:\n  - {tool: billing, level: write, for: ["+design+"]}\n  - {tool: search, level: read}\n", 1))
	in := map[string]bool{design: true}
	for name, c := range map[string]struct {
		change Change
		in     map[string]bool
		waits  bool
	}{
		"a key of its own":            {Change{Person: "ada@example.com", Tool: "mcp_server/orders", Give: true}, nil, true},
		"a key of its own, taken":     {Change{Person: "ada@example.com", Tool: "mcp_server/orders"}, nil, false},
		"a pack of theirs has it":     {Change{Person: "ada@example.com", Tool: "claude", Give: true}, nil, false},
		"meant for their group":       {Change{Person: "ada@example.com", Shelf: "billing", Give: true}, in, false},
		"meant for that group":        {Change{Group: design, Shelf: "billing", Give: true}, in, false},
		"meant for somebody else":     {Change{Person: "bob@example.com", Shelf: "billing", Give: true}, nil, true},
		"one person's own":            {Change{Person: "bob@example.com", Shelf: "hunting", Give: true}, nil, true},
		"said to be for nobody":       {Change{Person: "bob@example.com", Shelf: "search", Give: true}, nil, true},
		"both, and one of them waits": {Change{Person: "bob@example.com", Tool: "claude", Shelf: "billing", Give: true}, nil, true},
	} {
		if why := s.SecondYes(c.change, c.in); (why != "") != c.waits {
			t.Errorf("%s: %q", name, why)
		}
	}
}
