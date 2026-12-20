package shed

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const pinnedShed = `version: 1
pins: pins.yaml
marketplaces:
  - {name: kit, source: github:example/kit}
tools:
  - {name: atlas, kind: plugin, marketplace: kit, source: github.com/example/atlas}
  - {name: brief, kind: skill, source: github.com/example/skills}
  - {name: cobalt, kind: cli, source: github.com/example/cobalt, version: 1.0.0}
packs:
  - {name: everyone, targets: [session], tools: [atlas, brief, cobalt], rings: [{name: all}]}
`

func writeShed(t *testing.T, shed, pins string) string {
	t.Helper()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "shed.yaml"), []byte(shed), 0o644)
	if pins != "" {
		os.WriteFile(filepath.Join(dir, "pins.yaml"), []byte(pins), 0o644)
	}
	return filepath.Join(dir, "shed.yaml")
}

func TestPinsSetEachToolsVersion(t *testing.T) {
	path := writeShed(t, pinnedShed, `version: 1
pins:
  plugin/atlas: {version: 2.1.0}
  skill/brief: {digest: "sha256:ab"}
  cli/cobalt: {version: 1.2.0}
  plugin/gone: {version: 9.9.9}
`)
	s, files, err := ParseFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 || filepath.Base(files[1]) != "pins.yaml" {
		t.Errorf("files read: %v", files)
	}
	got := map[string]string{}
	for _, tl := range s.Tools {
		got[tl.ID()] = tl.Version + tl.Digest
	}
	want := map[string]string{"plugin/atlas": "2.1.0", "skill/brief": "sha256:ab", "cli/cobalt": "1.2.0"}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: %q, want %q", k, got[k], v)
		}
	}
}

func TestAMovedPinIsANewShed(t *testing.T) {
	pins := "version: 1\npins:\n  plugin/atlas: {version: 2.1.0}\n  skill/brief: {digest: \"sha256:ab\"}\n"
	a, _, err := ParseFile(writeShed(t, pinnedShed, pins))
	if err != nil {
		t.Fatal(err)
	}
	b, _, err := ParseFile(writeShed(t, pinnedShed, strings.Replace(pins, "2.1.0", "2.2.0", 1)))
	if err != nil {
		t.Fatal(err)
	}
	if a.Digest == b.Digest {
		t.Error("a moved pin must change the shed's digest")
	}
}

func TestAShedWithNoPinsKeepsItsDigest(t *testing.T) {
	b := []byte("version: 1\ntools:\n  - {name: cobalt, kind: cli, source: x, version: 1.0.0}\n")
	s, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	if s.Digest != "sha256:"+sha(b) {
		t.Errorf("digest %s", s.Digest)
	}
}

func TestPinsAreRefused(t *testing.T) {
	cases := map[string]struct{ shed, pins, want string }{
		"missing file":       {pinnedShed, "", "pins"},
		"an unpinned tool":   {pinnedShed, "version: 1\npins:\n  plugin/atlas: {version: 2.1.0}\n", "a tool names its version"},
		"both":               {pinnedShed, "version: 1\npins:\n  plugin/atlas: {version: 2.1.0, digest: \"sha256:ab\"}\n  skill/brief: {digest: \"sha256:ab\"}\n", "not both"},
		"neither":            {pinnedShed, "version: 1\npins:\n  plugin/atlas: {}\n  skill/brief: {digest: \"sha256:ab\"}\n", "not both"},
		"a bad version":      {pinnedShed, "version: 2\n", "version must be 1"},
		"an unknown field":   {pinnedShed, "version: 1\nextra: 1\n", "extra"},
		"a path, not a name": {strings.Replace(pinnedShed, "pins: pins.yaml", "pins: ../pins.yaml", 1), "version: 1\n", "beside the shed"},
	}
	for name, c := range cases {
		_, _, err := ParseFile(writeShed(t, c.shed, c.pins))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
	if _, err := Parse([]byte(pinnedShed)); err == nil || !strings.Contains(err.Error(), "read from a file") {
		t.Errorf("Parse of a shed with pins: %v", err)
	}
}

func sha(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
