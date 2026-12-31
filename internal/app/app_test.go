package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/orchard-suite/platformkit/v3/device"
	"github.com/orchard-suite/platformkit/v3/device/devicetest"
	"github.com/orchard-suite/platformkit/v3/guard/guardtest"
	"gopkg.in/yaml.v3"

	"github.com/orchard-suite/toolshed/internal/gate"
	"github.com/orchard-suite/toolshed/internal/machines/pgtest"
	"github.com/orchard-suite/toolshed/internal/ports/registry"
	"github.com/orchard-suite/toolshed/internal/tender"
	"github.com/orchard-suite/toolshed/reader"
)

func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }

const testShed = `version: 1
marketplaces:
  - {name: shop, source: "github:acme/plugins"}
tools:
  - {name: claude, kind: cli, source: "npm:@anthropic-ai/claude-code", version: 2.1.0}
  - {name: orders, kind: plugin, marketplace: shop, source: github.com/acme/orders, version: 1.2.0}
packs:
  - name: laptop
    targets: [laptop]
    tools: [claude, orders]
    rings:
      - {name: canary, people: [a@example.com]}
      - {name: everyone}
`

type harness struct {
	t     *testing.T
	srv   *httptest.Server
	app   *App
	token string
	dev   devicetest.Issued
}

func start(t *testing.T) *harness {
	t.Helper()
	return startWith(t, testShed)
}

func startWith(t *testing.T, shedYAML string) *harness {
	t.Helper()
	dir := t.TempDir()
	shedPath := filepath.Join(dir, "shed.yaml")
	os.WriteFile(shedPath, []byte(shedYAML), 0o644)
	token, line, err := gate.Mint("reader", gate.Viewer)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(nil)
	t.Cleanup(srv.Close)
	log := slog.New(slog.NewJSONHandler(io.Discard, nil))
	settings, err := Load(func(k string) string {
		return map[string]string{"DATABASE_URL": "postgres://unused", "PUBLIC_URL": srv.URL, "TOOLSHED_SHED_FILE": shedPath, "TOOLSHED_TOKENS": line}[k]
	})
	if err != nil {
		t.Fatal(err)
	}
	store := pgtest.Open(t)
	a, err := New(settings, "1.0.0", log, store)
	if err != nil {
		t.Fatal(err)
	}
	ca := devicetest.New(t)
	if a.Devices, err = device.New(device.Config{Audience: srv.URL, Roots: ca.Roots, HTTP: ca.Server.Client()}, log); err != nil {
		t.Fatal(err)
	}
	srv.Config.Handler = served(t, a)
	return &harness{t: t, srv: srv, app: a, token: token, dev: ca.Issue(t, devicetest.Leaf{CN: "dev-1", Email: "a@example.com", DNS: []string{"laptop-1"}})}
}

func served(t *testing.T, a *App) http.Handler {
	t.Helper()
	h, err := a.Handler()
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func (h *harness) device(method, body string, header ...string) *http.Response {
	h.t.Helper()
	req, _ := http.NewRequest(method, h.srv.URL+tender.Path, strings.NewReader(body))
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	if err := devicetest.Sign(req, h.dev.Key, h.dev.Chain, h.srv.URL); err != nil {
		h.t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	return res
}

func (h *harness) get(path string, v any) int {
	h.t.Helper()
	req, _ := http.NewRequest("GET", h.srv.URL+path, nil)
	if h.token != "" {
		req.Header.Set("Authorization", "Bearer "+h.token)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer res.Body.Close()
	if v != nil {
		json.NewDecoder(res.Body).Decode(v)
	}
	return res.StatusCode
}

func envelope(t *testing.T, rep reader.Report) string {
	version := 1
	if rep.Host != "" {
		version = 2
	}
	b, err := json.Marshal(map[string]any{"reader": "toolshed", "version": version, "at": rep.ScannedAt, "report": rep})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func report(at time.Time) reader.Report {
	return reader.Report{
		ScannedAt: at, OS: "darwin",
		Apps: []reader.App{
			{Name: "claude", Kind: "cli", Version: "2.1.0", Via: "native"},
			{Name: "claude", Kind: "cli", Version: "2.0.0", Via: "homebrew"},
		},
		Plugins:      []reader.Plugin{{Harness: "claude_code", Name: "orders", Marketplace: "shop", Version: "1.1.0", Scope: "user", Enabled: true}},
		Marketplaces: []reader.Marketplace{{Harness: "claude_code", Name: "shop", Source: "github:acme/plugins"}},
		Skills:       []reader.Skill{}, Agents: []reader.Agent{}, MCPServers: []reader.MCPServer{},
	}
}

func TestAMachineReportsAndAnAdminReadsIt(t *testing.T) {
	h := start(t)
	now := time.Now().UTC().Truncate(time.Second)

	res := h.device("GET", "")
	var ask map[string]any
	json.NewDecoder(res.Body).Decode(&ask)
	if res.StatusCode != 200 || ask["accept"] != true || ask["version"] != float64(1) || ask["every"] != "1h" || fmt.Sprint(ask["look"]) != "map[clis:[claude] tools:[map[kind:cli name:claude]]]" {
		t.Fatalf("ask: %d %v", res.StatusCode, ask)
	}
	res = h.device("GET", "", tender.VersionsHeader, "1, 2")
	json.NewDecoder(res.Body).Decode(&ask)
	if ask["version"] != float64(2) {
		t.Errorf("a device that writes version 2 is asked for it: %v", ask)
	}
	if res := h.device("POST", envelope(t, report(now))); res.StatusCode != 204 {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("post: %d %s", res.StatusCode, b)
	}
	older := report(now.Add(-time.Hour))
	older.Apps = older.Apps[:1]
	if res := h.device("POST", envelope(t, older)); res.StatusCode != 204 {
		t.Fatalf("an older post is taken and left aside: %d", res.StatusCode)
	}
	bad := strings.Replace(envelope(t, report(now)), `"os":"darwin"`, `"os":"darwin","path":"/Users/someone"`, 1)
	res = h.device("POST", bad)
	var body struct{ Code, Error, RequestID string }
	json.NewDecoder(res.Body).Decode(&body)
	if res.StatusCode != 400 || body.Code != "invalid" || body.RequestID == "" {
		t.Errorf("a field version 1 lacks is refused in the error body: %d %+v", res.StatusCode, body)
	}
	if res := h.device("POST", strings.Replace(envelope(t, report(now)), `"version":1`, `"version":3`, 1)); res.StatusCode != 409 {
		t.Errorf("another version: %d, want 409", res.StatusCode)
	}

	var list struct {
		Items []struct {
			ID, Name, Person string
			Packs            []struct{ Pack, Ring string }
			Counts           map[string]int
		}
		Next *string
	}
	if code := h.get("/v1/machines", &list); code != 200 || len(list.Items) != 1 {
		t.Fatalf("list: %d %+v", code, list)
	}
	m := list.Items[0]
	if m.ID != "dev-1" || m.Name != "laptop-1" || m.Person != "a@example.com" || len(m.Packs) != 1 || m.Packs[0].Ring != "canary" {
		t.Errorf("machine %+v", m)
	}
	if m.Counts["duplicate"] != 1 || m.Counts["behind"] != 1 || m.Counts["ok"] != 1 || list.Next != nil {
		t.Errorf("counts %v: the older post must not have replaced the newer", m.Counts)
	}
	if code := h.get("/v1/machines?status=missing", &list); code != 200 || len(list.Items) != 0 {
		t.Errorf("status filter: %d %+v", code, list.Items)
	}

	var one struct {
		ID   string
		Rows []struct{ Kind, Name, Status, Have, Want, Source string }
		More int
	}
	if code := h.get("/v1/machines/dev-1?status=duplicate", &one); code != 200 || len(one.Rows) != 1 || one.Rows[0].Source != "homebrew" || one.More != 2 {
		t.Errorf("one machine: %d %+v", code, one)
	}
	if code := h.get("/v1/machines/nope", nil); code != 404 {
		t.Errorf("unknown machine: %d", code)
	}

	var installs struct {
		Items []struct{ Machine, Have, Status string }
	}
	if code := h.get("/v1/installs?kind=cli&name=claude", &installs); code != 200 || len(installs.Items) != 2 {
		t.Errorf("installs: %d %+v", code, installs)
	}
	if code := h.get("/v1/installs?kind=gadget&name=x", nil); code != 400 {
		t.Errorf("a bad kind: %d", code)
	}

	// A version 2 report names the machine by its host name, and keeps
	// its device id.
	named := report(now.Add(time.Minute))
	named.Host = "acme-pc-7"
	if res := h.device("POST", envelope(t, named)); res.StatusCode != 204 {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("a version 2 post: %d %s", res.StatusCode, b)
	}
	if code := h.get("/v1/machines", &list); code != 200 || len(list.Items) != 1 || list.Items[0].ID != "dev-1" || list.Items[0].Name != "acme-pc-7" {
		t.Errorf("a machine is shown by its host name: %d %+v", code, list.Items)
	}
	hostInOne := strings.Replace(envelope(t, named), `"version":2`, `"version":1`, 1)
	if res := h.device("POST", hostInOne); res.StatusCode != 400 {
		t.Errorf("a version 1 report with a host is refused: %d", res.StatusCode)
	}

	h.token = ""
	if code := h.get("/v1/machines", &body); code != 401 || body.Code != "sign_in" {
		t.Errorf("no token: %d %+v", code, body)
	}
}

func TestAnAgentReadsAMachine(t *testing.T) {
	h := start(t)
	if res := h.device("POST", envelope(t, report(time.Now().UTC().Truncate(time.Second)))); res.StatusCode != 204 {
		t.Fatalf("post: %d", res.StatusCode)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	transport := &mcp.StreamableClientTransport{Endpoint: h.srv.URL + "/mcp", HTTPClient: &http.Client{Transport: bearer{h.token}}}
	session, err := client.Connect(context.Background(), transport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	tools, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range tools.Tools {
		names = append(names, tool.Name)
		if !tool.Annotations.ReadOnlyHint {
			t.Errorf("%s reads only and says so", tool.Name)
		}
	}
	if strings.Join(names, ",") != "toolshed_installs,toolshed_machine,toolshed_machines,toolshed_packs,toolshed_shed" {
		t.Errorf("tools %v", names)
	}
	got, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "toolshed_machine", Arguments: map[string]any{"machine": "laptop-1", "status": "behind"}})
	if err != nil || got.IsError {
		t.Fatalf("toolshed_machine: %v %+v", err, got)
	}
	text := got.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(text, `"name":"orders"`) || !strings.Contains(text, `"status":"behind"`) || !strings.Contains(text, "rows left out") {
		t.Errorf("toolshed_machine answered %s", text)
	}
	got, _ = session.CallTool(context.Background(), &mcp.CallToolParams{Name: "toolshed_machine", Arguments: map[string]any{"machine": "nope"}})
	if !got.IsError || !strings.Contains(got.Content[0].(*mcp.TextContent).Text, "toolshed_machines") {
		t.Errorf("an unknown machine names the call that lists them: %+v", got)
	}
}

type bearer struct{ token string }

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}

// TestDefinition holds openapi.yaml to the routes: it is generated, never
// written by hand. TOOLSHED_WRITE_OPENAPI=1 writes it again.
// Every route is shut to whoever nobody knows, but the few named public.
func TestEveryPortIsShut(t *testing.T) {
	h := start(t)
	h.app.Lists = &registry.Lists{} // every optional route on
	port, err := h.app.Port()
	if err != nil {
		t.Fatal(err)
	}
	guardtest.Shut(t, port)
	h.token = ""
	var body map[string]any
	if code := h.get("/v1/no-such-route", &body); code != 401 || body["code"] != "sign_in" || body["requestId"] == "" {
		t.Errorf("a refusal is not the one error body: %d %v", code, body)
	}
}

func TestDefinition(t *testing.T) {
	h := start(t)
	h.app.Lists = &registry.Lists{} // an estate that keeps its machines has two routes more
	def := h.app.Definition()
	def["info"].(map[string]any)["version"] = "see VERSION"
	got, err := yaml.Marshal(def)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join("..", "..", "openapi.yaml")
	if os.Getenv("TOOLSHED_WRITE_OPENAPI") == "1" {
		os.WriteFile(path, got, 0o644)
	}
	want, _ := os.ReadFile(path)
	if !bytes.Equal(got, want) {
		t.Errorf("openapi.yaml is not what the routes say; run TOOLSHED_WRITE_OPENAPI=1 go test ./internal/app -run TestDefinition")
	}
	paths := def["paths"].(map[string]map[string]any)
	if paths["/v1/machines"]["get"].(map[string]any)["x-required-role"] != "viewer" {
		t.Error("every route names its role")
	}
	var served map[string]any
	if code := h.get("/v1/openapi.json", &served); code != 200 || served["openapi"] != "3.1.0" {
		t.Errorf("the definition is served: %d", code)
	}
}
