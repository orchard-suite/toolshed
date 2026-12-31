package shed

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

const good = `version: 1
marketplaces:
  - name: shop
    source: github:acme/plugins
tools:
  - name: orders
    kind: plugin
    marketplace: shop
    source: github.com/acme/orders
    version: 1.2.0
  - name: orders
    kind: mcp_server
    source: github.com/acme/orders
    host: orders.example.com
  - name: claude
    kind: cli
    source: npm:@anthropic-ai/claude-code
    version: 2.1.0
packs:
  - name: laptop
    targets: [laptop]
    tools: [plugin/orders, mcp_server/orders, claude]
    rings:
      - name: canary
        people: [lead@example.com, "*@platform.example.com"]
      - name: everyone
  - name: sandbox
    targets: [sandbox]
    tools: [claude]
    rings:
      - name: everyone
  - name: catalog
    targets: [session]
    tools: [mcp_server/orders]
    shelf: [{tool: orders, level: read}]
    rings:
      - name: everyone
  - name: lead
    person: lead@example.com
    targets: [session]
    tools: [plugin/orders]
    shelf: [{tool: hunting, level: read}]
    rings:
      - name: lead
        people: [lead@example.com]
  - name: builders
    targets: [session]
    tools: [claude]
    rings:
      - name: builders
        groups: [0A4B82AD-0000-4000-8000-000000000001]
`

func TestParse(t *testing.T) {
	s, err := Parse([]byte(good))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(s.Digest, "sha256:") {
		t.Errorf("digest %q", s.Digest)
	}
	if s.Tools[0].Harness != ClaudeCode || s.Tools[2].Harness != "" {
		t.Errorf("a plugin defaults to claude_code and a cli has no harness: %+v", s.Tools)
	}
	if _, err := s.Tool("orders"); err == nil {
		t.Error("a name two kinds share must be written kind/name")
	}
	if tool, err := s.Tool("claude"); err != nil || tool.Kind != CLI {
		t.Errorf("claude: %+v %v", tool, err)
	}
	if got := s.Packs[0].Tools; !slices.Contains(got, "cli/claude") || slices.Contains(got, "claude") {
		t.Errorf("a pack names each tool in full, as a taken one is named: %v", got)
	}
}

func TestFor(t *testing.T) {
	s, err := Parse([]byte(good))
	if err != nil {
		t.Fatal(err)
	}
	for person, ring := range map[string]string{
		"lead@example.com":          "canary",
		"Ops@Platform.Example.com":  "canary",
		"someone@example.com":       "everyone",
		"lead@example.com.evil.com": "everyone",
	} {
		got := s.For(Laptop, person, nil)
		if len(got) != 1 || got[0] != (Assigned{Pack: "laptop", Ring: ring}) {
			t.Errorf("%s: %+v, want laptop in %s", person, got, ring)
		}
	}
	if got := s.For(Sandbox, "lead@example.com", nil); len(got) != 1 || got[0].Pack != "sandbox" {
		t.Errorf("a pack serves only the targets it names: %+v", got)
	}
	// A session holds the everyone pack's shelf tool, and a person's own
	// pack reaches that person alone, and comes last.
	// A ring that names a group holds a session for its members alone.
	builders := map[string]bool{"0a4b82ad-0000-4000-8000-000000000001": true}
	lead, other := s.Holds(Session, "lead@example.com", builders), s.Holds(Session, "someone@example.com", map[string]bool{})
	if len(lead) != 3 || lead[1].Pack != "builders" || lead[2].Person != "lead@example.com" || lead[2].Shelf[0] != (ShelfTool{Tool: "hunting", Level: "read"}) || lead[2].Tools[0].Kind != Plugin {
		t.Errorf("lead holds %+v", lead)
	}
	if len(other) != 1 || other[0].Pack != "catalog" || other[0].Shelf[0].Tool != "orders" {
		t.Errorf("someone else holds %+v", other)
	}
}

func TestInvalidNamesEveryIssue(t *testing.T) {
	_, err := Parse([]byte(`version: 2
marketplaces:
  - name: shop
    source: ftp://x
tools:
  - name: orders
    kind: plugin
    marketplace: elsewhere
    source: github.com/acme/orders
  - name: files
    kind: mcp_server
    source: github.com/acme/files
  - name: search
    kind: mcp_server
    harness: notepad
    source: github.com/acme/search
    host: search.example.com
  - name: catalog
    kind: mcp_server
    harness: gemini
    source: github.com/acme/catalog
    host: catalog.example.com
  - name: tool
    kind: gadget
    source: x
    version: "1"
packs:
  - name: laptop
    targets: [phone]
    tools: [nothing]
    rings: []
    shelf: [{tool: orders, level: read}, {tool: orders, level: write}]
  - name: mine
    person: lead@example.com
    targets: [session]
    tools: []
    rings: [{name: lead, people: [lead@example.com]}]
  - name: also-mine
    person: lead@example.com
    targets: [session]
    tools: []
    rings: [{name: two, people: [lead@example.com, ops@example.com]}]
`))
	var inv Invalid
	if !errors.As(err, &inv) {
		t.Fatalf("want Invalid, got %v", err)
	}
	want := []string{"version", "marketplaces[0].source", "tools[0].marketplace", "tools[0].version", "tools[1].host", "tools[2].harness", "tools[4].kind", "packs[0].targets[0]", "packs[0].tools[0]", "packs[0].rings", "packs[0].shelf", "packs[0].shelf[1].tool", "packs[2].person", "packs[2].rings"}
	got := map[string]bool{}
	for _, is := range inv {
		got[is.Path] = true
	}
	for _, w := range want {
		if !got[w] {
			t.Errorf("no issue at %s in %v", w, inv)
		}
	}
	if got["tools[3].harness"] {
		t.Errorf("gemini is a harness a report names: %v", inv)
	}
}

func TestUnknownFieldIsRefused(t *testing.T) {
	if _, err := Parse([]byte("version: 1\ntoolz: []\n")); err == nil {
		t.Error("a misspelt key must be refused, not ignored")
	}
}

func TestServiceIsForCommandLines(t *testing.T) {
	text := strings.Replace(good, "    version: 2.1.0\n", "    version: 2.1.0\n    service: {settings: {readers: {toolshed: {address: https://toolshed.example.com}}}}\n", 1)
	s, err := Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if c, _ := s.Tool("claude"); c.Service == nil || c.Service.Settings["readers"] == nil {
		t.Errorf("a command line keeps its service's settings, got %+v", c.Service)
	}
	text = strings.Replace(good, "    version: 1.2.0\n", "    version: 1.2.0\n    service: {}\n", 1)
	if _, err := Parse([]byte(text)); err == nil || !strings.Contains(err.Error(), "service") {
		t.Errorf("a plugin is no service, got %v", err)
	}
}

func TestAliasesAreForCommandLinesAndApps(t *testing.T) {
	text := strings.Replace(good, "    version: 2.1.0\n", "    version: 2.1.0\n    aliases: [claude-code]\n", 1)
	s, err := Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if c, _ := s.Tool("claude"); len(c.Aliases) != 1 || c.Aliases[0] != "claude-code" {
		t.Errorf("a command line keeps its aliases, got %+v", c.Aliases)
	}
	text = strings.Replace(good, "    version: 1.2.0\n", "    version: 1.2.0\n    aliases: [other]\n", 1)
	if _, err := Parse([]byte(text)); err == nil || !strings.Contains(err.Error(), "aliases") {
		t.Errorf("a plugin has no aliases, got %v", err)
	}
}
