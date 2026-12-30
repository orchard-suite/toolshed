// Package compare sets what a machine holds against what its packs
// approve. It reads a report and a shed and writes nothing.
package compare

import (
	"sort"
	"strconv"
	"strings"

	"github.com/orchard-suite/toolshed/internal/shed"
	"github.com/orchard-suite/toolshed/reader"
)

// Status is how one thing on a machine stands against the shed.
type Status string

const (
	// OK is a tool the machine's packs approve, at the admitted version.
	OK Status = "ok"
	// Behind and Ahead are an approved tool at an older or newer version
	// than the shed admits; Differs is one whose versions do not compare.
	Behind  Status = "behind"
	Ahead   Status = "ahead"
	Differs Status = "differs"
	// Missing is a tool a pack approves that the machine lacks.
	Missing Status = "missing"
	// Duplicate is a second copy of a tool the machine already holds.
	Duplicate Status = "duplicate"
	// WrongSource is an approved tool that came from somewhere the shed
	// does not name for it.
	WrongSource Status = "wrong_source"
	// NotInPack is a tool the shed admits that none of the machine's
	// packs hand out.
	NotInPack Status = "not_in_pack"
	// Unapproved is a tool or marketplace the shed does not admit.
	Unapproved Status = "unapproved"
)

// Statuses is every status, worst first: the order a machine's view
// lists them in.
var Statuses = []Status{Unapproved, WrongSource, Duplicate, Missing, Behind, Differs, Ahead, NotInPack, OK}

// Row is one thing on the machine, or one the machine lacks.
type Row struct {
	Kind    string `json:"kind"`
	Harness string `json:"harness,omitempty"`
	Name    string `json:"name"`
	// Have is the version on the machine, or its digest; empty when
	// missing.
	Have string `json:"have,omitempty"`
	// Want is the version or digest the shed admits.
	Want string `json:"want,omitempty"`
	// Source is where the copy came from: a plugin's marketplace, an MCP
	// server's host, an app's install route.
	Source string `json:"source,omitempty"`
	// Scope is where a harness keeps it: user, project, local, managed.
	Scope string `json:"scope,omitempty"`
	// Off is a plugin installed and turned off.
	Off    bool   `json:"off,omitempty"`
	Pack   string `json:"pack,omitempty"`
	Status Status `json:"status"`
}

// Result is a machine set against its packs.
type Result struct {
	Packs  []shed.Assigned `json:"packs"`
	Rows   []Row           `json:"rows"`
	Counts map[Status]int  `json:"counts"`
}

// Machine sets a report from a machine against the shed and the packs
// it holds.
func Machine(rep reader.Report, s *shed.Shed, packs []shed.Holding) Result {
	return machine(rep, s, packs, true)
}

// Unassigned sets a report against the shed alone, for a machine whose
// packs could not be read: it judges what the machine holds, and names
// nothing missing or outside its packs.
func Unassigned(rep reader.Report, s *shed.Shed) Result {
	return machine(rep, s, nil, false)
}

func machine(rep reader.Report, s *shed.Shed, packs []shed.Holding, known bool) Result {
	res := Result{Packs: []shed.Assigned{}, Rows: []Row{}, Counts: map[Status]int{}}
	approved := map[string]string{} // tool id to the pack that hands it out
	for _, h := range packs {
		res.Packs = append(res.Packs, h.Assigned)
		for _, t := range h.Tools {
			if _, seen := approved[t.ID()]; !seen {
				approved[t.ID()] = h.Pack
			}
		}
	}
	held := map[string][]Row{}
	for _, r := range items(rep) {
		k := key(r.Kind, r.Harness, r.Name)
		held[k] = append(held[k], r)
	}
	tools := map[string]shed.Tool{}
	for _, t := range s.Tools {
		if t.Kind == shed.Image {
			continue
		}
		tools[key(t.Kind, t.Harness, t.Name)] = t
	}
	for k, copies := range held {
		t, admitted := tools[k]
		pack, inPack := approved[t.ID()]
		judged := make([]Row, len(copies))
		for i, c := range copies {
			switch {
			case !admitted:
				c.Status = Unapproved
			default:
				c.Want, c.Pack, c.Status = want(t), pack, judge(c, t)
				if known && !inPack && c.Status != WrongSource {
					c.Status = NotInPack
				}
			}
			judged[i] = c
		}
		// The best copy keeps its status; every other copy is a duplicate.
		sort.SliceStable(judged, func(i, j int) bool { return rank(judged[i].Status) < rank(judged[j].Status) })
		for i := 1; i < len(judged); i++ {
			judged[i].Status = Duplicate
		}
		res.Rows = append(res.Rows, judged...)
	}
	for id, pack := range approved {
		t, _ := s.Tool(id)
		if t.Kind == shed.Image {
			continue
		}
		if _, ok := held[key(t.Kind, t.Harness, t.Name)]; !ok {
			res.Rows = append(res.Rows, Row{Kind: t.Kind, Harness: t.Harness, Name: t.Name, Want: want(t), Pack: pack, Status: Missing})
		}
	}
	res.Rows = append(res.Rows, marketplaces(rep, s)...)
	for _, r := range res.Rows {
		res.Counts[r.Status]++
	}
	sort.SliceStable(res.Rows, func(i, j int) bool {
		a, b := res.Rows[i], res.Rows[j]
		if a.Status != b.Status {
			return order(a.Status) < order(b.Status)
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.Source+a.Scope < b.Source+b.Scope
	})
	return res
}

// rank orders a tool's copies so the one that best meets the shed comes
// first.
func rank(s Status) int {
	switch s {
	case OK:
		return 0
	case Ahead, Behind, Differs:
		return 1
	case NotInPack:
		return 2
	}
	return 3
}

func order(s Status) int {
	for i, st := range Statuses {
		if st == s {
			return i
		}
	}
	return len(Statuses)
}

func key(kind, harness, name string) string {
	return kind + "\x00" + harness + "\x00" + strings.ToLower(name)
}

func want(t shed.Tool) string {
	switch {
	case t.Version != "":
		return t.Version
	case t.Digest != "":
		return t.Digest
	}
	return t.Host
}

func judge(c Row, t shed.Tool) Status {
	switch t.Kind {
	case shed.Plugin:
		if !strings.EqualFold(c.Source, t.Marketplace) && c.Source != shed.Kept {
			return WrongSource
		}
	case shed.MCPServer:
		if !strings.EqualFold(c.Source, t.Host) {
			return WrongSource
		}
		return OK
	}
	if t.Digest != "" && c.Have == t.Digest {
		return OK
	}
	if t.Version == "" {
		return Differs
	}
	return Versions(c.Have, t.Version)
}

// Versions compares a held version with an admitted one.
func Versions(have, want string) Status {
	if have == want {
		return OK
	}
	a, okA := numbers(have)
	b, okB := numbers(want)
	if !okA || !okB {
		return Differs
	}
	for i := 0; i < max(len(a), len(b)); i++ {
		x, y := at(a, i), at(b, i)
		if x < y {
			return Behind
		}
		if x > y {
			return Ahead
		}
	}
	return Differs
}

func numbers(v string) ([]int, bool) {
	v = strings.TrimPrefix(v, "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	if v == "" {
		return nil, false
	}
	parts := strings.Split(v, ".")
	out := make([]int, len(parts))
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			return nil, false
		}
		out[i] = n
	}
	return out, true
}

func at(s []int, i int) int {
	if i < len(s) {
		return s[i]
	}
	return 0
}

// items are the report's tools as rows, before they are judged.
func items(rep reader.Report) []Row {
	var out []Row
	for _, a := range rep.Apps {
		kind := shed.CLI
		if a.Kind == "desktop" {
			kind = shed.App
		}
		out = append(out, Row{Kind: kind, Name: a.Name, Have: a.Version, Source: a.Via})
	}
	kept := map[string]bool{}
	for _, p := range rep.Plugins {
		kept[p.Name] = kept[p.Name] || p.Marketplace == shed.Kept
	}
	for _, p := range rep.Plugins {
		// Tender switches off the copy a plugin had before it kept it, so
		// nothing starts from that one.
		if !p.Enabled && p.Marketplace != shed.Kept && kept[p.Name] {
			continue
		}
		out = append(out, Row{Kind: shed.Plugin, Harness: p.Harness, Name: p.Name, Have: p.Version, Source: p.Marketplace, Scope: p.Scope, Off: !p.Enabled})
	}
	for _, sk := range rep.Skills {
		have := sk.Version
		if have == "" {
			have = sk.Digest
		}
		out = append(out, Row{Kind: shed.Skill, Harness: sk.Harness, Name: sk.Name, Have: have})
	}
	for _, ag := range rep.Agents {
		out = append(out, Row{Kind: shed.Agent, Harness: ag.Harness, Name: ag.Name, Have: ag.Digest})
	}
	for _, m := range rep.MCPServers {
		out = append(out, Row{Kind: shed.MCPServer, Harness: m.Harness, Name: m.Name, Source: m.Host, Scope: m.Scope})
	}
	return out
}

// marketplaces judges each marketplace a harness knows: one the shed
// names, from the source it names, is fine and not listed.
func marketplaces(rep reader.Report, s *shed.Shed) []Row {
	named := map[string]string{}
	for _, m := range s.Marketplaces {
		named[strings.ToLower(m.Name)] = m.Source
	}
	var out []Row
	for _, m := range rep.Marketplaces {
		src, ok := named[strings.ToLower(m.Name)]
		switch {
		case m.Name == shed.Kept:
		case !ok:
			out = append(out, Row{Kind: "marketplace", Harness: m.Harness, Name: m.Name, Source: m.Source, Status: Unapproved})
		case !strings.EqualFold(src, m.Source):
			out = append(out, Row{Kind: "marketplace", Harness: m.Harness, Name: m.Name, Source: m.Source, Want: src, Status: WrongSource})
		}
	}
	return out
}
