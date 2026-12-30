// Package cosign checks a release's keyless signature with the cosign
// command, which knows every form a registry keeps one in.
package cosign

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"github.com/orchard-suite/toolshed/internal/shed"
)

// Command runs cosign from the PATH.
type Command struct{}

// Verify answers the digest the signature is on. It fails unless the
// certificate names exactly the signer and the issuer.
func (Command) Verify(ctx context.Context, r shed.Release) (string, error) {
	cmd := exec.CommandContext(ctx, "cosign", "verify",
		"--certificate-identity", r.Signer, "--certificate-oidc-issuer", r.Issuer, "--output", "json", "--", r.Artifact)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return "", errors.New("cosign is not on the PATH, and it is what checks a signature")
		}
		return "", fmt.Errorf("%s is not proven: %s", r.Artifact, reason(stderr.String(), err))
	}
	return signed(stdout.Bytes())
}

// signed reads the one digest the signatures cosign found are on.
func signed(out []byte) (string, error) {
	var found []struct {
		Critical struct {
			Image struct {
				Digest string `json:"docker-manifest-digest"`
			} `json:"image"`
		} `json:"critical"`
	}
	if err := json.Unmarshal(out, &found); err != nil {
		return "", fmt.Errorf("cosign's answer is not one this reads: %w", err)
	}
	digest := ""
	for _, f := range found {
		if d := f.Critical.Image.Digest; digest == "" {
			digest = d
		} else if d != digest {
			return "", errors.New("cosign found signatures on two digests")
		}
	}
	if !strings.HasPrefix(digest, "sha256:") {
		return "", errors.New("cosign named no digest")
	}
	return digest, nil
}

// reason is the line of cosign's that says why.
func reason(said string, err error) string {
	for _, line := range strings.Split(said, "\n") {
		if why, ok := strings.CutPrefix(strings.TrimSpace(line), "Error: "); ok {
			return why
		}
	}
	return err.Error()
}
