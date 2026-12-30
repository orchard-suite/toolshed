package intune

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// served is a tool server in a folder: <name>/<version>/ with its files
// and SHA256SUMS.
func served(t *testing.T, files map[string][]byte) *httptest.Server {
	t.Helper()
	root := t.TempDir()
	sums := map[string]string{}
	for p, b := range files {
		path := filepath.Join(root, p)
		os.MkdirAll(filepath.Dir(path), 0o755)
		os.WriteFile(path, b, 0o644)
		sum := sha256.Sum256(b)
		sums[filepath.Dir(p)] += hex.EncodeToString(sum[:]) + "  " + filepath.Base(p) + "\n"
	}
	for dir, s := range sums {
		os.WriteFile(filepath.Join(root, dir, "SHA256SUMS"), []byte(s), 0o644)
	}
	srv := httptest.NewServer(http.FileServer(http.Dir(root)))
	t.Cleanup(srv.Close)
	return srv
}

func skillZip(t *testing.T, body string) []byte {
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	w, _ := z.Create("SKILL.md")
	w.Write([]byte(body))
	z.Close()
	return buf.Bytes()
}

func needUnix(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the macOS scripts run on a Unix shell")
	}
	for _, c := range []string{macBash(), "curl", "unzip"} {
		if _, err := exec.LookPath(c); err != nil {
			t.Skip(c + " is not installed")
		}
	}
	if _, err := exec.LookPath("shasum"); err != nil {
		t.Skip("shasum is not installed")
	}
}

// script renders one pack's macOS script with the served address
// pointed at srv, and writes it to a file.
func script(t *testing.T, text, name, srv string) string {
	t.Helper()
	r, err := Of(parse(t, text))
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range r.Objects {
		if o.Name == name {
			s := strings.ReplaceAll(content(t, o, "scriptContent"), "https://served.example.com/generic", srv)
			path := filepath.Join(t.TempDir(), "script.sh")
			os.WriteFile(path, []byte(s), 0o755)
			return path
		}
	}
	t.Fatalf("no object %q", name)
	return ""
}

func run(t *testing.T, path string, env ...string) string {
	t.Helper()
	cmd := exec.Command(macBash(), path)
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", path, err, out)
	}
	return string(out)
}

func TestToolsScript(t *testing.T) {
	needUnix(t)
	arch := "amd64"
	if runtime.GOARCH == "arm64" {
		arch = "arm64"
	}
	srv := served(t, map[string][]byte{"orders/1.2.0/orders-darwin-" + arch: []byte("#!/bin/sh\necho orders\n")})
	bin, state := t.TempDir(), t.TempDir()
	text := strings.Replace(shedText, "    tools: [orders, drafts]\n", "    tools: [orders]\n", 1)
	text = strings.Replace(text, "    served: https://served.example.com/generic/\n", "    served: https://served.example.com/generic/\n    macBin: "+bin+"\n", 1)
	path := script(t, text, "Toolshed | Platform's tools | command lines (macOS)", srv.URL)
	if runtime.GOOS != "darwin" {
		t.Skip("uname -m names the Mac's architecture only on a Mac")
	}

	if out := run(t, path, "TOOLSHED_STATE="+state); !strings.Contains(out, "orders 1.2.0 installed") {
		t.Fatalf("first run: %s", out)
	}
	if b, _ := os.ReadFile(filepath.Join(bin, "orders")); string(b) != "#!/bin/sh\necho orders\n" {
		t.Errorf("installed %q", b)
	}
	if out := run(t, path, "TOOLSHED_STATE="+state); !strings.Contains(out, "orders 1.2.0 current") {
		t.Errorf("a second run leaves it: %s", out)
	}

	// The pack drops it: the next run removes it.
	os.WriteFile(filepath.Join(bin, "kept"), []byte("x"), 0o755)
	b, _ := os.ReadFile(path)
	if !bytes.Contains(b, []byte("TOOLS=('orders=1.2.0')")) {
		t.Fatal("the script does not list orders as expected")
	}
	os.WriteFile(path, bytes.Replace(b, []byte("TOOLS=('orders=1.2.0')"), []byte("TOOLS=()"), 1), 0o755)
	if out := run(t, path, "TOOLSHED_STATE="+state); !strings.Contains(out, "orders removed") {
		t.Errorf("a dropped tool goes: %s", out)
	}
	if _, err := os.Stat(filepath.Join(bin, "orders")); !os.IsNotExist(err) {
		t.Error("orders is still there")
	}
	if _, err := os.Stat(filepath.Join(bin, "kept")); err != nil {
		t.Error("a file the pack never put there stays")
	}
}

func TestAgentScript(t *testing.T) {
	t.Parallel()
	needUnix(t)
	srv := served(t, map[string][]byte{"recap/3.1.0/recap.zip": skillZip(t, "# recap 3.1.0\n")})
	home := t.TempDir()
	// A stand-in for Claude Code that logs what it was asked.
	os.MkdirAll(filepath.Join(home, ".local", "bin"), 0o755)
	os.WriteFile(filepath.Join(home, ".local", "bin", "claude"), []byte("#!/bin/sh\necho \"$@\" >> \"$HOME/claude.log\"\n"), 0o755)
	// A skill of the same name the person made, and one this pack
	// placed earlier and has since dropped.
	os.MkdirAll(filepath.Join(home, ".claude", "skills", "recap"), 0o755)
	os.WriteFile(filepath.Join(home, ".claude", "skills", "recap", "SKILL.md"), []byte("mine"), 0o644)
	os.MkdirAll(filepath.Join(home, ".claude", "skills", "old"), 0o755)
	os.WriteFile(filepath.Join(home, ".claude", "skills", "old", ".toolshed"), []byte("pack=Everyone version=1\n"), 0o644)
	os.MkdirAll(filepath.Join(home, ".claude", "skills", "other"), 0o755)
	os.WriteFile(filepath.Join(home, ".claude", "skills", "other", ".toolshed"), []byte("pack=Another version=1\n"), 0o644)

	path := script(t, shedText, "Toolshed | Everyone | plugins and skills (macOS)", srv.URL)
	out := run(t, path, "HOME="+home)
	for _, w := range []string{"plugin catalog@acme installed", "skill recap 3.1.0 installed", "skill old removed"} {
		if !strings.Contains(out, w) {
			t.Errorf("first run lacks %q:\n%s", w, out)
		}
	}
	log, _ := os.ReadFile(filepath.Join(home, "claude.log"))
	if !strings.Contains(string(log), "plugin marketplace update acme") || !strings.Contains(string(log), "plugin install catalog@acme") {
		t.Errorf("Claude Code was asked %q", log)
	}
	if b, _ := os.ReadFile(filepath.Join(home, ".claude", "skills", "recap", "SKILL.md")); string(b) != "# recap 3.1.0\n" {
		t.Errorf("recap holds %q", b)
	}
	kept, _ := filepath.Glob(filepath.Join(home, ".claude", "skills-replaced", "recap-*", "SKILL.md"))
	if len(kept) != 1 {
		t.Error("the person's own recap is kept aside, not lost")
	}
	if _, err := os.Stat(filepath.Join(home, ".claude", "skills", "other")); err != nil {
		t.Error("a skill another pack placed stays")
	}

	// Claude Code now lists the plugin: the next run changes nothing.
	os.MkdirAll(filepath.Join(home, ".claude", "plugins"), 0o755)
	os.WriteFile(filepath.Join(home, ".claude", "plugins", "installed_plugins.json"), []byte(`{"plugins":{"catalog@acme":[]}}`), 0o644)
	out = run(t, path, "HOME="+home)
	if !strings.Contains(out, "plugin catalog@acme current") || !strings.Contains(out, "skill recap 3.1.0 current") {
		t.Errorf("second run: %s", out)
	}
}
