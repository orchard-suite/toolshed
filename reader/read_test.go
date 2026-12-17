package reader

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// secret is a value the fixture puts where a careless reader would copy
// it: a header, an argument, an environment value, a URL's path.
const secret = "s3cr3t-token-value"

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}

// fixture is a home, a managed folder, a bin folder, and an applications
// folder holding one of everything the reader reads.
func fixture(t *testing.T) Config {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	managed := filepath.Join(root, "managed")
	bin := filepath.Join(root, "bin")
	brew := filepath.Join(root, "homebrew", "Cellar", "claude", "2.0.0", "bin")
	apps := filepath.Join(root, "Applications")

	write(t, filepath.Join(home, ".claude", "settings.json"), `{"enabledPlugins": {"vantage@shop": true, "stray@elsewhere": false}}`)
	write(t, filepath.Join(managed, "managed-settings.json"), `{"enabledPlugins": {"orrery@shop": true}}`)
	write(t, filepath.Join(home, ".claude", "plugins", "installed_plugins.json"), `{"version": 2, "plugins": {
		"vantage@shop": [{"scope": "user", "installPath": "`+home+`/x", "version": "6.1.0", "gitCommitSha": "abc"}],
		"orrery@shop": [{"scope": "user", "version": "2.0.0"}, {"scope": "project", "projectPath": "`+home+`/p", "version": "1.9.0"}],
		"stray@elsewhere": [{"version": "0.1.0"}]
	}}`)
	write(t, filepath.Join(home, ".claude", "plugins", "known_marketplaces.json"), `{
		"shop": {"source": {"source": "github", "repo": "Acme/Plugins"}, "installLocation": "`+home+`/m"},
		"elsewhere": {"source": {"source": "git", "url": "https://user:`+secret+`@git.example.com/acme/tools.git"}},
		"local": {"source": {"source": "directory", "path": "`+home+`/dev/plugins"}},
		"web": {"source": {"source": "url", "url": "https://plugins.example.com/`+secret+`/marketplace.json"}}
	}`)
	write(t, filepath.Join(home, ".claude", "skills", "deploy", "SKILL.md"), "---\nname: deploy\nversion: 1.2.0\ndescription: ships\n---\nbody "+secret)
	write(t, filepath.Join(home, ".claude", "skills", "bare", "SKILL.md"), "no front matter")
	write(t, filepath.Join(home, ".claude", "agents", "reviewer.md"), "---\nname: reviewer\n---\nreads code")
	write(t, filepath.Join(home, ".claude.json"), `{
		"mcpServers": {
			"orders": {"type": "http", "url": "https://orders.example.com/mcp?key=`+secret+`", "headers": {"Authorization": "Bearer `+secret+`"}},
			"files": {"command": "/usr/local/bin/files-mcp", "args": ["--token", "`+secret+`"], "env": {"KEY": "`+secret+`"}}
		},
		"projects": {
			"`+home+`/a": {"mcpServers": {"unity": {"type": "http", "url": "http://localhost:8080/mcp"}}},
			"`+home+`/b": {"mcpServers": {"unity": {"type": "http", "url": "http://localhost:8080/mcp"}}}
		}
	}`)
	write(t, filepath.Join(managed, "managed-mcp.json"), `{"mcpServers": {"catalog": {"type": "sse", "url": "https://catalog.example.com/sse"}}}`)
	write(t, filepath.Join(home, ".codex", "config.toml"), `model = "x"

[mcp_servers.orders]
url = "https://orders.example.com/mcp"

[mcp_servers."docs-search"]
command = "npx"
args = ["-y", "docs", "`+secret+`"]

[mcp_servers.docs-search.env]
TOKEN = "`+secret+`"
`)
	write(t, filepath.Join(home, ".codex", "skills", "triage", "SKILL.md"), "---\nname: triage\n---\n")
	write(t, filepath.Join(home, ".codex", "skills", "triage", PlacedMark), "pack=Workstation version=0.0.2\n")
	write(t, filepath.Join(home, ".gemini", "settings.json"), `{"theme": "x", "mcpServers": {
		"orders": {"httpUrl": "https://orders.example.com/mcp", "headers": {"Authorization": "Bearer `+secret+`"}},
		"catalog": {"url": "https://catalog.example.com/sse"},
		"files": {"command": "/opt/files/bin/files-mcp", "env": {"KEY": "`+secret+`"}}
	}}`)
	write(t, filepath.Join(home, ".cursor", "mcp.json"), `{"mcpServers": {"orders": {"url": "https://orders.example.com/mcp?key=`+secret+`"}}}`)

	// Two copies of claude, one twice through a link, and one codex.
	write(t, filepath.Join(bin, "claude"), "#!/bin/sh\n")
	write(t, filepath.Join(brew, "claude"), "#!/bin/sh\n")
	if err := os.MkdirAll(filepath.Join(root, "linked"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(brew, "claude"), filepath.Join(root, "linked", "claude")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(bin, "codex"), "#!/bin/sh\n")
	write(t, filepath.Join(bin, "notes.txt"), "")

	write(t, filepath.Join(apps, "Claude.app", "Contents", "Info.plist"), `<?xml version="1.0"?><plist><dict><key>CFBundleShortVersionString</key>
	<string>1.5.0</string></dict></plist>`)
	write(t, filepath.Join(apps, "T3 Code (Nightly).app", "Contents", "Info.plist"), `<plist><dict><key>CFBundleShortVersionString</key><string>0.2.0</string></dict></plist>`)
	write(t, filepath.Join(apps, "Calculator.app", "Contents", "Info.plist"), `<plist><dict><key>CFBundleShortVersionString</key><string>9</string></dict></plist>`)
	write(t, filepath.Join(bin, "grok"), "#!/bin/sh\n")
	write(t, filepath.Join(bin, "pim2"), "#!/bin/sh\n")
	copilot, _ := packageProgram("Microsoft.Copilot_1.25.95.0_x64__8wekyb3d8bbwe", "ms-resource:AppName")
	copilotLanguage, _ := packageProgram("Microsoft.Copilot_1.25.95.0_neutral_split.language-en_8wekyb3d8bbwe", "")
	notes, _ := packageProgram("AcmeCorp.Notes_3.1.0.0_x64__abc", "")
	programs := []Program{
		// What Windows records: installs for every person and for one, and
		// the person's MSIX packages.
		{Name: "Claude", Version: "1.5.1", Via: "user-installer"},
		{Name: "Cursor (User)", Version: "1.2.0", Via: "user-installer"},
		{Name: "Ollama version 0.5.7", Version: "0.5.7", Via: "installer"},
		{Name: "Ollama version 0.5.7", Version: "0.5.7", Via: "installer"},
		{Name: "Notepad Plus", Version: "8.0", Via: "installer"},
		copilot, copilotLanguage, notes,
	}

	versions := map[string]string{
		filepath.Join(bin, "claude"):            "2.1.0",
		filepath.Join(brew, "claude"):           "2.0.0",
		filepath.Join(bin, "codex"):             "0.9.0",
		filepath.Join(root, "linked", "claude"): "2.0.0",
		filepath.Join(bin, "grok"):              "0.1.0",
		filepath.Join(bin, "pim2"):              "1.0.0",
	}
	return Config{
		Home: home, Managed: managed,
		Path:         []string{bin, filepath.Join(root, "linked"), brew, ""},
		Applications: []string{apps},
		Programs:     func() []Program { return programs },
		Host:         "laptop-7",
		// What the hub's answer adds: a command line under another
		// command, and an app by its package's name.
		Tools: []Tool{
			{Name: "pim", Kind: KindCLI, Aliases: []string{"pim2"}},
			{Name: "Acme Notes", Kind: KindDesktop, Aliases: []string{"AcmeCorp.Notes"}},
		},
		Version: func(_ context.Context, p string) string { return versions[p] },
		Now:     func() time.Time { return time.Date(2026, 3, 4, 5, 6, 7, 800, time.UTC) },
	}
}

func TestRead(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fixture's command lines are Unix files")
	}
	c := fixture(t)
	r, err := Read(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	if want := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC); !r.ScannedAt.Equal(want) {
		t.Errorf("scannedAt %v, want %v", r.ScannedAt, want)
	}

	plugins := map[string]Plugin{}
	for _, p := range r.Plugins {
		plugins[p.Name+"@"+p.Marketplace+"/"+p.Scope] = p
	}
	if len(r.Plugins) != 4 {
		t.Errorf("plugins %+v, want one per install scope, 4", r.Plugins)
	}
	if p := plugins["vantage@shop/user"]; p.Version != "6.1.0" || !p.Enabled || p.Commit != "abc" || p.Harness != ClaudeCode {
		t.Errorf("vantage %+v", p)
	}
	if p := plugins["orrery@shop/project"]; p.Version != "1.9.0" || !p.Enabled {
		t.Errorf("orrery is on by managed settings in every scope: %+v", p)
	}
	if p := plugins["stray@elsewhere/user"]; p.Enabled {
		t.Errorf("stray is off: %+v", p)
	}

	sources := map[string]string{}
	for _, m := range r.Marketplaces {
		sources[m.Name] = m.Source
	}
	wantSources := map[string]string{"shop": "github:acme/plugins", "elsewhere": "git:git.example.com/acme/tools", "local": "directory", "web": "url:plugins.example.com"}
	for k, v := range wantSources {
		if sources[k] != v {
			t.Errorf("marketplace %s source %q, want %q", k, sources[k], v)
		}
	}

	if len(r.Skills) != 3 {
		t.Fatalf("skills %+v", r.Skills)
	}
	if s := r.Skills[0]; s.Harness != ClaudeCode || s.Name != "bare" || s.Version != "" || !strings.HasPrefix(s.Digest, "sha256:") {
		t.Errorf("a skill with no front matter takes its folder's name: %+v", s)
	}
	if s := r.Skills[1]; s.Name != "deploy" || s.Version != "1.2.0" {
		t.Errorf("deploy %+v", s)
	}
	if s := r.Skills[2]; s.Harness != Codex || s.Name != "triage" || s.Version != "0.0.2" {
		t.Errorf("a skill Toolshed placed has the version its installer recorded: %+v", s)
	}
	if len(r.Agents) != 1 || r.Agents[0].Name != "reviewer" {
		t.Errorf("agents %+v", r.Agents)
	}

	servers := map[string]MCPServer{}
	for _, s := range r.MCPServers {
		servers[s.Harness+"/"+s.Name+"/"+s.Scope] = s
	}
	want := []MCPServer{
		{Harness: ClaudeCode, Name: "orders", Transport: "http", Host: "orders.example.com", Scope: "user"},
		{Harness: ClaudeCode, Name: "files", Transport: "stdio", Host: "files-mcp", Scope: "user"},
		{Harness: ClaudeCode, Name: "unity", Transport: "http", Host: "localhost", Scope: "local"},
		{Harness: ClaudeCode, Name: "catalog", Transport: "sse", Host: "catalog.example.com", Scope: "managed"},
		{Harness: Codex, Name: "orders", Transport: "http", Host: "orders.example.com", Scope: "user"},
		{Harness: Codex, Name: "docs-search", Transport: "stdio", Host: "npx", Scope: "user"},
		{Harness: Gemini, Name: "orders", Transport: "http", Host: "orders.example.com", Scope: "user"},
		{Harness: Gemini, Name: "catalog", Transport: "sse", Host: "catalog.example.com", Scope: "user"},
		{Harness: Gemini, Name: "files", Transport: "stdio", Host: "files-mcp", Scope: "user"},
		{Harness: Cursor, Name: "orders", Transport: "http", Host: "orders.example.com", Scope: "user"},
	}
	if len(r.MCPServers) != len(want) {
		t.Errorf("servers %+v, want %d: a server two projects share is one", r.MCPServers, len(want))
	}
	for _, w := range want {
		if got := servers[w.Harness+"/"+w.Name+"/"+w.Scope]; got != w {
			t.Errorf("server %+v, want %+v", got, w)
		}
	}

	if r.Host != "laptop-7" {
		t.Errorf("host %q, want the machine's host name", r.Host)
	}
	wantApps := []App{
		{Name: "Acme Notes", Kind: "desktop", Version: "3.1.0.0", Via: "msix"},
		{Name: "Claude", Kind: "desktop", Version: "1.5.0", Via: "app"},
		{Name: "Claude", Kind: "desktop", Version: "1.5.1", Via: "user-installer"},
		{Name: "Cursor", Kind: "desktop", Version: "1.2.0", Via: "user-installer"},
		{Name: "Microsoft Copilot", Kind: "desktop", Version: "1.25.95.0", Via: "msix"},
		{Name: "Ollama", Kind: "desktop", Version: "0.5.7", Via: "installer"},
		{Name: "T3 Code", Kind: "desktop", Version: "0.2.0", Via: "app"},
		{Name: "grok", Kind: "cli", Version: "0.1.0", Via: "path"},
		{Name: "pim", Kind: "cli", Version: "1.0.0", Via: "path"},
		{Name: "claude", Kind: "cli", Version: "2.0.0", Via: "homebrew"},
		{Name: "claude", Kind: "cli", Version: "2.1.0", Via: "path"},
		{Name: "codex", Kind: "cli", Version: "0.9.0", Via: "path"},
	}
	if len(r.Apps) != len(wantApps) {
		t.Fatalf("apps %+v, want %+v: a link to a copy is that copy, an install recorded twice is one, and a language pack is no copy", r.Apps, wantApps)
	}
	got := map[App]bool{}
	for _, a := range r.Apps {
		got[a] = true
	}
	for _, a := range wantApps {
		if !got[a] {
			t.Errorf("no app %+v in %+v", a, r.Apps)
		}
	}
}

// TestReportCarriesNoPathOrSecret holds the package's promise: a report
// names things and never says where they are or what they carry.
func TestReportCarriesNoPathOrSecret(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fixture's command lines are Unix files")
	}
	c := fixture(t)
	r, err := Read(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(r)
	for _, bad := range []string{secret, filepath.Dir(c.Home), "body", "--token", "Bearer", "/mcp"} {
		if strings.Contains(string(b), bad) {
			t.Errorf("the report carries %q: %s", bad, b)
		}
	}
}

func TestEveryListIsPresent(t *testing.T) {
	r, err := Read(context.Background(), Config{Home: t.TempDir(), Managed: t.TempDir(), Path: []string{}, Applications: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(r)
	for _, k := range []string{`"apps":[]`, `"plugins":[]`, `"marketplaces":[]`, `"skills":[]`, `"agents":[]`, `"mcpServers":[]`} {
		if !strings.Contains(string(b), k) {
			t.Errorf("an empty machine's report lacks %s: %s", k, b)
		}
	}
}

func TestVia(t *testing.T) {
	for path, want := range map[string]string{
		"/opt/homebrew/Cellar/claude/2.0/bin/claude":                   "homebrew",
		"/usr/local/lib/node_modules/@anthropic-ai/claude-code/cli.js": "npm",
		`C:\Users\a\AppData\Roaming\npm\claude.cmd`:                    "npm",
		"/Users/a/.local/share/claude/versions/2.1.0":                  "native",
		"/Applications/Cursor.app/Contents/Resources/bin/cursor-agent": "app",
		"/usr/bin/claude": "path",
	} {
		if got := via(path); got != want {
			t.Errorf("via(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestLongValuesAreCutToFit(t *testing.T) {
	bin := t.TempDir()
	write(t, filepath.Join(bin, "claude"), "#!/bin/sh\n")
	if err := os.Chmod(filepath.Join(bin, "claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("é", MaxString) // two bytes each
	r, err := Read(context.Background(), Config{
		Home: t.TempDir(), Managed: t.TempDir(), Path: []string{bin}, Applications: []string{},
		Version: func(context.Context, string) string { return long },
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Apps) != 1 {
		t.Fatalf("apps = %+v, want the one command line", r.Apps)
	}
	v := r.Apps[0].Version
	if len(v) > MaxString || !utf8.ValidString(v) || !strings.HasPrefix(long, v) || len(v) < MaxString-1 {
		t.Errorf("version is %d bytes, valid %v; want the longest whole-character prefix within %d", len(v), utf8.ValidString(v), MaxString)
	}
}

func TestVersionOneHasNoHost(t *testing.T) {
	c := Config{Home: t.TempDir(), Managed: t.TempDir(), Path: []string{}, Applications: []string{}, Programs: func() []Program { return nil }, Host: "laptop-7"}
	c.ReportVersion = 1
	r, err := Read(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(r); strings.Contains(string(b), `"host"`) {
		t.Errorf("a version 1 report carries a host: %s", b)
	}
	c.ReportVersion = 3
	if _, err := Read(context.Background(), c); err == nil {
		t.Error("a version Read cannot write is refused")
	}
}

func TestBareName(t *testing.T) {
	for name, want := range map[string]string{
		"T3 Code (Nightly)":     "T3 Code",
		"Ollama version 0.5.7":  "Ollama",
		"LM Studio 0.3.5":       "LM Studio",
		"Cursor (User) (x64)":   "Cursor",
		"GPT4All":               "GPT4All",
		"Microsoft 365 Copilot": "Microsoft 365 Copilot",
		"Perplexity v1.2.0":     "Perplexity",
	} {
		if got := bareName(name); got != want {
			t.Errorf("bareName(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestPackageProgram(t *testing.T) {
	p, ok := packageProgram("OpenAI.ChatGPT-Desktop_1.2025.1.0_x64__2p2nqsd0c76g0", "ChatGPT")
	if !ok || p != (Program{Name: "ChatGPT", Package: "OpenAI.ChatGPT-Desktop", Version: "1.2025.1.0", Via: "msix"}) {
		t.Errorf("a package: %+v %v", p, ok)
	}
	if _, ok := packageProgram("Microsoft.Copilot_1.0.0.0_neutral_split.scale-100_8wekyb3d8bbwe", ""); ok {
		t.Error("a resource package is no program")
	}
	if !isProgram(Tool{Name: "ChatGPT", Kind: KindDesktop, Aliases: []string{"OpenAI.ChatGPT-Desktop"}}, Program{Package: "OpenAI.ChatGPT-Desktop"}) {
		t.Error("a package is found by an alias that names it")
	}
	if isProgram(Tool{Name: "Microsoft Copilot", Kind: KindDesktop, Aliases: []string{"Copilot", "Microsoft.Copilot"}}, Program{Name: "Microsoft 365 Copilot", Package: "Microsoft.MicrosoftOfficeHub"}) {
		t.Error("Microsoft 365 Copilot is not the Copilot app")
	}
}
