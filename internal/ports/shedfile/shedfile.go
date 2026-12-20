// Package shedfile is the shed port: where Toolshed reads the estate's
// shed file. File reads one the estate mounts and reads it again when it
// changes; Memory holds one in memory, and with no file named it is the
// empty shed.
package shedfile

import (
	"fmt"
	"log/slog"
	"os"
	"strings"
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

// File is a shed file on disk, with the pins file it names. It is read
// when opened, and again on a read once Every has passed and either file
// has changed. A change that does not parse keeps the shed in effect and
// logs why.
type File struct {
	path  string
	every time.Duration
	log   *slog.Logger
	// Rejected is told each time a changed file is refused.
	Rejected func(error)

	mu      sync.Mutex
	s       *shed.Shed
	seen    stamp
	checked time.Time
	now     func() time.Time
}

// Open reads the shed file at path. A file that does not parse stops the
// start.
func Open(path string, every time.Duration, log *slog.Logger) (*File, error) {
	f := &File{path: path, every: every, log: log, now: time.Now}
	s, files, err := shed.ParseFile(path)
	if err != nil {
		return nil, err
	}
	f.s, f.seen, f.checked = s, stampOf(files), f.now()
	log.Info("shed.loaded", "component", "shed", "digest", s.Digest, "tools", len(s.Tools), "packs", len(s.Packs))
	return f, nil
}

// stamp is what the files read last looked like: each one's name, time,
// and size. A file that cannot be read stamps as missing.
type stamp struct {
	files []string
	key   string
}

func stampOf(files []string) stamp {
	var b strings.Builder
	for _, p := range files {
		if info, err := os.Stat(p); err == nil {
			fmt.Fprintf(&b, "%s %d %d\n", p, info.ModTime().UnixNano(), info.Size())
		} else {
			fmt.Fprintf(&b, "%s missing\n", p)
		}
	}
	return stamp{files: files, key: b.String()}
}

// Current is the shed in effect, read again first if it changed.
func (f *File) Current() *shed.Shed {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.now().Sub(f.checked) < f.every {
		return f.s
	}
	f.checked = f.now()
	now := stampOf(f.seen.files)
	if now.key == f.seen.key {
		return f.s
	}
	s, files, err := shed.ParseFile(f.path)
	if err != nil {
		f.log.Error("shed.rejected", "component", "shed", "error", err.Error(), "keeps", f.s.Digest)
		if f.Rejected != nil {
			f.Rejected(err)
		}
		f.seen = now
		return f.s
	}
	f.log.Info("shed.loaded", "component", "shed", "digest", s.Digest, "was", f.s.Digest, "tools", len(s.Tools), "packs", len(s.Packs))
	f.s, f.seen = s, stampOf(files)
	return f.s
}
