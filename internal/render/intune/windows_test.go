package intune

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// windowsLocks stands in for Windows refusing to write over a program
// while it runs: every command line here runs, as a service would.
const windowsLocks = `function Copy-Item { param([switch]$Force, $Path, $Destination)
  if (Test-Path -LiteralPath $Destination) { throw "The process cannot access the file '$Destination' because it is being used by another process." }
  Microsoft.PowerShell.Management\Copy-Item -Force:$Force $Path $Destination; chmod +x $Destination }
`

// windowsPack runs the Windows pack's remediation on PowerShell with
// Windows' stand-ins, and answers what it wrote to each stream.
func windowsPack(t *testing.T, text, served string, env ...string) (stdout, stderr string, code int) {
	t.Helper()
	r, err := Of(parse(t, text))
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range r.Objects {
		if o.Name != "Toolshed | Platform's tools (Windows)" {
			continue
		}
		s := strings.ReplaceAll(content(t, o, "remediationScriptContent"), "https://served.example.com/generic", served)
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
	log := filepath.Join(dir, "orders.log")
	env := []string{"ProgramData=" + data, "TEMP=" + tmp, "LOG=" + log}
	base := strings.Replace(shedText, "    tools: [orders, drafts]\n", "    tools: [orders]\n", 1)
	base = strings.Replace(base, "    served: https://served.example.com/generic/\n", "    served: https://served.example.com/generic/\n    windowsBin: "+bin+"\n", 1)
	at := func(v string) string {
		return strings.Replace(base, "version: 1.2.0}", "version: "+v+", service: {settings: {x: 1}}}", 1)
	}
	calls := func() string { b, _ := os.ReadFile(log); return string(b) }

	if out, errs, code := windowsPack(t, at("1.2.0"), srv.URL, env...); code != 0 || calls() != "1.2.0 install --all-users\n" {
		t.Fatalf("first run: %d %s %s, asked %q", code, out, errs, calls())
	}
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
