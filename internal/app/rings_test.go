package app

import (
	"context"
	"errors"
	"testing"
	"time"
)

const groupRingShed = `version: 1
tools:
  - {name: claude, kind: cli, source: "npm:@anthropic-ai/claude-code", version: 2.1.0}
  - {name: deployer, kind: cli, source: "url:https://example.com/deployer", version: 1.0.0}
packs:
  - name: base
    targets: [laptop]
    tools: [claude]
    rings:
      - {name: everyone}
  - name: platform
    targets: [laptop]
    tools: [deployer]
    rings:
      - {name: platform, groups: [6f1d2c3b-0000-4000-8000-000000000002]}
`

type machineView struct {
	Packs      []struct{ Pack, Ring string }
	Counts     map[string]int
	PacksError string
	Rows       []struct{ Name, Status string }
}

// A machine's packs come from its person's groups, as the person's own
// packs do: one who is in no group of a ring does not hold its pack.
func TestAMachineHoldsOnlyThePacksItsPersonsGroupsGive(t *testing.T) {
	h := startWith(t, groupRingShed)
	h.app.Machines.Members = func(context.Context, string, []string) ([]string, error) { return []string{}, nil }
	rep := report(time.Now().UTC().Truncate(time.Second))
	rep.Apps = rep.Apps[:1]
	if res := h.device("POST", envelope(t, rep)); res.StatusCode != 204 {
		t.Fatalf("post: %d", res.StatusCode)
	}

	var list struct{ Items []machineView }
	var one machineView
	var installs struct {
		Items []struct{ Status, PacksError string }
	}
	var person struct{ Packs []struct{ Pack string } }
	h.get("/v1/machines", &list)
	h.get("/v1/machines/dev-1", &one)
	h.get("/v1/installs?kind=cli&name=claude", &installs)
	h.get("/v1/people/a@example.com/packs?target=laptop", &person)
	if len(person.Packs) != 1 || person.Packs[0].Pack != "base" {
		t.Fatalf("the person's packs: %+v", person.Packs)
	}
	if len(list.Items) != 1 || len(list.Items[0].Packs) != 1 || list.Items[0].Packs[0].Pack != "base" || list.Items[0].Counts["missing"] != 0 {
		t.Errorf("the list holds the machine to the person's packs only: %+v", list.Items)
	}
	if len(one.Packs) != 1 || one.Counts["missing"] != 0 {
		t.Errorf("the machine holds the person's packs only, and lacks nothing: %+v", one)
	}
	if len(installs.Items) != 1 || installs.Items[0].Status != "ok" {
		t.Errorf("installs: %+v", installs.Items)
	}

	h.app.Machines.Members = func(context.Context, string, []string) ([]string, error) {
		return []string{"6F1D2C3B-0000-4000-8000-000000000002"}, nil
	}
	h.get("/v1/machines/dev-1", &one)
	if len(one.Packs) != 2 || one.Counts["missing"] != 1 {
		t.Errorf("a member holds the group's pack and lacks its tool: %+v", one)
	}
}

// A directory that cannot be read is said on the machine, and the machine
// is never held to every pack.
func TestAMachineSaysWhenItsPersonsGroupsCannotBeRead(t *testing.T) {
	h := startWith(t, groupRingShed)
	h.app.Machines.Members = func(context.Context, string, []string) ([]string, error) {
		return nil, errors.New("graph GET /users: 503")
	}
	rep := report(time.Now().UTC().Truncate(time.Second))
	rep.Apps = rep.Apps[:1]
	if res := h.device("POST", envelope(t, rep)); res.StatusCode != 204 {
		t.Fatalf("post: %d", res.StatusCode)
	}
	var list struct{ Items []machineView }
	var one machineView
	var installs struct {
		Items []struct{ Status, PacksError string }
	}
	h.get("/v1/machines", &list)
	h.get("/v1/machines/dev-1", &one)
	h.get("/v1/installs?kind=cli&name=claude", &installs)
	if len(list.Items) != 1 || list.Items[0].PacksError == "" || len(list.Items[0].Packs) != 0 || list.Items[0].Counts["missing"] != 0 {
		t.Errorf("list: %+v", list.Items)
	}
	if one.PacksError == "" || len(one.Packs) != 0 || one.Counts["missing"] != 0 || one.Counts["ok"] != 1 {
		t.Errorf("one: %+v", one)
	}
	if len(installs.Items) != 1 || installs.Items[0].PacksError == "" || installs.Items[0].Status != "ok" {
		t.Errorf("installs: %+v", installs.Items)
	}
}
