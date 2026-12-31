package shed

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The org chart puts the technology division under finance. The shed puts
// it under the organization, so no finance layer reaches it, and its four
// departments inherit its rules.
const acmeChart = `version: 1
units:
  finance: {}
  payables: {under: finance}
  technology: {under: finance}
  platform: {under: technology}
  catalog: {under: technology}
  storefront: {under: technology}
  support: {under: technology}
  sales: {}
  field: {under: sales}
  field-east: {under: field}
`

const acme = `version: 1
chart: acme-chart.yaml
tools:
  - {name: claude, kind: cli, source: "url:https://example.com/claude", version: 1.0.0}
  - {name: ledger, kind: mcp_server, source: "url:https://example.com/ledger", host: ledger.example.com}
  - {name: deploy, kind: skill, source: "url:https://example.com/deploy", version: 1.0.0}
  - {name: budget, kind: skill, source: "url:https://example.com/budget", version: 1.0.0}
packs:
  - {name: everyone, targets: [session, laptop], tools: [claude], rings: [{name: all}]}
  - name: finance
    under: everyone
    targets: [session]
    tools: [ledger, budget]
    layer: finance
    persona: business
    builders: [{name: finance-builder, template: builder}]
    rings: [{name: people, people: [cfo@example.com]}]
  - name: technology
    under: everyone
    layer: technology
    persona: engineer
  - name: leaders
    under: technology
    layer: leaders
    rings: [{name: people, people: [lead@example.com]}]
  - name: platform
    under: chart
    targets: [session]
    # It needs one of finance's tools, so it says so itself.
    tools: [deploy, ledger]
    layer: platform
    builders: [{name: platform-builder, template: builder}, {name: writer, template: builder, persona: business}]
    rings: [{name: people, people: [lead@example.com, dev@example.com]}]
  - {name: catalog, under: chart, layer: catalog, rings: [{name: people, people: [cat@example.com]}]}
  - {name: storefront, under: chart, layer: storefront, rings: [{name: people, people: [shop@example.com]}]}
  - {name: support, under: chart, layer: support, rings: [{name: people, people: [help@example.com]}]}
  # A team that is any group the estate names.
  - name: payables-team
    title: Payables
    under: finance
    layer: payables
    builders: [{name: payables-builder, template: builder}]
    rings: [{name: people, people: [pay@example.com]}]
  - {name: sales, under: everyone, layer: sales, rings: [{name: people, people: [vp@example.com]}]}
  - {name: field-east, under: chart, layer: field-east, rings: [{name: people, people: [rep@example.com]}]}
  - name: lead
    person: lead@example.com
    targets: [session]
    tools: [budget]
    rings: [{name: lead, people: [lead@example.com]}]
`

func beside(t *testing.T, shed, chart string) (*Shed, error) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "shed.yaml")
	for name, text := range map[string]string{"shed.yaml": shed, "acme-chart.yaml": chart} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s, _, err := ParseFile(path)
	return s, err
}

func entries(h Handed) string {
	names := []string{}
	for _, e := range h.Entries {
		names = append(names, e.Pack)
	}
	return strings.Join(names, " ")
}

func packs(held []Holding) (names, tools string) {
	var n, t []string
	for _, h := range held {
		n = append(n, h.Pack)
		for _, tool := range h.Tools {
			t = append(t, tool.Name)
		}
	}
	return strings.Join(n, " "), strings.Join(t, " ")
}

func TestToolsAndLayersComeFromTheSameEntries(t *testing.T) {
	s, err := beside(t, acme, acmeChart)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ who, entries, layers, persona, tools string }{
		{"lead@example.com", "everyone technology leaders platform lead", "technology leaders platform", "engineer", "claude deploy ledger budget"},
		{"dev@example.com", "everyone technology platform", "technology platform", "engineer", "claude deploy ledger"},
		{"cat@example.com", "everyone technology catalog", "technology catalog", "engineer", "claude"},
		{"shop@example.com", "everyone technology storefront", "technology storefront", "engineer", "claude"},
		{"help@example.com", "everyone technology support", "technology support", "engineer", "claude"},
		{"cfo@example.com", "everyone finance", "finance", "business", "claude ledger budget"},
		{"pay@example.com", "everyone finance payables-team", "finance payables", "business", "claude ledger budget"},
		// The unit between a team and its department is no entry, so the
		// chart's next one up is what is above it.
		{"rep@example.com", "everyone sales field-east", "sales field-east", "", "claude"},
		{"new@example.com", "everyone", "", "", "claude"},
		{"platform-builder", "everyone technology platform", "technology platform", "engineer", "claude deploy ledger"},
		{"writer", "everyone technology platform", "technology platform", "business", "claude deploy ledger"},
		{"finance-builder", "everyone finance", "finance", "business", "claude ledger budget"},
		{"payables-builder", "everyone finance payables-team", "finance payables", "business", "claude ledger budget"},
	} {
		h, held := s.HandedTo(c.who, map[string]bool{}), s.Holds(Session, c.who, map[string]bool{})
		if b, ok := s.Builder(c.who); ok {
			h, held = s.HandedToBuilder(b), s.HoldsBuilder(b, Session)
		}
		names, tools := packs(held)
		if entries(h) != c.entries || strings.Join(h.Layers, " ") != c.layers || h.Persona != c.persona || tools != c.tools {
			t.Errorf("%s: entries %q, layers %q, persona %q, tools %q", c.who, entries(h), h.Layers, h.Persona, tools)
		}
		// Every pack with tools is one of the same entries, in their order.
		at := -1
		for _, name := range strings.Fields(names) {
			next := slices.Index(strings.Fields(c.entries), name)
			if next <= at {
				t.Errorf("%s holds %q, which is not in the entries %q in that order", c.who, names, c.entries)
			}
			at = next
		}
	}
	outline := map[string]Line{}
	for _, l := range s.Outline() {
		outline[l.Name] = l
	}
	if l := outline["payables-team"]; l.Title != "Payables" || strings.Join(l.Above, " ") != "everyone finance" || l.Persona != "business" || l.Builders[0].Persona != "business" {
		t.Errorf("the outline says what people call an entry, where it sits, and who builds for it: %+v", l)
	}
	if l, held := outline["lead"]; held {
		t.Errorf("one person's own pack is no part of the outline: %+v", l)
	}
	if h := s.HandedTo("pay@example.com", map[string]bool{}); h.Entries[1].Through != "payables-team" || h.Entries[1].Above != "everyone" {
		t.Errorf("an entry held from below says through which: %+v", h.Entries[1])
	}
}

func TestWhatCannotSitUnderIsRefused(t *testing.T) {
	for _, c := range []struct{ name, from, to, chart, want string }{
		{"loop", "under: everyone\n    targets: [session]", "under: payables-team\n    targets: [session]", acmeChart, "goes round: finance under payables-team under finance"},
		{"itself", "name: sales, under: everyone", "name: sales, under: sales", acmeChart, "goes round: sales under sales"},
		{"unknown", "name: sales, under: everyone", "name: sales, under: marketing", acmeChart, `"marketing" is not a pack here`},
		{"one layer in two entries", "layer: sales", "layer: finance", acmeChart, `"finance" is finance's layer`},
		{"one builder's name twice", "name: writer", "name: finance-builder", acmeChart, "is a builder of finance already"},
		{"under a person", "name: sales, under: everyone", "name: sales, under: lead", acmeChart, "one person's own pack"},
		{"a person's layer", "person: lead@example.com", "person: lead@example.com\n    layer: lead", acmeChart, "holds their tools alone"},
		{"not in the chart", "name: support, under: chart", "name: support, unit: helpdesk, under: chart", acmeChart, `"helpdesk" is not in the chart`},
		{"no chart", "chart: acme-chart.yaml", "", acmeChart, "the shed names no chart"},
		{"the chart goes round", "", "", strings.Replace(acmeChart, "field: {under: sales}", "field: {under: field-east}", 1), "the chart goes round"},
		{"the chart names nobody", "", "", strings.Replace(acmeChart, "sales: {}", "sales: {under: board}", 1), `is under "board"`},
		{"tools with nowhere to go", "targets: [session]\n    # It needs", "# It needs", acmeChart, "targets"},
		{"held only from below", "rings: [{name: people, people: [vp@example.com]}]", "", acmeChart, ""},
		{"held by nobody", ", rings: [{name: people, people: [cat@example.com]}]", "", acmeChart, "at least one ring, or a pack under it"},
	} {
		text := acme
		if c.from != "" {
			if !strings.Contains(acme, c.from) {
				t.Fatalf("%s: the shed does not say %q", c.name, c.from)
			}
			text = strings.Replace(acme, c.from, c.to, 1)
		}
		_, err := beside(t, text, c.chart)
		if c.want == "" {
			if err != nil {
				t.Errorf("%s: %v", c.name, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: want %q, got %v", c.name, c.want, err)
		}
	}
}

func TestTheChartIsPartOfTheDigest(t *testing.T) {
	one, err := beside(t, acme, acmeChart)
	if err != nil {
		t.Fatal(err)
	}
	two, err := beside(t, acme, strings.Replace(acmeChart, "support: {under: technology}", "support: {under: sales}", 1))
	if err != nil {
		t.Fatal(err)
	}
	if one.Digest == two.Digest {
		t.Error("a move in the chart changes who holds what, so it changes the digest")
	}
	if h := two.HandedTo("help@example.com", map[string]bool{}); strings.Join(h.Layers, " ") != "sales support" {
		t.Errorf("a move in the chart moves the entry that follows it: %q", h.Layers)
	}
}

func TestALayerNobodyWroteIsRefused(t *testing.T) {
	s, err := beside(t, acme, acmeChart)
	if err != nil {
		t.Fatal(err)
	}
	k := Known{
		Layers:    []string{"finance", "technology", "leaders", "platform", "catalog", "storefront", "support", "payables", "sales", "field-east"},
		Personas:  []string{"business", "engineer"},
		Templates: []string{"builder"},
	}
	if inv := s.Unknown(k); len(inv) != 0 {
		t.Errorf("the hub holds all of it: %v", inv)
	}
	inv := s.Unknown(Known{Layers: k.Layers[1:], Personas: k.Personas[1:]})
	said := inv.Error()
	for _, want := range []string{`no text for the layer "finance"`, `no persona "business"`, `no agent template "builder"`} {
		if !strings.Contains(said, want) {
			t.Errorf("want %q in %s", want, said)
		}
	}
	b, err := (Known{Units: s.units}).ChartYAML()
	if err != nil {
		t.Fatal(err)
	}
	if again, err := beside(t, acme, string(b)); err != nil || entries(again.HandedTo("rep@example.com", map[string]bool{})) != "everyone sales field-east" {
		t.Errorf("the chart the hub prints is one a shed reads: %v\n%s", err, b)
	}
}

func TestAShedThatNamesNoLayerSaysSo(t *testing.T) {
	s, err := Parse([]byte("version: 1\ntools:\n  - {name: claude, kind: cli, source: \"url:https://example.com/claude\", version: 1.0.0}\npacks:\n  - {name: platform, targets: [session], tools: [claude], rings: [{name: all}]}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if h := s.HandedTo("dev@example.com", nil); h.Layers != nil || len(h.Entries) != 1 {
		t.Errorf("nothing moved over yet, so the layers are unsaid, not none: %+v", h)
	}
}
