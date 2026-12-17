package machines

import (
	"fmt"
	"slices"
	"strings"

	"github.com/orchard-suite/toolshed/internal/shed"
)

// PersonPacks is what one person holds on one kind of machine: each pack,
// the ring that names them, its tools, and its shelf tools. A hosted
// agent session reads it as it starts (ORC-0080).
type PersonPacks struct {
	Person     string         `json:"person"`
	Target     string         `json:"target"`
	ShedDigest string         `json:"shedDigest"`
	Packs      []shed.Holding `json:"packs"`
}

// PacksFor answers which packs person holds on target, session when
// target is empty.
func (m *Machines) PacksFor(person, target string) (PersonPacks, error) {
	if target == "" {
		target = shed.Session
	}
	if !strings.Contains(person, "@") {
		return PersonPacks{}, fmt.Errorf("person is an email address")
	}
	if !slices.Contains(shed.Targets, target) {
		return PersonPacks{}, fmt.Errorf("target is one of %s", strings.Join(shed.Targets, ", "))
	}
	s := m.Sheds.Current()
	return PersonPacks{Person: person, Target: target, ShedDigest: s.Digest, Packs: s.Holds(target, person)}, nil
}
