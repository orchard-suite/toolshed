package keep

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"io"
	"testing"
)

func writeTar(t *testing.T, w io.Writer, name string) {
	t.Helper()
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	err := tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Size: 1, Mode: 0o644})
	_, werr := tw.Write([]byte("x"))
	if err := errors.Join(err, werr, tw.Close(), gz.Close()); err != nil {
		t.Fatal(err)
	}
}
