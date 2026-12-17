// Package entra reads a person's groups from Microsoft Entra ID over
// Microsoft Graph, for rings that name groups. It needs User.Read.All and
// GroupMember.Read.All as application permissions.
package entra

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Audience is the audience of a token for Microsoft Graph.
const Audience = "https://graph.microsoft.com"

// checkMax is how many groups Graph checks in one call.
const checkMax = 20

// Directory reads the tenant a token signs in to.
type Directory struct {
	// Base is Graph's v1.0 address; empty is Microsoft's.
	Base   string
	Token  func(context.Context) (string, error)
	Client *http.Client
}

// Members answers which of groups person is in, directly or through
// another group. A person is found by mail or by sign-in name; a person
// the tenant does not hold is in none.
func (d Directory) Members(ctx context.Context, person string, groups []string) ([]string, error) {
	q := strings.ReplaceAll(person, "'", "''")
	var users struct {
		Value []struct {
			ID string `json:"id"`
		} `json:"value"`
	}
	filter := url.Values{"$filter": {fmt.Sprintf("mail eq '%s' or userPrincipalName eq '%s'", q, q)}, "$select": {"id"}}
	if err := d.do(ctx, http.MethodGet, "/users?"+filter.Encode(), nil, &users); err != nil {
		return nil, err
	}
	if len(users.Value) == 0 {
		return []string{}, nil
	}
	in := []string{}
	for start := 0; start < len(groups); start += checkMax {
		end := min(start+checkMax, len(groups))
		var got struct {
			Value []string `json:"value"`
		}
		body := map[string][]string{"groupIds": groups[start:end]}
		if err := d.do(ctx, http.MethodPost, "/users/"+url.PathEscape(users.Value[0].ID)+"/checkMemberGroups", body, &got); err != nil {
			return nil, err
		}
		in = append(in, got.Value...)
	}
	return in, nil
}

func (d Directory) do(ctx context.Context, method, path string, body, out any) error {
	base := d.Base
	if base == "" {
		base = "https://graph.microsoft.com/v1.0"
	}
	var payload io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		payload = bytes.NewReader(b)
	}
	token, err := d.Token(ctx)
	if err != nil {
		return fmt.Errorf("sign in to Graph: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, payload)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	client := d.Client
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		var e struct {
			Error struct{ Code string } `json:"error"`
		}
		_ = json.Unmarshal(b, &e)
		return fmt.Errorf("graph %s %s: %d %s", method, req.URL.Path, resp.StatusCode, e.Error.Code)
	}
	return json.Unmarshal(b, out)
}
