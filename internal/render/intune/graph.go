package intune

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// GraphAudience is the audience of a token for Microsoft Graph.
const GraphAudience = "https://graph.microsoft.com"

// HTTP is Graph over HTTP. It needs DeviceManagementConfiguration and
// DeviceManagementScripts, read and write.
type HTTP struct {
	// Base is Graph's deviceManagement address; empty is Graph's beta.
	Base   string
	Token  func(context.Context) (string, error)
	Client *http.Client
}

func (h HTTP) base() string {
	if h.Base != "" {
		return h.Base
	}
	return "https://graph.microsoft.com/beta/deviceManagement"
}

func (h HTTP) do(ctx context.Context, method, addr string, body any, out any) error {
	var payload []byte
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return err
		}
	}
	client := h.Client
	if client == nil {
		client = &http.Client{Timeout: time.Minute}
	}
	for attempt := 0; ; attempt++ {
		token, err := h.Token(ctx)
		if err != nil {
			return fmt.Errorf("sign in to Graph: %w", err)
		}
		req, err := http.NewRequestWithContext(ctx, method, addr, bytes.NewReader(payload))
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()
		if (resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500) && attempt < 4 {
			wait := time.Duration(attempt+1) * 2 * time.Second
			if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil {
				wait = time.Duration(s) * time.Second
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(wait):
			}
			continue
		}
		if resp.StatusCode >= 300 {
			var e struct {
				Error struct{ Code, Message string } `json:"error"`
			}
			_ = json.Unmarshal(b, &e)
			return fmt.Errorf("%s %s: %d %s %s", method, req.URL.Path, resp.StatusCode, e.Error.Code, e.Error.Message)
		}
		if out != nil && len(b) > 0 {
			return json.Unmarshal(b, out)
		}
		return nil
	}
}

func (h HTTP) List(ctx context.Context, c Collection) ([]Existing, error) {
	var out []Existing
	addr := h.base() + "/" + string(c) + "?$select=id,displayName,description"
	for addr != "" {
		var page struct {
			Value []struct {
				ID          string `json:"id"`
				DisplayName string `json:"displayName"`
				Description string `json:"description"`
			} `json:"value"`
			Next string `json:"@odata.nextLink"`
		}
		if err := h.do(ctx, http.MethodGet, addr, nil, &page); err != nil {
			return nil, err
		}
		for _, v := range page.Value {
			out = append(out, Existing{ID: v.ID, Name: v.DisplayName, Description: v.Description})
		}
		addr = page.Next
	}
	return out, nil
}

func (h HTTP) Create(ctx context.Context, c Collection, body map[string]any) (string, error) {
	var made struct {
		ID string `json:"id"`
	}
	if err := h.do(ctx, http.MethodPost, h.base()+"/"+string(c), body, &made); err != nil {
		return "", err
	}
	return made.ID, nil
}

func (h HTTP) Update(ctx context.Context, c Collection, id string, body map[string]any) error {
	return h.do(ctx, http.MethodPatch, h.base()+"/"+string(c)+"/"+url.PathEscape(id), body, nil)
}

func (h HTTP) Delete(ctx context.Context, c Collection, id string) error {
	return h.do(ctx, http.MethodDelete, h.base()+"/"+string(c)+"/"+url.PathEscape(id), nil, nil)
}

// Assign replaces an object's assignments with the groups, and keeps it
// from the groups in exclude: Intune lets an exclusion win.
func (h HTTP) Assign(ctx context.Context, c Collection, id string, groups, exclude []string, at string) error {
	return h.do(ctx, http.MethodPost, h.base()+"/"+string(c)+"/"+url.PathEscape(id)+"/assign", assignment(c, groups, exclude, at), nil)
}

// assignment is the body Graph's assign takes for each collection.
func assignment(c Collection, groups, exclude []string, at string) map[string]any {
	list := make([]map[string]any, 0, len(groups)+len(exclude))
	for _, g := range exclude {
		target := map[string]any{"@odata.type": "#microsoft.graph.exclusionGroupAssignmentTarget", "groupId": g}
		switch c {
		case HealthScripts:
			list = append(list, map[string]any{
				"@odata.type":          "#microsoft.graph.deviceHealthScriptAssignment",
				"target":               target,
				"runRemediationScript": false,
			})
		default:
			list = append(list, map[string]any{"target": target})
		}
	}
	for _, g := range groups {
		target := map[string]any{"@odata.type": "#microsoft.graph.groupAssignmentTarget", "groupId": g}
		switch c {
		case HealthScripts:
			list = append(list, map[string]any{
				"@odata.type":          "#microsoft.graph.deviceHealthScriptAssignment",
				"target":               target,
				"runRemediationScript": true,
				"runSchedule": map[string]any{
					"@odata.type": "#microsoft.graph.deviceHealthScriptDailySchedule",
					"interval":    1,
					"time":        at + ":00.0000000",
					"useUtc":      false,
				},
			})
		default:
			list = append(list, map[string]any{"target": target})
		}
	}
	switch c {
	case HealthScripts:
		return map[string]any{"deviceHealthScriptAssignments": list}
	case ShellScripts:
		return map[string]any{"deviceManagementScriptAssignments": list}
	default:
		return map[string]any{"assignments": list}
	}
}
