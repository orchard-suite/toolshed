// Package orrery is the second-yes port on an Orrery: a change that needs
// one is a run of an action the estate defines, asked for in the name of
// the person who pressed. A yes calls Toolshed back; a no is read from the
// run.
package orrery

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

	"github.com/orchard-suite/toolshed/internal/machines"
)

// Approvals asks an Orrery.
type Approvals struct {
	// URL is its machine port, and Web its own origin, where a person
	// opens a run.
	URL, Web string
	// Action is the action's id.
	Action string
	// Token is a machine access token whose role holds actions.ask and
	// actions.list.
	Token string
	HTTP  *http.Client
}

type run struct {
	ID        string `json:"id"`
	State     string `json:"state"`
	Summary   string `json:"summary"`
	DecidedBy string `json:"decidedBy"`
	Log       []struct {
		Message string `json:"message"`
	} `json:"log"`
}

func (r run) said() string {
	if n := len(r.Log); n > 0 {
		return r.Log[n-1].Message
	}
	return r.Summary
}

// Ask starts a run of the action. Its inputs are ask, this change's id;
// what, in one line; changes, one line each; and why it needs a yes.
func (o Approvals) Ask(ctx context.Context, a machines.Ask, title string, lines []string) (string, string, error) {
	in := map[string]string{"ask": a.ID, "what": title, "changes": strings.Join(lines, "\n"), "reason": strings.Join(a.Reasons, "\n"), "why": a.Why}
	var r run
	if err := o.call(ctx, http.MethodPost, "/v1/actions/"+url.PathEscape(o.Action)+"/run", map[string]any{"inputs": in, "for": a.By}, &r); err != nil {
		return "", "", err
	}
	if r.State == "failed" {
		return "", "", fmt.Errorf("the approval did not start: %s", r.said())
	}
	return r.ID, strings.TrimSuffix(o.Web, "/") + "/actions/runs/" + url.PathEscape(r.ID), nil
}

// Ended reads how the run stands.
func (o Approvals) Ended(ctx context.Context, a machines.Ask) (machines.AskState, string, error) {
	r, err := o.read(ctx, a)
	if err != nil {
		return "", "", err
	}
	switch r.State {
	case "declined", "returned":
		return machines.Declined, r.said(), nil
	case "cancelled":
		return machines.Withdrawn, r.said(), nil
	case "failed":
		return machines.Failed, r.said(), nil
	}
	return machines.Waiting, "", nil
}

// Approved reads whether the run was let go on. A run waits until somebody
// says yes, and calls Toolshed while it runs.
func (o Approvals) Approved(ctx context.Context, a machines.Ask) (string, bool, error) {
	r, err := o.read(ctx, a)
	return r.DecidedBy, err == nil && (r.State == "running" || r.State == "succeeded"), err
}

func (o Approvals) read(ctx context.Context, a machines.Ask) (run, error) {
	var r run
	err := o.call(ctx, http.MethodGet, "/v1/action-runs/"+url.PathEscape(a.Run)+"?for="+url.QueryEscape(a.By), nil, &r)
	return r, err
}

// Withdraw takes the run back.
func (o Approvals) Withdraw(ctx context.Context, a machines.Ask) error {
	return o.call(ctx, http.MethodPost, "/v1/action-runs/"+url.PathEscape(a.Run)+"/withdraw", map[string]string{"reason": "Taken back in Toolshed before it was decided."}, nil)
}

func (o Approvals) call(ctx context.Context, method, path string, body, into any) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var send io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		send = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimSuffix(o.URL, "/")+path, send)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+o.Token)
	req.Header.Set("Content-Type", "application/json")
	client := o.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("the approvals did not answer: %w", err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return err
	}
	if res.StatusCode/100 != 2 {
		var said struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(b, &said)
		return fmt.Errorf("the approvals answered %d: %s", res.StatusCode, said.Error)
	}
	if into == nil {
		return nil
	}
	return json.Unmarshal(b, into)
}
