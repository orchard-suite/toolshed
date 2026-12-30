package shed

import (
	"strings"
	"testing"
)

const design = "0a4b82ad-0000-4000-8000-000000000002"

func alone(string) (map[string]bool, error) { return map[string]bool{}, nil }

// remake writes changes into file and reads it back, as the forge does.
func remake(t *testing.T, file string, changes ...Change) (string, *Shed) {
	t.Helper()
	s, err := Parse([]byte(file))
	if err != nil {
		t.Fatal(err)
	}
	g, err := s.Apply(changes, alone)
	if err != nil {
		t.Fatal(err)
	}
	b, err := WriteGrants([]byte(file), g)
	if err != nil {
		t.Fatal(err)
	}
	next, err := Parse(b)
	if err != nil {
		t.Fatalf("%v\n%s", err, b)
	}
	return string(b), next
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
// else, and never moves a line people wrote.
func TestAGiveOrATakeReachesOnlyWhoItNames(t *testing.T) {
	reviewed := "# why\n" + good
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
			file, s := remake(t, reviewed, c.changes...)
			groups := []string{}
			if c.group != "" {
				groups = append(groups, c.group)
			}
			if got := session(s, c.person, groups...); got != c.want {
				t.Errorf("holds %q, want %q\n%s", got, c.want, file[len(reviewed):])
			}
			if got := session(s, "bob@example.com"); got != "mcp_server/orders orders:read" {
				t.Errorf("somebody else now holds %q", got)
			}
			if !strings.HasPrefix(file, reviewed) {
				t.Error("the reviewed part moved")
			}
		})
	}
}

// Writing twice replaces the part, keeps what follows it, and an empty
// one leaves the file as people wrote it.
func TestTheGrantsPartIsReplacedNeverStacked(t *testing.T) {
	once, _ := remake(t, good, Change{Person: "ada@example.com", Shelf: "hunting", Give: true})
	once += "installers: {}\n"
	twice, _ := remake(t, once, Change{Person: "bob@example.com", Shelf: "hunting", Give: true})
	if strings.Count(twice, "\ngrants:") != 1 || strings.Count(twice, grantsNote) != 1 || !strings.HasSuffix(twice, "installers: {}\n") {
		t.Errorf("stacked, or lost what follows:\n%s", twice)
	}
	back, _ := remake(t, twice, Change{Person: "ada@example.com", Shelf: "hunting"}, Change{Person: "bob@example.com", Shelf: "hunting"})
	if back != good+"installers: {}\n" {
		t.Errorf("not as it was:\n%s", back)
	}
}

// A program goes to a laptop by directory group, so one person is refused
// in words, never answered with a change that does nothing.
func TestAProgramIsNeverGivenToOnePerson(t *testing.T) {
	s, _ := Parse([]byte(good))
	if _, err := s.Apply([]Change{{Person: "ada@example.com", Tool: "claude", Give: true}}, alone); err == nil {
		t.Error("given")
	}
}
