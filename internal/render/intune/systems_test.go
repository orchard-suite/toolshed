package intune

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

const (
	windowsHelperLine = `"C:\Program Files\Acme\bin\tool.exe" token https://gateway.example.com?a=1&b='2'`
	windowsProgram    = `C:\Program Files\Acme\bin\tool.exe`
)

// systemsText gives the pilot ring a command of Windows' own.
var systemsText = strings.Replace(ringsText, "      - name: broker\n", `        windowsSettings:
          apiKeyHelper: '`+strings.ReplaceAll(windowsHelperLine, "'", "''")+`'
        windowsCodex:
          model_providers:
            broker:
              auth: {command: '`+windowsProgram+`', args: [token, https://gateway.example.com]}
      - name: broker
`, 1)

func TestWindowsValuesReachWindowsAlone(t *testing.T) {
	before, after := byName(ringed(t, ringsText)), byName(ringed(t, systemsText))
	const changed = "Toolshed | Claude Code policy | pilot (Windows)"
	for name, o := range after {
		if same := reflect.DeepEqual(o, before[name]); same == (name == changed) {
			t.Errorf("%s: unchanged %v", name, same)
		}
	}
	if len(after) != len(before) {
		t.Errorf("%d objects, was %d", len(after), len(before))
	}
}

// TestWindowsCommandSurvives follows a command with a space, quotes, and
// what JSON and PowerShell would each escape, from the shed to where each
// harness reads it.
func TestWindowsCommandSurvives(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("pwsh"); err != nil || runtime.GOOS == "windows" {
		t.Skip("needs pwsh off Windows")
	}
	dir := t.TempDir()
	reg, path := filepath.Join(dir, "policy"), filepath.Join(dir, "policy.ps1")
	o := byName(ringed(t, systemsText))["Toolshed | Claude Code policy | pilot (Windows)"]
	os.WriteFile(path, []byte(policyStandIns+content(t, o, "remediationScriptContent")), 0o644)
	cmd := exec.Command("pwsh", "-NoProfile", "-File", path)
	cmd.Env = append(os.Environ(), "REG="+reg, "HOME_A="+dir, "HOME_B="+dir, "HOME_S="+dir, "ProgramData="+dir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	var claude struct{ APIKeyHelper string }
	b, _ := os.ReadFile(reg)
	if err := json.Unmarshal(b, &claude); err != nil || claude.APIKeyHelper != windowsHelperLine {
		t.Errorf("Claude Code reads %q (%v), want %q", claude.APIKeyHelper, err, windowsHelperLine)
	}
	var codex struct {
		ModelProviders map[string]struct {
			BaseURL string `toml:"base_url"`
			Auth    struct {
				Command string
				Args    []string
			}
		} `toml:"model_providers"`
	}
	for _, name := range []string{"requirements.toml", "config.toml"} {
		_, err := toml.DecodeFile(filepath.Join(dir, "OpenAI", "Codex", name), &codex)
		p := codex.ModelProviders["broker"]
		if err != nil || p.Auth.Command != windowsProgram || len(p.Auth.Args) != 2 || p.BaseURL == "" {
			t.Errorf("Codex's %s holds %+v (%v)", name, p, err)
		}
		clear(codex.ModelProviders)
	}
}

// TestKeptRingTakesEachSystemsValues holds the keeper's own copies of the
// settings to the system they are for.
func TestKeptRingTakesEachSystemsValues(t *testing.T) {
	text := strings.Replace(keptShed("alone"), "keep: alone}", `keep: alone, settings: {apiKeyHelper: /usr/local/bin/tool}, windowsSettings: {apiKeyHelper: 'C:\Acme\tool.exe'}}`, 1)
	got := byName(ringed(t, text))
	holds := func(name, field, want string) {
		t.Helper()
		found := false
		for _, m := range regexp.MustCompile(`[A-Za-z0-9+/]{40,}=*`).FindAllString(content(t, got[name], field), -1) {
			b, _ := base64.StdEncoding.DecodeString(m)
			var s struct{ APIKeyHelper string }
			if json.Unmarshal(b, &s) != nil || s.APIKeyHelper == "" {
				continue
			}
			found = true
			if s.APIKeyHelper != want {
				t.Errorf("%s holds %q, want %q", name, s.APIKeyHelper, want)
			}
		}
		if !found {
			t.Errorf("%s holds no settings", name)
		}
	}
	holds("Toolshed | Kept by Tender | pilot (macOS)", "scriptContent", "/usr/local/bin/tool")
	holds("Toolshed | Claude Code policy | pilot (Windows)", "remediationScriptContent", `C:\Acme\tool.exe`)
}

// TestWindowsNamesTheHelperOnceItAnswers holds the policy to a helper
// that is there and answers, at the path the keeper's script puts it.
func TestWindowsNamesTheHelperOnceItAnswers(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("pwsh"); err != nil || runtime.GOOS == "windows" {
		t.Skip("needs pwsh off Windows")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "Program Files", "bin")
	os.MkdirAll(bin, 0o755)
	reg, path := filepath.Join(dir, "policy"), filepath.Join(dir, "policy.ps1")
	policy := func(mode string) string {
		t.Helper()
		text := keptShed(mode, "    keeper: orders\n", "    keeper: orders\n    windowsBin: "+bin+"\n")
		o := byName(ringed(t, text))["Toolshed | Claude Code policy | pilot (Windows)"]
		os.WriteFile(path, []byte(policyStandIns+content(t, o, "remediationScriptContent")), 0o644)
		cmd := exec.Command("pwsh", "-NoProfile", "-File", path)
		cmd.Env = append(os.Environ(), "REG="+reg, "HOME_A="+dir, "HOME_B="+dir, "HOME_S="+dir)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		var s struct{ PolicyHelper struct{ Path string } }
		b, _ := os.ReadFile(reg)
		if err := json.Unmarshal(b, &s); err != nil {
			t.Fatal(err)
		}
		return s.PolicyHelper.Path
	}
	helper := filepath.Join(bin, "claude-policy.exe")
	if got := policy("alone"); got != "" {
		t.Errorf("a missing helper is named: %s", got)
	}
	os.WriteFile(helper, []byte("#!/bin/sh\nexit 1\n"), 0o755)
	if got := policy("alone"); got != "" {
		t.Errorf("a helper that does not answer is named: %s", got)
	}
	os.WriteFile(helper, []byte("#!/bin/sh\necho '{}'\n"), 0o755)
	if got := policy("alone"); got != bin+`\claude-policy.exe` {
		t.Errorf("a helper that answers is named %q", got)
	}
	if got := policy("beside"); got != "" {
		t.Errorf("beside the packs, a helper is named: %s", got)
	}
}
