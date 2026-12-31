package machines

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/orchard-suite/toolshed/internal/api"
	"github.com/orchard-suite/toolshed/internal/shed"
)

// Holdings is what each of many people holds, in one answer. A pack is
// named, and GET /v1/shed says what is in it.
type Holdings struct {
	ShedDigest string `json:"shedDigest"`
	// Changes says this Toolshed gives and takes tools; it always does.
	Changes bool           `json:"changes"`
	People  []PersonHolds  `json:"people"`
	Groups  []GroupHolding `json:"groups"`
	// Waiting is every change that waits for a second yes, whoever it is
	// for.
	Waiting []Ask `json:"waiting"`
}

// PersonHolds is one person's packs by target, and what was taken from
// them in a session.
type PersonHolds struct {
	Person  string          `json:"person"`
	Laptop  []shed.Assigned `json:"laptop"`
	Session []shed.Assigned `json:"session"`
	Taken   Taken           `json:"taken"`
	// Presses is who last gave or took each tool of theirs by itself.
	Presses []Press `json:"presses"`
	// Unkept says a computer of theirs does not follow a press yet:
	// Tender does not keep its tools.
	Unkept bool `json:"unkept"`
	// Error says why the person's groups could not be read; nothing else
	// is then known.
	Error string `json:"error,omitempty"`
}

// Taken names tools by id and shelf tools by name.
type Taken struct {
	Tools []string `json:"tools"`
	Shelf []string `json:"shelf"`
}

// GroupHolding is what a directory group's own packs hold: the packs
// with a ring that names it.
type GroupHolding struct {
	Group   string   `json:"group"`
	Packs   []string `json:"packs"`
	Presses []Press  `json:"presses"`
}

const (
	peopleMax = 2000
	atOnce    = 8
)

// HoldingsFor answers what each of people holds on a laptop and in a
// session, and which packs name each of groups.
func (m *Machines) HoldingsFor(ctx context.Context, people, groups []string) (Holdings, error) {
	if len(people) > peopleMax || len(groups) > peopleMax {
		return Holdings{}, AskError(fmt.Sprintf("people and groups hold at most %d each", peopleMax))
	}
	for _, p := range people {
		if !strings.Contains(p, "@") {
			return Holdings{}, AskError("people are email addresses")
		}
	}
	s := m.Sheds.Current()
	out := Holdings{ShedDigest: s.Digest, Changes: true, People: make([]PersonHolds, len(people)), Groups: []GroupHolding{}}
	var wg sync.WaitGroup
	turn := make(chan struct{}, atOnce)
	for i, person := range people {
		wg.Go(func() {
			turn <- struct{}{}
			defer func() { <-turn }()
			out.People[i] = m.holds(ctx, s, person)
		})
	}
	wg.Wait()
	for _, g := range groups {
		h := GroupHolding{Group: g, Packs: []string{}, Presses: []Press{}}
		for _, pk := range s.Packs {
			if slices.ContainsFunc(pk.Rings, func(r shed.Ring) bool {
				return slices.ContainsFunc(r.Groups, func(id string) bool { return strings.EqualFold(id, g) })
			}) {
				h.Packs = append(h.Packs, pk.Name)
			}
		}
		out.Groups = append(out.Groups, h)
	}
	if err := m.history(ctx, &out, people, groups); err != nil {
		return Holdings{}, err
	}
	return out, ctx.Err()
}

// history adds who pressed what, what waits, and whose computer follows.
func (m *Machines) history(ctx context.Context, out *Holdings, people, groups []string) error {
	presses, err := m.Store.Presses(ctx, people, groups)
	if err != nil {
		return err
	}
	if out.Waiting, err = m.Store.Asks(ctx); err != nil {
		return err
	}
	unkept := map[string]bool{}
	if len(people) > 0 {
		if unkept, err = m.Store.Unkept(ctx, people); err != nil {
			return err
		}
	}
	for i, p := range people {
		out.People[i].Presses = append(out.People[i].Presses, presses[strings.ToLower(p)]...)
		out.People[i].Unkept = unkept[strings.ToLower(p)]
	}
	for i, g := range groups {
		out.Groups[i].Presses = append(out.Groups[i].Presses, presses[strings.ToLower(g)]...)
	}
	return m.Store.Know(ctx, people)
}

func (m *Machines) holds(ctx context.Context, s *shed.Shed, person string) PersonHolds {
	h := PersonHolds{Person: person, Laptop: []shed.Assigned{}, Session: []shed.Assigned{}, Taken: Taken{Tools: []string{}, Shelf: []string{}}, Presses: []Press{}}
	member, err := m.memberOf(ctx, s, person)
	if err != nil {
		h.Error = err.Error()
		return h
	}
	h.Laptop = append(h.Laptop, s.For(shed.Laptop, person, member)...)
	h.Session = append(h.Session, s.For(shed.Session, person, member)...)
	tools, shelf := s.TakenFrom(person, member)
	for id := range tools {
		h.Taken.Tools = append(h.Taken.Tools, id)
	}
	for id := range shelf {
		h.Taken.Shelf = append(h.Taken.Shelf, id)
	}
	slices.Sort(h.Taken.Tools)
	slices.Sort(h.Taken.Shelf)
	return h
}

// memberOf reads which of every group the shed names, and of also, a
// person is in, in one ask of the directory.
func (m *Machines) memberOf(ctx context.Context, s *shed.Shed, person string, also ...string) (map[string]bool, error) {
	groups := allGroups(s)
	for _, g := range also {
		if !slices.Contains(groups, g) {
			groups = append(groups, g)
		}
	}
	r := &rings{members: m.Members, shed: s, target: shed.Session, groups: groups, read: map[string]membership{}}
	member, err := r.member(ctx, person)
	if member == nil && err == nil {
		member = map[string]bool{}
	}
	return member, err
}

func (m *Machines) holdings(w http.ResponseWriter, r *http.Request) {
	var ask struct {
		People []string `json:"people"`
		Groups []string `json:"groups"`
	}
	if !body(w, r, &ask) {
		return
	}
	h, err := m.HoldingsFor(r.Context(), ask.People, ask.Groups)
	if err != nil {
		answer(w, r, err)
		return
	}
	api.JSON(w, http.StatusOK, h)
}

func (m *Machines) changes(w http.ResponseWriter, r *http.Request) {
	var ask struct {
		Changes []shed.Change `json:"changes"`
		By      string        `json:"by"`
		Why     string        `json:"why"`
	}
	if !body(w, r, &ask) {
		return
	}
	done, err := m.Change(r.Context(), ask.Changes, ask.By, ask.Why)
	if err != nil {
		answer(w, r, err)
		return
	}
	api.JSON(w, http.StatusOK, done)
}

func (m *Machines) accept(w http.ResponseWriter, r *http.Request) {
	var ask struct {
		By string `json:"by"`
	}
	if !body(w, r, &ask) {
		return
	}
	done, err := m.Accept(r.Context(), r.PathValue("id"), ask.By)
	if err != nil {
		answer(w, r, err)
		return
	}
	api.JSON(w, http.StatusOK, done)
}

func (m *Machines) moves(w http.ResponseWriter, r *http.Request) {
	limit, ok := api.Limit(r)
	after, err := strconv.ParseInt(cmp.Or(r.URL.Query().Get("after"), "0"), 10, 64)
	if !ok || err != nil {
		api.Fail(w, r, http.StatusBadRequest, api.Invalid, "limit is 1 to 500, and after is a move's serial.", nil)
		return
	}
	items, err := m.Store.Moves(r.Context(), after, limit)
	if err != nil {
		answer(w, r, err)
		return
	}
	api.JSON(w, http.StatusOK, map[string]any{"items": items})
}

func body(w http.ResponseWriter, r *http.Request, into any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil {
		api.Fail(w, r, http.StatusBadRequest, api.Invalid, "The body is not JSON this route takes.", nil)
		return false
	}
	return true
}

func answer(w http.ResponseWriter, r *http.Request, err error) {
	var ask AskError
	var refused shed.Refused
	switch {
	case errors.As(err, &ask):
		api.Fail(w, r, http.StatusBadRequest, api.Invalid, ask.Error()+".", nil)
	case errors.As(err, &refused):
		api.Fail(w, r, http.StatusUnprocessableEntity, api.Invalid, refused.Error()+".", nil)
	case errors.Is(err, ErrNotFound):
		api.Fail(w, r, http.StatusNotFound, api.NotFound, "Nothing by that id was asked.", nil)
	case errors.Is(err, ErrOver), errors.Is(err, ErrNoYes):
		api.Fail(w, r, http.StatusConflict, api.Conflict, err.Error()+".", nil)
	default:
		api.Fail(w, r, http.StatusBadGateway, api.Unavailable, err.Error()+".", nil)
	}
}
