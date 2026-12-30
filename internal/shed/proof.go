package shed

import (
	"context"
	"fmt"
	"net/url"
	"strings"
)

// Release is what a tool's shed entry says its admitted release is: where
// it is published, and who must have signed it.
type Release struct {
	// Artifact is the OCI reference of the admitted version.
	Artifact string
	// Signer is the identity the signature's certificate must carry, whole.
	Signer string
	// Issuer is who must have vouched for the signer.
	Issuer string
}

// Verifier checks a release's signature and answers the digest it is on.
type Verifier interface {
	Verify(ctx context.Context, r Release) (digest string, err error)
}

// Proof is what a tool's admitted release was found to be.
type Proof struct {
	Tool    Tool
	Release Release
	// Digest is what the signature is on: sha256:<hex>.
	Digest string
	// Err says why the release is not proven; nil when it is.
	Err error
}

// versionMark stands for the admitted version in a tool's artifact.
const versionMark = "{version}"

// Prove checks each tool that names its signer, in the shed's order: the
// admitted version must be published where the shed says and signed by
// exactly that signer. A tool that names no signer is not in the answer.
func (s *Shed) Prove(ctx context.Context, v Verifier) []Proof {
	var out []Proof
	for _, t := range s.Tools {
		if t.Signer == "" {
			continue
		}
		p := Proof{Tool: t}
		if p.Release, p.Err = t.release(); p.Err == nil {
			p.Digest, p.Err = v.Verify(ctx, p.Release)
		}
		out = append(out, p)
	}
	return out
}

func (t Tool) release() (Release, error) {
	if t.Artifact == "" {
		return Release{}, fmt.Errorf("names a signer and no artifact, so there is nothing to check")
	}
	if t.Version == "" {
		return Release{}, fmt.Errorf("names no version, so no release of it is admitted")
	}
	issuer, err := issuerOf(t.Signer)
	if err != nil {
		return Release{}, err
	}
	return Release{Artifact: strings.ReplaceAll(t.Artifact, versionMark, t.Version), Signer: t.Signer, Issuer: issuer}, nil
}

// issuerOf is who vouches for a forge's workflows: GitHub's own token
// service, or a GitLab's own address.
func issuerOf(signer string) (string, error) {
	u, err := url.Parse(signer)
	if err != nil || u.Scheme != "https" || u.Host == "" || strings.Trim(u.Path, "/") == "" {
		return "", fmt.Errorf("must be the whole address of the workflow that signs, such as https://github.com/<owner>/<repo>/.github/workflows/build.yml@refs/heads/main")
	}
	if u.Host == "github.com" {
		return "https://token.actions.githubusercontent.com", nil
	}
	return "https://" + u.Host, nil
}

// checkProof names what is wrong with how a tool says it is proven.
func (t Tool) checkProof(p string) Invalid {
	var out Invalid
	if t.Signer != "" {
		if _, err := issuerOf(t.Signer); err != nil {
			out = append(out, Issue{Path: p + ".signer", Message: err.Error()})
		}
	}
	if t.Artifact != "" {
		if t.Signer == "" {
			out = append(out, Issue{Path: p + ".artifact", Message: "names no signer to check it against"})
		}
		if !strings.Contains(t.Artifact, versionMark) {
			out = append(out, Issue{Path: p + ".artifact", Message: "must hold " + versionMark + " where the version goes, such as ghcr.io/<owner>/<repo>:plugin-{version}"})
		}
	}
	return out
}
