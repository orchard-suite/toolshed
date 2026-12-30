package keep

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"strings"
)

// ListVersion is the one version of the list this package reads.
const ListVersion = 1

// Kinds of tool a list holds.
const (
	Plugin = "plugin"
	Skill  = "skill"
	Agent  = "agent"
	CLI    = "cli"
)

// Kinds is every kind Tender keeps.
var Kinds = []string{Plugin, Skill, Agent, CLI}

// Harnesses a plugin, skill, or agent is for.
const (
	ClaudeCode = "claude_code"
	Codex      = "codex"
)

// List is every tool a machine may be given: the shed's tools, each at
// the version it admits, with the digest of each file.
type List struct {
	Version int `json:"version"`
	// Serial only rises. A machine refuses a list older than the one it
	// has.
	Serial int64 `json:"serial"`
	// Shed is the digest of the shed file the list was built from.
	Shed  string `json:"shed"`
	Tools []Tool `json:"tools"`
}

// Tool is one tool on the list.
type Tool struct {
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	Version string `json:"version"`
	// Harness is the harness a plugin, skill, or agent is for.
	Harness string `json:"harness,omitempty"`
	// Marketplace is where people had a plugin from before Tender kept
	// it. That copy is switched off.
	Marketplace string `json:"marketplace,omitempty"`
	Files       []File `json:"files"`
}

// ID is the shed's id for the tool.
func (t Tool) ID() string { return t.Kind + "/" + t.Name }

// File is one file of a tool. A plugin, a skill, and an agent are one
// tar.gz for every machine. A command line is a program for each
// platform, or a tar.gz that holds the program under its own name.
type File struct {
	// OS and Arch are Go's names, empty for every platform.
	OS   string `json:"os,omitempty"`
	Arch string `json:"arch,omitempty"`
	// SHA256 is the file's digest, in hex, which is also its address.
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
	// Archive says the file is a tar.gz.
	Archive bool `json:"archive,omitempty"`
}

// For is the tool's file for a platform.
func (t Tool) For(os, arch string) (File, bool) {
	for _, f := range t.Files {
		if (f.OS == "" || f.OS == os) && (f.Arch == "" || f.Arch == arch) {
			return f, true
		}
	}
	return File{}, false
}

// Tool finds a tool by its id.
func (l *List) Tool(id string) (Tool, bool) {
	for _, t := range l.Tools {
		if t.ID() == id {
			return t, true
		}
	}
	return Tool{}, false
}

// maxFile is the largest file a list may name.
const maxFile = 512 << 20

// A name and a version become folders on a person's machine, so neither
// may hold a separator or lead out of its place.
var (
	safe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]*$`)
	hex  = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// Check says what is wrong with a list, or nil.
func (l *List) Check() error {
	if l.Version != ListVersion {
		return fmt.Errorf("the list is version %d, and this reads version %d", l.Version, ListVersion)
	}
	if l.Serial <= 0 {
		return errors.New("the list has no serial")
	}
	seen := map[string]bool{}
	for _, t := range l.Tools {
		id := t.ID()
		switch {
		case !slices.Contains(Kinds, t.Kind):
			return fmt.Errorf("%s: a list holds no %q", id, t.Kind)
		case !safe.MatchString(t.Name) || !safe.MatchString(t.Version):
			return fmt.Errorf("%s: its name or version %q is not one a folder can have", id, t.Version)
		case seen[id]:
			return fmt.Errorf("%s is listed twice", id)
		case len(t.Files) == 0:
			return fmt.Errorf("%s has no file", id)
		}
		seen[id] = true
		for _, f := range t.Files {
			if !hex.MatchString(f.SHA256) || f.Size <= 0 || f.Size > maxFile {
				return fmt.Errorf("%s: a file needs its sha256, and a size up to %d bytes", id, maxFile)
			}
			if t.Kind != CLI && !f.Archive {
				return fmt.Errorf("%s: a %s is a tar.gz", id, t.Kind)
			}
		}
	}
	return nil
}

// Digest is what the estate's key signs: the sha256 of the list's bytes.
func Digest(list []byte) []byte {
	sum := sha256.Sum256(list)
	return sum[:]
}

// Open checks a list's signature against the estate's keys, then reads
// it. The signature is ES256: r and s, 32 bytes each, over Digest.
func Open(list, signature []byte, keys []*ecdsa.PublicKey) (*List, error) {
	if len(keys) == 0 {
		return nil, errors.New("no key to check the list with")
	}
	if len(signature) != 64 {
		return nil, errors.New("the list is not signed")
	}
	r, s := new(big.Int).SetBytes(signature[:32]), new(big.Int).SetBytes(signature[32:])
	if !slices.ContainsFunc(keys, func(k *ecdsa.PublicKey) bool { return ecdsa.Verify(k, Digest(list), r, s) }) {
		return nil, errors.New("the list is not signed by the estate's key")
	}
	var l List
	if err := json.Unmarshal(list, &l); err != nil {
		return nil, fmt.Errorf("the list cannot be read: %w", err)
	}
	if err := l.Check(); err != nil {
		return nil, err
	}
	return &l, nil
}

// Keys reads the estate's public keys: each is a P-256 key as PEM, or the
// base64 inside it on one line. Two are for the time a key is replaced.
func Keys(texts []string) ([]*ecdsa.PublicKey, error) {
	var out []*ecdsa.PublicKey
	for _, t := range texts {
		var der []byte
		if b, _ := pem.Decode([]byte(t)); b != nil {
			der = b.Bytes
		} else {
			var err error
			if der, err = base64.StdEncoding.DecodeString(strings.Join(strings.Fields(t), "")); err != nil {
				return nil, errors.New("a key is a public key as PEM, or its base64")
			}
		}
		k, err := x509.ParsePKIXPublicKey(der)
		if err != nil {
			return nil, fmt.Errorf("a key cannot be read: %w", err)
		}
		ec, ok := k.(*ecdsa.PublicKey)
		if !ok || ec.Curve != elliptic.P256() {
			return nil, errors.New("a key is a P-256 public key")
		}
		out = append(out, ec)
	}
	return out, nil
}

// Answer is what Toolshed says to a machine: the signed list as it was
// built, and the ids of the tools its person holds.
type Answer struct {
	Person    string   `json:"person"`
	List      []byte   `json:"list"`
	Signature []byte   `json:"signature"`
	Held      []string `json:"held"`
}
