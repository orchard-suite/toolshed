package intune

import (
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orchard-suite/toolshed/internal/shed"
)

const (
	tenant   = "00000000-0000-4000-8000-000000000001"
	canary   = "00000000-0000-4000-8000-0000000000c1"
	everyone = "00000000-0000-4000-8000-0000000000e1"
	platform = "00000000-0000-4000-8000-0000000000f1"
)

const shedText = `version: 1
marketplaces:
  - name: acme
    source: url:plugins.example.com
    address: https://plugins.example.com/marketplace.json
  - name: community
    source: github:acme/community
tools:
  - {name: orders, kind: cli, source: github.com/acme/orders, version: 1.2.0}
  - {name: drafts, kind: cli, source: github.com/acme/drafts, digest: "sha256:00"}
  - {name: catalog, kind: plugin, marketplace: acme, source: github.com/acme/catalog, version: 2.0.0}
  - {name: recap, kind: skill, source: github.com/acme/skills, version: 3.1.0}
  - {name: Claude, kind: app, source: https://claude.ai/download, version: 1.5.0}
  - {name: search, kind: mcp_server, source: github.com/acme/search, host: search.example.com}
  - {name: base, kind: image, source: ghcr.io/acme/base, version: 1.0.0}
packs:
  - name: Everyone
    targets: [laptop]
    tools: [catalog, recap, Claude, search]
    rings:
      - {name: canary, people: [lead@example.com], groups: [CANARY]}
      - {name: everyone, groups: [EVERYONE]}
  - name: Platform's tools
    targets: [laptop]
    tools: [orders, drafts]
    rings:
      - {name: everyone, groups: [PLATFORM]}
  - name: sandbox
    targets: [sandbox]
    tools: [orders, base]
    rings:
      - {name: everyone}
installers:
  intune:
    tenant: TENANT
    prefix: Toolshed
    publisher: Acme IT
    served: https://served.example.com/generic/
    settings:
      env: {CATALOG_URL: https://catalog.example.com}
      cleanupPeriodDays: 30
`

func parse(t *testing.T, text string) *shed.Shed {
	t.Helper()
	r := strings.NewReplacer("CANARY", canary, "EVERYONE", everyone, "PLATFORM", platform, "TENANT", tenant)
	s, err := shed.Parse([]byte(r.Replace(text)))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func byName(r Render) map[string]Object {
	out := map[string]Object{}
	for _, o := range r.Objects {
		out[o.Name] = o
	}
	return out
}

func content(t *testing.T, o Object, field string) string {
	t.Helper()
	b, err := base64.StdEncoding.DecodeString(o.Body[field].(string))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestRender(t *testing.T) {
	r, err := Of(parse(t, shedText))
	if err != nil {
		t.Fatal(err)
	}
	got := byName(r)
	names := make([]string, 0, len(got))
	for n := range got {
		names = append(names, n)
	}
	slices.Sort(names)
	want := []string{
		"Toolshed | Claude Code policy (Windows)",
		"Toolshed | Claude Code policy (macOS)",
		"Toolshed | Everyone (Windows)",
		"Toolshed | Everyone | plugins and skills (macOS)",
		"Toolshed | Platform's tools (Windows)",
		"Toolshed | Platform's tools | command lines (macOS)",
	}
	if !slices.Equal(names, want) {
		t.Fatalf("objects %q\nwant %q", names, want)
	}

	if g := got["Toolshed | Claude Code policy (macOS)"].Groups; !slices.Equal(g, []string{canary, everyone, platform}) {
		t.Errorf("the policy goes to every laptop pack's groups, got %v", g)
	}
	if g := got["Toolshed | Everyone (Windows)"].Groups; !slices.Equal(g, []string{canary, everyone}) {
		t.Errorf("a pack goes to its rings' groups, got %v", g)
	}
	if o := got["Toolshed | Platform's tools | command lines (macOS)"]; o.Body["runAsAccount"] != "system" {
		t.Errorf("command lines install as root, got %v", o.Body["runAsAccount"])
	}
	if o := got["Toolshed | Everyone | plugins and skills (macOS)"]; o.Body["runAsAccount"] != "user" {
		t.Errorf("plugins and skills install as the person, got %v", o.Body["runAsAccount"])
	}
	if o := got["Toolshed | Everyone (Windows)"]; o.Time != shed.DefaultWindowsTime || o.Body["publisher"] != "Acme IT" {
		t.Errorf("a remediation runs at the default time with the publisher, got %q %v", o.Time, o.Body["publisher"])
	}

	skipped := map[string]string{}
	for _, s := range r.Skipped {
		skipped[s.Pack+"/"+s.Tool] = s.Why
	}
	for _, k := range []string{"Everyone/app/Claude", "Everyone/mcp_server/search", "Platform's tools/cli/drafts"} {
		if skipped[k] == "" {
			t.Errorf("%s should be skipped with why, got %v", k, skipped)
		}
	}
	if len(skipped) != 3 {
		t.Errorf("only the laptop packs' tools Intune cannot install are skipped, got %v", skipped)
	}
}

// A service macOS has not approved never starts, so a wrong profile
// leaves every Mac in the pack silent.
func TestBackgroundServicesApproveAMacService(t *testing.T) {
	text := strings.Replace(shedText, "- {name: orders, kind: cli, source: github.com/acme/orders, version: 1.2.0}", "- {name: orders, kind: cli, source: github.com/acme/orders, version: 1.2.0, service: {mac: {label: com.example.orders, team: ABCDE12345}}}", 1)
	r, err := Of(parse(t, text))
	if err != nil {
		t.Fatal(err)
	}
	bg := byName(r)["Toolshed | Platform's tools | background services (macOS)"]
	if !slices.Equal(bg.Groups, []string{platform}) || bg.Body["@odata.type"] != "#microsoft.graph.macOSCustomConfiguration" {
		t.Errorf("the background services profile is a custom configuration for the pack's groups, got %v %v", bg.Groups, bg.Body["@odata.type"])
	}
	profile := content(t, bg, "payload")
	if _, err := exec.LookPath("plutil"); err == nil {
		cmd := exec.Command("plutil", "-lint", "-")
		cmd.Stdin = strings.NewReader(profile)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("the profile is not a property list: %s", out)
		}
	}
	for _, want := range []string{
		"<string>com.apple.servicemanagement</string>",
		"<key>RuleType</key><string>Label</string><key>RuleValue</key><string>com.example.orders</string>",
		"<key>RuleType</key><string>TeamIdentifier</string><key>RuleValue</key><string>ABCDE12345</string>",
	} {
		if !strings.Contains(profile, want) {
			t.Errorf("the profile lacks %s", want)
		}
	}
	again, _ := Of(parse(t, text))
	if content(t, byName(again)[bg.Name], "payload") != profile {
		t.Error("the same shed renders a different profile, so every apply would change it")
	}

}

func TestPolicy(t *testing.T) {
	s := parse(t, shedText)
	settings := Settings(s, *s.Installers.Intune, shed.Mac)
	b, _ := json.Marshal(settings)
	for _, w := range []string{
		`"acme":{"autoUpdate":true,"source":{"source":"url","url":"https://plugins.example.com/marketplace.json"}}`,
		`"community":{"autoUpdate":true,"source":{"repo":"acme/community","source":"github"}}`,
		`"env":{"CATALOG_URL":"https://catalog.example.com"}`,
		`"cleanupPeriodDays":30`,
	} {
		if !strings.Contains(string(b), w) {
			t.Errorf("settings lack %s: %s", w, b)
		}
	}

	r, _ := Of(s)
	got := byName(r)
	mac := got["Toolshed | Claude Code policy (macOS)"]
	if mac.Body["bundleId"] != MacBundle {
		t.Errorf("bundle %v", mac.Body["bundleId"])
	}
	keys := content(t, mac, "configurationXml")
	var dict struct{ XMLName xml.Name }
	if err := xml.Unmarshal([]byte("<dict>"+keys+"</dict>"), &dict); err != nil {
		t.Fatalf("the preference keys are not well formed: %v\n%s", err, keys)
	}
	for _, w := range []string{"<key>cleanupPeriodDays</key><integer>30</integer>", "<key>autoUpdate</key><true/>", "<key>CATALOG_URL</key><string>https://catalog.example.com</string>"} {
		if !strings.Contains(keys, w) {
			t.Errorf("the preference keys lack %s:\n%s", w, keys)
		}
	}

	win := got["Toolshed | Claude Code policy (Windows)"]
	detect, fix := content(t, win, "detectionScriptContent"), content(t, win, "remediationScriptContent")
	if !strings.Contains(detect, "$Mode = 'detect'") || !strings.Contains(fix, "$Mode = 'fix'") {
		t.Error("detection and remediation must differ only in their mode")
	}
	enc := base64.StdEncoding.EncodeToString(b)
	if !strings.Contains(fix, enc) {
		t.Error("the Windows policy carries the same settings, encoded")
	}
}

func TestOwnSettingsAreRefused(t *testing.T) {
	text := strings.Replace(shedText, "      cleanupPeriodDays: 30\n", "      extraKnownMarketplaces: {}\n", 1)
	r := strings.NewReplacer("CANARY", canary, "EVERYONE", everyone, "PLATFORM", platform, "TENANT", tenant)
	if _, err := shed.Parse([]byte(r.Replace(text))); err == nil || !strings.Contains(err.Error(), "extraKnownMarketplaces") {
		t.Errorf("the marketplaces come from the shed alone, got %v", err)
	}
}

func TestNoIntuneRendersNothing(t *testing.T) {
	text := shedText[:strings.Index(shedText, "installers:")]
	r, err := Of(parse(t, text))
	if err != nil || len(r.Objects) != 0 {
		t.Errorf("a shed with no Intune settings renders nothing, got %v %v", r.Objects, err)
	}
}

// TestScriptsParse fills every script and checks each parses, with a
// pack name that carries a quote.
func TestScriptsParse(t *testing.T) {
	t.Parallel()
	r, err := Of(parse(t, shedText))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	var ps []string
	for i, o := range r.Objects {
		for _, f := range []string{"scriptContent", "detectionScriptContent", "remediationScriptContent"} {
			if _, ok := o.Body[f]; !ok {
				continue
			}
			text := content(t, o, f)
			if strings.Contains(text, "__") {
				t.Errorf("%s %s leaves a placeholder", o.Name, f)
			}
			path := filepath.Join(dir, fmt.Sprintf("%d-%s", i, f))
			if o.Collection == ShellScripts {
				os.WriteFile(path+".sh", []byte(text), 0o755)
				if out, err := exec.Command(macBash(), "-n", path+".sh").CombinedOutput(); err != nil {
					t.Errorf("%s does not parse: %s", o.Name, out)
				}
				continue
			}
			os.WriteFile(path+".ps1", []byte(text), 0o644)
			ps = append(ps, path+".ps1")
		}
	}
	for _, p := range ps {
		b, _ := os.ReadFile(p)
		if clash := caseClash(string(b)); clash != "" {
			t.Errorf("%s: PowerShell names ignore case, so %s are one variable", p, clash)
		}
		if loose := positionalWrite.FindString(string(b)); loose != "" {
			t.Errorf("%s: %q: PowerShell 7 writes the path into a file named for the value; name -Path and -Value", p, loose)
		}
	}
	if len(ps) != 6 {
		t.Fatalf("want three remediations of two scripts each, got %d", len(ps))
	}
	if _, err := exec.LookPath("pwsh"); err != nil {
		t.Log("pwsh is not installed; the PowerShell is not parsed")
		return
	}
	check := filepath.Join(dir, "check.ps1")
	os.WriteFile(check, []byte(`foreach ($p in $args) { $e = $null; [System.Management.Automation.Language.Parser]::ParseFile($p, [ref]$null, [ref]$e) | Out-Null; if ($e) { $e | ForEach-Object { "${p}: $_" }; $bad = $true } }; if ($bad) { exit 1 }`), 0o644)
	if out, err := exec.Command("pwsh", append([]string{"-NoProfile", "-File", check}, ps...)...).CombinedOutput(); err != nil {
		t.Errorf("the PowerShell does not parse: %s", out)
	}
}
