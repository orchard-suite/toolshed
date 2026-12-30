package keep

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// An archive may hold this much, so a small file cannot fill a disk.
const (
	maxEntries  = 100_000
	maxUnpacked = 2 << 30
)

// Pack writes the folder dir as a tar.gz with nothing in it but names,
// bytes, and whether each file runs, so one folder always makes one
// digest. A link to a file is written as the file.
func Pack(dir string, w io.Writer) error {
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil || rel == "." {
			return err
		}
		fi, err := os.Stat(path)
		if err != nil {
			return err
		}
		if d.Type()&fs.ModeSymlink != 0 && fi.IsDir() {
			return fmt.Errorf("%s links to a folder, which an archive does not hold", rel)
		}
		h := &tar.Header{Name: filepath.ToSlash(rel), Mode: 0o644, ModTime: time.Unix(0, 0), Format: tar.FormatPAX}
		if fi.IsDir() {
			h.Typeflag, h.Name, h.Mode = tar.TypeDir, h.Name+"/", 0o755
			return tw.WriteHeader(h)
		}
		if !fi.Mode().IsRegular() {
			return fmt.Errorf("%s is not a file or a folder", rel)
		}
		if fi.Mode()&0o111 != 0 {
			h.Mode = 0o755
		}
		h.Typeflag, h.Size = tar.TypeReg, fi.Size()
		if err := tw.WriteHeader(h); err != nil {
			return err
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = io.Copy(tw, f)
		return err
	})
	return errors.Join(err, tw.Close(), gz.Close())
}

// Unpack puts a tar.gz into dir, which must not hold anything. It takes
// only files and folders that stay inside dir: no links, no devices.
func Unpack(r io.Reader, dir string) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	tr, left := tar.NewReader(gz), int64(maxUnpacked)
	for range maxEntries {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		name := filepath.Clean(filepath.FromSlash(h.Name))
		if name == "." || h.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		if !filepath.IsLocal(name) {
			return fmt.Errorf("the archive names %q, outside its folder", h.Name)
		}
		switch h.Typeflag {
		case tar.TypeDir:
			err = root.MkdirAll(name, 0o755)
		case tar.TypeReg:
			if left -= h.Size; left < 0 {
				return fmt.Errorf("the archive holds more than %d bytes", int64(maxUnpacked))
			}
			err = unpackFile(root, name, h, tr)
		default:
			return fmt.Errorf("the archive holds %q, which is not a file or a folder", h.Name)
		}
		if err != nil {
			return err
		}
	}
	return fmt.Errorf("the archive holds more than %d files", maxEntries)
}

func unpackFile(root *os.Root, name string, h *tar.Header, r io.Reader) error {
	if err := root.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return err
	}
	mode := fs.FileMode(0o644)
	if h.Mode&0o111 != 0 {
		mode = 0o755
	}
	f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, r)
	return errors.Join(err, f.Close())
}
