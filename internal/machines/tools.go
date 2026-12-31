package machines

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/orchard-suite/toolshed/internal/api"
	"github.com/orchard-suite/toolshed/internal/compare"
	"github.com/orchard-suite/toolshed/internal/shed"
)

// Instructions is what an agent is told when it connects.
const Instructions = `Toolshed says what may run on an estate's machines, where it came from, and whether each machine holds it. A machine is a person's computer that Tender reports from: every agent app and command line (each copy), plugin, marketplace, skill, agent, and MCP server it holds, with versions.
toolshed_machines lists machines with counts by status; toolshed_machine sets one machine against its packs, worst rows first; toolshed_installs finds every copy of one tool across machines; toolshed_packs says what one person or one builder holds: their packs with tools and shelf tools, and the entries that hand them their layers of instructions; toolshed_shed reads the shed: the admitted tools and the packs.
Statuses, worst first: unapproved (the shed does not admit it), wrong_source (from a marketplace or host the shed does not name for it), duplicate (a second copy), missing (a pack hands it out and the machine lacks it), behind, differs, ahead (versions against the admitted one), not_in_pack (admitted, not handed to this machine), ok.`

// MaxRows is the most rows toolshed_machine answers in one call.
const MaxRows = 100

type machinesArgs struct {
	Person string `json:"person,omitempty" jsonschema:"keep one person's machines, by email"`
	Status string `json:"status,omitempty" jsonschema:"keep machines with at least one row of this status"`
	Limit  int    `json:"limit,omitempty" jsonschema:"at most this many machines, 1 to 200; 50 when absent"`
	Cursor string `json:"cursor,omitempty" jsonschema:"the next of the answer before"`
}

type machineArgs struct {
	Machine string `json:"machine" jsonschema:"the machine's id or name"`
	Status  string `json:"status,omitempty" jsonschema:"keep rows of this status"`
	Limit   int    `json:"limit,omitempty" jsonschema:"at most this many rows, 1 to 100; 100 when absent"`
}

type installsArgs struct {
	Kind    string `json:"kind" jsonschema:"plugin, skill, agent, mcp_server, cli, or app"`
	Name    string `json:"name" jsonschema:"the tool's name as the machine knows it"`
	Harness string `json:"harness,omitempty" jsonschema:"claude_code or codex"`
	Limit   int    `json:"limit,omitempty" jsonschema:"machines to look through, 1 to 200; 50 when absent"`
	Cursor  string `json:"cursor,omitempty" jsonschema:"the next of the answer before"`
}

type packsArgs struct {
	Person  string `json:"person,omitempty" jsonschema:"the person, by email"`
	Builder string `json:"builder,omitempty" jsonschema:"a builder, by its name, in place of a person"`
	Target  string `json:"target,omitempty" jsonschema:"laptop, host, sandbox, or session; session when absent"`
}

type shedArgs struct {
	Pack string `json:"pack,omitempty" jsonschema:"one pack and only the tools it hands out"`
}

// Tools adds the module's agent tools. count is told each call's
// outcome.
func (m *Machines) Tools(server *mcp.Server, count func(ctx context.Context, tool, outcome string)) {
	read(server, count, "toolshed_machines", "List machines that have reported, with their packs and counts by status. Narrow by person or status; page with cursor.", m.toolMachines)
	read(server, count, "toolshed_machine", "One machine set against its packs: every app, plugin, skill, agent, MCP server, and marketplace it holds, and what its packs approve that it lacks, worst first.", m.toolMachine)
	read(server, count, "toolshed_installs", "Every copy of one tool on every machine, with its version, source, and status. Answers who has it, at what version, and twice.", m.toolInstalls)
	read(server, count, "toolshed_packs", "What one person, or one builder, holds: the packs on one kind of machine, each with the ring that names them, its tools, and its shelf tools, and every entry that is theirs, broadest first, with their layers of instructions and persona.", m.toolPacks)
	read(server, count, "toolshed_shed", "The shed in effect: the marketplaces, the admitted tools with source and version, and the packs with their targets and rings.", m.toolShed)
}

func read[A any](server *mcp.Server, count func(context.Context, string, string), name, desc string, fn func(context.Context, A) (any, error)) {
	mcp.AddTool(server, &mcp.Tool{Name: name, Description: desc, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
		func(ctx context.Context, _ *mcp.CallToolRequest, a A) (*mcp.CallToolResult, any, error) {
			v, err := fn(ctx, a)
			if err != nil {
				count(ctx, name, "refused")
				return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}}}, nil, nil
			}
			count(ctx, name, "ok")
			raw, err := json.Marshal(v)
			if err != nil {
				return nil, nil, err
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(raw)}}}, nil, nil
		})
}

func limitOf(n, def, most int) (int, error) {
	switch {
	case n == 0:
		return def, nil
	case n < 1 || n > most:
		return 0, fmt.Errorf("limit is 1 to %d", most)
	}
	return n, nil
}

type page[T any] struct {
	Items []T    `json:"items"`
	Next  string `json:"next,omitempty"`
	// More names the call that reads on, when there is more.
	More string `json:"more,omitempty"`
}

func (m *Machines) toolMachines(ctx context.Context, a machinesArgs) (any, error) {
	limit, err := limitOf(a.Limit, 50, 200)
	if err != nil {
		return nil, err
	}
	after, ok := api.After(a.Cursor)
	if !ok {
		return nil, errors.New("cursor is the next of an answer before")
	}
	items, last, err := m.List(ctx, ListQuery{Person: a.Person, Status: compare.Status(a.Status), After: after, Limit: limit})
	if err != nil {
		return nil, err
	}
	type brief struct {
		ID        string                 `json:"id"`
		Name      string                 `json:"name"`
		Person    string                 `json:"person"`
		OS        string                 `json:"os"`
		ScannedAt string                 `json:"scannedAt"`
		Packs     []shed.Assigned        `json:"packs"`
		Counts    map[compare.Status]int `json:"counts"`
		PacksErr  string                 `json:"packsError,omitempty"`
	}
	out := page[brief]{Items: []brief{}}
	for _, s := range items {
		out.Items = append(out.Items, brief{ID: s.ID, Name: s.Name, Person: s.Person, OS: s.OS, ScannedAt: s.ScannedAt.Format("2006-01-02T15:04:05Z"), Packs: s.Packs, Counts: s.Counts, PacksErr: s.PacksError})
	}
	if last != "" {
		out.Next = *api.Cursor(last)
		out.More = fmt.Sprintf(`toolshed_machines {"cursor": %q}`, out.Next)
	}
	return out, nil
}

func (m *Machines) toolMachine(ctx context.Context, a machineArgs) (any, error) {
	limit, err := limitOf(a.Limit, MaxRows, MaxRows)
	if err != nil {
		return nil, err
	}
	if a.Machine == "" {
		return nil, errors.New("machine is the machine's id or name; toolshed_machines lists them")
	}
	found, err := m.Find(ctx, a.Machine)
	if errors.Is(err, ErrNotFound) {
		return nil, fmt.Errorf("no machine %q has reported; toolshed_machines lists those that have", a.Machine)
	}
	if err != nil {
		return nil, err
	}
	if len(found) > 1 {
		ids := make([]string, len(found))
		for i, f := range found {
			ids[i] = f.ID + " (" + f.Person + ")"
		}
		return nil, fmt.Errorf("%d machines are named %q: %v; name one by id", len(found), a.Machine, ids)
	}
	d, err := m.Judge(ctx, found[0], compare.Status(a.Status), limit)
	if err != nil {
		return nil, err
	}
	if d.More > 0 {
		return struct {
			Detail
			Note string `json:"note"`
		}{d, fmt.Sprintf("%d rows left out; narrow with status, as toolshed_machine {\"machine\": %q, \"status\": \"<status>\"}", d.More, d.ID)}, nil
	}
	return d, nil
}

func (m *Machines) toolInstalls(ctx context.Context, a installsArgs) (any, error) {
	limit, err := limitOf(a.Limit, 50, 200)
	if err != nil {
		return nil, err
	}
	after, ok := api.After(a.Cursor)
	if !ok {
		return nil, errors.New("cursor is the next of an answer before")
	}
	if a.Name == "" {
		return nil, errors.New("name is the tool's name as the machine knows it")
	}
	items, last, err := m.Holders(ctx, HoldersQuery{Kind: a.Kind, Name: a.Name, Harness: a.Harness, After: after, Limit: limit})
	if err != nil {
		return nil, err
	}
	out := page[Holder]{Items: items}
	if last != "" {
		out.Next = *api.Cursor(last)
		out.More = fmt.Sprintf(`toolshed_installs {"kind": %q, "name": %q, "cursor": %q}`, a.Kind, a.Name, out.Next)
	}
	return out, nil
}

func (m *Machines) toolShed(_ context.Context, a shedArgs) (any, error) {
	s := m.Sheds.Current()
	if a.Pack == "" {
		return s, nil
	}
	p, ok := s.Pack(a.Pack)
	if !ok {
		names := make([]string, len(s.Packs))
		for i, pk := range s.Packs {
			names[i] = pk.Name
		}
		return nil, fmt.Errorf("no pack %q; the shed has %v", a.Pack, names)
	}
	tools := []shed.Tool{}
	for _, ref := range p.Tools {
		if t, err := s.Tool(ref); err == nil {
			tools = append(tools, t)
		}
	}
	return map[string]any{"digest": s.Digest, "pack": p, "tools": tools}, nil
}

func (m *Machines) toolPacks(ctx context.Context, a packsArgs) (any, error) {
	if (a.Person == "") == (a.Builder == "") {
		return nil, AskError("name a person or a builder, and not both")
	}
	if a.Builder != "" {
		return m.PacksForBuilder(a.Builder, a.Target)
	}
	return m.PacksFor(ctx, a.Person, a.Target)
}
