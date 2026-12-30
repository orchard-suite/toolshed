package keep

import (
	"context"
	"crypto/ecdsa"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"time"
)

// Toolshed is where a machine asks, and gets its files.
type Toolshed interface {
	// Tools answers which tools the person holds. mark is what the last
	// answer was called; the same answer again is unchanged.
	Tools(ctx context.Context, mark string) (body []byte, now string, unchanged bool, err error)
	// File writes the file with this digest.
	File(ctx context.Context, sha256 string, to io.Writer) error
}

// Keeper makes one person's machine match their tools. Set Toolshed,
// Keys, and Dir; the rest have defaults.
type Keeper struct {
	Toolshed Toolshed
	// Keys are the estate's public keys, which sign its lists.
	Keys []*ecdsa.PublicKey
	// Dir is the folder this package keeps its own things in.
	Dir string
	// Home is the person's home folder, and Bin the folder on their PATH
	// command lines go to. Bin is ~/.local/bin when empty.
	Home, Bin string
	// OS and Arch are the platform's, by default this program's.
	OS, Arch string
	Now      func() time.Time
	Log      *slog.Logger
}

// How long a folder nothing starts from any more is left alone: an open
// conversation may still run something out of it. One of a tool that was
// taken goes sooner.
const (
	oldStays   = 24 * time.Hour
	takenStays = 10 * time.Minute
)

// Pass is what one pass did.
type Pass struct {
	// Got and Gone name the tools that came and went, by id.
	Got, Gone []string
	// Held is how many of the list's tools the person holds.
	Held int
}

func (k Keeper) withDefaults() Keeper {
	if k.Home == "" {
		k.Home, _ = os.UserHomeDir()
	}
	if k.Bin == "" {
		k.Bin = filepath.Join(k.Home, ".local", "bin")
	}
	if k.OS == "" {
		k.OS, k.Arch = runtime.GOOS, runtime.GOARCH
	}
	if k.Now == nil {
		k.Now = time.Now
	}
	if k.Log == nil {
		k.Log = slog.New(slog.DiscardHandler)
	}
	return k
}

// Keep asks once and makes the machine match the answer. A tool that
// could not be had is in the error, and the rest are kept anyway; the
// machine goes on with that tool's last version until it can. When
// Toolshed cannot be reached nothing changes.
func (k Keeper) Keep(ctx context.Context) (Pass, error) {
	k = k.withDefaults()
	s, err := Load(k.Dir)
	if err != nil {
		k.Log.Warn("what was kept could not be read, so it is asked for again", "error", err.Error())
	}
	list, note, err := k.ask(ctx, &s)
	if err != nil {
		return Pass{}, err
	}
	if list == nil {
		return Pass{}, note
	}
	var p Pass
	errs := []error{note}
	for _, t := range list.Tools {
		id := t.ID()
		if !slices.Contains(s.Held, id) {
			continue
		}
		p.Held++
		f, ok := t.For(k.OS, k.Arch)
		if !ok {
			continue // not made for this platform
		}
		if was, ok := s.Placed[id]; ok && was.Version == t.Version && was.SHA256 == f.SHA256 && k.stands(was) {
			continue
		}
		if err := k.place(ctx, &s, t, f); err != nil {
			errs = append(errs, fmt.Errorf("%s %s: %w", id, t.Version, err))
			// The next pass must ask for it again, not hear that nothing changed.
			s.Mark = ""
			continue
		}
		p.Got = append(p.Got, id)
	}
	for id, was := range s.Placed {
		if t, ok := list.Tool(id); ok && slices.Contains(s.Held, id) {
			if _, ok := t.For(k.OS, k.Arch); ok {
				continue
			}
		}
		if err := k.remove(&s, id, was); err != nil {
			errs = append(errs, fmt.Errorf("take away %s: %w", id, err))
			s.Mark = ""
			continue
		}
		p.Gone = append(p.Gone, id)
	}
	slices.Sort(p.Gone)
	if err := k.market(s, list); err != nil {
		errs = append(errs, err)
		s.Mark = ""
	}
	errs = append(errs, k.strays(s))
	k.sweep(&s)
	if err := s.save(k.Dir); err != nil {
		errs = append(errs, err)
	}
	return p, errors.Join(errs...)
}

// ask gets the answer, and says which list to go by: the new one, or the
// one this machine has when the new one may not be used. A new answer
// about who holds what always counts, so a tool is taken even when the
// list beside it is refused.
func (k Keeper) ask(ctx context.Context, s *Saved) (*List, error, error) {
	if err := os.MkdirAll(k.Dir, 0o700); err != nil {
		return nil, nil, err
	}
	body, mark, unchanged, err := k.Toolshed.Tools(ctx, s.Mark)
	if err != nil {
		return nil, nil, fmt.Errorf("ask Toolshed: %w", err)
	}
	have, haveErr := Open(s.List, s.Signature, k.Keys)
	if unchanged {
		if haveErr == nil {
			return have, nil, nil
		}
		// What is on disk is not what was saved. Ask as if for the first time.
		if body, mark, _, err = k.Toolshed.Tools(ctx, ""); err != nil {
			return nil, nil, fmt.Errorf("ask Toolshed: %w", err)
		}
	}
	var a Answer
	if err := json.Unmarshal(body, &a); err != nil {
		return nil, nil, fmt.Errorf("Toolshed's answer cannot be read: %w", err)
	}
	s.Person, s.Held, s.At = a.Person, a.Held, k.Now().UTC()
	got, err := Open(a.List, a.Signature, k.Keys)
	if err == nil && got.Serial < s.Serial {
		err = fmt.Errorf("the list is older than the one this machine has (%d, not %d)", got.Serial, s.Serial)
	}
	if err != nil {
		s.Mark = ""
		if haveErr != nil {
			return nil, err, nil
		}
		return have, err, nil
	}
	s.Answer, s.Serial, s.Mark = a, got.Serial, mark
	return got, nil, nil
}

// stands says whether what was placed is still there.
func (k Keeper) stands(p Placed) bool {
	for _, at := range []string{p.Path, k.under(p.Folder)} {
		if at == "" {
			continue
		}
		if _, err := os.Stat(at); err != nil {
			return false
		}
	}
	return true
}

func (k Keeper) under(folder string) string {
	if folder == "" {
		return ""
	}
	return filepath.Join(k.Dir, filepath.FromSlash(folder))
}

// sweep removes the folders whose time is up.
func (k Keeper) sweep(s *Saved) {
	s.Left = slices.DeleteFunc(s.Left, func(l Left) bool {
		for _, p := range s.Placed {
			if p.Folder == l.Folder {
				return true
			}
		}
		return !k.Now().Before(l.After) && os.RemoveAll(k.under(l.Folder)) == nil
	})
}

// catalog is the marketplace file a harness reads.
type catalog struct {
	Name    string        `json:"name"`
	Owner   catalogOwner  `json:"owner"`
	Plugins []catalogItem `json:"plugins"`
}

type catalogOwner struct {
	Name string `json:"name"`
}

type catalogItem struct {
	Name    string `json:"name"`
	Source  string `json:"source"`
	Version string `json:"version"`
}

// market writes the marketplace: each plugin in place, at its version.
func (k Keeper) market(s Saved, l *List) error {
	c := catalog{Name: Market, Owner: catalogOwner{Name: "Toolshed"}, Plugins: []catalogItem{}}
	for _, t := range l.Tools {
		if p, ok := s.Placed[t.ID()]; ok && t.Kind == Plugin && t.Harness != Codex {
			c.Plugins = append(c.Plugins, catalogItem{Name: t.Name, Source: "./" + p.Folder[len("marketplace/"):], Version: p.Version})
		}
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	at := filepath.Join(k.Dir, "marketplace", ".claude-plugin", "marketplace.json")
	if old, err := os.ReadFile(at); err == nil && string(old) == string(b) {
		return nil
	}
	return write(at, b, 0o644)
}
