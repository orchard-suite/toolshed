package intune

import (
	"context"
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

const (
	broker = "00000000-0000-4000-8000-0000000000b1"
	pilot  = "00000000-0000-4000-8000-0000000000b2"
)

// ringsText moves two groups onto a gateway token: the pilot first, with
// Codex too, then the broker ring for Claude Code alone.
const ringsText = shedText + `    settingsRings:
      - name: pilot
        groups: [PILOT]
        settings:
          apiKeyHelper: /usr/local/bin/broker-token
          env: {ANTHROPIC_BASE_URL: https://gateway.example.com, ANTHROPIC_API_KEY: ""}
        codex:
          model_provider: broker
          model_providers:
            broker:
              name: Broker
              base_url: https://gateway.example.com/v1
              auth: {command: broker-token, args: [--audience, codex]}
      - name: broker
        groups: [BROKER]
        settings:
          apiKeyHelper: /usr/local/bin/broker-token
`

func ringed(t *testing.T, text string) Render {
	t.Helper()
	r, err := Of(parse(t, strings.NewReplacer("PILOT", pilot, "BROKER", broker).Replace(text)))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestSettingsRingsAssignAndExclude(t *testing.T) {
	got := byName(ringed(t, ringsText))
	for _, c := range []struct {
		name            string
		groups, exclude []string
	}{
		{"Toolshed | Claude Code policy (macOS)", []string{canary, everyone, platform}, []string{broker, pilot}},
		{"Toolshed | Claude Code policy (Windows)", []string{canary, everyone, platform}, []string{broker, pilot}},
		{"Toolshed | Claude Code policy | pilot (macOS)", []string{pilot}, nil},
		{"Toolshed | Claude Code policy | pilot (Windows)", []string{pilot}, nil},
		{"Toolshed | Codex config | pilot (macOS)", []string{pilot}, nil},
		{"Toolshed | Claude Code policy | broker (macOS)", []string{broker}, []string{pilot}},
		{"Toolshed | Claude Code policy | broker (Windows)", []string{broker}, []string{pilot}},
	} {
		o, ok := got[c.name]
		if !ok {
			t.Errorf("%s is not rendered", c.name)
			continue
		}
		if !slices.Equal(o.Groups, c.groups) || !slices.Equal(o.Exclude, c.exclude) {
			t.Errorf("%s: assigned %v excluding %v, want %v excluding %v", c.name, o.Groups, o.Exclude, c.groups, c.exclude)
		}
	}
	if _, ok := got["Toolshed | Codex config | broker (macOS)"]; ok {
		t.Error("a ring with no codex config renders no Codex profile")
	}

	keys := content(t, got["Toolshed | Claude Code policy | pilot (macOS)"], "configurationXml")
	for _, w := range []string{
		"<key>apiKeyHelper</key><string>/usr/local/bin/broker-token</string>",
		"<key>ANTHROPIC_API_KEY</key><string></string>",
		"<key>ANTHROPIC_BASE_URL</key><string>https://gateway.example.com</string>",
		"<key>CATALOG_URL</key><string>https://catalog.example.com</string>",
		"<key>cleanupPeriodDays</key><integer>30</integer>",
		"<key>extraKnownMarketplaces</key>",
	} {
		if !strings.Contains(keys, w) {
			t.Errorf("a ring's profile is the whole policy, base and ring; it lacks %s:\n%s", w, keys)
		}
	}
	if base := content(t, got["Toolshed | Claude Code policy (macOS)"], "configurationXml"); strings.Contains(base, "apiKeyHelper") {
		t.Error("the base policy carries a ring's settings")
	}
}

func TestCodexPayload(t *testing.T) {
	got := byName(ringed(t, ringsText))
	o := got["Toolshed | Codex config | pilot (macOS)"]
	if o.Body["bundleId"] != CodexMacBundle || o.Body["@odata.type"] != "#microsoft.graph.macOSCustomAppConfiguration" {
		t.Fatalf("the Codex profile is app configuration for %s, got %v", CodexMacBundle, o.Body)
	}
	keys := content(t, o, "configurationXml")
	m := regexp.MustCompile(`^<key>config_toml_base64</key><string>([A-Za-z0-9+/=]+)</string>$`).FindStringSubmatch(keys)
	if m == nil {
		t.Fatalf("the profile holds one key, config_toml_base64, unwrapped: %s", keys)
	}
	doc, err := base64.StdEncoding.DecodeString(m[1])
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		ModelProvider  string `toml:"model_provider"`
		ModelProviders map[string]struct {
			BaseURL string `toml:"base_url"`
			Auth    struct {
				Command string   `toml:"command"`
				Args    []string `toml:"args"`
			} `toml:"auth"`
		} `toml:"model_providers"`
	}
	if _, err := toml.Decode(string(doc), &cfg); err != nil {
		t.Fatalf("the payload is not TOML: %v\n%s", err, doc)
	}
	p := cfg.ModelProviders["broker"]
	if cfg.ModelProvider != "broker" || p.BaseURL != "https://gateway.example.com/v1" || p.Auth.Command != "broker-token" || !slices.Equal(p.Auth.Args, []string{"--audience", "codex"}) {
		t.Errorf("the payload lost the config: %+v", cfg)
	}

	win := content(t, got["Toolshed | Claude Code policy | pilot (Windows)"], "remediationScriptContent")
	if !strings.Contains(win, base64.StdEncoding.EncodeToString(doc)) {
		t.Error("the ring's Windows remediation carries the same Codex config")
	}
	if !strings.Contains(content(t, got["Toolshed | Claude Code policy (Windows)"], "remediationScriptContent"), "FromBase64String('')") {
		t.Error("the base remediation carries no Codex config, so it removes one it wrote")
	}
}

func TestDroppingARingRemovesItsObjectsAndExclusions(t *testing.T) {
	ctx := context.Background()
	m := newMemory()
	r := ringed(t, ringsText)
	if _, err := Apply(ctx, m, "Toolshed", r.Objects, nil); err != nil {
		t.Fatal(err)
	}
	var baseID string
	for id, o := range m.objects[Configurations] {
		if o["displayName"] == "Toolshed | Claude Code policy (macOS)" {
			baseID = id
		}
	}
	if !slices.Equal(m.excludes[baseID], []string{broker, pilot}) {
		t.Fatalf("the base is kept from every ring's groups, got %v", m.excludes[baseID])
	}

	m.calls = nil
	plain, _ := Of(parse(t, shedText))
	plan, err := Apply(ctx, m, "Toolshed", plain.Objects, nil)
	if err != nil {
		t.Fatal(err)
	}
	var deleted []string
	for _, ch := range plan {
		if ch.Action == "delete" {
			deleted = append(deleted, ch.Name)
		}
	}
	slices.Sort(deleted)
	want := []string{
		"Toolshed | Claude Code policy | broker (Windows)",
		"Toolshed | Claude Code policy | broker (macOS)",
		"Toolshed | Claude Code policy | pilot (Windows)",
		"Toolshed | Claude Code policy | pilot (macOS)",
		"Toolshed | Codex config | pilot (macOS)",
	}
	if !slices.Equal(deleted, want) {
		t.Errorf("dropping the rings deletes their objects\n got %q\nwant %q", deleted, want)
	}
	if len(m.excludes[baseID]) != 0 {
		t.Errorf("dropping the rings drops the base's exclusions, got %v", m.excludes[baseID])
	}
	if a := actions(plan); a["update"] != 2 || a["create"] != 0 {
		t.Errorf("only the base's assignments change, got %v: %v", a, m.calls)
	}
}

// policyStandIns stand in for Windows: the profiles a machine holds, and
// the policy key, kept in a file.
const policyStandIns = `function Get-CimInstance { param($ClassName)
  @([pscustomobject]@{ Special = $false; LocalPath = $env:HOME_A }, [pscustomobject]@{ Special = $false; LocalPath = $env:HOME_B }, [pscustomobject]@{ Special = $true; LocalPath = $env:HOME_S }) }
function Get-ItemProperty { param($Path, $Name, $ErrorAction)
  if (Test-Path -LiteralPath $env:REG) { [pscustomobject]@{ Settings = [IO.File]::ReadAllText($env:REG) } } }
function Set-ItemProperty { param($Path, $Name, $Value, $Type) [IO.File]::WriteAllText($env:REG, $Value) }
function New-Item { param([switch]$Force, $ItemType, $Path)
  if ($Path -like 'HKLM:*') { return }
  Microsoft.PowerShell.Management\New-Item -Force:$Force -ItemType $ItemType -Path $Path }
`

func TestWindowsPolicyKeepsCodex(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("pwsh"); err != nil || runtime.GOOS == "windows" {
		t.Skip("needs pwsh off Windows")
	}
	got := byName(ringed(t, ringsText))
	dir := t.TempDir()
	homes := map[string]string{}
	for _, h := range []string{"HOME_A", "HOME_B", "HOME_S"} {
		homes[h] = filepath.Join(dir, strings.ToLower(h))
		os.MkdirAll(homes[h], 0o755)
	}
	reg := filepath.Join(dir, "policy")
	run := func(object, field string) (string, int) {
		t.Helper()
		path := filepath.Join(dir, "policy.ps1")
		os.WriteFile(path, []byte(policyStandIns+content(t, got[object], field)), 0o644)
		cmd := exec.Command("pwsh", "-NoProfile", "-File", path)
		cmd.Env = append(os.Environ(), "REG="+reg, "HOME_A="+homes["HOME_A"], "HOME_B="+homes["HOME_B"], "HOME_S="+homes["HOME_S"])
		out, err := cmd.CombinedOutput()
		if exit, ok := err.(*exec.ExitError); ok {
			return string(out), exit.ExitCode()
		} else if err != nil {
			t.Fatal(err)
		}
		return string(out), 0
	}
	file := func(h string) string { return filepath.Join(homes[h], ".codex", "managed_config.toml") }

	ring := "Toolshed | Claude Code policy | pilot (Windows)"
	if out, code := run(ring, "detectionScriptContent"); code != 1 || !strings.Contains(out, "Codex config for home_a missing") {
		t.Fatalf("detection names what is missing, got %d %s", code, out)
	}
	if out, code := run(ring, "remediationScriptContent"); code != 0 {
		t.Fatalf("remediation: %d %s", code, out)
	}
	a, err := os.ReadFile(file("HOME_A"))
	if err != nil || !strings.HasPrefix(string(a), "# Written by Toolshed") || !strings.Contains(string(a), `model_provider = "broker"`) {
		t.Fatalf("the person's Codex config is written with Toolshed's mark: %q %v", a, err)
	}
	if _, err := os.Stat(file("HOME_S")); err == nil {
		t.Error("a system profile gets no Codex config")
	}
	if s, _ := os.ReadFile(reg); !strings.Contains(string(s), `"apiKeyHelper":"/usr/local/bin/broker-token"`) {
		t.Errorf("the ring's Claude Code policy is written: %s", s)
	}
	if out, code := run(ring, "detectionScriptContent"); code != 0 {
		t.Errorf("after remediation, detection finds it current, got %d %s", code, out)
	}

	// The person leaves the ring: the base removes the config it wrote,
	// and leaves one the person wrote themself.
	os.WriteFile(file("HOME_B"), []byte("model = \"mine\"\n"), 0o644)
	base := "Toolshed | Claude Code policy (Windows)"
	if out, code := run(base, "remediationScriptContent"); code != 0 {
		t.Fatalf("base remediation: %d %s", code, out)
	}
	if _, err := os.Stat(file("HOME_A")); err == nil {
		t.Error("the base leaves the Codex config Toolshed wrote")
	}
	if b, _ := os.ReadFile(file("HOME_B")); string(b) != "model = \"mine\"\n" {
		t.Errorf("the base touched a config it did not write: %q", b)
	}
	if s, _ := os.ReadFile(reg); strings.Contains(string(s), "apiKeyHelper") {
		t.Errorf("the base policy replaces the ring's: %s", s)
	}
	if out, code := run(base, "detectionScriptContent"); code != 0 {
		t.Errorf("the base is current after its remediation, got %d %s", code, out)
	}
}
