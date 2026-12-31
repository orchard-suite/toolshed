package intune

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

const (
	pilotWindows = "Toolshed | Claude Code policy | pilot (Windows)"
	baseWindows  = "Toolshed | Claude Code policy (Windows)"
	detects      = "detectionScriptContent"
	fixes        = "remediationScriptContent"
	mine         = "model = \"mine\"\n"
)

// tuned is ringsText whose Codex config also holds a setting that
// requirements.toml does not take.
var tuned = strings.Replace(ringsText, "          model_provider: broker\n", "          model_provider: broker\n          model_reasoning_effort: high\n", 1)

// codexMachine is a Windows machine's folders, and the policies run on it.
type codexMachine struct {
	t    *testing.T
	dir  string
	objs map[string]Object
	env  []string
}

func newCodexMachine(t *testing.T, text string) *codexMachine {
	t.Helper()
	t.Parallel()
	if _, err := exec.LookPath("pwsh"); err != nil || runtime.GOOS == "windows" {
		t.Skip("needs pwsh off Windows")
	}
	m := &codexMachine{t: t, dir: t.TempDir()}
	m.takes(text)
	for _, h := range []string{"home_a", "home_b", "home_s"} {
		os.MkdirAll(filepath.Join(m.dir, h), 0o755)
	}
	return m
}

func (m *codexMachine) takes(text string) { m.objs = byName(ringed(m.t, text)) }

func (m *codexMachine) run(object, field string) (string, int) {
	m.t.Helper()
	path := filepath.Join(m.dir, "policy.ps1")
	os.WriteFile(path, []byte(policyStandIns+content(m.t, m.objs[object], field)), 0o644)
	cmd := exec.Command("pwsh", "-NoProfile", "-File", path)
	cmd.Env = append(append(os.Environ(), "REG="+filepath.Join(m.dir, "policy"), "ProgramData="+m.dir,
		"HOME_A="+filepath.Join(m.dir, "home_a"), "HOME_B="+filepath.Join(m.dir, "home_b"), "HOME_S="+filepath.Join(m.dir, "home_s")), m.env...)
	out, err := cmd.CombinedOutput()
	if exit, ok := err.(*exec.ExitError); ok {
		return string(out), exit.ExitCode()
	} else if err != nil {
		m.t.Fatal(err)
	}
	return string(out), 0
}

// says holds one run to its exit code and to what it reports.
func (m *codexMachine) says(object, field string, code int, words ...string) {
	m.t.Helper()
	out, got := m.run(object, field)
	if got != code {
		m.t.Fatalf("%s of %s exits %d, want %d: %s", field, object, got, code, out)
	}
	for _, w := range words {
		if !strings.Contains(out, w) {
			m.t.Errorf("%s of %s does not say %q: %s", field, object, w, out)
		}
	}
}

func (m *codexMachine) machineFile(name string) string {
	return filepath.Join(m.dir, "OpenAI", "Codex", name)
}

func (m *codexMachine) oldFile(home string) string {
	return filepath.Join(m.dir, home, ".codex", "managed_config.toml")
}

func (m *codexMachine) puts(path, text string) {
	os.MkdirAll(filepath.Dir(path), 0o755)
	os.WriteFile(path, []byte(text), 0o644)
}

func (m *codexMachine) holds(path, want string) {
	m.t.Helper()
	if b, err := os.ReadFile(path); err != nil || string(b) != want {
		m.t.Errorf("%s holds %q (%v), want %q", path, b, err, want)
	}
}

func (m *codexMachine) gone(paths ...string) {
	m.t.Helper()
	for _, p := range paths {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			m.t.Errorf("%s is still there (%v)", p, err)
		}
	}
}

func TestWindowsPolicyKeepsCodex(t *testing.T) {
	m := newCodexMachine(t, tuned)
	required, defaults := m.machineFile("requirements.toml"), m.machineFile("config.toml")
	m.puts(m.oldFile("home_a"), "# Written by Toolshed from the estate's shed file. A change made here is replaced.\nmodel = \"old\"\n")
	m.puts(m.oldFile("home_b"), mine)

	m.says(pilotWindows, detects, 1, "Codex config for home_a no longer wanted", "Codex requirements.toml missing", "Codex config.toml missing")
	m.gone(required, defaults)
	m.says(pilotWindows, fixes, 0)
	m.gone(m.oldFile("home_a"))
	m.holds(m.oldFile("home_b"), mine)

	for name, keys := range map[string][]string{
		required: {"model_provider", "model_providers"},
		defaults: {"model_provider", "model_providers", "model_reasoning_effort"},
	} {
		b, _ := os.ReadFile(name)
		var doc map[string]any
		if err := toml.Unmarshal(b, &doc); err != nil || len(doc) != len(keys) || !strings.HasPrefix(string(b), "# Written by Toolshed") {
			t.Fatalf("%s should hold Toolshed's mark and only %v (%v):\n%s", name, keys, err, b)
		}
		for _, k := range keys {
			if doc[k] == nil {
				t.Errorf("%s lacks %s", name, k)
			}
		}
	}
	m.says(pilotWindows, detects, 0)

	b, _ := os.ReadFile(required)
	m.puts(required, strings.Replace(string(b), "gateway.example.com", "elsewhere.example.com", 1))
	m.says(pilotWindows, detects, 1, "Codex requirements.toml differs")
	m.says(pilotWindows, fixes, 0)
	m.holds(required, string(b))

	// The person leaves the ring: the base takes both files away.
	m.says(baseWindows, detects, 1, "requirements.toml no longer wanted", "config.toml no longer wanted")
	m.says(baseWindows, fixes, 0)
	m.gone(required, defaults)
	m.holds(m.oldFile("home_b"), mine)
	m.says(baseWindows, detects, 0)
}

// TestWindowsLeavesAnothersCodexFile holds the policy to a file it did not
// write: left as it is, and reported for as long as the ring wants it.
func TestWindowsLeavesAnothersCodexFile(t *testing.T) {
	m := newCodexMachine(t, ringsText)
	required, defaults := m.machineFile("requirements.toml"), m.machineFile("config.toml")
	m.puts(required, mine)
	m.says(pilotWindows, detects, 1, "requirements.toml is there and not Toolshed's")
	m.says(pilotWindows, fixes, 1, "requirements.toml is there and not Toolshed's")
	m.holds(required, mine)
	if _, err := os.Stat(defaults); err != nil {
		t.Errorf("the other file is still written: %v", err)
	}
	if _, err := os.Stat(filepath.Join(m.dir, "policy")); err != nil {
		t.Errorf("Claude Code's policy is still written: %v", err)
	}
	m.says(baseWindows, fixes, 0)
	m.holds(required, mine)
	m.gone(defaults)
	m.says(baseWindows, detects, 0)
}

// TestWindowsReportsRequirementsReadElsewhere: a policy that sends Codex to
// another file means the one written here holds no one to anything.
func TestWindowsReportsRequirementsReadElsewhere(t *testing.T) {
	m := newCodexMachine(t, ringsText)
	m.env = []string{`ELSEWHERE=D:\codex\requirements.toml`}
	m.says(pilotWindows, fixes, 1, `has Codex read D:\codex\requirements.toml`)
	m.says(pilotWindows, detects, 1, `has Codex read D:\codex\requirements.toml`)
}

// TestWindowsEmptyCodexTakesFilesAway: a shed whose last config is emptied
// still names Codex, so a machine loses what was written.
func TestWindowsEmptyCodexTakesFilesAway(t *testing.T) {
	m := newCodexMachine(t, ringsText)
	m.says(pilotWindows, fixes, 0)
	from, to := strings.Index(ringsText, "        codex:\n"), strings.Index(ringsText, "      - name: broker\n")
	m.takes(ringsText[:from] + "        codex: {}\n" + ringsText[to:])
	m.says(pilotWindows, fixes, 0)
	m.gone(m.machineFile("requirements.toml"), m.machineFile("config.toml"))
}

// TestCodexWithNoProviderRequiresNothing: only the provider can be held.
func TestCodexWithNoProviderRequiresNothing(t *testing.T) {
	from, to := strings.Index(ringsText, "        codex:\n"), strings.Index(ringsText, "      - name: broker\n")
	m := newCodexMachine(t, ringsText[:from]+"        codex: {model_reasoning_effort: high}\n"+ringsText[to:])
	m.says(pilotWindows, fixes, 0)
	m.gone(m.machineFile("requirements.toml"))
	if _, err := os.Stat(m.machineFile("config.toml")); err != nil {
		t.Error(err)
	}
}

// TestNoCodexNamesNoMachineFile: a shed that never says codex gets the
// policy it always had.
func TestNoCodexNamesNoMachineFile(t *testing.T) {
	for name, o := range byName(ringed(t, keptShed("beside"))) {
		if strings.Contains(name, "policy") && strings.Contains(name, "(Windows)") && strings.Contains(content(t, o, fixes), "requirements.toml") {
			t.Errorf("%s names Codex's machine files", name)
		}
	}
}
