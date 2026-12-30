package intune

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// macBash is the bash the scripts run on: a Mac's own /bin/bash, which is
// bash 3.2, where there is one.
func macBash() string {
	if _, err := os.Stat("/bin/bash"); err == nil {
		return "/bin/bash"
	}
	return "bash"
}

// TestEmptyLists runs each macOS script with nothing in its lists: the
// Mac's bash 3.2 treats an empty array as unset under set -u.
func TestEmptyLists(t *testing.T) {
	needUnix(t)
	srv := served(t, map[string][]byte{"recap/3.1.0/recap.zip": skillZip(t, "# recap\n")})
	home, bin, state := t.TempDir(), t.TempDir(), t.TempDir()
	os.MkdirAll(filepath.Join(home, ".local", "bin"), 0o755)
	os.WriteFile(filepath.Join(home, ".local", "bin", "claude"), []byte("#!/bin/sh\n"), 0o755)
	text := strings.Replace(shedText, "    tools: [catalog, recap, Claude, search]\n", "    tools: [catalog, Claude, search]\n", 1)
	text = strings.Replace(text, "    tools: [orders, drafts]\n", "    tools: [recap]\n", 1)
	text = strings.Replace(text, "    served: https://served.example.com/generic/\n", "    served: https://served.example.com/generic/\n    macBin: "+bin+"\n", 1)
	r, err := Of(parse(t, text))
	if err != nil {
		t.Fatal(err)
	}
	ran := 0
	for _, o := range r.Objects {
		if o.Collection != ShellScripts {
			continue
		}
		run(t, script(t, text, o.Name, srv.URL), "HOME="+home, "TOOLSHED_STATE="+state)
		ran++
	}
	if ran != 2 {
		t.Errorf("want a pack with no skills and one with no plugins, ran %d scripts", ran)
	}
}

var (
	psVar           = regexp.MustCompile(`\$([A-Za-z_][A-Za-z0-9_]*)\b`)
	positionalWrite = regexp.MustCompile(`Set-Content(\s+-NoNewline)?\s+[^-\s]\S*`)
)

// caseClash names two variables in a script whose names differ only in
// case, or is empty.
func caseClash(script string) string {
	seen := map[string]string{}
	for _, m := range psVar.FindAllStringSubmatch(script, -1) {
		k := strings.ToLower(m[1])
		if was, ok := seen[k]; ok && was != m[1] {
			return "$" + was + " and $" + m[1]
		}
		seen[k] = m[1]
	}
	return ""
}

func TestCaseClash(t *testing.T) {
	if c := caseClash("$Skills = @()\n$skills = 'x'"); c == "" {
		t.Error("a list and a folder of one name must clash")
	}
	if c := caseClash("$Skills = @()\nforeach ($s in $Skills) {}"); c != "" {
		t.Errorf("one name, one spelling, got %q", c)
	}
}

// TestServiceScript runs a command line that is a service through its
// life on a Mac: started with its settings, started again when they
// change, left alone when nothing does, stopped when the shed drops the
// service, and stopped before it goes.
func TestServiceScript(t *testing.T) {
	t.Parallel()
	needUnix(t)
	if runtime.GOOS != "darwin" {
		t.Skip("uname -m names the Mac's architecture only on a Mac")
	}
	arch := "amd64"
	if runtime.GOARCH == "arm64" {
		arch = "arm64"
	}
	srv := served(t, map[string][]byte{"orders/1.2.0/orders-darwin-" + arch: []byte("#!/bin/sh\necho \"$@\" >> \"$LOG\"\necho \"$@\"\n[ -z \"$REFUSE\" ] || { echo \"a-user: not running: $REFUSE\"; exit 1; }\n")})
	bin, state, settings, dir := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	log := filepath.Join(dir, "orders.log")
	env := []string{"TOOLSHED_STATE=" + state, "TOOLSHED_SETTINGS=" + settings, "LOG=" + log}
	base := strings.Replace(shedText, "    tools: [orders, drafts]\n", "    tools: [orders]\n", 1)
	base = strings.Replace(base, "    served: https://served.example.com/generic/\n", "    served: https://served.example.com/generic/\n    macBin: "+bin+"\n", 1)
	with := func(service string) string {
		return strings.Replace(base, "version: 1.2.0}", "version: 1.2.0, service: "+service+"}", 1)
	}
	name := "Toolshed | Platform's tools | command lines (macOS)"
	calls := func() string { b, _ := os.ReadFile(log); return string(b) }
	conf := filepath.Join(settings, "orders", "orders.yaml")

	out := run(t, script(t, with("{settings: {readers: {orders: {address: https://a.example.com}}}}"), name, srv.URL), env...)
	if !strings.Contains(out, "orders runs for every person") || calls() != "install --all-users\n" {
		t.Fatalf("first run: %s, asked %q", out, calls())
	}
	if b, _ := os.ReadFile(conf); !strings.Contains(string(b), "address: https://a.example.com") {
		t.Errorf("settings %q", b)
	}
	// Nothing changed: install runs again all the same, so a session that
	// lost the service gets it back, and what it says is the output.
	out = run(t, script(t, with("{settings: {readers: {orders: {address: https://a.example.com}}}}"), name, srv.URL), env...)
	if calls() != "install --all-users\ninstall --all-users\n" || !strings.Contains(out, "orders: install --all-users") {
		t.Errorf("a quiet run must install again and show its words: %s, asked %q", out, calls())
	}
	// An install that fails says why, and the run fails.
	refused := exec.Command(macBash(), script(t, with("{settings: {readers: {orders: {address: https://a.example.com}}}}"), name, srv.URL))
	refused.Env = append(append(os.Environ(), env...), "REFUSE=launchd dropped it")
	b, err := refused.CombinedOutput()
	if err == nil || !strings.Contains(string(b), "orders failed to start") || !strings.Contains(string(b), "orders: a-user: not running: launchd dropped it") {
		t.Errorf("a refused install must fail with its reason: %v: %s", err, b)
	}
	run(t, script(t, with("{settings: {readers: {orders: {address: https://b.example.com}}}}"), name, srv.URL), env...)
	if b, _ := os.ReadFile(conf); !strings.Contains(string(b), "b.example.com") || strings.Count(calls(), "install --all-users") != 4 {
		t.Errorf("new settings start it again: %q, asked %q", b, calls())
	}
	out = run(t, script(t, base, name, srv.URL), env...)
	if !strings.Contains(out, "no longer runs for every person") || !strings.HasSuffix(calls(), "uninstall --all-users\n") {
		t.Errorf("a dropped service stops: %s, asked %q", out, calls())
	}
	if _, err := os.Stat(conf); !os.IsNotExist(err) {
		t.Error("its settings go with it")
	}
	run(t, script(t, with("{settings: {x: 1}}"), name, srv.URL), env...)
	path := script(t, with("{settings: {x: 1}}"), name, srv.URL)
	b, _ = os.ReadFile(path)
	os.WriteFile(path, bytes.Replace(b, []byte("TOOLS=('orders=1.2.0')"), []byte("TOOLS=()"), 1), 0o755)
	out = run(t, path, env...)
	if !strings.Contains(out, "orders removed") || !strings.HasSuffix(calls(), "uninstall --all-users\n") {
		t.Errorf("a dropped tool stops first: %s, asked %q", out, calls())
	}
}

// TestServiceWindows runs the Windows pack script on PowerShell where
// it is installed, with stand-ins for a Windows-only call and for a copy
// that keeps a program runnable, through
// a service's start, a quiet second run, and its stop.
func TestServiceWindows(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("pwsh"); err != nil || runtime.GOOS == "windows" {
		t.Skip("needs pwsh off Windows")
	}
	srv := served(t, map[string][]byte{"orders/1.2.0/orders-windows-amd64.exe": []byte("#!/bin/sh\necho \"$@\" >> \"$LOG\"\n")})
	bin, data, tmp, dir := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	log := filepath.Join(dir, "orders.log")
	base := strings.Replace(shedText, "    tools: [orders, drafts]\n", "    tools: [orders]\n", 1)
	base = strings.Replace(base, "    served: https://served.example.com/generic/\n", "    served: https://served.example.com/generic/\n    windowsBin: "+bin+"\n", 1)
	with := strings.Replace(base, "version: 1.2.0}", "version: 1.2.0, service: {settings: {x: 1}}}", 1)
	calls := func() string { b, _ := os.ReadFile(log); return string(b) }
	ps := func(text string) string {
		t.Helper()
		r, err := Of(parse(t, text))
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range r.Objects {
			if o.Name != "Toolshed | Platform's tools (Windows)" {
				continue
			}
			s := strings.ReplaceAll(content(t, o, "remediationScriptContent"), "https://served.example.com/generic", srv.URL)
			path := filepath.Join(t.TempDir(), "pack.ps1")
			os.WriteFile(path, []byte(windowsStandIns+s), 0o644)
			cmd := exec.Command("pwsh", "-NoProfile", "-File", path)
			cmd.Env = append(os.Environ(), "ProgramData="+data, "TEMP="+tmp, "LOG="+log)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			return string(out)
		}
		t.Fatal("no Windows pack")
		return ""
	}
	out := ps(with)
	conf := filepath.Join(data, "orders", "orders.yaml")
	if b, _ := os.ReadFile(conf); string(b) != "x: 1\n" || !strings.Contains(out, "orders runs for every person") || calls() != "install --all-users\n" {
		t.Fatalf("first run: %s, settings %q, asked %q", out, b, calls())
	}
	if out := ps(with); strings.Contains(out, "runs for every person") || calls() != "install --all-users\n" {
		t.Errorf("nothing changed, yet: %s, asked %q", out, calls())
	}
	if out := ps(base); !strings.Contains(out, "no longer runs") || !strings.HasSuffix(calls(), "uninstall --all-users\n") {
		t.Errorf("a dropped service stops: %s, asked %q", out, calls())
	}
	if _, err := os.Stat(conf); !os.IsNotExist(err) {
		t.Error("its settings go with it")
	}
}

// windowsStandIns stand in for what only Windows has: the signed-in
// person, a copy that leaves a program runnable, and the processes that
// run: one line each in the file $env:PROCS, empty when it is unset, as
// "<id>\t<program>\t<started, UTC>\t<file it runs from>". Windows keeps
// reporting a program under the name it started from, so a rename moves
// only the last field. A process ended is written to "$env:PROCS.stopped".
const windowsStandIns = `function Get-CimInstance { param($ClassName)
  if ($ClassName -ne 'Win32_Process') { return [pscustomobject]@{ UserName = $null } }
  foreach ($l in (Get-Procs)) {
    $f = $l -split "` + "`" + `t"
    [pscustomobject]@{ ProcessId = [int]$f[0]; ExecutablePath = $f[1]; CreationDate = [datetime]::Parse($f[2], [cultureinfo]::InvariantCulture, 'AdjustToUniversal,AssumeUniversal') }
  }
}
function Get-Procs { if ($env:PROCS -and (Test-Path $env:PROCS)) { [IO.File]::ReadAllLines($env:PROCS) } }
function Stop-Process { [CmdletBinding()] param([switch]$Force, $Id)
  [IO.File]::WriteAllLines($env:PROCS, [string[]]@(Get-Procs | Where-Object { ($_ -split "` + "`" + `t")[0] -ne "$Id" }))
  Add-Content "$env:PROCS.stopped" "$Id"
}
function Copy-Item { param([switch]$Force, $Path, $Destination) Microsoft.PowerShell.Management\Copy-Item -Force:$Force $Path $Destination; chmod +x $Destination }
`

// TestServiceUpdateMac puts a new build of a service in place on a Mac
// and starts it again on that build: install writes a new file, so the
// copy that runs is never written over.
func TestServiceUpdateMac(t *testing.T) {
	t.Parallel()
	needUnix(t)
	if runtime.GOOS != "darwin" {
		t.Skip("uname -m names the Mac's architecture only on a Mac")
	}
	arch := "amd64"
	if runtime.GOARCH == "arm64" {
		arch = "arm64"
	}
	build := func(v string) []byte { return []byte("#!/bin/sh\necho \"" + v + " $@\" >> \"$LOG\"\n") }
	srv := served(t, map[string][]byte{
		"orders/1.2.0/orders-darwin-" + arch: build("1.2.0"),
		"orders/1.3.0/orders-darwin-" + arch: build("1.3.0"),
	})
	bin, state, settings, dir := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	log := filepath.Join(dir, "orders.log")
	env := []string{"TOOLSHED_STATE=" + state, "TOOLSHED_SETTINGS=" + settings, "LOG=" + log}
	base := strings.Replace(shedText, "    tools: [orders, drafts]\n", "    tools: [orders]\n", 1)
	base = strings.Replace(base, "    served: https://served.example.com/generic/\n", "    served: https://served.example.com/generic/\n    macBin: "+bin+"\n", 1)
	at := func(v string) string {
		return strings.Replace(base, "version: 1.2.0}", "version: "+v+", service: {settings: {x: 1}}}", 1)
	}
	name := "Toolshed | Platform's tools | command lines (macOS)"
	run(t, script(t, at("1.2.0"), name, srv.URL), env...)
	before, _ := os.Stat(filepath.Join(bin, "orders"))
	run(t, script(t, at("1.3.0"), name, srv.URL), env...)
	after, _ := os.Stat(filepath.Join(bin, "orders"))
	if b, _ := os.ReadFile(log); string(b) != "1.2.0 install --all-users\n1.3.0 install --all-users\n" {
		t.Errorf("the service starts again on the new build: %q", b)
	}
	if os.SameFile(before, after) {
		t.Error("the new build is a new file, so the one that runs is not written over")
	}
}
