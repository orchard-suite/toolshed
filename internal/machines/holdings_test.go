package machines_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"slices"
	"testing"

	"github.com/orchard-suite/toolshed/internal/machines"
	"github.com/orchard-suite/toolshed/internal/machines/pgtest"
	"github.com/orchard-suite/toolshed/internal/ports/shedfile"
	"github.com/orchard-suite/toolshed/internal/shed"
)

func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }

const (
	builders = "6f1d2c3b-0000-4000-8000-000000000002"
	estate   = `version: 1
marketplaces:
  - {name: shop, source: "github:acme/plugins"}
tools:
  - {name: orders, kind: plugin, marketplace: shop, source: github.com/acme/orders, version: 1.2.0}
  - {name: notes, kind: plugin, marketplace: shop, source: github.com/acme/notes, version: 1.0.0, for: [everyone]}
packs:
  - name: builders
    targets: [session, laptop]
    tools: [orders]
    shelf: [{tool: hunting, level: read}]
    rings:
      - {name: builders, groups: [6f1d2c3b-0000-4000-8000-000000000002]}
`
)

// approvals keeps what was asked, and answers as told.
type approvals struct {
	asked     []machines.Ask
	withdrawn []string
	fails     error
	ended     machines.AskState
	// yes is whether somebody said yes.
	yes bool
}

func (a *approvals) Ask(_ context.Context, ask machines.Ask, _ string, _ []string) (string, string, error) {
	a.asked = append(a.asked, ask)
	return "run-" + ask.ID, "https://approvals.example.com/" + ask.ID, a.fails
}
func (a *approvals) Ended(context.Context, machines.Ask) (machines.AskState, string, error) {
	return a.ended, "not now", nil
}
func (a *approvals) Approved(context.Context, machines.Ask) (string, bool, error) {
	return "owner@example.com", a.yes, nil
}
func (a *approvals) Withdraw(_ context.Context, ask machines.Ask) error {
	a.withdrawn = append(a.withdrawn, ask.ID)
	return nil
}

type hub struct {
	*machines.Machines
	asker *approvals
	// in is the people who are builders.
	in map[string]bool
}

func open(t *testing.T) *hub {
	t.Helper()
	s, err := shed.Parse([]byte(estate))
	if err != nil {
		t.Fatal(err)
	}
	store := pgtest.Open(t)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	granted, err := machines.OpenGranted(context.Background(), shedfile.NewMemory(s), store, log)
	if err != nil {
		t.Fatal(err)
	}
	h := &hub{asker: &approvals{ended: machines.Waiting}, in: map[string]bool{"ada@example.com": true}}
	h.Machines = &machines.Machines{Store: store, Sheds: granted, Log: log, Asker: h.asker, Members: func(_ context.Context, person string, groups []string) ([]string, error) {
		if h.in[person] {
			return groups, nil
		}
		return nil, nil
	}}
	return h
}

func (h *hub) press(t *testing.T, c ...shed.Change) machines.Changed {
	t.Helper()
	done, err := h.Change(context.Background(), c, "lead@example.com", "")
	if err != nil {
		t.Fatal(err)
	}
	return done
}

func (h *hub) holds(t *testing.T, person, target string) []string {
	t.Helper()
	p, err := h.PacksFor(context.Background(), person, target)
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, pk := range p.Packs {
		for _, tool := range pk.Tools {
			out = append(out, tool.Name)
		}
	}
	return out
}

// A press holds at once, everywhere, and says who made it.
func TestAPressHoldsAtOnce(t *testing.T) {
	h := open(t)
	if done := h.press(t, shed.Change{Person: "Bob@example.com", Tool: "plugin/notes", Give: true}); !done.Changed || done.Asked != nil {
		t.Fatalf("%+v", done)
	}
	for _, target := range []string{shed.Laptop, shed.Session} {
		if got := h.holds(t, "bob@example.com", target); !slices.Equal(got, []string{"notes"}) {
			t.Errorf("on a %s bob holds %v", target, got)
		}
	}
	if again := h.press(t, shed.Change{Person: "bob@example.com", Tool: "plugin/notes", Give: true}); again.Changed {
		t.Error("the same press was made twice")
	}
	h.press(t, shed.Change{Person: "ada@example.com", Tool: "plugin/orders"})
	got, err := h.HoldingsFor(context.Background(), []string{"ada@example.com", "bob@example.com"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ada, bob := got.People[0], got.People[1]
	if !slices.Equal(ada.Taken.Tools, []string{"plugin/orders"}) || len(ada.Presses) != 1 || ada.Presses[0].Give || ada.Presses[0].By != "lead@example.com" {
		t.Errorf("ada: %+v", ada)
	}
	if len(bob.Presses) != 1 || !bob.Presses[0].Give {
		t.Errorf("bob: %+v", bob)
	}
}

// What is not an administrator's to give alone changes nothing until its
// yes, and that yes counts once.
func TestAGiveThatNeedsASecondYesWaitsForIt(t *testing.T) {
	h, ctx := open(t), context.Background()
	give := shed.Change{Person: "bob@example.com", Tool: "plugin/orders", Give: true}
	done := h.press(t, give, shed.Change{Person: "bob@example.com", Tool: "plugin/notes", Give: true})
	if !done.Changed || done.Asked == nil || done.Asked.URL == "" || len(done.Asked.Reasons) != 1 {
		t.Fatalf("%+v", done)
	}
	if got := h.holds(t, "bob@example.com", ""); !slices.Equal(got, []string{"notes"}) {
		t.Fatalf("before the yes bob holds %v", got)
	}
	if again := h.press(t, give); again.Asked == nil || again.Asked.ID != done.Asked.ID || len(h.asker.asked) != 1 {
		t.Errorf("the same change was asked for twice: %+v", again)
	}
	if _, err := h.Accept(ctx, done.Asked.ID, "owner@example.com"); !errors.Is(err, machines.ErrNoYes) {
		t.Fatalf("accepted on a caller's word: %v", err)
	}
	if got := h.holds(t, "bob@example.com", ""); !slices.Equal(got, []string{"notes"}) {
		t.Fatalf("with nobody's yes bob holds %v", got)
	}
	h.asker.yes = true
	for range 2 {
		if a, err := h.Accept(ctx, done.Asked.ID, "somebody else"); err != nil || a.DecidedBy != "owner@example.com" {
			t.Fatalf("%+v %v", a, err)
		}
	}
	if got := h.holds(t, "bob@example.com", ""); !slices.Equal(got, []string{"notes", "orders"}) {
		t.Errorf("after the yes bob holds %v", got)
	}
	h.press(t, shed.Change{Person: "bob@example.com", Tool: "plugin/orders"})
	if _, err := h.Accept(ctx, done.Asked.ID, "owner@example.com"); err != nil {
		t.Fatal(err)
	}
	if got := h.holds(t, "bob@example.com", ""); !slices.Equal(got, []string{"notes"}) {
		t.Errorf("an old yes gave it back: %v", got)
	}
}

// A change taken back, declined, or never asked for can no longer be made.
func TestAnAskThatEndedGivesNothing(t *testing.T) {
	give := shed.Change{Person: "bob@example.com", Tool: "plugin/orders", Give: true}
	for name, end := range map[string]func(*testing.T, *hub){
		"taken back": func(t *testing.T, h *hub) {
			h.press(t, shed.Change{Person: "bob@example.com", Tool: "plugin/orders"})
			if len(h.asker.withdrawn) != 1 {
				t.Error("its run was left waiting")
			}
		},
		"declined": func(t *testing.T, h *hub) {
			h.asker.ended = machines.Declined
			if err := h.ReadAsks(context.Background()); err != nil {
				t.Fatal(err)
			}
		},
	} {
		h := open(t)
		h.asker.yes = true
		id := h.press(t, give).Asked.ID
		end(t, h)
		if _, err := h.Accept(context.Background(), id, "owner@example.com"); !errors.Is(err, machines.ErrOver) {
			t.Errorf("%s: accepted: %v", name, err)
		}
		if got := h.holds(t, "bob@example.com", ""); len(got) != 0 {
			t.Errorf("%s: bob holds %v", name, got)
		}
	}
	h := open(t)
	h.asker.fails = errors.New("closed")
	if a := h.press(t, give).Asked; a.State != machines.Failed || a.Note != "closed" {
		t.Errorf("%+v", a)
	}
	h.Asker = nil
	if _, err := h.Change(context.Background(), []shed.Change{give, {Person: "bob@example.com", Tool: "plugin/notes", Give: true}}, "lead@example.com", ""); err == nil {
		t.Error("made with nowhere to ask")
	}
	if got := h.holds(t, "bob@example.com", ""); len(got) != 0 {
		t.Errorf("half of a refused change was made: %v", got)
	}
}

// A person who changes department is told of once, with what moved.
func TestAChangeOfGroupIsWrittenDownOnce(t *testing.T) {
	h, ctx := open(t), context.Background()
	if err := h.Store.Know(ctx, []string{"ada@example.com", "bob@example.com"}); err != nil {
		t.Fatal(err)
	}
	read := func() []machines.Move {
		if err := h.ReadMoves(ctx); err != nil {
			t.Fatal(err)
		}
		m, err := h.Store.Moves(ctx, 0, 10)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	if m := read(); len(m) != 0 {
		t.Fatalf("the first read counted as a move: %+v", m)
	}
	h.in = map[string]bool{"bob@example.com": true}
	read()
	m := read()
	if len(m) != 2 || !slices.Equal(m[0].Lost, []string{"hunting", "plugin/orders"}) || !slices.Equal(m[1].Gained, []string{"hunting", "plugin/orders"}) {
		t.Errorf("%+v", m)
	}
}

// A directory that fails for one person says so on their row, never that
// they hold nothing.
func TestAPersonWhoseGroupsCannotBeReadIsNotShownEmpty(t *testing.T) {
	h := open(t)
	h.Members = func(context.Context, string, []string) ([]string, error) { return nil, context.DeadlineExceeded }
	got, err := h.HoldingsFor(context.Background(), []string{"ada@example.com"}, nil)
	if err != nil || got.People[0].Error == "" {
		t.Errorf("%+v %v", got, err)
	}
}
