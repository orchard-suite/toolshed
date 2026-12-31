package machines

import (
	"context"
	"slices"
	"strings"

	"github.com/orchard-suite/toolshed/internal/shed"
)

// PersonPacks is what one person, or one builder, holds: each pack on one
// kind of machine, the ring that names them, its tools, and its shelf
// tools; and, whatever the machine, every entry of the shed they hold with
// their layers and persona. Both come from the same entries, worked out
// once, so what an agent reads and what it holds never disagree. A hosted
// agent session reads the packs as it starts, and the hub reads the layers
// (ORC-0080).
type PersonPacks struct {
	Person string `json:"person,omitempty"`
	// Builder is the builder asked for, in place of a person.
	Builder    *shed.Declared `json:"builder,omitempty"`
	Target     string         `json:"target"`
	ShedDigest string         `json:"shedDigest"`
	Packs      []shed.Holding `json:"packs"`
	shed.Handed
	// Unread says why the entries and layers are left out: the shed names
	// groups and nothing here can read who is in them. A layer is never
	// guessed.
	Unread string `json:"unread,omitempty"`
}

// AskError is a question PacksFor cannot answer as asked.
type AskError string

func (e AskError) Error() string { return string(e) }

// NoBuilder is a builder the shed does not declare, by the name asked for.
type NoBuilder string

func (e NoBuilder) Error() string { return "the shed declares no builder " + string(e) }

// PacksFor answers which packs person holds on target, session when
// target is empty, and which entries they hold anywhere. A ring that names
// groups is its members' only, so the shed's groups are read from the
// directory; with no directory to read, such a question is refused rather
// than answered for everyone. A laptop's packs alone are still answered
// then, since its installer is what assigns a group's ring.
func (m *Machines) PacksFor(ctx context.Context, person, target string) (PersonPacks, error) {
	target, err := targetOf(target)
	if err != nil {
		return PersonPacks{}, err
	}
	if !strings.Contains(person, "@") {
		return PersonPacks{}, AskError("person is an email address")
	}
	s := m.Sheds.Current()
	out := PersonPacks{Person: person, Target: target, ShedDigest: s.Digest}
	if m.Members == nil && len(s.Groups()) > 0 {
		if out.Packs, err = m.rings(s, target).packs(ctx, person); err != nil {
			return PersonPacks{}, err
		}
		out.Unread = errNoDirectory.Error()
		out.Handed = shed.Handed{Entries: []shed.Entry{}, Layers: []string{}}
		return out, nil
	}
	every := m.rings(s, target)
	every.groups = s.Groups()
	member, err := every.member(ctx, person)
	if err != nil {
		return PersonPacks{}, err
	}
	out.Packs, out.Handed = s.Holds(target, person, member), s.HandedTo(person, member)
	return out, nil
}

// PacksForBuilder answers what a builder holds: the entry it is declared
// in and everything that sits above it, and nothing of whoever starts it.
func (m *Machines) PacksForBuilder(name, target string) (PersonPacks, error) {
	target, err := targetOf(target)
	if err != nil {
		return PersonPacks{}, err
	}
	s := m.Sheds.Current()
	b, ok := s.Builder(name)
	if !ok {
		return PersonPacks{}, NoBuilder(name)
	}
	return PersonPacks{Builder: &b, Target: target, ShedDigest: s.Digest, Packs: s.HoldsBuilder(b, target), Handed: s.HandedToBuilder(b)}, nil
}

// Builders is every builder the shed declares, each with the entry it is
// declared in.
func (m *Machines) Builders() []shed.Declared { return m.Sheds.Current().Builders() }

func targetOf(target string) (string, error) {
	if target == "" {
		return shed.Session, nil
	}
	if !slices.Contains(shed.Targets, target) {
		return "", AskError("target is one of " + strings.Join(shed.Targets, ", "))
	}
	return target, nil
}

// HeldOnLaptop names every tool person holds on a laptop, by id and in
// order: their packs' tools and what was given them, less what was taken.
func (m *Machines) HeldOnLaptop(ctx context.Context, person string) ([]string, error) {
	h, err := m.PacksFor(ctx, person, shed.Laptop)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, pk := range h.Packs {
		for _, t := range pk.Tools {
			out = append(out, t.ID())
		}
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}
