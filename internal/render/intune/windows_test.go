package intune

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// windowsLocks stands in for Windows refusing to write over a program
// while it runs: every command line here runs, as a service would. A
// program that runs from a file holds it against delete, and a rename
// renames the program of every process that runs it.
const windowsLocks = `function Copy-Item { param([switch]$Force, $Path, $Destination)
  if (Test-Path -LiteralPath $Destination) { throw "The process cannot access the file '$Destination' because it is being used by another process." }
  Microsoft.PowerShell.Management\Copy-Item -Force:$Force $Path $Destination; chmod +x $Destination }
function Held { @(Get-Procs | ForEach-Object { ($_ -split "` + "`" + `t", 2)[1] }) }
function Remove-Item { [CmdletBinding()] param([switch]$Force, [switch]$Recurse, [Parameter(Position = 0)]$Path)
  foreach ($x in @($Path)) { if ((Held) -contains $x) { Write-Error "The process cannot access the file '$x' because it is being used by another process."; return } }
  Microsoft.PowerShell.Management\Remove-Item -Force:$Force -Recurse:$Recurse -Path $Path }
function Move-Item { param([switch]$Force, $LiteralPath, $Destination)
  Microsoft.PowerShell.Management\Move-Item -Force:$Force -LiteralPath $LiteralPath -Destination $Destination
  if (Get-Procs) { [IO.File]::WriteAllLines($env:PROCS, [string[]]@(Get-Procs | ForEach-Object { $_.Replace("` + "`" + `t$LiteralPath", "` + "`" + `t$Destination") })) } }
`

// windowsPack runs the Windows pack's remediation on PowerShell with
// Windows' stand-ins, and answers what it wrote to each stream.
func windowsPack(t *testing.T, text, served string, env ...string) (stdout, stderr string, code int) {
	t.Helper()
	return windowsScript(t, "remediationScriptContent", text, served, env...)
}

// windowsScript runs one of the Windows pack's scripts, detection or
// remediation, as windowsPack does.
func windowsScript(t *testing.T, field, text, served string, env ...string) (stdout, stderr string, code int) {
	t.Helper()
	r, err := Of(parse(t, text))
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range r.Objects {
		if o.Name != "Toolshed | Platform's tools (Windows)" {
			continue
		}
		s := strings.ReplaceAll(content(t, o, field), "https://served.example.com/generic", served)
		path := filepath.Join(t.TempDir(), "pack.ps1")
		os.WriteFile(path, []byte(windowsStandIns+windowsLocks+s), 0o644)
		cmd := exec.Command("pwsh", "-NoProfile", "-File", path)
		cmd.Env = append(os.Environ(), env...)
		var out, errs bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errs
		err := cmd.Run()
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			code = exit.ExitCode()
		} else if err != nil {
			t.Fatal(err)
		}
		return out.String(), errs.String(), code
	}
	t.Fatal("no Windows pack")
	return "", "", 0
}

// TestWindowsUpdatesARunningService moves a new build in over a service
// that runs, starts it again on that build, and leaves nothing aside.
// A failure reaches stderr with its reason, where Intune keeps it.
func TestWindowsUpdatesARunningService(t *testing.T) {
	if _, err := exec.LookPath("pwsh"); err != nil || runtime.GOOS == "windows" {
		t.Skip("needs pwsh off Windows")
	}
	build := func(v string) []byte { return []byte("#!/bin/sh\necho \"" + v + " $@\" >> \"$LOG\"\n") }
	srv := served(t, map[string][]byte{
		"orders/1.2.0/orders-windows-amd64.exe": build("1.2.0"),
		"orders/1.3.0/orders-windows-amd64.exe": build("1.3.0"),
	})
	bin, data, tmp, dir := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	log, procs := filepath.Join(dir, "orders.log"), filepath.Join(dir, "procs")
	env := []string{"ProgramData=" + data, "TEMP=" + tmp, "LOG=" + log, "PROCS=" + procs}
	base := strings.Replace(shedText, "    tools: [orders, drafts]\n", "    tools: [orders]\n", 1)
	base = strings.Replace(base, "    served: https://served.example.com/generic/\n", "    served: https://served.example.com/generic/\n    windowsBin: "+bin+"\n", 1)
	at := func(v string) string {
		return strings.Replace(base, "version: 1.2.0}", "version: "+v+", service: {settings: {x: 1}}}", 1)
	}
	calls := func() string { b, _ := os.ReadFile(log); return string(b) }

	if out, errs, code := windowsPack(t, at("1.2.0"), srv.URL, env...); code != 0 || calls() != "1.2.0 install --all-users\n" {
		t.Fatalf("first run: %d %s %s, asked %q", code, out, errs, calls())
	}
	os.WriteFile(procs, []byte("101\t"+filepath.Join(bin, "orders.exe")+"\n"), 0o644)
	out, errs, code := windowsPack(t, at("1.3.0"), srv.URL, env...)
	if code != 0 || errs != "" || !strings.Contains(out, "orders 1.3.0 installed") {
		t.Fatalf("update: %d %s %s", code, out, errs)
	}
	if got, _ := os.ReadFile(filepath.Join(bin, "orders.exe")); !bytes.Equal(got, build("1.3.0")) {
		t.Errorf("the new build is in place: %q", got)
	}
	if !strings.HasSuffix(calls(), "1.3.0 install --all-users\n") {
		t.Errorf("the service starts again on the new build: %q", calls())
	}
	if stopped, _ := os.ReadFile(procs + ".stopped"); string(stopped) != "101\n" {
		t.Errorf("the old build's run ends: stopped %q", stopped)
	}
	if aside, _ := filepath.Glob(filepath.Join(bin, ".orders.*.old")); len(aside) != 0 {
		t.Errorf("the old build is cleared once it stops: %v", aside)
	}
	if mark, _ := os.ReadFile(filepath.Join(data, "Toolshed", "packs", "Platform's tools", "orders")); string(mark) != "1.3.0 service" {
		t.Errorf("mark %q", mark)
	}

	out, errs, code = windowsPack(t, at("1.4.0"), srv.URL, env...)
	if code != 1 || !strings.Contains(errs, "orders 1.4.0 failed: ") || !strings.Contains(errs, "404") {
		t.Errorf("a failure reaches stderr with its reason: %d\nout: %s\nerr: %s", code, out, errs)
	}
	if got, _ := os.ReadFile(filepath.Join(bin, "orders.exe")); !bytes.Equal(got, build("1.3.0")) {
		t.Errorf("a build that cannot be fetched leaves the one that runs: %q", got)
	}
}

// TestWindowsEndsOldBuildsLeftRunning starts from a machine that holds
// the build the shed admits, with two older builds still running from
// the copies an earlier script set aside. Detection finds them; the
// fix ends their runs, and only theirs, and deletes the copies.
func TestWindowsEndsOldBuildsLeftRunning(t *testing.T) {
	if _, err := exec.LookPath("pwsh"); err != nil || runtime.GOOS == "windows" {
		t.Skip("needs pwsh off Windows")
	}
	srv := served(t, map[string][]byte{"orders/1.3.0/orders-windows-amd64.exe": []byte("#!/bin/sh\n")})
	bin, data, tmp, dir, other := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	procs := filepath.Join(dir, "procs")
	env := []string{"ProgramData=" + data, "TEMP=" + tmp, "PROCS=" + procs}
	text := strings.Replace(shedText, "    tools: [orders, drafts]\n", "    tools: [orders]\n", 1)
	text = strings.Replace(text, "    served: https://served.example.com/generic/\n", "    served: https://served.example.com/generic/\n    windowsBin: "+bin+"\n", 1)
	text = strings.Replace(text, "version: 1.2.0}", "version: 1.3.0, service: {settings: {x: 1}}}", 1)
	if out, errs, code := windowsPack(t, text, srv.URL, env...); code != 0 {
		t.Fatalf("first run: %d %s %s", code, out, errs)
	}

	var table strings.Builder
	for i, f := range []string{"orders.exe", ".orders.0a.old", ".orders.0b.old", ".ordersx.0c.old"} {
		path := filepath.Join(bin, f)
		if i > 0 {
			os.WriteFile(path, []byte("old"), 0o755)
		}
		table.WriteString(strconv.Itoa(101+i) + "\t" + path + "\n")
	}
	table.WriteString("105\t" + filepath.Join(other, ".orders.0d.old") + "\n")
	os.WriteFile(procs, []byte(table.String()), 0o644)

	out, _, code := windowsScript(t, "detectionScriptContent", text, srv.URL, env...)
	if code != 1 || !strings.Contains(out, "lacks orders old copies (2)") {
		t.Fatalf("detection finds the old builds: %d %s", code, out)
	}
	out, errs, code := windowsPack(t, text, srv.URL, env...)
	if code != 0 || errs != "" {
		t.Fatalf("fix: %d %s %s", code, out, errs)
	}
	if stopped, _ := os.ReadFile(procs + ".stopped"); string(stopped) != "102\n103\n" {
		t.Errorf("only the old builds' runs end: stopped %q", stopped)
	}
	if aside, _ := filepath.Glob(filepath.Join(bin, ".orders.*.old")); len(aside) != 0 {
		t.Errorf("their copies go: %v", aside)
	}
	if _, err := os.Stat(filepath.Join(bin, ".ordersx.0c.old")); err != nil {
		t.Errorf("another tool's copy stays: %v", err)
	}
	// Off Windows the machine's PATH cannot be set, so detection still
	// lacks it, and only it.
	if out, _, _ := windowsScript(t, "detectionScriptContent", text, srv.URL, env...); !strings.Contains(out, "lacks PATH\n") {
		t.Errorf("then the machine lacks nothing else: %s", out)
	}
}
