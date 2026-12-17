package machines

import (
	"context"
	"errors"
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

// AskError is a question PacksFor cannot answer as asked.
type AskError string

func (e AskError) Error() string { return string(e) }

// PacksFor answers which packs person holds on target, session when
// target is empty. A ring that names groups holds a session or a
// sandbox for its members only, so the shed's groups are read from the
// directory; with no directory to read, such a question is refused
// rather than answered for everyone.
func (m *Machines) PacksFor(ctx context.Context, person, target string) (PersonPacks, error) {
	if target == "" {
		target = shed.Session
	}
	if !strings.Contains(person, "@") {
		return PersonPacks{}, AskError("person is an email address")
	}
	if !slices.Contains(shed.Targets, target) {
		return PersonPacks{}, AskError("target is one of " + strings.Join(shed.Targets, ", "))
	}
	s := m.Sheds.Current()
	var member map[string]bool
	if groups := s.Groups(target); len(groups) > 0 {
		if m.Members == nil {
			if target != shed.Laptop {
				return PersonPacks{}, errors.New("the shed's rings name groups, and this Toolshed reads no directory: set TOOLSHED_DIRECTORY")
			}
		} else {
			in, err := m.Members(ctx, person, groups)
			if err != nil {
				return PersonPacks{}, fmt.Errorf("read the person's groups: %w", err)
			}
			member = map[string]bool{}
			for _, g := range in {
				member[strings.ToLower(g)] = true
			}
		}
	}
	return PersonPacks{Person: person, Target: target, ShedDigest: s.Digest, Packs: s.Holds(target, person, member)}, nil
}
