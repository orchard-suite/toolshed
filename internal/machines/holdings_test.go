package machines

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/orchard-suite/toolshed/internal/ports/forge"
	"github.com/orchard-suite/toolshed/internal/ports/shedfile"
	"github.com/orchard-suite/toolshed/internal/shed"
)

const pinnedShed = `# reviewed
version: 1
pins: pins.yaml
grants: grants.yaml
marketplaces:
  - {name: shop, source: "github:acme/plugins"}
tools:
  - {name: orders, kind: plugin, marketplace: shop, source: github.com/acme/orders}
packs:
  - name: everyone
    targets: [session, laptop]
    tools: [orders]
    shelf: [{tool: hunting, level: read}]
    rings:
      - {name: builders, groups: [6f1d2c3b-0000-4000-8000-000000000002]}
`

// hub serves one GitHub repository's two files, and lets somebody else
// write first when moved is set.
func hub(t *testing.T, moved bool) (*forge.Repo, map[string]string) {
	files := map[string]string{"etc/grants.yaml": "version: 1\n"}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/repos/acme/estate/contents/")
		sha := func() string {
			return base64.StdEncoding.EncodeToString([]byte(files[p]))[:12] + string(rune('a'+len(files[p])%26))
		}
		if r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(map[string]string{"content": base64.StdEncoding.EncodeToString([]byte(files[p])), "sha": sha()})
			return
		}
		if moved {
			moved = false
			files[p] = "version: 1\ngiven: [{person: cy@example.com, tools: [plugin/orders]}]\n"
		}
		var put struct{ Content, SHA string }
		_ = json.NewDecoder(r.Body).Decode(&put)
		if put.SHA != sha() {
			w.WriteHeader(http.StatusConflict)
			return
		}
		b, _ := base64.StdEncoding.DecodeString(put.Content)
		files[p] = string(b)
		_ = json.NewEncoder(w).Encode(map[string]any{"commit": map[string]string{"html_url": "https://forge.example.com/c/1"}})
	}))
	t.Cleanup(srv.Close)
	repo, err := forge.Open(forge.Settings{Repo: "github:acme/estate", Token: "t", API: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	return repo, files
}

// A take lands on top of what somebody else wrote meanwhile, asks nothing
// of the file when it already stands, and says what the laptop keeps.
func TestAChangeNeverWritesOverAnothers(t *testing.T) {
	repo, files := hub(t, true)
	now := func() *shed.Shed {
		s, err := shed.ParseWith([]byte(pinnedShed), func(name string) ([]byte, error) {
			if name == "pins.yaml" {
				return []byte("version: 1\npins: {plugin/orders: {version: 1.2.0}}\n"), nil
			}
			return []byte(files["etc/grants.yaml"]), nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	m := &Machines{Sheds: shedfile.NewMemory(now()), Repo: repo, RepoPath: "etc/grants.yaml", Members: func(_ context.Context, person string, groups []string) ([]string, error) {
		if person == "ada@example.com" {
			return groups, nil
		}
		return nil, nil
	}}
	take := []shed.Change{{Person: "ada@example.com", Tool: "plugin/orders", Shelf: "hunting"}}
	done, err := m.Change(context.Background(), take, "")
	if err != nil || !done.Changed || !slices.Equal(done.Laptop, []string{"orders"}) {
		t.Fatalf("%+v %v", done, err)
	}
	if got := files["etc/grants.yaml"]; !strings.Contains(got, "cy@example.com") || !strings.Contains(got, "taken:") {
		t.Errorf("wrote over the other change:\n%s", got)
	}
	if again, err := m.Change(context.Background(), take, ""); err != nil || again.Changed {
		t.Errorf("the same change was written twice: %+v %v", again, err)
	}
	if _, err := m.Change(context.Background(), []shed.Change{{Person: "bob@example.com", Tool: "plugin/orders", Give: true}}, ""); err != nil {
		t.Fatal(err)
	}
	m.Sheds = shedfile.NewMemory(now())
	h, err := m.HoldingsFor(context.Background(), []string{"ada@example.com", "bob@example.com"}, []string{"6F1D2C3B-0000-4000-8000-000000000002"})
	if err != nil {
		t.Fatal(err)
	}
	ada, bob := h.People[0], h.People[1]
	if len(ada.Session) != 1 || !slices.Equal(ada.Taken.Tools, []string{"plugin/orders"}) || !slices.Equal(ada.Taken.Shelf, []string{"hunting"}) {
		t.Errorf("ada: %+v", ada)
	}
	if len(bob.Session) != 1 || bob.Session[0].Pack != "bob@example.com" || len(bob.Laptop) != 0 {
		t.Errorf("bob: %+v", bob)
	}
	if !slices.Equal(h.Groups[0].Packs, []string{"everyone"}) {
		t.Errorf("group: %+v", h.Groups)
	}
}

// A directory that fails for one person says so on their row, never that
// they hold nothing.
func TestAPersonWhoseGroupsCannotBeReadIsNotShownEmpty(t *testing.T) {
	s, _ := shed.Parse([]byte(groupShed))
	m := &Machines{Sheds: shedfile.NewMemory(s), Members: func(context.Context, string, []string) ([]string, error) { return nil, context.DeadlineExceeded }}
	h, err := m.HoldingsFor(context.Background(), []string{"ada@example.com"}, nil)
	if err != nil || h.People[0].Error == "" {
		t.Errorf("%+v %v", h, err)
	}
}
