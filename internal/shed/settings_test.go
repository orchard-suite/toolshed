package shed

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

func TestLayer(t *testing.T) {
	base := map[string]any{
		"env":               map[string]any{"CATALOG_URL": "https://catalog.example.com", "ANTHROPIC_API_KEY": "from-base"},
		"permissions":       map[string]any{"deny": []any{"Read(./.env)"}},
		"availableModels":   []any{"opus", "sonnet"},
		"modelSettings":     map[string]any{"opus": map[string]any{"effort": "high"}, "sonnet": map[string]any{"effort": "low"}},
		"cleanupPeriodDays": 30,
	}
	add := map[string]any{
		"env":               map[string]any{"ANTHROPIC_API_KEY": "", "ANTHROPIC_BASE_URL": "https://gateway.example.com"},
		"permissions":       map[string]any{"deny": []any{"Read(./.env)", "Read(./secrets/**)"}},
		"availableModels":   []any{"opus"},
		"modelSettings":     map[string]any{"opus": map[string]any{"thinking": true}},
		"apiKeyHelper":      "/usr/local/bin/broker-token",
		"cleanupPeriodDays": 7,
	}
	got, _ := json.Marshal(Layer(base, add))
	want := `{"apiKeyHelper":"/usr/local/bin/broker-token","availableModels":["opus"],"cleanupPeriodDays":7,` +
		`"env":{"ANTHROPIC_API_KEY":"","ANTHROPIC_BASE_URL":"https://gateway.example.com","CATALOG_URL":"https://catalog.example.com"},` +
		`"modelSettings":{"opus":{"thinking":true},"sonnet":{"effort":"low"}},` +
		`"permissions":{"deny":["Read(./.env)","Read(./secrets/**)"]}}`
	if string(got) != want {
		t.Errorf("layered\n got %s\nwant %s", got, want)
	}
	b, _ := json.Marshal(base)
	if strings.Contains(string(b), "gateway") || strings.Contains(string(b), "secrets") {
		t.Errorf("layering changed the base: %s", b)
	}
	if out := Layer(nil, add); out["apiKeyHelper"] == nil {
		t.Error("a ring layers onto no base settings")
	}
}

func TestCodexTOML(t *testing.T) {
	doc := "model_provider = \"broker\"\n\n[model_providers.broker]\nname = \"Broker\"\nbase_url = \"https://gateway.example.com/v1\"\n"
	if got, err := (SettingsRing{Codex: strings.TrimSuffix(doc, "\n")}).CodexOn(Mac); err != nil || got != doc {
		t.Errorf("a document is kept as written, ending in a newline: %q %v", got, err)
	}
	m := map[string]any{
		"model_provider": "broker",
		"model_providers": map[string]any{"broker": map[string]any{
			"name":     "Broker",
			"base_url": "https://gateway.example.com/v1",
			"auth":     map[string]any{"command": "broker-token", "args": []any{"--audience", "codex"}},
		}},
	}
	got, err := (SettingsRing{Codex: m}).CodexOn(Mac)
	if err != nil {
		t.Fatal(err)
	}
	var back map[string]any
	if _, err := toml.Decode(got, &back); err != nil {
		t.Fatalf("a map renders to TOML that parses: %v\n%s", err, got)
	}
	a, _ := json.Marshal(m)
	b, _ := json.Marshal(back)
	if string(a) != string(b) {
		t.Errorf("the TOML holds the map\n got %s\nwant %s", b, a)
	}
	again, _ := (SettingsRing{Codex: m}).CodexOn(Mac)
	if again != got {
		t.Error("the same map renders different TOML, so every apply would change it")
	}
	if _, err := (SettingsRing{Codex: "model = "}).CodexOn(Mac); err == nil {
		t.Error("a document that does not parse is refused")
	}
	if _, err := (SettingsRing{Codex: 3}).CodexOn(Mac); err == nil {
		t.Error("a codex config that is neither a document nor a map is refused")
	}
}

func TestCheckSettingsRings(t *testing.T) {
	text := `version: 1
packs: []
installers:
  intune:
    tenant: 00000000-0000-4000-8000-000000000001
    prefix: Toolshed
    publisher: Acme IT
    served: https://served.example.com/tools
    settings:
      cleanupPeriodDays: ~
    settingsRings:
      - name: broker
        groups: [00000000-0000-4000-8000-0000000000b1]
        settings: {apiKeyHelper: /usr/local/bin/broker-token, extraKnownMarketplaces: {}}
        codex: "model = "
      - name: Broker
        groups: [00000000-0000-4000-8000-0000000000b1, not-a-group]
        settings: {env: {A: ~}}
      - name: "a | b"
        groups: []
`
	_, err := Parse([]byte(text))
	if err == nil {
		t.Fatal("the rings are not valid")
	}
	for _, w := range []string{
		"installers.intune.settings.cleanupPeriodDays: has no value",
		"settingsRings[0].settings.extraKnownMarketplaces: is written by Toolshed from the rest of the shed",
		"settingsRings[0].codex:",
		`settingsRings[1].name: "Broker" is listed twice`,
		`settingsRings[1].groups[0]: is in ring "broker" already`,
		"settingsRings[1].groups[1]: must be a group id",
		"settingsRings[1].settings.env.A: has no value",
		"settingsRings[2].name: may not hold a bar",
		"settingsRings[2].groups: is required",
		"settingsRings[2]: names settings, a codex config, or how its laptops are kept",
	} {
		if !strings.Contains(err.Error(), w) {
			t.Errorf("the check lacks %q:\n%v", w, err)
		}
	}
}
