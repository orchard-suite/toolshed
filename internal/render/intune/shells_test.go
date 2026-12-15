package intune

import (
	"os"
	"path/filepath"
	"regexp"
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

var psVar = regexp.MustCompile(`\$([A-Za-z_][A-Za-z0-9_]*)\b`)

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
