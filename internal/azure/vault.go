package azure

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// VaultAudience is Key Vault's audience.
const VaultAudience = "https://vault.azure.net"

// SignES256 has a Key Vault key sign a sha256 digest. The key never
// leaves the vault. key is its address, https://<vault>/keys/<name>, with
// or without a version.
func SignES256(ctx context.Context, token func(context.Context) (string, error), key string, digest []byte) ([]byte, error) {
	u, err := url.Parse(key)
	if err != nil || u.Host == "" || !strings.HasPrefix(u.Path, "/keys/") {
		return nil, fmt.Errorf("%q is not a Key Vault key's address, https://<vault>/keys/<name>", key)
	}
	u = u.JoinPath("sign")
	u.RawQuery = "api-version=7.4"
	t, err := token(ctx)
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(map[string]string{"alg": "ES256", "value": base64.RawURLEncoding.EncodeToString(digest)})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+t)
	req.Header.Set("Content-Type", "application/json")
	res, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	said, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	var out struct {
		Value string `json:"value"`
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(said, &out); err != nil || res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the vault did not sign: status %d: %s", res.StatusCode, out.Error.Message)
	}
	return base64.RawURLEncoding.DecodeString(out.Value)
}
