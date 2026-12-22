package intune

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

// memory is Intune in memory.
type memory struct {
	objects  map[Collection]map[string]map[string]any
	assigns  map[string][]string
	excludes map[string][]string
	calls    []string
	next     int
}

func newMemory() *memory {
	return &memory{objects: map[Collection]map[string]map[string]any{}, assigns: map[string][]string{}, excludes: map[string][]string{}}
}

func (m *memory) List(_ context.Context, c Collection) ([]Existing, error) {
	var out []Existing
	for id, o := range m.objects[c] {
		d, _ := o["description"].(string)
		out = append(out, Existing{ID: id, Name: o["displayName"].(string), Description: d})
	}
	return out, nil
}

func (m *memory) Create(_ context.Context, c Collection, body map[string]any) (string, error) {
	m.next++
	id := fmt.Sprintf("id-%d", m.next)
	if m.objects[c] == nil {
		m.objects[c] = map[string]map[string]any{}
	}
	m.objects[c][id] = body
	m.calls = append(m.calls, "create "+body["displayName"].(string))
	return id, nil
}

func (m *memory) Update(_ context.Context, c Collection, id string, body map[string]any) error {
	m.objects[c][id] = body
	m.calls = append(m.calls, "update "+body["displayName"].(string))
	return nil
}

func (m *memory) Delete(_ context.Context, c Collection, id string) error {
	m.calls = append(m.calls, "delete "+m.objects[c][id]["displayName"].(string))
	delete(m.objects[c], id)
	return nil
}

func (m *memory) Assign(_ context.Context, _ Collection, id string, groups, exclude []string, _ string) error {
	m.assigns[id] = groups
	m.excludes[id] = exclude
	return nil
}

func actions(plan []Change) map[string]int {
	out := map[string]int{}
	for _, ch := range plan {
		out[ch.Action]++
	}
	return out
}

func TestApply(t *testing.T) {
	ctx := context.Background()
	m := newMemory()
	m.Create(ctx, ShellScripts, map[string]any{"displayName": "Someone else's script"})
	m.Create(ctx, ShellScripts, map[string]any{"displayName": "Toolshed | Retired pack | command lines (macOS)"})
	m.calls = nil

	r, _ := Of(parse(t, shedText))
	plan, err := Apply(ctx, m, "Toolshed", r.Objects, nil)
	if err != nil {
		t.Fatal(err)
	}
	if a := actions(plan); a["create"] != 6 || a["delete"] != 1 {
		t.Fatalf("first apply %v", a)
	}
	if last := m.calls[len(m.calls)-1]; last != "delete Toolshed | Retired pack | command lines (macOS)" {
		t.Errorf("a delete comes after every create, got %v", m.calls)
	}
	if _, ok := m.objects[ShellScripts]["id-1"]; !ok {
		t.Error("an object Toolshed does not own is never touched")
	}
	for id, o := range m.objects[HealthScripts] {
		if len(m.assigns[id]) == 0 || !strings.Contains(o["description"].(string), "toolshed:") {
			t.Errorf("%v is not assigned or marked", o["displayName"])
		}
	}

	again, err := Plan(ctx, m, "Toolshed", r.Objects)
	if err != nil {
		t.Fatal(err)
	}
	if a := actions(again); a["keep"] != 6 || len(a) != 1 {
		t.Errorf("a second plan with nothing changed keeps everything, got %v", a)
	}

	// The platform pack leaves the shed; the canary ring of Everyone
	// moves to another group.
	text := strings.Replace(shedText, "    tools: [orders, drafts]\n    rings:\n      - {name: everyone, groups: [PLATFORM]}\n", "    tools: []\n    rings:\n      - {name: everyone, groups: [PLATFORM]}\n", 1)
	text = strings.Replace(text, "groups: [CANARY]", "groups: [PLATFORM]", 1)
	r2, _ := Of(parse(t, text))
	m.calls = nil
	plan, err = Apply(ctx, m, "Toolshed", r2.Objects, nil)
	if err != nil {
		t.Fatal(err)
	}
	a := actions(plan)
	if a["delete"] != 2 || a["update"] != 4 || a["create"] != 0 {
		t.Errorf("dropping a pack's tools deletes its objects, and a group change updates the rest, got %v: %v", a, m.calls)
	}
}

func TestPlanRefusesAnObjectItDoesNotOwn(t *testing.T) {
	_, err := Plan(context.Background(), newMemory(), "Toolshed", []Object{{Collection: ShellScripts, Name: "Other | x"}})
	if err == nil {
		t.Error("an object outside the prefix must be refused")
	}
}

func TestGraph(t *testing.T) {
	var throttled atomic.Bool
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer t0ken" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		b, _ := io.ReadAll(r.Body)
		switch {
		case r.Method == http.MethodGet && r.URL.Query().Get("page") == "":
			if !throttled.Swap(true) {
				w.Header().Set("Retry-After", "0")
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			json.NewEncoder(w).Encode(map[string]any{
				"value":           []map[string]string{{"id": "1", "displayName": "a"}},
				"@odata.nextLink": "http://" + r.Host + r.URL.Path + "?page=2",
			})
		case r.Method == http.MethodGet:
			json.NewEncoder(w).Encode(map[string]any{"value": []map[string]string{{"id": "2", "displayName": "b", "description": "d"}}})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/assign"):
			bodies = append(bodies, string(b))
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost:
			w.WriteHeader(http.StatusCreated)
			fmt.Fprint(w, `{"id":"new"}`)
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":{"code":"BadRequest","message":"in use"}}`)
		}
	}))
	defer srv.Close()
	g := HTTP{Base: srv.URL + "/beta/deviceManagement", Token: func(context.Context) (string, error) { return "t0ken", nil }}
	ctx := context.Background()

	got, err := g.List(ctx, HealthScripts)
	if err != nil || len(got) != 2 || got[1] != (Existing{ID: "2", Name: "b", Description: "d"}) {
		t.Fatalf("list follows the next page after a throttle, got %v %v", got, err)
	}
	if id, err := g.Create(ctx, ShellScripts, map[string]any{}); err != nil || id != "new" {
		t.Errorf("create %q %v", id, err)
	}
	if err := g.Delete(ctx, ShellScripts, "1"); err == nil || !strings.Contains(err.Error(), "in use") {
		t.Errorf("an error names Graph's message, got %v", err)
	}
	g.Assign(ctx, HealthScripts, "1", []string{canary}, nil, "09:30")
	g.Assign(ctx, ShellScripts, "1", []string{canary}, nil, "")
	g.Assign(ctx, Configurations, "1", []string{canary}, nil, "")
	g.Assign(ctx, HealthScripts, "1", []string{everyone}, []string{canary}, "09:30")
	g.Assign(ctx, Configurations, "1", []string{everyone}, []string{canary}, "")
	for i, w := range []string{
		`"deviceHealthScriptAssignments":[{"@odata.type":"#microsoft.graph.deviceHealthScriptAssignment","runRemediationScript":true,"runSchedule":{"@odata.type":"#microsoft.graph.deviceHealthScriptDailySchedule","interval":1,"time":"09:30:00.0000000","useUtc":false}`,
		`{"deviceManagementScriptAssignments":[{"target":{"@odata.type":"#microsoft.graph.groupAssignmentTarget","groupId":"` + canary + `"}}]}`,
		`{"assignments":[{"target":`,
		`{"deviceHealthScriptAssignments":[{"@odata.type":"#microsoft.graph.deviceHealthScriptAssignment","runRemediationScript":false,"target":{"@odata.type":"#microsoft.graph.exclusionGroupAssignmentTarget","groupId":"` + canary + `"}},{"@odata.type":"#microsoft.graph.deviceHealthScriptAssignment","runRemediationScript":true`,
		`{"assignments":[{"target":{"@odata.type":"#microsoft.graph.exclusionGroupAssignmentTarget","groupId":"` + canary + `"}},{"target":{"@odata.type":"#microsoft.graph.groupAssignmentTarget","groupId":"` + everyone + `"}}]}`,
	} {
		if i >= len(bodies) || !strings.Contains(bodies[i], w) {
			t.Errorf("assignment %d lacks %s: %v", i, w, bodies)
		}
	}
	if !slices.ContainsFunc(bodies, func(b string) bool { return strings.Contains(b, canary) }) {
		t.Error("an assignment names its group")
	}
}
