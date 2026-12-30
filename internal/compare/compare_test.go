package compare

import (
	"testing"

	"github.com/orchard-suite/toolshed/internal/shed"
	"github.com/orchard-suite/toolshed/reader"
)

func testShed(t *testing.T) *shed.Shed {
	t.Helper()
	s, err := shed.Parse([]byte(`version: 1
marketplaces:
  - name: shop
    source: github:acme/plugins
tools:
  - {name: orders, kind: plugin, marketplace: shop, source: github.com/acme/orders, version: 1.2.0}
  - {name: billing, kind: plugin, marketplace: shop, source: github.com/acme/billing, version: 3.0.0}
  - {name: ledger, kind: plugin, marketplace: shop, source: github.com/acme/ledger, version: 1.0.0}
  - {name: catalog, kind: mcp_server, source: github.com/acme/catalog, host: catalog.example.com}
  - {name: deploy, kind: skill, source: github.com/acme/skills, digest: "sha256:aa"}
  - {name: claude, kind: cli, source: npm:@anthropic-ai/claude-code, version: 2.1.0}
  - {name: spare, kind: plugin, marketplace: shop, source: github.com/acme/spare, version: 1.0.0}
  - {name: base, kind: image, source: ghcr.io/acme/base, version: 1.0.0}
packs:
  - name: laptop
    targets: [laptop]
    tools: [orders, billing, ledger, catalog, deploy, claude, base]
    rings: [{name: everyone}]
`))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestMachine(t *testing.T) {
	rep := reader.Report{
		Apps: []reader.App{
			{Name: "claude", Kind: "cli", Version: "2.1.0", Via: "native"},
			{Name: "claude", Kind: "cli", Version: "2.0.0", Via: "homebrew"},
			{Name: "Cursor", Kind: "desktop", Version: "1.0", Via: "app"},
		},
		Plugins: []reader.Plugin{
			{Harness: "claude_code", Name: "orders", Marketplace: "shop", Version: "1.1.0", Scope: "user", Enabled: true},
			{Harness: "claude_code", Name: "billing", Marketplace: "fork", Version: "3.0.0", Scope: "user", Enabled: true},
			{Harness: "claude_code", Name: "spare", Marketplace: "shop", Version: "1.0.0", Scope: "user"},
			{Harness: "claude_code", Name: "stray", Marketplace: "fork", Version: "0.1.0", Scope: "user"},
		},
		Marketplaces: []reader.Marketplace{
			{Harness: "claude_code", Name: "shop", Source: "github:acme/plugins"},
			{Harness: "claude_code", Name: "fork", Source: "github:someone/plugins"},
		},
		Skills:     []reader.Skill{{Harness: "claude_code", Name: "deploy", Digest: "sha256:aa"}},
		MCPServers: []reader.MCPServer{{Harness: "claude_code", Name: "catalog", Transport: "http", Host: "catalog.example.com", Scope: "managed"}},
	}
	sh := testShed(t)
	res := Machine(rep, sh, sh.Holds(shed.Laptop, "a@example.com", nil))
	if len(res.Packs) != 1 || res.Packs[0].Pack != "laptop" {
		t.Fatalf("packs %+v", res.Packs)
	}
	got := map[string]Status{}
	for _, r := range res.Rows {
		got[r.Kind+"/"+r.Name+"/"+r.Source] = r.Status
	}
	want := map[string]Status{
		"cli/claude/native":                       OK,
		"cli/claude/homebrew":                     Duplicate,
		"app/Cursor/app":                          Unapproved,
		"plugin/orders/shop":                      Behind,
		"plugin/billing/fork":                     WrongSource,
		"plugin/ledger/":                          Missing,
		"plugin/spare/shop":                       NotInPack,
		"plugin/stray/fork":                       Unapproved,
		"skill/deploy/":                           OK,
		"mcp_server/catalog/catalog.example.com":  OK,
		"marketplace/fork/github:someone/plugins": Unapproved,
	}
	for k, w := range want {
		if got[k] != w {
			t.Errorf("%s: %q, want %q", k, got[k], w)
		}
	}
	if len(res.Rows) != len(want) {
		t.Errorf("rows %+v: an image is never on a laptop's list, and a named marketplace is not listed", res.Rows)
	}
	if res.Rows[0].Status != Unapproved || res.Rows[len(res.Rows)-1].Status != OK {
		t.Errorf("rows are worst first: %+v", res.Rows)
	}
	if res.Counts[OK] != 3 || res.Counts[Unapproved] != 3 {
		t.Errorf("counts %+v", res.Counts)
	}
}

func TestAMachineWhosePacksAreUnreadIsJudgedOnTheShedAlone(t *testing.T) {
	rep := reader.Report{
		Apps:    []reader.App{{Name: "claude", Kind: "cli", Version: "2.1.0", Via: "native"}},
		Plugins: []reader.Plugin{{Harness: "claude_code", Name: "stray", Marketplace: "fork", Version: "0.1.0", Scope: "user"}},
	}
	res := Unassigned(rep, testShed(t))
	got := map[string]Status{}
	for _, r := range res.Rows {
		got[r.Kind+"/"+r.Name] = r.Status
	}
	if len(res.Packs) != 0 || len(res.Rows) != 2 || got["cli/claude"] != OK || got["plugin/stray"] != Unapproved {
		t.Errorf("with no packs known, nothing is missing or outside a pack: %+v", res)
	}
}

func TestNoShedMakesEverythingUnapproved(t *testing.T) {
	rep := reader.Report{Plugins: []reader.Plugin{{Harness: "claude_code", Name: "a", Marketplace: "m"}, {Harness: "claude_code", Name: "a", Marketplace: "m", Scope: "project"}}}
	res := Machine(rep, shed.Empty(), nil)
	if len(res.Rows) != 2 || res.Rows[0].Status != Unapproved || res.Rows[1].Status != Duplicate {
		t.Errorf("rows %+v", res.Rows)
	}
}

func TestVersions(t *testing.T) {
	for _, c := range []struct {
		have, want string
		s          Status
	}{
		{"1.2.0", "1.2.0", OK},
		{"1.2", "1.2.0", Differs},
		{"1.10.0", "1.9.0", Ahead},
		{"v1.0.0", "1.0.1", Behind},
		{"2.0.0-beta.1", "2.0.0", Differs},
		{"nightly", "1.0.0", Differs},
	} {
		if got := Versions(c.have, c.want); got != c.s {
			t.Errorf("Versions(%q, %q) = %q, want %q", c.have, c.want, got, c.s)
		}
	}
}
