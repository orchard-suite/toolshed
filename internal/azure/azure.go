// Package azure signs Toolshed in to Azure as the pod's workload
// identity, with no secret: the federated token the cluster mounts is
// traded for a token for one audience.
package azure

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

// PostgresAudience is Azure Database for PostgreSQL's audience.
const PostgresAudience = "https://ossrdbms-aad.database.windows.net"

// Identity is what the azure-identity ConfigMap gives a pod.
type Identity struct {
	TenantID, ClientID, TokenFile, AuthorityHost string
}

// FromEnv reads the identity from the environment the ConfigMap sets.
func FromEnv() (Identity, error) {
	id := Identity{
		TenantID:      os.Getenv("AZURE_TENANT_ID"),
		ClientID:      os.Getenv("AZURE_CLIENT_ID"),
		TokenFile:     os.Getenv("AZURE_FEDERATED_TOKEN_FILE"),
		AuthorityHost: os.Getenv("AZURE_AUTHORITY_HOST"),
	}
	if id.TenantID == "" || id.ClientID == "" || id.TokenFile == "" {
		return id, errors.New("AZURE_TENANT_ID, AZURE_CLIENT_ID, and AZURE_FEDERATED_TOKEN_FILE must be set")
	}
	if id.AuthorityHost == "" {
		id.AuthorityHost = "https://login.microsoftonline.com/"
	}
	return id, nil
}

// Tokens gives tokens for an audience, signing in again a few minutes
// before the last one expires.
func Tokens(id Identity, audience string) func(context.Context) (string, error) {
	var (
		mu    sync.Mutex
		token string
		renew time.Time
	)
	return func(ctx context.Context) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		if token != "" && time.Now().Before(renew) {
			return token, nil
		}
		t, life, err := signIn(ctx, id, audience)
		if err != nil {
			return "", err
		}
		token, renew = t, time.Now().Add(life-5*time.Minute)
		return token, nil
	}
}

// signIn trades the service account token for a token for audience, and
// says how long it lives. The kubelet rotates the file, so it is read on
// every sign-in.
func signIn(ctx context.Context, id Identity, audience string) (string, time.Duration, error) {
	assertion, err := os.ReadFile(id.TokenFile)
	if err != nil {
		return "", 0, fmt.Errorf("service account token: %w", err)
	}
	form := url.Values{
		"grant_type":            {"client_credentials"},
		"client_id":             {id.ClientID},
		"scope":                 {audience + "/.default"},
		"client_assertion_type": {"urn:ietf:params:oauth:client-assertion-type:jwt-bearer"},
		"client_assertion":      {strings.TrimSpace(string(assertion))},
	}
	endpoint := strings.TrimSuffix(id.AuthorityHost, "/") + "/" + id.TenantID + "/oauth2/v2.0/token"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return "", 0, err
	}
	defer res.Body.Close()
	var out struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
		Error       string `json:"error_description"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		return "", 0, fmt.Errorf("token: %w", err)
	}
	if out.AccessToken == "" {
		return "", 0, fmt.Errorf("token: %s", out.Error)
	}
	return out.AccessToken, time.Duration(out.ExpiresIn) * time.Second, nil
}
