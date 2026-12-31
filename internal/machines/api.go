package machines

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/orchard-suite/toolshed/internal/api"
	"github.com/orchard-suite/toolshed/internal/compare"
	"github.com/orchard-suite/toolshed/internal/gate"
)

// Routes are the module's routes on the machine door.
func (m *Machines) Routes(g *gate.Gate) []api.Route {
	return []api.Route{
		{Method: "GET", Path: "/v1/machines", Role: gate.Viewer, Summary: "Machines that have reported, each with its packs and its counts by status",
			Query:  []api.Param{{Name: "person", Description: "Keep one person's machines"}, {Name: "status", Description: "Keep machines with a row of this status"}, {Name: "limit"}, {Name: "cursor"}},
			Answer: "A page of machines", Handler: g.Need(gate.Viewer, http.HandlerFunc(m.list))},
		{Method: "GET", Path: "/v1/machines/{id}", Role: gate.Viewer, Summary: "One machine set against its packs, worst rows first",
			Query:  []api.Param{{Name: "status", Description: "Keep rows of this status"}, {Name: "limit", Description: "At most this many rows; all when absent"}},
			Answer: "The machine, its packs, and its rows", Handler: g.Need(gate.Viewer, http.HandlerFunc(m.one))},
		{Method: "GET", Path: "/v1/installs", Role: gate.Viewer, Summary: "Every copy of one tool on every machine, each judged against its machine's packs",
			Query:  []api.Param{{Name: "kind", Description: "plugin, skill, agent, mcp_server, cli, or app"}, {Name: "name"}, {Name: "harness", Description: "claude_code or codex"}, {Name: "limit", Description: "Machines per page"}, {Name: "cursor"}},
			Answer: "A page of copies", Handler: g.Need(gate.Viewer, http.HandlerFunc(m.installs))},
		{Method: "GET", Path: "/v1/people/{person}/packs", Role: gate.Viewer, Summary: "What one person holds: the packs on one kind of machine, each with its tools and shelf tools, and every entry of the shed that is theirs, broadest first, with its layers and their persona. A hosted session loads the packs as it starts, and the hub works out the stack from the layers",
			Query:  []api.Param{{Name: "target", Description: "laptop, host, sandbox, or session; session when absent"}},
			Answer: "The person's packs, entries, layers, and persona", Handler: g.Need(gate.Viewer, http.HandlerFunc(m.personPacks))},
		{Method: "GET", Path: "/v1/entries", Role: gate.Viewer, Summary: "Every entry of the shed in outline: its org chart unit, every entry it sits under, its layer, the persona nearest to it, and its builders, each with the agent template it runs on and its persona",
			Answer: "The entries, in the shed's order, and layered, which is false while none names a layer", Handler: g.Need(gate.Viewer, http.HandlerFunc(m.entries))},
		{Method: "GET", Path: "/v1/builders/{builder}/packs", Role: gate.Viewer, Summary: "What one builder holds, as a person's packs answer: its entry's and everything that entry sits under, and nothing of whoever starts it",
			Query:  []api.Param{{Name: "target", Description: "laptop, host, sandbox, or session; session when absent"}},
			Answer: "The builder's packs, entries, layers, and persona", Handler: g.Need(gate.Viewer, http.HandlerFunc(m.builderPacks))},
		{Method: "POST", Path: "/v1/holdings", Role: gate.Viewer, Summary: "What each of many people holds on a laptop and in a session, and the packs that name each group. The body is people, email addresses, and groups, directory ids",
			Answer: "Each person's packs, by name, what was taken from them, who gave or took each tool, and what waits for a second yes", Handler: g.Need(gate.Viewer, http.HandlerFunc(m.holdings))},
		{Method: "POST", Path: "/v1/changes", Role: gate.Admin, Summary: "Give tools to people and groups, or take them, at once. The body is changes, each a person or a group, a tool or a shelf tool, and give; by, the email address of who asks; and why",
			Answer: "Whether anything changed, what a computer does not follow yet, and what waits for a second yes with the page it waits on", Handler: g.Need(gate.Admin, http.HandlerFunc(m.changes))},
		{Method: "POST", Path: "/v1/asks/{id}/accept", Role: gate.Decider, Summary: "Make the changes that waited for a second yes, which the estate's approvals call once somebody says yes. The body is by, who said it",
			Answer: "The changes, done", Handler: g.Need(gate.Decider, http.HandlerFunc(m.accept))},
		{Method: "GET", Path: "/v1/moves", Role: gate.Viewer, Summary: "People whose directory groups changed, and the tools that gave them and took from them, oldest first",
			Query:  []api.Param{{Name: "after", Description: "The serial of the last move read"}, {Name: "limit"}},
			Answer: "Moves", Handler: g.Need(gate.Viewer, http.HandlerFunc(m.moves))},
		{Method: "GET", Path: "/v1/shed", Role: gate.Viewer, Summary: "The shed in effect: marketplaces, admitted tools, and packs",
			Answer: "The shed", Handler: g.Need(gate.Viewer, http.HandlerFunc(m.shed))},
	}
}

func (m *Machines) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, ok := api.Limit(r)
	after, okC := api.After(q.Get("cursor"))
	status := compare.Status(q.Get("status"))
	if !ok || !okC || !ValidStatus(status) {
		api.Fail(w, r, http.StatusBadRequest, api.Invalid, "limit is 1 to 500, cursor is a list's next, and "+ErrBadStatus.Error()+".", nil)
		return
	}
	items, last, err := m.List(r.Context(), ListQuery{Person: q.Get("person"), Status: status, After: after, Limit: limit})
	if err != nil {
		api.Fail(w, r, http.StatusInternalServerError, api.Internal, "", nil)
		return
	}
	page := api.Page[Summary]{Items: items}
	if items == nil {
		page.Items = []Summary{}
	}
	if last != "" {
		page.Next = api.Cursor(last)
	}
	api.JSON(w, http.StatusOK, page)
}

func (m *Machines) one(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := 0
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			api.Fail(w, r, http.StatusBadRequest, api.Invalid, "limit is a number of rows, 1 or more.", nil)
			return
		}
		limit = n
	}
	mc, err := m.Store.Get(r.Context(), r.PathValue("id"))
	if errors.Is(err, ErrNotFound) {
		api.Fail(w, r, http.StatusNotFound, api.NotFound, "No machine "+r.PathValue("id")+" has reported.", nil)
		return
	}
	if err != nil {
		api.Fail(w, r, http.StatusInternalServerError, api.Internal, "", nil)
		return
	}
	d, err := m.Judge(r.Context(), mc, compare.Status(q.Get("status")), limit)
	if err != nil {
		api.Fail(w, r, http.StatusBadRequest, api.Invalid, err.Error()+".", nil)
		return
	}
	api.JSON(w, http.StatusOK, d)
}

func (m *Machines) installs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, ok := api.Limit(r)
	after, okC := api.After(q.Get("cursor"))
	if !ok || !okC || q.Get("name") == "" {
		api.Fail(w, r, http.StatusBadRequest, api.Invalid, "name is required, limit is 1 to 500, and cursor is a list's next.", nil)
		return
	}
	items, last, err := m.Holders(r.Context(), HoldersQuery{Kind: q.Get("kind"), Name: q.Get("name"), Harness: q.Get("harness"), After: after, Limit: limit})
	if err != nil {
		var status = http.StatusInternalServerError
		if _, _, kindErr := lists(q.Get("kind"), "", ""); kindErr != nil {
			api.Fail(w, r, http.StatusBadRequest, api.Invalid, kindErr.Error()+".", nil)
			return
		}
		api.Fail(w, r, status, api.Internal, "", nil)
		return
	}
	page := api.Page[Holder]{Items: items}
	if last != "" {
		page.Next = api.Cursor(last)
	}
	api.JSON(w, http.StatusOK, page)
}

func (m *Machines) personPacks(w http.ResponseWriter, r *http.Request) {
	p, err := m.PacksFor(r.Context(), r.PathValue("person"), r.URL.Query().Get("target"))
	answerPacks(w, r, p, err)
}

func (m *Machines) builderPacks(w http.ResponseWriter, r *http.Request) {
	p, err := m.PacksForBuilder(r.PathValue("builder"), r.URL.Query().Get("target"))
	answerPacks(w, r, p, err)
}

func (m *Machines) entries(w http.ResponseWriter, _ *http.Request) {
	s := m.Sheds.Current()
	api.JSON(w, http.StatusOK, map[string]any{"entries": s.Outline(), "layered": s.Layered(), "shedDigest": s.Digest})
}

func answerPacks(w http.ResponseWriter, r *http.Request, p PersonPacks, err error) {
	var ask AskError
	var none NoBuilder
	switch {
	case errors.As(err, &ask):
		api.Fail(w, r, http.StatusBadRequest, api.Invalid, ask.Error()+".", nil)
	case errors.As(err, &none):
		api.Fail(w, r, http.StatusNotFound, api.NotFound, none.Error()+".", nil)
	case err != nil:
		api.Fail(w, r, http.StatusBadGateway, api.Unavailable, err.Error()+".", nil)
	default:
		api.JSON(w, http.StatusOK, p)
	}
}

func (m *Machines) shed(w http.ResponseWriter, r *http.Request) {
	api.JSON(w, http.StatusOK, m.Sheds.Current())
}
