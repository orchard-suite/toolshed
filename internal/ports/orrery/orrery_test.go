package orrery

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/orchard-suite/toolshed/internal/machines"
	"github.com/orchard-suite/toolshed/internal/shed"
)

// A run is asked for in the name of whoever pressed, and one that ended
// with no yes is never read as still waiting.
func TestARunIsAskedForInAPersonsName(t *testing.T) {
	state := "awaiting"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.Method + " " + r.URL.RequestURI() {
		case "POST /v1/actions/give_tool/run":
			var ask struct {
				For    string            `json:"for"`
				Inputs map[string]string `json:"inputs"`
			}
			if err := json.NewDecoder(r.Body).Decode(&ask); err != nil || ask.For != "lead@example.com" || ask.Inputs["ask"] != "a1" {
				t.Errorf("%+v %v", ask, err)
			}
		case "GET /v1/action-runs/r1?for=lead%40example.com":
		default:
			t.Errorf("%s %s", r.Method, r.URL)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "r1", "state": state, "decidedBy": "owner@example.com", "log": []map[string]string{{"message": "not this quarter"}}})
	}))
	defer srv.Close()
	o := Approvals{URL: srv.URL, Web: "https://orrery.example.com", Action: "give_tool", Token: "key"}
	a := machines.Ask{ID: "a1", By: "lead@example.com", Changes: []shed.Change{{Person: "bob@example.com", Tool: "orders", Give: true}}}
	run, url, err := o.Ask(context.Background(), a, "Give orders to bob@example.com", []string{"Give orders to bob@example.com"})
	if err != nil || run != "r1" || url != "https://orrery.example.com/actions/runs/r1" {
		t.Fatalf("%q %q %v", run, url, err)
	}
	a.Run = run
	for in, want := range map[string]machines.AskState{"awaiting": machines.Waiting, "running": machines.Waiting, "declined": machines.Declined, "returned": machines.Declined, "cancelled": machines.Withdrawn, "failed": machines.Failed} {
		state = in
		if got, _, err := o.Ended(context.Background(), a); err != nil || got != want {
			t.Errorf("%s: %s %v, want %s", in, got, err, want)
		}
	}
	for in, want := range map[string]bool{"awaiting": false, "queued": false, "running": true, "succeeded": true, "declined": false, "returned": false, "cancelled": false, "failed": false, "unknown": false} {
		state = in
		if by, got, err := o.Approved(context.Background(), a); err != nil || got != want || by != "owner@example.com" {
			t.Errorf("%s: a yes from %q is %v %v, want %v", in, by, got, err, want)
		}
	}
	o.Token = "wrong"
	if _, ok, err := o.Approved(context.Background(), a); ok || err == nil {
		t.Error("approvals that do not answer were read as a yes")
	}
	if _, _, err := o.Ask(context.Background(), a, "", nil); err == nil {
		t.Error("a refused ask looked sent")
	}
}
