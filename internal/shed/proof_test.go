package shed

import (
	"context"
	"errors"
	"strings"
	"testing"
)

const signer = "https://github.com/acme/orders/.github/workflows/build.yml@refs/heads/main"

// signed is a registry that holds one signed release.
type signed struct{ release Release }

func (s signed) Verify(_ context.Context, r Release) (string, error) {
	if r != s.release {
		return "", errors.New("no signature of " + r.Signer)
	}
	return "sha256:ab", nil
}

func proven(t *testing.T, lines string) []Proof {
	t.Helper()
	s, err := Parse([]byte(strings.Replace(good, "    source: github.com/acme/orders\n    version: 1.2.0\n",
		"    source: github.com/acme/orders\n    version: 1.2.0\n"+lines, 1)))
	if err != nil {
		t.Fatal(err)
	}
	return s.Prove(context.Background(), signed{Release{
		Artifact: "ghcr.io/acme/orders:plugin-1.2.0", Signer: signer, Issuer: "https://token.actions.githubusercontent.com"}})
}

func TestProveAdmitsTheSignedReleaseOfTheAdmittedVersion(t *testing.T) {
	got := proven(t, "    signer: "+signer+"\n    artifact: ghcr.io/acme/orders:plugin-{version}\n")
	if len(got) != 1 || got[0].Err != nil || got[0].Digest != "sha256:ab" || got[0].Tool.ID() != "plugin/orders" {
		t.Errorf("proofs = %+v", got)
	}
}

func TestProveRefusesWhatItsSignerDidNotSign(t *testing.T) {
	for name, lines := range map[string]string{
		"another signer":   "    signer: https://github.com/other/orders/.github/workflows/build.yml@refs/heads/main\n    artifact: ghcr.io/acme/orders:plugin-{version}\n",
		"another artifact": "    signer: " + signer + "\n    artifact: ghcr.io/other/orders:plugin-{version}\n",
		"no artifact":      "    signer: " + signer + "\n",
	} {
		if got := proven(t, lines); len(got) != 1 || got[0].Err == nil {
			t.Errorf("%s: proofs = %+v", name, got)
		}
	}
	if got := proven(t, ""); len(got) != 0 {
		t.Errorf("a tool with no signer has proofs %+v", got)
	}
}

func TestAShedSaysHowAReleaseIsProvenWhole(t *testing.T) {
	for want, lines := range map[string]string{
		"tools[0].signer":   "    signer: acme\n",
		"tools[0].artifact": "    artifact: ghcr.io/acme/orders:plugin-{version}\n",
		"must hold":         "    signer: " + signer + "\n    artifact: ghcr.io/acme/orders:latest\n",
	} {
		_, err := Parse([]byte(strings.Replace(good, "    version: 1.2.0\n", "    version: 1.2.0\n"+lines, 1)))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v", lines, err)
		}
	}
}

func TestAGitLabVouchesForItsOwnJobs(t *testing.T) {
	got, err := issuerOf("https://gitlab.example.com/acme/orders//.gitlab-ci.yml@refs/heads/main")
	if err != nil || got != "https://gitlab.example.com" {
		t.Errorf("issuer = %q, %v", got, err)
	}
}
