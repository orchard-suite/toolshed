package intune

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/orchard-suite/toolshed/internal/shed"
)

// keptText is an estate whose pilot ring Tender keeps, the way MODE says.
// orders stands in for Tender: a command line that runs as a service.
const keptText = shedText + `    keeper: orders
    settingsRings:
      - {name: pilot, groups: [PILOT], keep: MODE}
      - {name: broker, groups: [BROKER], settings: {cleanupPeriodDays: 7}}
`

func keptShed(mode string, more ...string) string {
	s := strings.Replace(keptText, "MODE", mode, 1)
	s = strings.Replace(s, "version: 1.2.0}", "version: 1.2.0, service: {settings: {x: 1}}}", 1)
	return strings.NewReplacer(more...).Replace(s)
}

func TestTenderKeepsARing(t *testing.T) {
	beside, alone := byName(ringed(t, keptShed("beside"))), byName(ringed(t, keptShed("alone")))
	const (
		profile = "Toolshed | Claude Code policy | pilot (macOS)"
		keptMac = "Toolshed | Kept by Tender | pilot (macOS)"
		pack    = "Toolshed | Platform's tools | command lines (macOS)"
	)
	if _, ok := beside[profile]; !ok || len(beside[pack].Exclude) != 0 {
		t.Error("beside the packs, a laptop loses neither its profile nor a pack")
	}
	if _, ok := alone[profile]; ok {
		t.Error("a Mac profile would win over the settings that name the helper")
	}
	for _, name := range []string{pack, "Toolshed | Everyone (Windows)"} {
		if !slices.Equal(alone[name].Exclude, []string{pilot}) {
			t.Errorf("%s still goes to the ring Tender keeps alone: %v", name, alone[name].Exclude)
		}
	}
	if o := alone[keptMac]; !slices.Equal(o.Groups, []string{pilot}) {
		t.Errorf("the keeper goes to its ring, got %v", o.Groups)
	}
	for _, o := range alone {
		for _, f := range []string{"scriptContent", "remediationScriptContent"} {
			if _, ok := o.Body[f]; ok {
				if s := content(t, o, f); strings.Contains(s, "__") || strings.Contains(s, "#KEEP") {
					t.Errorf("%s leaves a placeholder", o.Name)
				}
			}
		}
	}
	if clash := caseClash(content(t, alone["Toolshed | Kept by Tender | pilot (Windows)"], "remediationScriptContent")); clash != "" {
		t.Errorf("PowerShell names ignore case: %s", clash)
	}
	for why, text := range map[string]string{
		"a later ring alone":       strings.Replace(keptShed("beside"), "settings: {cleanupPeriodDays: 7}", "keep: alone", 1),
		"no keeper":                strings.Replace(keptShed("alone"), "    keeper: orders\n", "", 1),
		"a keeper with no service": strings.Replace(keptText, "MODE", "alone", 1),
	} {
		r := strings.NewReplacer("CANARY", canary, "EVERYONE", everyone, "PLATFORM", platform, "TENANT", tenant, "PILOT", pilot, "BROKER", broker)
		if _, err := shed.Parse([]byte(r.Replace(text))); err == nil {
			t.Errorf("%s is refused", why)
		}
	}
}

// TestKeepScriptMac runs a Mac from its packs to Tender alone: the helper
// comes before the settings that name it, and the packs' command lines go
// only once Tender has kept the person's own.
func TestKeepScriptMac(t *testing.T) {
	t.Parallel()
	needUnix(t)
	if runtime.GOOS != "darwin" {
		t.Skip("uname -m names the Mac's architecture only on a Mac")
	}
	srv := served(t, map[string][]byte{"orders/1.2.0/orders-darwin-" + runtime.GOARCH: []byte("#!/bin/sh\n[ -n \"$1\" ] || [ -n \"$MUTE\" ] || echo '{}'\n")})
	dir := t.TempDir()
	at := func(p ...string) string { return filepath.Join(append([]string{dir}, p...)...) }
	exists := func(p ...string) bool { _, err := os.Stat(at(p...)); return err == nil }
	put := func(text string, p ...string) {
		os.MkdirAll(filepath.Dir(at(p...)), 0o755)
		os.WriteFile(at(p...), []byte(text), 0o755)
	}
	put("1.0.0\n", "state", "Everyone", "drafts")
	put("1.1.0 service\n", "state", "Everyone", "orders")
	put("#!/bin/sh\n", "bin", "drafts")
	me := os.Getenv("USER")
	env := []string{"TOOLSHED_STATE=" + at("state"), "TOOLSHED_SETTINGS=" + at("settings"), "TOOLSHED_MANAGED=" + at("managed"), "TOOLSHED_KEPTBIN=" + at("kept"), "TOOLSHED_PATHS=" + at("paths"), "TOOLSHED_HOME=" + at("home"), "TOOLSHED_PERSON=" + me}
	scriptOf := func(mode string) string {
		text := strings.NewReplacer("PILOT", pilot, "BROKER", broker).Replace(keptShed(mode, "    keeper: orders\n", "    keeper: orders\n    macBin: "+at("bin")+"\n"))
		return script(t, text, "Toolshed | Kept by Tender | pilot (macOS)", srv.URL)
	}
	run(t, scriptOf("beside"), env...)
	if b, _ := os.ReadFile(at("managed", "toolshed-start.json")); string(b) != "{}\n" || !exists("bin", "claude-policy") {
		t.Errorf("beside the packs' profile, no setting names a helper that is not in use: %q", b)
	}
	path := scriptOf("alone")

	mute := exec.Command(macBash(), path)
	mute.Env = append(append(os.Environ(), env...), "MUTE=1")
	if out, err := mute.CombinedOutput(); err == nil || !strings.Contains(string(out), "does not answer") {
		t.Errorf("a helper that does not answer fails the run: %s", out)
	}
	if b, _ := os.ReadFile(at("managed", "toolshed-start.json")); string(b) != "{}\n" {
		t.Errorf("no setting names a helper that does not answer: %q", b)
	}
	run(t, path, env...)
	var start struct {
		Helper struct{ Path string } `json:"policyHelper"`
	}
	b, _ := os.ReadFile(at("managed", "toolshed-start.json"))
	if err := json.Unmarshal(b, &start); err != nil || start.Helper.Path != at("bin", "claude-policy") || !exists("bin", "claude-policy") {
		t.Errorf("the settings name the helper that is there: %s", b)
	}
	if b, _ := os.ReadFile(at("managed", "toolshed.json")); !strings.Contains(string(b), "extraKnownMarketplaces") {
		t.Errorf("the estate's own settings are beside it: %s", b)
	}
	if !exists("bin", "drafts") {
		t.Error("a pack's command line goes before Tender kept anything")
	}
	put("{}", "home", "Library", "Application Support", "tender", "toolshed", "kept.json")
	run(t, path, env...)
	if exists("bin", "drafts") || !exists("bin", "orders") {
		t.Error("once Tender keeps the laptop, the packs' command lines go and Tender stays")
	}
	if out := run(t, path, env...); strings.Contains(out, "removed") || strings.Contains(out, "wrote") {
		t.Errorf("a third run changes nothing: %s", out)
	}
}

// personStandIns are a signed-in person, for the Windows script.
const personStandIns = `function Get-CimInstance { param($ClassName)
  if ($ClassName -eq 'Win32_ComputerSystem') { [pscustomobject]@{ UserName = 'acme\a-user' } }
  if ($ClassName -eq 'Win32_UserProfile') { [pscustomobject]@{ SID = 'S-1-5-21-7'; LocalPath = $env:PERSON } } }
function New-Object { param($TypeName, $ArgumentList) [pscustomobject]@{} | Add-Member -PassThru ScriptMethod Translate { [pscustomobject]@{ Value = 'S-1-5-21-7' } } }
`

func TestKeepScriptWindows(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("pwsh"); err != nil || runtime.GOOS == "windows" {
		t.Skip("needs pwsh off Windows")
	}
	srv := served(t, map[string][]byte{"orders/1.2.0/orders-windows-amd64.exe": []byte("#!/bin/sh\n")})
	dir := t.TempDir()
	at := func(p ...string) string { return filepath.Join(append([]string{dir}, p...)...) }
	exists := func(p ...string) bool { _, err := os.Stat(at(p...)); return err == nil }
	put := func(text string, p ...string) {
		os.MkdirAll(filepath.Dir(at(p...)), 0o755)
		os.WriteFile(at(p...), []byte(text), 0o755)
	}
	os.MkdirAll(at("tmp"), 0o755)
	put("1.0.0", "data", "Toolshed", "packs", "Everyone", "drafts")
	put("#!/bin/sh\n", "bin", "drafts.exe")
	text := keptShed("alone", "    keeper: orders\n", "    keeper: orders\n    windowsBin: "+at("bin")+"\n")
	o := byName(ringed(t, text))["Toolshed | Kept by Tender | pilot (Windows)"]
	pwsh := func(field string) string {
		t.Helper()
		s := strings.ReplaceAll(content(t, o, field), "https://served.example.com/generic", srv.URL)
		path := at(field + ".ps1")
		os.WriteFile(path, []byte(windowsStandIns+personStandIns+s), 0o644)
		cmd := exec.Command("pwsh", "-NoProfile", "-File", path)
		cmd.Env = append(os.Environ(), "ProgramData="+at("data"), "TEMP="+at("tmp"), "PERSON="+at("person"))
		out, err := cmd.CombinedOutput()
		t.Logf("%s: %v\n%s", field, err, out)
		return string(out)
	}
	pwsh("remediationScriptContent")
	if !exists("bin", "claude-policy.exe") || !exists("bin", "drafts.exe") {
		t.Fatal("the helper comes, and nothing goes before Tender kept anything")
	}
	put("{}", "person", "AppData", "Local", "tender", "toolshed", "kept.json")
	pwsh("remediationScriptContent")
	if exists("bin", "drafts.exe") || !exists("bin", "orders.exe") {
		t.Error("once Tender keeps the machine, the packs' command lines go and Tender stays")
	}
	// PowerShell keeps no machine PATH off Windows, so that alone is lacking.
	if out := strings.TrimSpace(pwsh("detectionScriptContent")); out != "toolshed: Kept by Tender: lacks PATH" {
		t.Errorf("a machine that has everything lacks nothing: %s", out)
	}
}
