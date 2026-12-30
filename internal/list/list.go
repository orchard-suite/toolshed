// Package list builds and signs the list Tender keeps a machine by: the
// shed's tools, each with the digest of its files. The estate's pipeline
// builds it from the shed file and a folder it laid the tools' files in,
// signs it with the estate's key, and pushes both to the estate's own
// registry. The hub hands it on and holds no key.
package list

import (
	"bufio"
	"bytes"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/orchard-suite/toolshed/internal/shed"
	"github.com/orchard-suite/toolshed/reader/keep"
)

// Names in a built folder.
const (
	ListFile      = "list.json"
	SignatureFile = "list.sig"
	Files         = "files"
)

// platforms a command line may be laid out for.
var platforms = [][2]string{{"darwin", "arm64"}, {"darwin", "amd64"}, {"windows", "amd64"}, {"windows", "arm64"}, {"linux", "amd64"}, {"linux", "arm64"}}

// Built is a list just built.
type Built struct {
	List *keep.List
	// Without names the tools a laptop pack holds, or a person may be
	// given, whose files were not laid out: Tender does not keep them.
	Without []string
}

// Build makes the list for a shed. laid holds each tool's files at
// <kind>/<name>/<version>/: a plugin's, a skill's, or an agent's own
// folder, and for a command line one program for each platform,
// <name>-<os>-<arch>[.exe], or one archive for every platform,
// <name>.tar.gz, that holds the program. It writes the list and its files
// to out, which must not hold a list yet. now is its serial.
func Build(s *shed.Shed, laid, out string, now time.Time) (Built, error) {
	if _, err := os.Stat(filepath.Join(out, ListFile)); err == nil {
		return Built{}, fmt.Errorf("%s holds a list already", out)
	}
	if err := os.MkdirAll(filepath.Join(out, Files), 0o755); err != nil {
		return Built{}, err
	}
	b := Built{List: &keep.List{Version: keep.ListVersion, Serial: now.Unix(), Shed: s.Digest, Tools: []keep.Tool{}}}
	for _, t := range s.Tools {
		if !Keeps(t) {
			continue
		}
		k := keep.Tool{Kind: t.Kind, Name: t.Name, Version: version(t), Harness: t.Harness, Marketplace: t.Marketplace}
		dir := filepath.Join(laid, t.Kind, t.Name, k.Version)
		if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
			b.Without = append(b.Without, t.ID())
			continue
		}
		var err error
		if t.Kind == shed.CLI {
			k.Files, err = programs(t.Name, dir, out)
		} else {
			k.Files, err = tree(dir, out)
		}
		if err != nil {
			return Built{}, fmt.Errorf("%s %s: %w", t.ID(), k.Version, err)
		}
		b.List.Tools = append(b.List.Tools, k)
	}
	if err := b.List.Check(); err != nil {
		return Built{}, err
	}
	raw, err := json.MarshalIndent(b.List, "", " ")
	if err != nil {
		return Built{}, err
	}
	return b, os.WriteFile(filepath.Join(out, ListFile), raw, 0o644)
}

// Keeps says whether Tender may keep a tool. One that runs as a service
// for every person stays with the estate's installer, as Tender itself
// does where an estate installs it so.
func Keeps(t shed.Tool) bool {
	return slices.Contains(keep.Kinds, t.Kind) && t.Service == nil && !(t.Kind == shed.Plugin && t.Harness == shed.Codex)
}

// version is the tool's version, or the start of its digest when the shed
// holds it by that alone.
func version(t shed.Tool) string {
	if t.Version != "" {
		return t.Version
	}
	d := strings.TrimPrefix(t.Digest, "sha256:")
	return "sha256-" + d[:min(12, len(d))]
}

func tree(dir, out string) ([]keep.File, error) {
	var b bytes.Buffer
	if err := keep.Pack(dir, &b); err != nil {
		return nil, err
	}
	f, err := add(&b, out)
	f.Archive = true
	return []keep.File{f}, err
}

func programs(name, dir, out string) ([]keep.File, error) {
	sums, err := sums(filepath.Join(dir, "SHA256SUMS"))
	if err != nil {
		return nil, err
	}
	var files []keep.File
	take := func(file string, f keep.File) error {
		in, err := os.Open(filepath.Join(dir, file))
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		defer in.Close()
		got, err := add(in, out)
		if err != nil {
			return err
		}
		if want, ok := sums[file]; ok && want != got.SHA256 {
			return fmt.Errorf("%s is not the file SHA256SUMS names", file)
		}
		f.SHA256, f.Size = got.SHA256, got.Size
		files = append(files, f)
		return nil
	}
	for _, p := range platforms {
		file := name + "-" + p[0] + "-" + p[1]
		if p[0] == "windows" {
			file += ".exe"
		}
		if err := take(file, keep.File{OS: p[0], Arch: p[1]}); err != nil {
			return nil, err
		}
	}
	if err := take(name+".tar.gz", keep.File{Archive: true}); err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("its folder holds no %s-<os>-<arch> and no %s.tar.gz", name, name)
	}
	return files, nil
}

// sums reads a SHA256SUMS file, when there is one.
func sums(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	out := map[string]string{}
	lines := bufio.NewScanner(f)
	for lines.Scan() {
		if p := strings.Fields(lines.Text()); len(p) == 2 {
			out[strings.TrimPrefix(p[1], "*")] = p[0]
		}
	}
	return out, lines.Err()
}

// add copies a file into out under its digest.
func add(r io.Reader, out string) (keep.File, error) {
	tmp, err := os.CreateTemp(filepath.Join(out, Files), ".new-")
	if err != nil {
		return keep.File{}, err
	}
	defer os.Remove(tmp.Name())
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, sum), r)
	if err := errors.Join(err, tmp.Close()); err != nil {
		return keep.File{}, err
	}
	f := keep.File{SHA256: hex.EncodeToString(sum.Sum(nil)), Size: n}
	return f, os.Rename(tmp.Name(), filepath.Join(out, Files, f.SHA256))
}

// Signer signs a digest with the estate's key: ES256, r and s of 32 bytes
// each.
type Signer func(digest []byte) ([]byte, error)

// Sign signs the list in a built folder and checks the signature against
// the key machines hold, so a wrong key never leaves the pipeline.
func Sign(dir string, sign Signer, public []*ecdsa.PublicKey) error {
	raw, err := os.ReadFile(filepath.Join(dir, ListFile))
	if err != nil {
		return err
	}
	sig, err := sign(keep.Digest(raw))
	if err != nil {
		return err
	}
	if len(public) > 0 {
		if _, err := keep.Open(raw, sig, public); err != nil {
			return err
		}
	}
	return os.WriteFile(filepath.Join(dir, SignatureFile), sig, 0o644)
}

// KeyFile signs with a private key in a PEM file: for a test, or an
// estate with no vault.
func KeyFile(path string) (Signer, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(b)
	if block == nil {
		return nil, fmt.Errorf("%s holds no PEM key", path)
	}
	var key *ecdsa.PrivateKey
	if k, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		key, _ = k.(*ecdsa.PrivateKey)
	} else {
		key, _ = x509.ParseECPrivateKey(block.Bytes)
	}
	if key == nil {
		return nil, fmt.Errorf("%s holds no P-256 private key", path)
	}
	return func(digest []byte) ([]byte, error) {
		r, s, err := ecdsa.Sign(rand.Reader, key, digest)
		if err != nil {
			return nil, err
		}
		sig := make([]byte, 64)
		r.FillBytes(sig[:32])
		s.FillBytes(sig[32:])
		return sig, nil
	}, nil
}
