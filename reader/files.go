package reader

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
)

// PlacedMark is the file Toolshed's installers leave in a skill's folder:
// one line, pack=<pack> version=<version>.
const PlacedMark = ".toolshed"

// readSkills reads every <dir>/<name>/SKILL.md. A skill Toolshed placed
// has the version its installer recorded, where its front matter states
// none.
func readSkills(harness, dir string) []Skill {
	found, _ := filepath.Glob(filepath.Join(dir, "*", "SKILL.md"))
	out := make([]Skill, 0, len(found))
	for _, f := range found {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		front := frontMatter(b)
		name := front["name"]
		if name == "" {
			name = filepath.Base(filepath.Dir(f))
		}
		version := front["version"]
		if version == "" {
			version = placedVersion(filepath.Join(filepath.Dir(f), PlacedMark))
		}
		out = append(out, Skill{Harness: harness, Name: name, Version: version, Digest: digest(b)})
	}
	return out
}

// placedVersion is the version in a skill's PlacedMark, or empty.
func placedVersion(mark string) string {
	b, err := os.ReadFile(mark)
	if err != nil {
		return ""
	}
	for _, field := range strings.Fields(string(b)) {
		if v, ok := strings.CutPrefix(field, "version="); ok {
			return v
		}
	}
	return ""
}

// readAgents reads every <dir>/<name>.md.
func readAgents(harness, dir string) []Agent {
	found, _ := filepath.Glob(filepath.Join(dir, "*.md"))
	out := make([]Agent, 0, len(found))
	for _, f := range found {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		name := frontMatter(b)["name"]
		if name == "" {
			name = strings.TrimSuffix(filepath.Base(f), ".md")
		}
		out = append(out, Agent{Harness: harness, Name: name, Digest: digest(b)})
	}
	return out
}

func digest(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// frontMatter reads the top-level key: value lines of a file's leading
// --- block. Only the keys a report names are read from it.
func frontMatter(b []byte) map[string]string {
	out := map[string]string{}
	s := bufio.NewScanner(bytes.NewReader(b))
	if !s.Scan() || strings.TrimSpace(s.Text()) != "---" {
		return out
	}
	for s.Scan() {
		line := s.Text()
		if strings.TrimSpace(line) == "---" {
			break
		}
		if line == "" || line[0] == ' ' || line[0] == '\t' {
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		switch k = strings.TrimSpace(k); k {
		case "name", "version":
			out[k] = strings.Trim(strings.TrimSpace(v), `"'`)
		}
	}
	return out
}
