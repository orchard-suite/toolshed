package intune

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// fakeClaude is a stand-in for Claude Code that keeps its state in
// files beside it, as the real one keeps the person's marketplaces:
//
//   - known: the person has the marketplace; without it, update fails.
//   - old: it cannot read the marketplace until `claude update` ran.
//   - stuck: `claude update` fails.
//   - stale: install does not find the plugin until `claude update` ran,
//     as when the person's marketplace copy predates its plugins.
//   - broken: install fails.
//
// Every call is logged to calls.
const fakeClaude = `#!/bin/sh
F=FAKE
echo "$*" >> "$F/calls"
case "$*" in
  "update")
    if [ -f "$F/stuck" ]; then echo "Could not update: access denied" >&2; exit 1; fi
    touch "$F/new"; echo "Successfully updated"; exit 0 ;;
  "plugin marketplace update "*)
    if [ ! -f "$F/known" ]; then echo "Marketplace '$4' not found. Available marketplaces: none"; exit 1; fi
    if [ -f "$F/old" ] && [ ! -f "$F/new" ]; then echo "Invalid marketplace schema from URL: plugins.0.source: Invalid input" >&2; exit 1; fi
    exit 0 ;;
  "plugin marketplace add "*)
    if [ -f "$F/old" ] && [ ! -f "$F/new" ]; then echo "Invalid marketplace schema from URL: plugins.0.source: Invalid input" >&2; exit 1; fi
    touch "$F/known"; exit 0 ;;
  "plugin install "*)
    if [ -f "$F/broken" ]; then printf 'Installing...\nFailed to install plugin "catalog": access denied\n' >&2; exit 1; fi
    if [ -f "$F/stale" ] && [ ! -f "$F/new" ]; then printf 'Installing...\nPlugin "catalog" not found in marketplace "acme"\n' >&2; exit 1; fi
    mkdir -p "$(dirname "$F")/.claude/plugins"
    echo "{\"plugins\":{\"$3\":[]}}" > "$(dirname "$F")/.claude/plugins/installed_plugins.json"
    exit 0 ;;
esac
exit 0
`

// person is a home with Claude Code's stand-in at file, its state in
// home/fake.
type person struct{ home, fake string }

func newPerson(t *testing.T) person {
	home := t.TempDir()
	p := person{home: home, fake: filepath.Join(home, "fake")}
	os.MkdirAll(p.fake, 0o755)
	return p
}

func (p person) install(t *testing.T, file string) {
	path := filepath.Join(p.home, ".local", "bin", file)
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, []byte(strings.Replace(fakeClaude, "F=FAKE", "F='"+p.fake+"'", 1)), 0o755); err != nil {
		t.Fatal(err)
	}
}

func (p person) set(flags ...string) {
	for _, f := range []string{"known", "old", "new", "stuck", "stale", "broken", "calls"} {
		os.Remove(filepath.Join(p.fake, f))
	}
	for _, f := range flags {
		os.WriteFile(filepath.Join(p.fake, f), nil, 0o644)
	}
	os.Remove(filepath.Join(p.home, ".claude", "plugins", "installed_plugins.json"))
}

func (p person) calls() string {
	b, _ := os.ReadFile(filepath.Join(p.fake, "calls"))
	return string(b)
}

// pluginsOnly is the shed with the Everyone pack holding the plugin
// alone.
var pluginsOnly = strings.Replace(shedText, "    tools: [catalog, recap, Claude, search]\n", "    tools: [catalog, Claude, search]\n", 1)

const addAcme = "plugin marketplace add https://plugins.example.com/marketplace.json"

func TestAgentPlugins(t *testing.T) {
	t.Parallel()
	needUnix(t)
	path := script(t, pluginsOnly, "Toolshed | Everyone | plugins and skills (macOS)", "http://127.0.0.1:1")
	if b, _ := os.ReadFile(path); !strings.Contains(string(b), "MARKETS=('acme=https://plugins.example.com/marketplace.json')") {
		t.Fatalf("the script does not carry the marketplace's address:\n%s", b)
	}
	p := newPerson(t)
	sh := func() (string, error) {
		cmd := exec.Command(macBash(), path)
		cmd.Env = append(os.Environ(), "HOME="+p.home, "PATH=/usr/bin:/bin")
		out, err := cmd.CombinedOutput()
		return string(out), err
	}

	// The script also searches the machine's own folders; this Mac may
	// hold a Claude Code there, so this case searches the person's alone.
	b, _ := os.ReadFile(path)
	bare := filepath.Join(t.TempDir(), "bare.sh")
	own := strings.Replace(string(b), `export PATH="$HOME/.local/bin:/opt/homebrew/bin:/usr/local/bin:$PATH"`, `export PATH="$HOME/.local/bin:$PATH"`, 1)
	if own == string(b) {
		t.Fatal("the script no longer sets its search folders as this test expects")
	}
	os.WriteFile(bare, []byte(own), 0o755)
	cmd := exec.Command(macBash(), bare)
	cmd.Env = append(os.Environ(), "HOME="+p.home, "PATH=/usr/bin:/bin")
	if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "Claude Code is not installed; plugins wait for it: catalog@acme") {
		t.Errorf("a Mac without Claude Code fails and says its plugins wait for it: %v %s", err, out)
	}

	p.install(t, "claude")
	p.set()
	if out, err := sh(); err != nil || !strings.Contains(out, "plugin catalog@acme installed") || !strings.Contains(p.calls(), addAcme) {
		t.Errorf("an unknown marketplace is added first: %v %s, asked %q", err, out, p.calls())
	}

	p.set("old")
	out, err := sh()
	if err != nil || !strings.Contains(out, "Claude Code updated") || !strings.Contains(out, "plugin catalog@acme installed") || strings.Count(p.calls(), "\nupdate\n") != 1 {
		t.Errorf("an old Claude Code is updated once, then installs: %v %s, asked %q", err, out, p.calls())
	}

	p.set("old", "stuck")
	if out, err := sh(); err == nil || !strings.Contains(out, "plugin catalog@acme failed: Invalid marketplace schema") || !strings.Contains(out, "Claude Code update failed: Could not update") {
		t.Errorf("one that will not update says why: %v %s", err, out)
	}

	p.set("known", "stale")
	if out, err := sh(); err != nil || !strings.Contains(out, "Claude Code updated") || !strings.Contains(out, "plugin catalog@acme installed") || strings.Count(p.calls(), "\nupdate\n") != 1 {
		t.Errorf("a stale marketplace that lacks the plugin updates Claude Code once, then installs: %v %s, asked %q", err, out, p.calls())
	}

	p.set("known", "stale", "stuck")
	if out, err := sh(); err == nil || !strings.Contains(out, `plugin catalog@acme failed: Installing... Plugin "catalog" not found in marketplace "acme"`) {
		t.Errorf("one still not found after the update says what Claude Code said: %v %s", err, out)
	}

	p.set("known", "broken")
	if out, err := sh(); err == nil || !strings.Contains(out, `failed: Installing... Failed to install plugin "catalog": access denied`) || strings.Contains(p.calls(), "\nupdate\n") {
		t.Errorf("a failed install says what Claude Code said, with no update: %v %s, asked %q", err, out, p.calls())
	}
}

// windowsPerson stands in for what only Windows has: the person signed
// in, their account, and the scheduled task, which runs its command
// apart and never reads Running, so only its answer ends the wait.
const windowsPerson = `function Get-CimInstance { param($ClassName) if ($ClassName -eq 'Win32_ComputerSystem') { [pscustomobject]@{ UserName = 'ACME\pat' } } else { [pscustomobject]@{ SID = 'S-1-5-21-7'; LocalPath = $env:PERSON } } }
function New-Object { param($TypeName, $ArgumentList) [pscustomobject]@{} | Add-Member -PassThru ScriptMethod Translate { [pscustomobject]@{ Value = 'S-1-5-21-7' } } }
function New-ScheduledTaskAction { param($Execute, $Argument) [pscustomobject]@{ Argument = $Argument } }
function New-ScheduledTaskPrincipal { param($UserId, $LogonType) }
function Register-ScheduledTask { param($TaskName, $Action, $Principal, [switch]$Force) $global:TaskAction = $Action }
function Start-ScheduledTask { param($TaskName) $enc = [regex]::Match($global:TaskAction.Argument, '-EncodedCommand (\S+)').Groups[1].Value; Start-Process pwsh -ArgumentList '-NoProfile', '-NonInteractive', '-EncodedCommand', $enc | Out-Null }
function Get-ScheduledTask { param($TaskName) [pscustomobject]@{ State = 'Ready' } }
function Get-ScheduledTaskInfo { param($TaskName) [pscustomobject]@{ LastRunTime = [datetime]::MinValue; LastTaskResult = 0 } }
function Unregister-ScheduledTask { param($TaskName, [switch]$Confirm) }
`

// TestPluginsWindows runs the Windows pack's plugins through each case
// on PowerShell, the person's task included.
func TestPluginsWindows(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("pwsh"); err != nil || runtime.GOOS == "windows" {
		t.Skip("needs pwsh off Windows")
	}
	r, err := Of(parse(t, strings.Replace(pluginsOnly, "    served: https://served.example.com/generic/\n", "    served: https://served.example.com/generic/\n    windowsBin: "+t.TempDir()+"\n", 1)))
	if err != nil {
		t.Fatal(err)
	}
	o := byName(r)["Toolshed | Everyone (Windows)"]
	dir := t.TempDir()
	for _, f := range []string{"detectionScriptContent", "remediationScriptContent"} {
		os.WriteFile(filepath.Join(dir, f+".ps1"), []byte(windowsPerson+content(t, o, f)), 0o644)
	}
	p, data := newPerson(t), t.TempDir()
	ps := func(f string) (string, error) {
		cmd := exec.Command("pwsh", "-NoProfile", "-File", filepath.Join(dir, f+".ps1"))
		cmd.Dir = t.TempDir()
		cmd.Env = append(os.Environ(), "ProgramData="+data, "TEMP="+t.TempDir(), "PERSON="+p.home)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	detect := func() (string, error) { return ps("detectionScriptContent") }
	fix := func() (string, error) { return ps("remediationScriptContent") }

	for _, run := range []func() (string, error){detect, fix} {
		out, err := run()
		if err == nil || strings.Contains(out, "current") || !strings.Contains(out, "Claude Code is not installed; plugins wait for it: catalog@acme") || !strings.Contains(out, "lacks Claude Code (not installed; plugins wait for it: catalog@acme)") {
			t.Errorf("a machine without Claude Code lacks its plugins and says why: %v %s", err, out)
		}
	}

	p.install(t, "claude.exe")
	p.set("old")
	out, err := fix()
	if err != nil || !strings.Contains(out, "Claude Code updated") || !strings.Contains(out, "plugin catalog@acme installed") {
		t.Errorf("an unknown marketplace on an old Claude Code: %v %s", err, out)
	}
	for _, w := range []string{"plugin marketplace update acme\n" + addAcme + "\nupdate\n", addAcme + "\nplugin install catalog@acme\n"} {
		if !strings.Contains(p.calls(), w) {
			t.Errorf("Claude Code was asked %q, want %q in it", p.calls(), w)
		}
	}
	if out, err := detect(); err != nil || !strings.Contains(out, "Everyone: current") {
		t.Errorf("after it installs, detection finds it: %v %s", err, out)
	}

	p.set("known", "stale")
	out, err = fix()
	if err != nil || !strings.Contains(out, "Claude Code updated") || !strings.Contains(out, "plugin catalog@acme installed") || !strings.Contains(p.calls(), "plugin install catalog@acme\nupdate\nplugin marketplace update acme\nplugin install catalog@acme\n") {
		t.Errorf("a stale marketplace that lacks the plugin updates Claude Code once, then installs: %v %s, asked %q", err, out, p.calls())
	}

	p.set("known", "stale", "stuck")
	out, err = fix()
	if err == nil || !strings.Contains(out, `plugin catalog@acme failed: Claude Code said: Installing... Plugin "catalog" not found in marketplace "acme"`) {
		t.Errorf("one still not found after the update says what Claude Code said: %v %s", err, out)
	}

	p.set("known", "broken")
	out, err = fix()
	said := `Claude Code said: Installing... Failed to install plugin "catalog": access denied`
	if err == nil || !strings.Contains(out, "plugin catalog@acme failed: "+said) || strings.Contains(p.calls(), "\nupdate\n") {
		t.Errorf("a failed install puts Claude Code's words in the remediation's errors, with no update: %v %s, asked %q", err, out, p.calls())
	}
	if out, err := detect(); err == nil || !strings.Contains(out, "lacks catalog@acme ("+said+")") {
		t.Errorf("detection names why it lacks the plugin: %v %s", err, out)
	}
}

// TestPolicyWindows checks the policy's detection says whether the value
// is missing or holds something else.
func TestPolicyWindows(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("pwsh"); err != nil || runtime.GOOS == "windows" {
		t.Skip("needs pwsh off Windows")
	}
	r, err := Of(parse(t, shedText))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "policy.ps1")
	standIn := "function Get-ItemProperty { param($Path, $Name) if ($env:HAVE) { [pscustomobject]@{ Settings = $env:HAVE } } }\nfunction Get-CimInstance { param($ClassName) @() }\n"
	os.WriteFile(path, []byte(standIn+content(t, byName(r)["Toolshed | Claude Code policy (Windows)"], "detectionScriptContent")), 0o644)
	ps := func(have string) string {
		cmd := exec.Command("pwsh", "-NoProfile", "-File", path)
		cmd.Env = append(os.Environ(), "HAVE="+have)
		out, _ := cmd.CombinedOutput()
		return string(out)
	}
	if out := ps(""); !strings.Contains(out, "toolshed: Claude Code policy missing") {
		t.Errorf("no value: %s", out)
	}
	if out := ps("{}"); !strings.Contains(out, "toolshed: Claude Code policy differs: holds 2 characters, wants ") {
		t.Errorf("another value: %s", out)
	}
}
