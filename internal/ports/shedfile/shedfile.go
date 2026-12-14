// Package shedfile is the shed port: where Toolshed reads the estate's
// shed file. File reads one the estate mounts and reads it again when it
// changes; Memory holds one in memory, and with no file named it is the
// empty shed.
package shedfile

import (
	"fmt"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/orchard-suite/toolshed/internal/shed"
)

// Memory is a shed held in memory.
type Memory struct {
	mu sync.RWMutex
	s  *shed.Shed
}

// NewMemory holds s; nil is the empty shed.
func NewMemory(s *shed.Shed) *Memory {
	if s == nil {
		s = shed.Empty()
	}
	return &Memory{s: s}
}

// Current is the shed in effect.
func (m *Memory) Current() *shed.Shed {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.s
}

// Set replaces the shed.
func (m *Memory) Set(s *shed.Shed) {
	m.mu.Lock()
	m.s = s
	m.mu.Unlock()
}

// File is a shed file on disk. It is read when opened, and again on a
// read once Every has passed and the file has changed. A change that does
// not parse keeps the shed in effect and logs why.
type File struct {
	path  string
	every time.Duration
	log   *slog.Logger
	// Rejected is told each time a changed file is refused.
	Rejected func(error)

	mu      sync.Mutex
	s       *shed.Shed
	mod     time.Time
	size    int64
	checked time.Time
	now     func() time.Time
}

// Open reads the shed file at path. A file that does not parse stops the
// start.
func Open(path string, every time.Duration, log *slog.Logger) (*File, error) {
	f := &File{path: path, every: every, log: log, now: time.Now}
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("shed file: %w", err)
	}
	s, err := read(path)
	if err != nil {
		return nil, err
	}
	f.s, f.mod, f.size, f.checked = s, info.ModTime(), info.Size(), f.now()
	log.Info("shed.loaded", "component", "shed", "digest", s.Digest, "tools", len(s.Tools), "packs", len(s.Packs))
	return f, nil
}

func read(path string) (*shed.Shed, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("shed file: %w", err)
	}
	return shed.Parse(b)
}

// Current is the shed in effect, read again first if it changed.
func (f *File) Current() *shed.Shed {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.now().Sub(f.checked) < f.every {
		return f.s
	}
	f.checked = f.now()
	info, err := os.Stat(f.path)
	if err != nil || (info.ModTime().Equal(f.mod) && info.Size() == f.size) {
		return f.s
	}
	s, err := read(f.path)
	if err != nil {
		f.log.Error("shed.rejected", "component", "shed", "error", err.Error(), "keeps", f.s.Digest)
		if f.Rejected != nil {
			f.Rejected(err)
		}
		f.mod, f.size = info.ModTime(), info.Size()
		return f.s
	}
	f.log.Info("shed.loaded", "component", "shed", "digest", s.Digest, "was", f.s.Digest, "tools", len(s.Tools), "packs", len(s.Packs))
	f.s, f.mod, f.size = s, info.ModTime(), info.Size()
	return f.s
}
