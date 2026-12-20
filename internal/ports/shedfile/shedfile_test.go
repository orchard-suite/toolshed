package shedfile

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/orchard-suite/toolshed/internal/shed"
)

const one = "version: 1\ntools:\n  - {name: claude, kind: cli, source: x, version: 1.0.0}\n"
const two = "version: 1\ntools:\n  - {name: claude, kind: cli, source: x, version: 2.0.0}\n"

// source is what both adapters answer, so both pass the same test.
type source interface{ Current() *shed.Shed }

func TestBothAdaptersAnswerTheShed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shed.yaml")
	os.WriteFile(path, []byte(one), 0o644)
	f, err := Open(path, 0, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	s, _ := shed.Parse([]byte(one))
	for name, src := range map[string]source{"file": f, "memory": NewMemory(s)} {
		if got := src.Current().Tools[0].Version; got != "1.0.0" {
			t.Errorf("%s: version %q", name, got)
		}
	}
	if len(NewMemory(nil).Current().Tools) != 0 {
		t.Error("no shed is the empty shed")
	}
}

func TestFileReadsAChangeAndKeepsTheLastGoodOne(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shed.yaml")
	os.WriteFile(path, []byte(one), 0o644)
	f, err := Open(path, time.Minute, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	f.now = func() time.Time { return now }
	os.WriteFile(path, []byte(two), 0o644)
	os.Chtimes(path, now.Add(time.Second), now.Add(time.Second))
	if got := f.Current().Tools[0].Version; got != "1.0.0" {
		t.Errorf("read again before a minute passed: %q", got)
	}
	now = now.Add(2 * time.Minute)
	if got := f.Current().Tools[0].Version; got != "2.0.0" {
		t.Errorf("a changed file is read again: %q", got)
	}
	var rejected error
	f.Rejected = func(err error) { rejected = err }
	os.WriteFile(path, []byte("version: 7\n"), 0o644)
	os.Chtimes(path, now.Add(time.Hour), now.Add(time.Hour))
	now = now.Add(2 * time.Minute)
	if got := f.Current().Tools[0].Version; got != "2.0.0" || rejected == nil {
		t.Errorf("a bad change keeps the last good shed: %q, %v", got, rejected)
	}
}

func TestOpenRefusesABadFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shed.yaml")
	os.WriteFile(path, []byte("version: 2\n"), 0o644)
	if _, err := Open(path, 0, slog.New(slog.NewTextHandler(io.Discard, nil))); err == nil {
		t.Error("a bad shed file must stop the start")
	}
}

func TestFileReadsAMovedPin(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "shed.yaml")
	pins := filepath.Join(dir, "pins.yaml")
	os.WriteFile(path, []byte("version: 1\npins: pins.yaml\ntools:\n  - {name: claude, kind: cli, source: x}\n"), 0o644)
	os.WriteFile(pins, []byte("version: 1\npins:\n  cli/claude: {version: 1.0.0}\n"), 0o644)
	f, err := Open(path, time.Minute, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	f.now = func() time.Time { return now }
	if got := f.Current().Tools[0].Version; got != "1.0.0" {
		t.Fatalf("pinned version %q", got)
	}
	os.WriteFile(pins, []byte("version: 1\npins:\n  cli/claude: {version: 2.0.0}\n"), 0o644)
	os.Chtimes(pins, now.Add(time.Second), now.Add(time.Second))
	now = now.Add(2 * time.Minute)
	if got := f.Current().Tools[0].Version; got != "2.0.0" {
		t.Errorf("a moved pin alone is read again: %q", got)
	}
}
