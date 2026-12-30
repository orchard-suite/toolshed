package shed

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// A pins file holds the version or digest each tool is held at, apart
// from the reviewed shed file, so a machine that follows a lock writes
// only it. The shed names it with `pins`, a file beside the shed. A pin
// keys a tool by kind/name and wins over the version or digest the shed
// writes; a pin for a tool the shed does not list is ignored, so taking a
// tool out of the shed never waits on the machine that writes the pins.
type pinsFile struct {
	Version int            `yaml:"version"`
	Pins    map[string]Pin `yaml:"pins"`
}

// Pin is one tool's version, or its digest.
type Pin struct {
	Version string `yaml:"version,omitempty"`
	Digest  string `yaml:"digest,omitempty"`
}

// ParseFile reads and checks the shed file at path and the pins file it
// names. It answers the files it read, the shed's first: a change to any
// of them is a change to the shed.
func ParseFile(path string) (*Shed, []string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, fmt.Errorf("shed file: %w", err)
	}
	files := []string{path}
	s, err := parse(b, func(name string) ([]byte, error) {
		p := filepath.Join(filepath.Dir(path), name)
		files = append(files, p)
		return os.ReadFile(p)
	})
	return s, files, err
}

// applyPins reads the pins file the shed names and sets each pinned
// tool's version or digest. It answers the bytes it read.
func (s *Shed) applyPins(read func(string) ([]byte, error)) ([]byte, Invalid) {
	issue := func(format string, a ...any) Invalid {
		return Invalid{{Path: "pins", Message: fmt.Sprintf(format, a...)}}
	}
	if s.Pins == "" {
		return nil, nil
	}
	if read == nil {
		return nil, issue("a shed with pins is read from a file, beside its pins file")
	}
	if filepath.Base(s.Pins) != s.Pins || strings.HasPrefix(s.Pins, ".") {
		return nil, issue("names a file beside the shed, by its name alone")
	}
	b, err := read(s.Pins)
	if err != nil {
		return nil, issue("%s", err)
	}
	var pf pinsFile
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&pf); err != nil {
		return nil, issue("%s: %s", s.Pins, err)
	}
	if pf.Version != 1 {
		return nil, issue("%s: version must be 1", s.Pins)
	}
	var out Invalid
	keys := make([]string, 0, len(pf.Pins))
	for k := range pf.Pins {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		p := pf.Pins[k]
		if (p.Version == "") == (p.Digest == "") {
			out = append(out, Issue{Path: s.Pins + ": " + k, Message: "a pin names a version or a digest, not both"})
			continue
		}
		for i := range s.Tools {
			if s.Tools[i].ID() == k {
				s.Tools[i].Version, s.Tools[i].Digest = p.Version, p.Digest
			}
		}
	}
	return b, out
}

// digest is the shed's: its file's sha256, or, with files beside it, the
// sha256 of them all, so a moved pin or a tool given is a new shed.
func digest(shed, pins, grants []byte) string {
	h := sha256.New()
	h.Write(shed)
	for _, beside := range []struct {
		name string
		b    []byte
	}{{"pins", pins}, {"grants", grants}} {
		if beside.b != nil {
			h.Write([]byte("\x00" + beside.name + "\x00"))
			h.Write(beside.b)
		}
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}
