// Package machines is what each machine holds, as Tender's agent-tooling
// reader last reported it, and how it stands against the shed. It is the
// only code that writes the machines table.
package machines

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/orchard-suite/toolshed/internal/compare"
	"github.com/orchard-suite/toolshed/internal/shed"
)

// Sheds is the port the shed comes through.
type Sheds interface {
	Current() *shed.Shed
}

// Machines is the domain.
type Machines struct {
	Store *Store
	Sheds Sheds
	// Members answers which of groups person is in, from the estate's
	// directory. Nil when the estate gave Toolshed none to read.
	Members Members
	// Repo is where the shed file is kept and RepoPath its path there.
	// Nil when the estate gave none: nothing can then be given or taken.
	Repo     Repo
	RepoPath string
}

// Members answers which of groups, by id, person is a member of,
// directly or through another group. A person the directory does not
// hold is in none.
type Members func(ctx context.Context, person string, groups []string) ([]string, error)

// Target is the kind of machine Tender reports from: a person's own.
const Target = shed.Laptop

// Summary is one machine in a list.
type Summary struct {
	Machine
	OS     string                 `json:"os"`
	Packs  []shed.Assigned        `json:"packs"`
	Counts map[compare.Status]int `json:"counts"`
	// PacksError says why the machine's packs could not be read. Its
	// rows are then judged against the shed alone: none is missing or
	// outside a pack.
	PacksError string `json:"packsError,omitempty"`
}

// Detail is one machine set against its packs.
type Detail struct {
	Machine
	OS         string `json:"os"`
	ShedDigest string `json:"shedDigest"`
	compare.Result
	// PacksError says why the machine's packs could not be read. Its
	// rows are then judged against the shed alone: none is missing or
	// outside a pack.
	PacksError string `json:"packsError,omitempty"`
	// More is how many rows a status filter or a limit left out.
	More int `json:"more,omitempty"`
}

// Holder is one copy of a tool on a machine.
type Holder struct {
	Machine string `json:"machine"`
	Name    string `json:"machineName"`
	Person  string `json:"person"`
	compare.Row
	// PacksError says why the machine's packs could not be read, and the
	// copy was judged against the shed alone.
	PacksError string `json:"packsError,omitempty"`
}

// ListQuery narrows a list of machines.
type ListQuery struct {
	Person string
	// Status keeps machines with at least one row of this status.
	Status compare.Status
	After  string
	Limit  int
}

// ErrBadStatus is a status that is not one of compare.Statuses.
var ErrBadStatus = errors.New("status must be one of " + statusList())

func statusList() string {
	names := make([]string, len(compare.Statuses))
	for i, s := range compare.Statuses {
		names[i] = string(s)
	}
	return strings.Join(names, ", ")
}

// ValidStatus says whether s is a status a filter may name.
func ValidStatus(s compare.Status) bool { return s == "" || slices.Contains(compare.Statuses, s) }

// List reads machines in id order, and the key of the last one when more
// may follow.
func (m *Machines) List(ctx context.Context, q ListQuery) ([]Summary, string, error) {
	if !ValidStatus(q.Status) {
		return nil, "", ErrBadStatus
	}
	held := m.rings(m.Sheds.Current(), Target)
	var out []Summary
	after := q.After
	for len(out) < q.Limit {
		page, err := m.Store.List(ctx, Filter{Person: q.Person, After: after, Limit: q.Limit})
		if err != nil {
			return nil, "", err
		}
		for _, mc := range page {
			after = mc.ID
			res, packsErr := held.judge(ctx, mc)
			if q.Status != "" && res.Counts[q.Status] == 0 {
				continue
			}
			out = append(out, Summary{Machine: mc, OS: mc.Report.OS, Packs: res.Packs, Counts: res.Counts, PacksError: packsErr})
			if len(out) == q.Limit {
				return out, mc.ID, nil
			}
		}
		if len(page) < q.Limit {
			return out, "", nil
		}
	}
	return out, after, nil
}

// Find reads a machine by its id, else by its name. A name two machines
// share answers both, so the caller can pick.
func (m *Machines) Find(ctx context.Context, ref string) ([]Machine, error) {
	if mc, err := m.Store.Get(ctx, ref); err == nil {
		return []Machine{mc}, nil
	} else if !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	found, err := m.Store.List(ctx, Filter{Name: ref, Limit: 20})
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, ErrNotFound
	}
	return found, nil
}

// Judge sets one machine against its packs, keeping only rows of status
// when one is named, and at most limit rows.
func (m *Machines) Judge(ctx context.Context, mc Machine, status compare.Status, limit int) (Detail, error) {
	if !ValidStatus(status) {
		return Detail{}, ErrBadStatus
	}
	sh := m.Sheds.Current()
	res, packsErr := m.rings(sh, Target).judge(ctx, mc)
	d := Detail{Machine: mc, OS: mc.Report.OS, ShedDigest: sh.Digest, Result: res, PacksError: packsErr}
	if status != "" {
		kept := []compare.Row{}
		for _, r := range res.Rows {
			if r.Status == status {
				kept = append(kept, r)
			}
		}
		d.More = len(res.Rows) - len(kept)
		d.Rows = kept
	}
	if limit > 0 && len(d.Rows) > limit {
		d.More += len(d.Rows) - limit
		d.Rows = d.Rows[:limit]
	}
	return d, nil
}

// lists maps a tool's kind to the report list that holds it, and the
// fields that pick it out there.
func lists(kind, name, harness string) (string, map[string]string, error) {
	match := map[string]string{"name": name}
	switch kind {
	case shed.Plugin:
		return "plugins", withHarness(match, harness), nil
	case shed.Skill:
		return "skills", withHarness(match, harness), nil
	case shed.Agent:
		return "agents", withHarness(match, harness), nil
	case shed.MCPServer:
		return "mcpServers", withHarness(match, harness), nil
	case shed.CLI:
		match["kind"] = "cli"
		return "apps", match, nil
	case shed.App:
		match["kind"] = "desktop"
		return "apps", match, nil
	}
	return "", nil, fmt.Errorf("kind must be one of plugin, skill, agent, mcp_server, cli, app")
}

func withHarness(m map[string]string, harness string) map[string]string {
	if harness != "" {
		m["harness"] = harness
	}
	return m
}

// HoldersQuery names a tool.
type HoldersQuery struct {
	Kind, Name, Harness string
	After               string
	Limit               int
}

// Holders reads every copy of a tool on every machine, in machine order,
// each judged against that machine's packs, and the key of the last
// machine when more may follow.
func (m *Machines) Holders(ctx context.Context, q HoldersQuery) ([]Holder, string, error) {
	list, match, err := lists(q.Kind, q.Name, q.Harness)
	if err != nil {
		return nil, "", err
	}
	page, err := m.Store.Holding(ctx, list, match, q.After, q.Limit)
	if err != nil {
		return nil, "", err
	}
	held := m.rings(m.Sheds.Current(), Target)
	out := []Holder{}
	for _, mc := range page {
		res, packsErr := held.judge(ctx, mc)
		for _, r := range res.Rows {
			if r.Kind == q.Kind && strings.EqualFold(r.Name, q.Name) && (q.Harness == "" || r.Harness == q.Harness) && r.Status != compare.Missing {
				out = append(out, Holder{Machine: mc.ID, Name: mc.Name, Person: mc.Person, Row: r, PacksError: packsErr})
			}
		}
	}
	last := ""
	if len(page) == q.Limit {
		last = page[len(page)-1].ID
	}
	return out, last, nil
}
