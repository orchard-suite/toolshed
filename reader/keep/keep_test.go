package keep

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	encoding "encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// shop is a Toolshed with a list of its own, and the machine that asks it.
type shop struct {
	t      *testing.T
	key    *ecdsa.PrivateKey
	list   List
	files  map[string][]byte
	held   []string
	down   bool
	keeper Keeper
	now    time.Time
}

func open(t *testing.T) *shop {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	s := &shop{t: t, key: key, files: map[string][]byte{}, list: List{Version: 1, Serial: 100}, now: time.Date(2026, 3, 2, 9, 0, 0, 0, time.UTC)}
	s.keeper = Keeper{
		Toolshed: s, Keys: []*ecdsa.PublicKey{&key.PublicKey}, Dir: filepath.Join(home, "state", "toolshed"), Home: home,
		OS: "darwin", Arch: "arm64", Now: func() time.Time { return s.now },
	}
	return s
}

func (s *shop) add(kind, name, version string, tree map[string]string) {
	s.t.Helper()
	body := []byte(tree[""])
	if tree[""] == "" {
		dir := s.t.TempDir()
		for f, text := range tree {
			at := filepath.Join(dir, f)
			mode := os.FileMode(0o644)
			if strings.HasPrefix(text, "#!") {
				mode = 0o755
			}
			if err := errors.Join(os.MkdirAll(filepath.Dir(at), 0o755), os.WriteFile(at, []byte(text), mode)); err != nil {
				s.t.Fatal(err)
			}
		}
		var b bytes.Buffer
		if err := Pack(dir, &b); err != nil {
			s.t.Fatal(err)
		}
		body = b.Bytes()
	}
	sum := sha256.Sum256(body)
	f := File{SHA256: encoding.EncodeToString(sum[:]), Size: int64(len(body)), Archive: tree[""] == ""}
	s.files[f.SHA256] = body
	t := Tool{Kind: kind, Name: name, Version: version, Files: []File{f}}
	if kind == Plugin {
		t.Harness, t.Marketplace = ClaudeCode, "acme"
	}
	for i, was := range s.list.Tools {
		if was.ID() == t.ID() {
			s.list.Tools[i] = t
			return
		}
	}
	s.list.Tools = append(s.list.Tools, t)
}

func (s *shop) Tools(_ context.Context, mark string) ([]byte, string, bool, error) {
	if s.down {
		return nil, "", false, errors.New("no route to host")
	}
	list, _ := json.Marshal(s.list)
	r, v, err := ecdsa.Sign(rand.Reader, s.key, Digest(list))
	if err != nil {
		return nil, "", false, err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	v.FillBytes(sig[32:])
	now := string(list) + strings.Join(s.held, ",")
	if mark == now {
		return nil, now, true, nil
	}
	body, err := json.Marshal(Answer{Person: "pat@example.com", List: list, Signature: sig, Held: s.held})
	return body, now, false, err
}

func (s *shop) File(_ context.Context, sum string, to io.Writer) error {
	_, err := to.Write(s.files[sum])
	return err
}

func (s *shop) keep() Pass {
	s.t.Helper()
	p, err := s.keeper.Keep(context.Background())
	if err != nil {
		s.t.Fatalf("keep: %v", err)
	}
	return p
}

// on is the plugins a harness starts with, "off" for one switched off.
func (s *shop) on(name string) any {
	s.t.Helper()
	p, err := Policy(s.keeper.Dir, filepath.Join(s.keeper.Home, ".claude"), map[string]any{"policyHelper": 1, "model": "opus"}, s.keeper.Keys)
	if err != nil {
		s.t.Fatalf("policy: %v", err)
	}
	if p["policyHelper"] != nil || p["model"] != "opus" {
		s.t.Fatalf("the estate's own settings changed: %v", p)
	}
	return p["enabledPlugins"].(map[string]any)[name]
}

func (s *shop) read(at ...string) string {
	b, err := os.ReadFile(filepath.Join(append([]string{s.keeper.Home}, at...)...))
	if err != nil {
		return ""
	}
	return string(b)
}

func (s *shop) stock() {
	s.add(Plugin, "orders", "1.0.0", map[string]string{".claude-plugin/plugin.json": `{"name":"orders"}`, "hooks/go.sh": "#!/bin/sh\n"})
	s.add(CLI, "stock", "2.0.0", map[string]string{"": "program two"})
	s.add(CLI, "till", "1.0.0", map[string]string{"till": "#!/bin/sh\necho till", "lib/a": "a"})
	s.add(Skill, "recap", "1.0.0", map[string]string{"SKILL.md": "recap one"})
	s.held = []string{"plugin/orders", "cli/stock", "cli/till", "skill/recap"}
}

func TestAMachineFollowsWhatItsPersonHolds(t *testing.T) {
	s := open(t)
	s.stock()
	mine := filepath.Join(s.keeper.Home, ".claude", "skills", "recap")
	if err := errors.Join(os.MkdirAll(mine, 0o755), os.WriteFile(filepath.Join(mine, "SKILL.md"), []byte("mine"), 0o644)); err != nil {
		t.Fatal(err)
	}
	if p := s.keep(); len(p.Got) != 4 || p.Held != 4 {
		t.Fatalf("got %+v", p)
	}
	// A managed "off" stops every test of a plugin with that name, so the
	// old copy is named only where there is one.
	if s.on("orders@toolshed") != true || s.on("orders@acme") != nil {
		t.Fatal("a held plugin is not on, or its old copy is off where there is none")
	}
	for _, c := range [][2]string{
		{"settings.json", `{"enabledPlugins": {"orders@acme": true}}`},
		{"settings.json", `not json`},
		{"plugins/installed_plugins.json", `{"plugins": {"orders@acme": [{"scope": "project"}]}}`},
	} {
		file, text := c[0], c[1]
		at := filepath.Join(s.keeper.Home, ".claude", file)
		if err := errors.Join(os.MkdirAll(filepath.Join(s.keeper.Home, ".claude", "plugins"), 0o755), os.WriteFile(at, []byte(text), 0o644)); err != nil {
			t.Fatal(err)
		}
		if s.on("orders@toolshed") != true || s.on("orders@acme") != false {
			t.Fatalf("two copies of a plugin load with %s: %s", file, text)
		}
		if err := os.Remove(at); err != nil {
			t.Fatal(err)
		}
	}
	if s.read(".local", "bin", "stock") != "program two" || !strings.Contains(s.read(".local", "bin", "till"), "echo till") || s.read(".claude", "skills", "recap", "SKILL.md") != "recap one" {
		t.Fatal("a held tool is not in place")
	}
	if kept, _ := filepath.Glob(filepath.Join(s.keeper.Home, ".claude", "skills-replaced", "recap-*", "SKILL.md")); len(kept) != 1 {
		t.Fatal("the person's own skill of the same name is gone")
	}
	if p := s.keep(); len(p.Got)+len(p.Gone) != 0 {
		t.Fatalf("a second pass changed %+v", p)
	}

	// A new version comes; the old folder stays for conversations that use it.
	s.list.Serial++
	s.add(Plugin, "orders", "1.1.0", map[string]string{".claude-plugin/plugin.json": `{"name":"orders","v":2}`})
	if p := s.keep(); len(p.Got) != 1 {
		t.Fatalf("got %+v", p)
	}
	folders := func() int {
		f, _ := filepath.Glob(filepath.Join(s.keeper.Dir, "marketplace", "plugins", "orders", "*"))
		return len(f)
	}
	if folders() != 2 || !strings.Contains(s.read("state", "toolshed", "marketplace", ".claude-plugin", "marketplace.json"), "./plugins/orders/1.1.0-") {
		t.Fatal("the marketplace does not name the new version, or the old one went at once")
	}

	// Everything is taken, and the network is gone after.
	s.held = nil
	if p := s.keep(); len(p.Gone) != 4 {
		t.Fatalf("gone %+v", p)
	}
	if s.on("orders@toolshed") != false || s.on("orders@acme") != false {
		t.Fatal("a taken plugin can be turned back on")
	}
	if s.read(".local", "bin", "stock")+s.read(".local", "bin", "till")+s.read(".claude", "skills", "recap", "SKILL.md") != "" {
		t.Fatal("a taken tool is still there")
	}
	s.now = s.now.Add(25 * time.Hour)
	s.keep()
	if folders() != 0 {
		t.Fatal("an old plugin's folder is never cleaned up")
	}
}

func TestAMachineTakesOnlyWhatTheEstateSigned(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	s.stock()
	s.keep()

	// A changed file is refused, and the version in place goes on.
	s.list.Serial++
	s.add(CLI, "stock", "3.0.0", map[string]string{"": "program three"})
	f, _ := s.list.Tools[1].For("darwin", "arm64")
	s.files[f.SHA256] = []byte("program thr33")
	if _, err := s.keeper.Keep(ctx); err == nil || s.read(".local", "bin", "stock") != "program two" {
		t.Fatalf("a changed file was put in place: %v", err)
	}
	s.files[f.SHA256] = []byte("program three")
	if s.keep(); s.read(".local", "bin", "stock") != "program three" {
		t.Fatal("the right file is not asked for again")
	}

	// An older list is refused, and what was taken is taken all the same.
	s.list.Serial = 50
	s.add(CLI, "stock", "1.0.0", map[string]string{"": "program one"})
	s.held = []string{"cli/stock"}
	if p, err := s.keeper.Keep(ctx); err == nil || len(p.Gone) != 3 || s.read(".local", "bin", "stock") != "program three" {
		t.Fatalf("an older list was used: %+v %v", p, err)
	}

	// So is a list some other key signed.
	mine := s.key
	s.key, _ = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	s.list.Serial, s.held = 200, nil
	if p, err := s.keeper.Keep(ctx); err == nil || len(p.Gone) != 1 {
		t.Fatalf("an unsigned list was used: %+v %v", p, err)
	}
	s.key = mine

	// With no answer, nothing changes.
	s.held, s.down = []string{"cli/stock"}, false
	s.keep()
	s.down = true
	if _, err := s.keeper.Keep(ctx); err == nil || s.read(".local", "bin", "stock") != "program one" {
		t.Fatal("a machine that cannot ask lost its tools")
	}

	// An edited copy of the list gives the harness nothing to go by.
	saved, _ := Load(s.keeper.Dir)
	saved.List = bytes.Replace(saved.List, []byte(`"orders"`), []byte(`"ledger"`), 1)
	if err := saved.save(s.keeper.Dir); err != nil {
		t.Fatal(err)
	}
	if _, err := Policy(s.keeper.Dir, filepath.Join(s.keeper.Home, ".claude"), nil, s.keeper.Keys); err == nil {
		t.Fatal("an edited list was believed")
	}
}

func TestAnArchiveStaysInItsFolder(t *testing.T) {
	for _, name := range []string{"../out", "/out", "a/../../out"} {
		var b bytes.Buffer
		writeTar(t, &b, name)
		dir := t.TempDir()
		if err := Unpack(&b, dir); err == nil {
			t.Errorf("%s was unpacked", name)
		}
	}
	l := List{Version: 1, Serial: 1, Tools: []Tool{{Kind: CLI, Name: "..", Version: "1", Files: []File{{SHA256: strings.Repeat("a", 64), Size: 1}}}}}
	if l.Check() == nil {
		t.Error("a tool named .. was taken")
	}
}

func TestKeysAreReadAsPEMOrOneLine(t *testing.T) {
	s := open(t)
	der, err := x509.MarshalPKIXPublicKey(&s.key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	line := base64.StdEncoding.EncodeToString(der)
	keys, err := Keys([]string{line, "-----BEGIN PUBLIC KEY-----\n" + line + "\n-----END PUBLIC KEY-----\n"})
	if err != nil || len(keys) != 2 || !keys[0].Equal(&s.key.PublicKey) || !keys[1].Equal(&s.key.PublicKey) {
		t.Fatalf("keys: %v %v", keys, err)
	}
	if _, err := Keys([]string{"not a key"}); err == nil {
		t.Fatal("any text is a key")
	}
}
