package machines

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/orchard-suite/toolshed/internal/compare"
	"github.com/orchard-suite/toolshed/internal/shed"
)

// rings answers which packs each person holds on one kind of machine
// under one shed. It is the one path from a person to their packs: the
// machine views and PacksFor all ask it. It reads each person's groups
// from the directory at most once, so make one per request.
type rings struct {
	members Members
	shed    *shed.Shed
	target  string
	groups  []string
	read    map[string]membership
}

var errNoDirectory = errors.New("the shed's rings name groups, and this Toolshed reads no directory: set TOOLSHED_DIRECTORY")

type membership struct {
	member map[string]bool
	err    error
}

func (m *Machines) rings(s *shed.Shed, target string) *rings {
	return &rings{members: m.Members, shed: s, target: target, groups: s.Groups(target), read: map[string]membership{}}
}

// member is the shed's group ids, lower case, that person is in. It is
// nil, with no error, when membership need not be read: the shed's rings
// on target name no group, or the machine is a laptop and the estate
// gave no directory, so its installer is what assigns a group's ring.
func (r *rings) member(ctx context.Context, person string) (map[string]bool, error) {
	if len(r.groups) == 0 {
		return nil, nil
	}
	if r.members == nil {
		if r.target == shed.Laptop {
			return nil, nil
		}
		return nil, errNoDirectory
	}
	key := strings.ToLower(person)
	if got, ok := r.read[key]; ok {
		return got.member, got.err
	}
	got := membership{}
	in, err := r.members(ctx, person, r.groups)
	if err != nil {
		got.err = fmt.Errorf("read the person's groups: %w", err)
	} else {
		got.member = map[string]bool{}
		for _, g := range in {
			got.member[strings.ToLower(g)] = true
		}
	}
	r.read[key] = got
	return got.member, got.err
}

// packs is each pack person holds on the rings' target, and what it hands
// them.
func (r *rings) packs(ctx context.Context, person string) ([]shed.Holding, error) {
	member, err := r.member(ctx, person)
	if err != nil {
		return nil, err
	}
	return r.shed.Holds(r.target, person, member), nil
}

// judge sets a machine against the packs its person holds. When those
// cannot be read, it says why, and judges the machine against the shed
// alone: never against every pack.
func (r *rings) judge(ctx context.Context, mc Machine) (compare.Result, string) {
	packs, err := r.packs(ctx, mc.Person)
	if err != nil {
		return compare.Unassigned(mc.Report, r.shed), err.Error()
	}
	return compare.Machine(mc.Report, r.shed, packs), ""
}
