package app

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	ggcr "github.com/google/go-containerregistry/pkg/registry"

	"github.com/orchard-suite/platformkit/v3/device/devicetest"
	"github.com/orchard-suite/toolshed/internal/list"
	"github.com/orchard-suite/toolshed/internal/ports/registry"
	"github.com/orchard-suite/toolshed/internal/shed"
	"github.com/orchard-suite/toolshed/internal/tender"
	"github.com/orchard-suite/toolshed/reader/keep"
)

const keptShed = `version: 1
marketplaces:
  - {name: shop, source: "github:acme/plugins"}
tools:
  - {name: orders, kind: plugin, marketplace: shop, source: github.com/acme/orders, version: 1.2.0}
  - {name: refunds, kind: plugin, marketplace: shop, source: github.com/acme/refunds, version: 0.4.0, for: [everyone]}
  - {name: till, kind: cli, source: github.com/acme/till, version: 3.0.0}
  - {name: unlaid, kind: cli, source: github.com/acme/unlaid, version: 1.0.0}
packs:
  - {name: laptop, targets: [laptop], tools: [orders, till, unlaid], rings: [{name: everyone}]}
`

// pushed builds, signs, and pushes a list for a shed to a registry of its
// own, and answers its reference and the key a machine checks it with.
func pushed(t *testing.T, shedYAML string) (string, *ecdsa.PublicKey) {
	t.Helper()
	dir := t.TempDir()
	lay := func(at, text string) {
		at = filepath.Join(dir, "laid", at)
		if err := errors.Join(os.MkdirAll(filepath.Dir(at), 0o755), os.WriteFile(at, []byte(text), 0o755)); err != nil {
			t.Fatal(err)
		}
	}
	lay("plugin/orders/1.2.0/.claude-plugin/plugin.json", `{"name":"orders","version":"1.2.0"}`)
	lay("plugin/refunds/0.4.0/.claude-plugin/plugin.json", `{"name":"refunds","version":"0.4.0"}`)
	lay("cli/till/3.0.0/till-darwin-arm64", "#!/bin/sh\necho 3\n")
	s, issues := shed.Parse([]byte(shedYAML))
	if issues != nil {
		t.Fatal(issues)
	}
	out := filepath.Join(dir, "out")
	b, err := list.Build(s, filepath.Join(dir, "laid"), out, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(b.List.Tools) != 3 || !slices.Equal(b.Without, []string{"cli/unlaid"}) {
		t.Fatalf("the list holds %d tools, without %v", len(b.List.Tools), b.Without)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	pemAt := filepath.Join(dir, "key.pem")
	os.WriteFile(pemAt, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0o600)
	sign, err := list.KeyFile(pemAt)
	if err != nil {
		t.Fatal(err)
	}
	other, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err := list.Sign(out, sign, []*ecdsa.PublicKey{&other.PublicKey}); err == nil {
		t.Fatal("a list signed with a key machines do not hold leaves the pipeline")
	}
	if err := list.Sign(out, sign, []*ecdsa.PublicKey{&key.PublicKey}); err != nil {
		t.Fatal(err)
	}
	reg := httptest.NewServer(ggcr.New(ggcr.Logger(log.New(io.Discard, "", 0))))
	t.Cleanup(reg.Close)
	ref := strings.TrimPrefix(reg.URL, "http://") + "/shop/tools:current"
	if _, err := registry.Push(context.Background(), out, ref); err != nil {
		t.Fatal(err)
	}
	return ref, &key.PublicKey
}

// laptop asks the harness's Toolshed as Tender does.
type laptop struct {
	h   *harness
	dev devicetest.Issued
}

func (l laptop) get(path, mark string) (*http.Response, error) {
	req, _ := http.NewRequest("GET", l.h.srv.URL+path, nil)
	if mark != "" {
		req.Header.Set("If-None-Match", mark)
	}
	if err := devicetest.Sign(req, l.dev.Key, l.dev.Chain, l.h.srv.URL); err != nil {
		return nil, err
	}
	return http.DefaultClient.Do(req)
}

func (l laptop) Tools(_ context.Context, mark string) ([]byte, string, bool, error) {
	res, err := l.get(tender.ToolsPath, mark)
	if err != nil {
		return nil, "", false, err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if res.StatusCode != 200 && res.StatusCode != 304 {
		err = fmt.Errorf("status %d: %s", res.StatusCode, b)
	}
	return b, res.Header.Get("ETag"), res.StatusCode == 304, err
}

func (l laptop) file(sum string) (int, []byte) {
	res, err := l.get(tender.Path+"/files/"+sum, "")
	if err != nil {
		l.h.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, b
}

func (l laptop) File(_ context.Context, sum string, to io.Writer) error {
	code, b := l.file(sum)
	if code != 200 {
		return fmt.Errorf("status %d: %s", code, b)
	}
	_, err := to.Write(b)
	return err
}

// TestALaptopMatchesWhatAnAdminGivesAndTakes walks the whole road: the
// pipeline's list, the registry, the hub, a give and a take, and the
// machine that asks.
func TestALaptopMatchesWhatAnAdminGivesAndTakes(t *testing.T) {
	h := startWith(t, keptShed)
	ref, key := pushed(t, keptShed)
	ctx := context.Background()
	var err error
	if h.app.Lists, err = registry.Open(ctx, ref, time.Minute, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	h.srv.Config.Handler = served(t, h.app)
	lap := laptop{h: h, dev: h.dev}
	home := t.TempDir()
	k := keep.Keeper{Toolshed: lap, Keys: []*ecdsa.PublicKey{key}, Dir: filepath.Join(home, "state"), Home: home, OS: "darwin", Arch: "arm64"}
	pass := func() keep.Pass {
		t.Helper()
		p, err := k.Keep(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	if p := pass(); !slices.Equal(p.Got, []string{"plugin/orders", "cli/till"}) {
		t.Fatalf("a new laptop got %v", p.Got)
	}
	if p := pass(); len(p.Got)+len(p.Gone) != 0 {
		t.Fatalf("nothing changed, and the laptop did %+v", p)
	}
	l := h.app.Lists.Current().List
	refunds, _ := l.Tool("plugin/refunds")
	if code, _ := lap.file(refunds.Files[0].SHA256); code != 404 {
		t.Fatalf("a laptop gets a file of a tool its person does not hold: %d", code)
	}
	change := func(tool string, give bool) {
		t.Helper()
		if _, err := h.app.Machines.Change(ctx, []shed.Change{{Person: "a@example.com", Tool: tool, Give: give}}, "admin@example.com", ""); err != nil {
			t.Fatal(err)
		}
	}
	change("plugin/refunds", true)
	change("plugin/orders", false)
	if p := pass(); !slices.Equal(p.Got, []string{"plugin/refunds"}) || !slices.Equal(p.Gone, []string{"plugin/orders"}) {
		t.Fatalf("after a give and a take the laptop did %+v", p)
	}
	unsigned, err := http.Get(h.srv.URL + tender.ToolsPath)
	if err != nil {
		t.Fatal(err)
	}
	unsigned.Body.Close()
	if unsigned.StatusCode != 401 {
		t.Fatalf("a request no device signed: %d", unsigned.StatusCode)
	}
}
