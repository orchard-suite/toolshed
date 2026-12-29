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
// another group. A person the tenant does not hold is in none.
func (d Directory) Members(ctx context.Context, person string, groups []string) ([]string, error) {
	id, err := d.find(ctx, person)
	if err != nil {
		return nil, err
	}
	if id == "" {
		return []string{}, nil
	}
	in := []string{}
	for start := 0; start < len(groups); start += checkMax {
		end := min(start+checkMax, len(groups))
		var got struct {
			Value []string `json:"value"`
		}
		body := map[string][]string{"groupIds": groups[start:end]}
		if err := d.do(ctx, http.MethodPost, "/users/"+url.PathEscape(id)+"/checkMemberGroups", body, &got); err != nil {
			return nil, err
		}
		in = append(in, got.Value...)
	}
	return in, nil
}

// find is the id of the one account person names, empty when the tenant
// holds none. A sign-in name is one account's alone, so it wins; a mail
// address is not, so one that several accounts carry names nobody, and
// is an error: guessing would give a person another's groups.
func (d Directory) find(ctx context.Context, person string) (string, error) {
	q := strings.ReplaceAll(person, "'", "''")
	var users struct {
		Value []struct {
			ID     string `json:"id"`
			SignIn string `json:"userPrincipalName"`
		} `json:"value"`
	}
	filter := url.Values{"$filter": {fmt.Sprintf("mail eq '%s' or userPrincipalName eq '%s'", q, q)}, "$select": {"id,userPrincipalName"}}
	if err := d.do(ctx, http.MethodGet, "/users?"+filter.Encode(), nil, &users); err != nil {
		return "", err
	}
	for _, u := range users.Value {
		if strings.EqualFold(u.SignIn, person) {
			return u.ID, nil
		}
	}
	switch len(users.Value) {
	case 0:
		return "", nil
	case 1:
		return users.Value[0].ID, nil
	}
	return "", fmt.Errorf("%d accounts share this mail address and none signs in with it", len(users.Value))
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
