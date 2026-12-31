package shed

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

const systemsText = `version: 1
packs: []
installers:
  intune:
    tenant: 00000000-0000-4000-8000-000000000001
    prefix: Toolshed
    publisher: Acme IT
    served: https://served.example.com/tools
`

func TestSettingsOnLayersTheSystemLast(t *testing.T) {
	in := Intune{
		Settings:        map[string]any{"env": map[string]any{"A": "base", "B": "base", "C": "base", "D": "base"}},
		WindowsSettings: map[string]any{"env": map[string]any{"B": "base windows", "C": "base windows", "D": "base windows"}},
	}
	r := SettingsRing{
		Settings:        map[string]any{"env": map[string]any{"C": "ring", "D": "ring"}},
		WindowsSettings: map[string]any{"env": map[string]any{"D": "ring windows"}},
	}
	for sys, want := range map[System]string{
		Windows: `{"env":{"A":"base","B":"base windows","C":"ring","D":"ring windows"}}`,
		Mac:     `{"env":{"A":"base","B":"base","C":"ring","D":"ring"}}`,
	} {
		if got, _ := json.Marshal(r.SettingsOn(sys, in.SettingsOn(sys))); string(got) != want {
			t.Errorf("%s\n got %s\nwant %s", sys, got, want)
		}
	}
}

func TestCodexOnMergesAsCodexDoes(t *testing.T) {
	shared := "model_provider = \"gateway\" # kept as written\n\n[model_providers.gateway]\nbase_url = \"https://gateway.example.com/v1\"\nauth = {command = \"/usr/local/bin/tool\", args = [\"--for\", \"codex\"]}\n"
	r := SettingsRing{Codex: shared, WindowsCodex: map[string]any{"model_providers": map[string]any{"gateway": map[string]any{
		"auth": map[string]any{"command": `C:\Program Files\Acme\bin\tool.exe`, "args": []any{"token"}}}}}}
	if got, err := r.CodexOn(Mac); err != nil || got != shared {
		t.Errorf("a system with nothing of its own keeps the document as written: %v\n%s", err, got)
	}
	doc, err := r.CodexOn(Windows)
	if err != nil {
		t.Fatal(err)
	}
	var got any
	if _, err := toml.Decode(doc, &got); err != nil {
		t.Fatalf("%v\n%s", err, doc)
	}
	b, _ := json.Marshal(got)
	want := `{"model_provider":"gateway","model_providers":{"gateway":{"auth":{"args":["token"],"command":"C:\\Program Files\\Acme\\bin\\tool.exe"},"base_url":"https://gateway.example.com/v1"}}}`
	if string(b) != want {
		t.Errorf("tables merge and a list is replaced\n got %s\nwant %s", b, want)
	}
	if doc, _ := (SettingsRing{WindowsCodex: map[string]any{"model": "a"}}).CodexOn(Mac); doc != "" {
		t.Errorf("a config for Windows alone reaches a Mac: %s", doc)
	}
}

func TestSystemKeysAreChecked(t *testing.T) {
	_, err := Parse([]byte(systemsText + `    macSettings: {policyHelper: {path: /x}}
    settingsRings:
      - name: gateway
        groups: [00000000-0000-4000-8000-0000000000b1]
        windowsSettings: {env: {A: ~}}
        windowsCodex: "model = "
`))
	if err == nil {
		t.Fatal("the shed is not valid")
	}
	for _, w := range []string{
		"installers.intune.macSettings.policyHelper: is written by Toolshed",
		"settingsRings[0].windowsSettings.env.A: has no value",
		"settingsRings[0].windowsCodex:",
	} {
		if !strings.Contains(err.Error(), w) {
			t.Errorf("the check lacks %q:\n%v", w, err)
		}
	}
}

func TestWarningsNameACommandASystemCannotStart(t *testing.T) {
	s, err := Parse([]byte(systemsText + `    settings:
      otelHeadersHelper: /usr/local/bin/headers --secret abc
    settingsRings:
      - name: shared
        groups: [00000000-0000-4000-8000-0000000000b1]
        settings:
          apiKeyHelper: /usr/local/bin/tool token
          env: {command: /not/a/command}
        codex:
          notify: [/usr/local/bin/ping]
          model_providers: {gateway: {auth: {command: /usr/local/bin/tool}}}
      - name: apart
        groups: [00000000-0000-4000-8000-0000000000b2]
        macSettings: {apiKeyHelper: /usr/local/bin/tool token}
        windowsSettings: {apiKeyHelper: '"C:\Program Files\Acme\bin\tool.exe" token /x', otelHeadersHelper: headers.exe}
        macCodex: {model_providers: {gateway: {auth: {command: /usr/local/bin/tool}}}}
        windowsCodex: {model_providers: {gateway: {auth: {command: 'C:\Program Files\Acme\bin\tool.exe'}}}}
      - name: unquoted
        groups: [00000000-0000-4000-8000-0000000000b3]
        windowsSettings: {otelHeadersHelper: headers.exe, apiKeyHelper: 'C:\Program Files\Acme\bin\tool.exe token'}
        windowsCodex: {model_providers: {gateway: {auth: {command: '"C:\Program Files\Acme\bin\tool.exe"'}}}}
      - name: windows for all
        groups: [00000000-0000-4000-8000-0000000000b4]
        settings: {otelHeadersHelper: 'C:\Acme\headers.exe'}
`))
	if err != nil {
		t.Fatalf("a shed with the fault still parses, so it can be mended after an upgrade: %v", err)
	}
	var got []string
	for _, w := range s.Warnings() {
		m, _, _ := strings.Cut(w.Message, "; what differs")
		got = append(got, strings.TrimPrefix(w.Path, "installers.intune")+" "+m)
	}
	want := []string{
		`.settingsRings[3] on macOS, settings.otelHeadersHelper names C:\Acme\headers.exe, a path only Windows has`,
		` on Windows, settings.otelHeadersHelper names /usr/local/bin/headers, a path Windows does not have`,
		`.settingsRings[0] on Windows, settings.apiKeyHelper names /usr/local/bin/tool, a path Windows does not have`,
		`.settingsRings[0] on Windows, codex.model_providers.gateway.auth.command names /usr/local/bin/tool, a path Windows does not have`,
		`.settingsRings[0] on Windows, codex.notify[0] names /usr/local/bin/ping, a path Windows does not have`,
		`.settingsRings[2] on Windows, settings.apiKeyHelper is cut at its first space, so it runs C:\Program: put the program's path in double quotes`,
		`.settingsRings[2] on Windows, codex.model_providers.gateway.auth.command starts with a quote, and no shell reads it: give the path as it is, and what follows it as args`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("warnings\n got %s\nwant %s", strings.Join(got, "\n     "), strings.Join(want, "\n     "))
	}
}

func TestCommandsFollowHowEachIsStarted(t *testing.T) {
	hook := func(more map[string]any) map[string]any {
		h := map[string]any{"type": "command"}
		for k, v := range more {
			h[k] = v
		}
		return map[string]any{"hooks": map[string]any{"Stop": []any{map[string]any{"hooks": []any{h}}}}}
	}
	for _, c := range []struct {
		why   string
		in    map[string]any
		sys   System
		fault bool
	}{
		{"Git Bash has /usr/bin", hook(map[string]any{"command": "/usr/bin/env node x.js"}), Windows, false},
		{"Git Bash has its drives", hook(map[string]any{"command": "/c/Acme/x.exe"}), Windows, false},
		{"Git Bash has no /opt", hook(map[string]any{"command": "/opt/acme/x"}), Windows, true},
		{"with args there is no shell", hook(map[string]any{"command": "/usr/bin/env", "args": []any{"x"}}), Windows, true},
		{"with args a space is part of the path", hook(map[string]any{"command": `C:\Program Files\x.exe`, "args": []any{}}), Windows, false},
		{"a Codex hook's own for Windows is used", hook(map[string]any{"command": "/opt/acme/x", "commandWindows": "x.exe"}), Windows, false},
		{"and is checked", hook(map[string]any{"command": "x", "command_windows": "/opt/acme/x"}), Windows, true},
		{"the Mac's is still checked", hook(map[string]any{"command": `C:\x.exe`, "commandWindows": `C:\x.exe`}), Mac, true},
		{"Windows ignores the launcher", map[string]any{"processWrapper": "/opt/acme/launcher"}, Windows, false},
		{"a later argument's space is no fault", map[string]any{"apiKeyHelper": `C:\Acme\x.exe "a b.exe"`}, Windows, false},
		{"a bare name is no path", map[string]any{"apiKeyHelper": "tool token"}, Windows, false},
	} {
		got := false
		for _, cmd := range commandsIn("settings", c.in, c.sys) {
			got = got || cmd.fault(c.sys) != ""
		}
		if got != c.fault {
			t.Errorf("%s: fault %v", c.why, got)
		}
	}
}
