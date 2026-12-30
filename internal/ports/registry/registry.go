// Package registry is the list port: the estate's container registry
// holds the signed list and the files it names as one artifact. Push puts
// one there, from the estate's pipeline; Lists reads the newest and gets
// its files by digest, for the hub.
package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2"
	"oras.land/oras-go/v2/content"
	"oras.land/oras-go/v2/registry/remote"
	"oras.land/oras-go/v2/registry/remote/auth"
	"oras.land/oras-go/v2/registry/remote/credentials"
	"oras.land/oras-go/v2/registry/remote/retry"

	"github.com/orchard-suite/toolshed/internal/azure"
	"github.com/orchard-suite/toolshed/internal/list"
	"github.com/orchard-suite/toolshed/reader/keep"
)

// The artifact's types.
const (
	ArtifactType  = "application/vnd.orchard-suite.toolshed-list.v1"
	listType      = ArtifactType + "+json"
	signatureType = ArtifactType + ".signature"
	fileType      = "application/octet-stream"
)

// maxList is the largest list read into memory.
const maxList = 4 << 20

// repository is the repository a reference names, signed in to.
func repository(ref string) (*remote.Repository, error) {
	repo, err := remote.NewRepository(ref)
	if err != nil {
		return nil, fmt.Errorf("%q: %w", ref, err)
	}
	if repo.Reference.Reference == "" {
		return nil, fmt.Errorf("%q names no tag", ref)
	}
	host := repo.Reference.Registry
	if name, _, _ := strings.Cut(host, ":"); name == "localhost" || name == "127.0.0.1" {
		repo.PlainHTTP = true
	}
	cred, err := credential(host)
	if err != nil {
		return nil, err
	}
	repo.Client = &auth.Client{Client: retry.DefaultClient, Cache: auth.NewCache(), Credential: cred}
	return repo, nil
}

// credential signs in with what docker has saved, and to an Azure
// registry it has nothing for, as the pod's workload identity.
func credential(host string) (auth.CredentialFunc, error) {
	store, err := credentials.NewStoreFromDocker(credentials.StoreOptions{})
	if err != nil {
		return nil, err
	}
	saved := credentials.Credential(store)
	if !strings.HasSuffix(host, ".azurecr.io") {
		return saved, nil
	}
	id, err := azure.FromEnv()
	if err != nil {
		return saved, nil
	}
	token := azure.Tokens(id, "https://containerregistry.azure.net")
	return func(ctx context.Context, at string) (auth.Credential, error) {
		if c, err := saved(ctx, at); err == nil && c != auth.EmptyCredential {
			return c, nil
		}
		t, err := token(ctx)
		if err != nil {
			return auth.EmptyCredential, err
		}
		refresh, err := exchange(ctx, host, id.TenantID, t)
		return auth.Credential{RefreshToken: refresh}, err
	}, nil
}

// exchange trades an Entra token for the registry's own.
func exchange(ctx context.Context, host, tenant, token string) (string, error) {
	form := url.Values{"grant_type": {"access_token"}, "service": {host}, "tenant": {tenant}, "access_token": {token}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+host+"/oauth2/exchange", strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := retry.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	var out struct {
		RefreshToken string `json:"refresh_token"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&out); err != nil || out.RefreshToken == "" {
		return "", fmt.Errorf("%s did not trade the identity's token: status %d", host, res.StatusCode)
	}
	return out.RefreshToken, nil
}

// Push puts a built, signed folder at ref, and at its serial's own tag,
// so an older one can be looked at. Files the registry has stay.
func Push(ctx context.Context, dir, ref string) (string, error) {
	repo, err := repository(ref)
	if err != nil {
		return "", err
	}
	raw, err := os.ReadFile(filepath.Join(dir, list.ListFile))
	if err != nil {
		return "", err
	}
	sig, err := os.ReadFile(filepath.Join(dir, list.SignatureFile))
	if err != nil {
		return "", fmt.Errorf("the list is not signed: %w", err)
	}
	var l keep.List
	if err := json.Unmarshal(raw, &l); err != nil {
		return "", err
	}
	layers := []ocispec.Descriptor{}
	for _, b := range []struct {
		media, title string
		body         []byte
	}{{listType, list.ListFile, raw}, {signatureType, list.SignatureFile, sig}} {
		d, err := oras.PushBytes(ctx, repo, b.media, b.body)
		if err != nil {
			return "", fmt.Errorf("push %s: %w", b.title, err)
		}
		d.Annotations = map[string]string{ocispec.AnnotationTitle: b.title}
		layers = append(layers, d)
	}
	seen := map[string]bool{}
	for _, t := range l.Tools {
		for _, f := range t.Files {
			if seen[f.SHA256] {
				continue
			}
			seen[f.SHA256] = true
			d := blob(f)
			if err := pushFile(ctx, repo, filepath.Join(dir, list.Files, f.SHA256), d); err != nil {
				return "", fmt.Errorf("push %s: %w", t.ID(), err)
			}
			d.Annotations = map[string]string{ocispec.AnnotationTitle: strings.Join([]string{t.Kind, t.Name, t.Version, f.OS, f.Arch}, "_")}
			layers = append(layers, d)
		}
	}
	m, err := oras.PackManifest(ctx, repo, oras.PackManifestVersion1_1, ArtifactType, oras.PackManifestOptions{Layers: layers})
	if err != nil {
		return "", err
	}
	for _, tag := range []string{strconv.FormatInt(l.Serial, 10), repo.Reference.Reference} {
		if err := repo.Tag(ctx, m, tag); err != nil {
			return "", err
		}
	}
	return m.Digest.String(), nil
}

func blob(f keep.File) ocispec.Descriptor {
	return ocispec.Descriptor{MediaType: fileType, Digest: digest.NewDigestFromEncoded(digest.SHA256, f.SHA256), Size: f.Size}
}

func pushFile(ctx context.Context, repo *remote.Repository, path string, d ocispec.Descriptor) error {
	if ok, err := repo.Blobs().Exists(ctx, d); err != nil || ok {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return repo.Blobs().Push(ctx, d, f)
}

// Lists reads the estate's list from its registry, and again each time
// the tag moves.
type Lists struct {
	repo  *remote.Repository
	every time.Duration
	log   *slog.Logger

	mu      sync.RWMutex
	current *List
	seen    digest.Digest
}

// List is one signed list, as it was pushed.
type List struct {
	Raw, Signature []byte
	List           keep.List
}

// Open reads the list at ref. One that cannot be read now is read later:
// machines keep what they have meanwhile.
func Open(ctx context.Context, ref string, every time.Duration, log *slog.Logger) (*Lists, error) {
	repo, err := repository(ref)
	if err != nil {
		return nil, err
	}
	l := &Lists{repo: repo, every: every, log: log}
	l.refresh(ctx)
	return l, nil
}

// Current is the newest list read, or nil.
func (l *Lists) Current() *List {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.current
}

// Watch reads the list again when its tag moves, until ctx ends.
func (l *Lists) Watch(ctx context.Context) {
	tick := time.NewTicker(l.every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			l.refresh(ctx)
		}
	}
}

func (l *Lists) refresh(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	at, err := l.repo.Resolve(ctx, l.repo.Reference.Reference)
	if err == nil && at.Digest != l.seen {
		var got *List
		if got, err = l.read(ctx, at); err == nil {
			l.mu.Lock()
			l.current = got
			l.mu.Unlock()
			l.seen = at.Digest
			l.log.Info("list.loaded", "component", "list", "serial", got.List.Serial, "tools", len(got.List.Tools), "shed", got.List.Shed)
		}
	}
	if err != nil && ctx.Err() == nil {
		l.log.Error("list.failed", "component", "list", "error", err.Error())
	}
}

func (l *Lists) read(ctx context.Context, at ocispec.Descriptor) (*List, error) {
	b, err := content.FetchAll(ctx, l.repo, at)
	if err != nil {
		return nil, err
	}
	var m ocispec.Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	if m.ArtifactType != ArtifactType {
		return nil, fmt.Errorf("%s is not a Toolshed list", l.repo.Reference)
	}
	got := &List{}
	for _, d := range m.Layers {
		if d.MediaType != listType && d.MediaType != signatureType {
			continue
		}
		if d.Size > maxList {
			return nil, errors.New("the list is too large")
		}
		b, err := content.FetchAll(ctx, l.repo.Blobs(), d)
		if err != nil {
			return nil, err
		}
		if d.MediaType == listType {
			got.Raw = b
		} else {
			got.Signature = b
		}
	}
	if err := json.Unmarshal(got.Raw, &got.List); err != nil {
		return nil, fmt.Errorf("the list cannot be read: %w", err)
	}
	return got, got.List.Check()
}

// File opens a file the list names.
func (l *Lists) File(ctx context.Context, f keep.File) (io.ReadCloser, error) {
	return l.repo.Blobs().Fetch(ctx, blob(f))
}
