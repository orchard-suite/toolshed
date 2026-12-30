package keep

import (
	"context"
	"crypto/sha256"
	encoding "encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// place gets a tool's file, checks it, and puts the tool where its
// person's harness or shell finds it. The old version stays in place
// until the new one is whole.
func (k Keeper) place(ctx context.Context, s *Saved, t Tool, f File) error {
	tmp := filepath.Join(k.Dir, "tmp")
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		return err
	}
	work, err := os.MkdirTemp(tmp, "get-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	got := filepath.Join(work, "file")
	if err := k.fetch(ctx, f, got); err != nil {
		return err
	}
	was, had := s.Placed[t.ID()]
	now := Placed{Version: t.Version, SHA256: f.SHA256, Marketplace: t.Marketplace}
	if !f.Archive {
		now.Path = filepath.Join(k.Bin, t.Name+k.exe())
		if err := program(got, now.Path); err != nil {
			return err
		}
	} else {
		tree := filepath.Join(work, "tree")
		if err := os.Mkdir(tree, 0o755); err != nil {
			return err
		}
		if err := unpack(got, tree); err != nil {
			return err
		}
		if now, err = k.settle(t, now, tree, had); err != nil {
			return err
		}
	}
	s.Placed[t.ID()] = now
	if was.Folder != "" && was.Folder != now.Folder {
		s.Left = append(s.Left, Left{Folder: was.Folder, After: k.Now().Add(oldStays)})
	}
	k.Log.Info("tool kept", "tool", t.ID(), "version", t.Version, "was", was.Version)
	return nil
}

// fetch gets a file and checks its size and digest.
func (k Keeper) fetch(ctx context.Context, f File, to string) error {
	out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	sum := sha256.New()
	w := &limited{w: io.MultiWriter(out, sum), left: f.Size}
	err = errors.Join(k.Toolshed.File(ctx, f.SHA256, w), out.Close())
	if err != nil {
		return fmt.Errorf("get its file: %w", err)
	}
	if w.left != 0 || encoding.EncodeToString(sum.Sum(nil)) != f.SHA256 {
		return errors.New("its file is not the one the list names")
	}
	return nil
}

// limited fails once more than left bytes come.
type limited struct {
	w    io.Writer
	left int64
}

func (l *limited) Write(b []byte) (int, error) {
	if int64(len(b)) > l.left {
		return 0, errors.New("the file is longer than the list says")
	}
	l.left -= int64(len(b))
	return l.w.Write(b)
}

func unpack(file, dir string) error {
	r, err := os.Open(file)
	if err != nil {
		return err
	}
	defer r.Close()
	return Unpack(r, dir)
}

// settle puts an unpacked tool in its place.
func (k Keeper) settle(t Tool, now Placed, tree string, had bool) (Placed, error) {
	switch t.Kind {
	case Plugin:
		if t.Harness == Codex {
			return now, errors.New("Tender keeps no Codex plugin")
		}
		now.Folder = path.Join("marketplace", "plugins", t.Name, t.Version+"-"+now.SHA256[:8])
		return now, swap(tree, k.under(now.Folder))
	case CLI:
		now.Folder = path.Join("programs", t.Name, t.Version+"-"+now.SHA256[:8])
		run := filepath.Join(k.under(now.Folder), t.Name+k.exe())
		if _, err := os.Stat(filepath.Join(tree, t.Name+k.exe())); err != nil {
			return now, fmt.Errorf("its archive holds no program named %s", t.Name+k.exe())
		}
		if err := swap(tree, k.under(now.Folder)); err != nil {
			return now, err
		}
		if k.OS == "windows" {
			now.Path = filepath.Join(k.Bin, t.Name+".cmd")
			return now, write(now.Path, []byte("@\""+run+"\" %*\r\n"), 0o755)
		}
		now.Path = filepath.Join(k.Bin, t.Name)
		return now, link(run, now.Path)
	case Skill, Agent:
		now.Path = filepath.Join(k.harness(t.Harness), t.Kind+"s", t.Name)
		from := tree
		if t.Kind == Agent {
			now.Path += ".md"
			from = filepath.Join(tree, t.Name+".md")
		} else if err := os.WriteFile(filepath.Join(tree, ".toolshed"), []byte("kept version="+t.Version+"\n"), 0o644); err != nil {
			return now, err
		}
		if _, err := os.Stat(from); err != nil {
			return now, fmt.Errorf("its archive holds no %s", filepath.Base(from))
		}
		if !had {
			if err := k.aside(now.Path); err != nil {
				return now, err
			}
		}
		return now, swap(from, now.Path)
	}
	return now, fmt.Errorf("Tender keeps no %s", t.Kind)
}

func (k Keeper) harness(name string) string {
	if name == Codex {
		return filepath.Join(k.Home, ".codex")
	}
	return filepath.Join(k.Home, ".claude")
}

func (k Keeper) exe() string {
	if k.OS == "windows" {
		return ".exe"
	}
	return ""
}

// aside moves the person's own skill or agent of the same name to a
// folder beside, so the estate's copy never costs them theirs. One an
// installer of the estate's put there, which it marked, is only replaced.
func (k Keeper) aside(at string) error {
	if _, err := os.Lstat(at); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if _, err := os.Stat(filepath.Join(at, ".toolshed")); err == nil {
		return nil
	}
	dir := filepath.Dir(at) + "-replaced"
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return os.Rename(at, filepath.Join(dir, filepath.Base(at)+"-"+k.Now().UTC().Format("20060102150405")))
}

// remove takes a tool away: what is in the person's folders at once, and
// what is behind it a little later.
func (k Keeper) remove(s *Saved, id string, was Placed) error {
	if was.Path != "" {
		if err := discard(was.Path); err != nil {
			return err
		}
	}
	if was.Folder != "" {
		s.Left = append(s.Left, Left{Folder: was.Folder, After: k.Now().Add(takenStays)})
	}
	delete(s.Placed, id)
	k.Log.Info("tool taken away", "tool", id, "version", was.Version)
	return nil
}

// strays removes the skills an installer of the estate's put there, which
// it marked, that this package does not keep: from the day Tender keeps a
// machine's tools, nothing else does.
func (k Keeper) strays(s Saved) error {
	marks, _ := filepath.Glob(filepath.Join(k.harness(ClaudeCode), "skills", "*", ".toolshed"))
	var errs []error
	for _, m := range marks {
		dir := filepath.Dir(m)
		if p, ok := s.Placed[Skill+"/"+filepath.Base(dir)]; !ok || p.Path != dir {
			errs = append(errs, discard(dir))
		}
	}
	return errors.Join(errs...)
}

// program puts a program in place whole: a run of the old one goes on.
func program(from, at string) error {
	if err := os.MkdirAll(filepath.Dir(at), 0o755); err != nil {
		return err
	}
	next := beside(at, "new")
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(next, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err := errors.Join(err, out.Close(), os.Chmod(next, 0o755)); err != nil {
		os.Remove(next)
		return err
	}
	return swap(next, at)
}

// link points at to a program, whole.
func link(to, at string) error {
	if err := os.MkdirAll(filepath.Dir(at), 0o755); err != nil {
		return err
	}
	next := beside(at, "new")
	os.Remove(next)
	if err := os.Symlink(to, next); err != nil {
		return err
	}
	return swap(next, at)
}

// write writes a file whole.
func write(at string, b []byte, mode fs.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(at), 0o755); err != nil {
		return err
	}
	next := beside(at, "new")
	if err := os.WriteFile(next, b, mode); err != nil {
		return err
	}
	return swap(next, at)
}

// swap moves from to at, over whatever is there. One rename does it for a
// file, so a program is never missing for a moment; a folder, and a
// program Windows is running, first step aside.
func swap(from, at string) error {
	if err := os.MkdirAll(filepath.Dir(at), 0o755); err != nil {
		return err
	}
	if os.Rename(from, at) == nil {
		return nil
	}
	if err := discard(at); err != nil {
		return err
	}
	return os.Rename(from, at)
}

// discard takes what is at a path out of the way, then removes it.
// Windows lets a program that runs be renamed and not removed, so its
// old file is left beside and goes on a later pass.
func discard(at string) error {
	old, _ := filepath.Glob(beside(at, "old-*"))
	for _, o := range old {
		os.RemoveAll(o)
	}
	if _, err := os.Lstat(at); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	aside := beside(at, "old-"+strings.TrimLeft(time.Now().UTC().Format("150405.000000000"), "0"))
	if err := os.Rename(at, aside); err != nil {
		return err
	}
	os.RemoveAll(aside)
	return nil
}

func beside(at, what string) string {
	return filepath.Join(filepath.Dir(at), "."+filepath.Base(at)+"."+what)
}
