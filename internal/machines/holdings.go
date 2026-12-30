package machines

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/orchard-suite/toolshed/internal/api"
	"github.com/orchard-suite/toolshed/internal/ports/forge"
	"github.com/orchard-suite/toolshed/internal/shed"
)

// Repo is the port the shed file is changed through: the repository
// people review it in.
type Repo interface {
	Read(ctx context.Context, path string) (forge.File, error)
	Write(ctx context.Context, path string, content []byte, rev, message string) (string, error)
}

// Holdings is what each of many people holds, in one answer. A pack is
// named, and GET /v1/shed says what is in it.
type Holdings struct {
	ShedDigest string `json:"shedDigest"`
	// Changes says whether this Toolshed can give and take tools.
	Changes bool           `json:"changes"`
	People  []PersonHolds  `json:"people"`
	Groups  []GroupHolding `json:"groups"`
}

// PersonHolds is one person's packs by target, and what was taken from
// them in a session.
type PersonHolds struct {
	Person  string          `json:"person"`
	Laptop  []shed.Assigned `json:"laptop"`
	Session []shed.Assigned `json:"session"`
	Taken   Taken           `json:"taken"`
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
	Group string   `json:"group"`
	Packs []string `json:"packs"`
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
	out := Holdings{ShedDigest: s.Digest, Changes: m.Repo != nil, People: make([]PersonHolds, len(people)), Groups: []GroupHolding{}}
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
		h := GroupHolding{Group: g, Packs: []string{}}
		for _, pk := range s.Packs {
			if slices.ContainsFunc(pk.Rings, func(r shed.Ring) bool {
				return slices.ContainsFunc(r.Groups, func(id string) bool { return strings.EqualFold(id, g) })
			}) {
				h.Packs = append(h.Packs, pk.Name)
			}
		}
		out.Groups = append(out.Groups, h)
	}
	return out, ctx.Err()
}

func (m *Machines) holds(ctx context.Context, s *shed.Shed, person string) PersonHolds {
	h := PersonHolds{Person: person, Laptop: []shed.Assigned{}, Session: []shed.Assigned{}, Taken: Taken{Tools: []string{}, Shelf: []string{}}}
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

// memberOf reads which of every group the shed names a person is in, in
// one ask of the directory.
func (m *Machines) memberOf(ctx context.Context, s *shed.Shed, person string) (map[string]bool, error) {
	groups := s.Groups(shed.Session)
	for _, g := range s.Groups(shed.Laptop) {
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

// ErrNoRepo is a change asked of a Toolshed that was given no repository
// to write the grants in, and ErrNoGrants one asked where the shed names
// no grants file.
var (
	ErrNoRepo   = errors.New("this Toolshed was given no repository to write what was given in: set TOOLSHED_REPO")
	ErrNoGrants = errors.New("the shed names no grants file, so nothing can be given or taken here: add `grants: grants.yaml` to it")
)

// Changed is a change that was made.
type Changed struct {
	// Changed is false when the shed already stood that way.
	Changed bool `json:"changed"`
	// URL is the commit's page.
	URL string `json:"url,omitempty"`
	// Laptop names what a person or a group still holds on a computer
	// after a take: an installer hands out whole packs there.
	Laptop []string `json:"laptop"`
}

// Change gives and takes tools: it writes the grants file in the
// repository the shed is reviewed in, checked with the shed as any is.
// What a machine holds follows once the estate delivers the file.
func (m *Machines) Change(ctx context.Context, changes []shed.Change, why string) (Changed, error) {
	if m.Repo == nil {
		return Changed{}, ErrNoRepo
	}
	if len(changes) == 0 || len(changes) > 200 {
		return Changed{}, AskError("changes holds 1 to 200 changes")
	}
	// Two changes at once are settled by the forge: the later write is
	// refused, read again, and made on top.
	for range 3 {
		done, err := m.change(ctx, changes, why)
		if !errors.Is(err, forge.ErrMoved) {
			return done, err
		}
	}
	return Changed{}, forge.ErrMoved
}

func (m *Machines) change(ctx context.Context, changes []shed.Change, why string) (Changed, error) {
	now := m.Sheds.Current()
	if now.GrantsFile == "" {
		return Changed{}, ErrNoGrants
	}
	file, err := m.Repo.Read(ctx, m.RepoPath)
	if err != nil {
		return Changed{}, fmt.Errorf("read the grants: %w", err)
	}
	// The shed in effect, beside the newest grants: a give on its way out
	// is already counted.
	s, err := now.WithGrants(file.Content)
	if err != nil {
		return Changed{}, err
	}
	grants, err := s.Apply(changes, func(person string) (map[string]bool, error) { return m.memberOf(ctx, s, person) })
	if err != nil {
		return Changed{}, err
	}
	out := Changed{Laptop: m.stays(ctx, s, changes)}
	if reflect.DeepEqual(grants, shed.Grants{Given: orEmpty(s.Grants.Given), Taken: orEmpty(s.Grants.Taken)}) {
		return out, nil
	}
	next, err := grants.Encode()
	if err != nil {
		return Changed{}, err
	}
	if _, err := s.WithGrants(next); err != nil {
		return Changed{}, err
	}
	url, err := m.Repo.Write(ctx, m.RepoPath, next, file.Rev, message(changes, why))
	if err != nil {
		return Changed{}, err
	}
	out.Changed, out.URL = true, url
	return out, nil
}

func orEmpty(g []shed.Grant) []shed.Grant {
	if g == nil {
		return []shed.Grant{}
	}
	return g
}

// stays names each taken tool an installer keeps on a computer.
func (m *Machines) stays(ctx context.Context, s *shed.Shed, changes []shed.Change) []string {
	out := []string{}
	for _, c := range changes {
		if c.Give || c.Tool == "" {
			continue
		}
		t, err := s.Tool(c.Tool)
		if err != nil {
			continue
		}
		member := map[string]bool{strings.ToLower(c.Group): true}
		if c.Person != "" {
			if member, err = m.memberOf(ctx, s, c.Person); err != nil {
				continue
			}
		}
		for _, h := range s.Holds(shed.Laptop, c.Person, member) {
			if !slices.Contains(out, t.Name) && slices.ContainsFunc(h.Tools, func(x shed.Tool) bool { return x.ID() == t.ID() }) {
				out = append(out, t.Name)
			}
		}
	}
	return out
}

// message is the commit's: what moved and why, never who for.
func message(changes []shed.Change, why string) string {
	verb, name := "take", changes[0].Tool
	if changes[0].Give {
		verb = "give"
	}
	if name == "" {
		name = changes[0].Shelf
	}
	subject := verb + " " + strings.ReplaceAll(name, "/", " ")
	if len(changes) > 1 {
		subject = fmt.Sprintf("%s, and %d more", subject, len(changes)-1)
	}
	out := "chore(toolshed): " + subject
	if why != "" {
		out += "\n\n" + why
	}
	return out + "\n"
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
		Why     string        `json:"why"`
	}
	if !body(w, r, &ask) {
		return
	}
	done, err := m.Change(r.Context(), ask.Changes, ask.Why)
	if err != nil {
		answer(w, r, err)
		return
	}
	api.JSON(w, http.StatusOK, done)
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
	case errors.Is(err, ErrNoRepo), errors.Is(err, ErrNoGrants), errors.Is(err, forge.ErrMoved):
		api.Fail(w, r, http.StatusConflict, api.Conflict, err.Error()+".", nil)
	default:
		api.Fail(w, r, http.StatusBadGateway, api.Unavailable, err.Error()+".", nil)
	}
}
