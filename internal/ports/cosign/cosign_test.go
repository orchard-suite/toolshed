package cosign

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orchard-suite/toolshed/internal/shed"
)

var release = shed.Release{Artifact: "ghcr.io/acme/orders:plugin-1.2.0",
	Signer: "https://github.com/acme/orders/.github/workflows/build.yml@refs/heads/main", Issuer: "https://token.actions.githubusercontent.com"}

// answers puts a made-up cosign first on the PATH. It keeps the arguments
// it was given in the file this answers.
func answers(t *testing.T, script string) string {
	t.Helper()
	dir := t.TempDir()
	asked := filepath.Join(dir, "asked")
	if err := os.WriteFile(filepath.Join(dir, "cosign"), []byte("#!/bin/sh\necho \"$@\" > '"+asked+"'\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":/usr/bin:/bin")
	return asked
}

func TestVerifyAnswersTheDigestTheSignerSigned(t *testing.T) {
	asked := answers(t, `echo '[{"critical":{"image":{"docker-manifest-digest":"sha256:ab"}}}]'`)
	got, err := Command{}.Verify(context.Background(), release)
	if err != nil || got != "sha256:ab" {
		t.Fatalf("digest = %q, %v", got, err)
	}
	args, _ := os.ReadFile(asked)
	for _, want := range []string{"--certificate-identity " + release.Signer, "--certificate-oidc-issuer " + release.Issuer, "-- " + release.Artifact} {
		if !strings.Contains(string(args), want) {
			t.Errorf("cosign was asked %q, without %q", args, want)
		}
	}
}

func TestVerifyRefusesWhatCosignDoes(t *testing.T) {
	for want, script := range map[string]string{
		"no matching signatures": "echo 'Error: no matching signatures' >&2\nexit 10",
		"named no digest":        "echo '[]'",
		"two digests":            `echo '[{"critical":{"image":{"docker-manifest-digest":"sha256:ab"}}},{"critical":{"image":{"docker-manifest-digest":"sha256:cd"}}}]'`,
	} {
		answers(t, script)
		if got, err := (Command{}).Verify(context.Background(), release); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: digest = %q, %v", want, got, err)
		}
	}
	t.Setenv("PATH", t.TempDir())
	if _, err := (Command{}).Verify(context.Background(), release); err == nil || !strings.Contains(err.Error(), "not on the PATH") {
		t.Errorf("with no cosign: %v", err)
	}
}
