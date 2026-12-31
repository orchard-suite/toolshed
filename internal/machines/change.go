package machines

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/orchard-suite/toolshed/internal/shed"
)

// Asker is the port a change that needs a second yes is asked through:
// the estate's approvals.
type Asker interface {
	// Ask asks for a's yes in the name of whoever asked for it, and
	// answers the run it waits on and its page.
	Ask(ctx context.Context, a Ask, title string, lines []string) (run, url string, err error)
	// Ended says how a run ended without the change being made: Declined
	// or Failed, and why. Waiting is one that may still say yes.
	Ended(ctx context.Context, a Ask) (AskState, string, error)
	// Approved says whether a's run got its yes, read from the approvals
	// themselves, and who gave it. By is empty when they do not say.
	Approved(ctx context.Context, a Ask) (by string, ok bool, err error)
	// Withdraw takes a run back that nobody should decide any more.
	Withdraw(ctx context.Context, a Ask) error
}

// Changed is what a press did.
type Changed struct {
	// Changed is false when nothing moved: it stood that way already, or
	// it waits.
	Changed bool `json:"changed"`
	// Laptop names each changed tool a computer still holds, or still
	// lacks: Tender does not keep the tools there yet.
	Laptop []string `json:"laptop"`
	// Asked is what waits for a second yes, and why. Nil when nothing does.
	Asked *Ask `json:"asked"`
}

const changesMax = 200

// ErrNoAsker is a change that needs a second yes, asked of a Toolshed
// that was given nowhere to ask for one.
var ErrNoAsker = errors.New("it needs a second yes, and this Toolshed was given nowhere to ask for one: set TOOLSHED_ASK_URL")

// ErrOver is an answer to an ask that no longer waits.
var ErrOver = errors.New("this no longer waits")

// ErrNoYes is an ask said to have its yes, whose approvals gave none.
var ErrNoYes = errors.New("the approvals say nobody has said yes to this")

// Change gives and takes tools in the name of by. What an administrator's
// press may do holds at once, for every session and every machine Tender
// keeps; the rest waits for a second yes.
func (m *Machines) Change(ctx context.Context, changes []shed.Change, by, why string) (Changed, error) {
	switch {
	case len(changes) == 0 || len(changes) > changesMax:
		return Changed{}, AskError(fmt.Sprintf("changes holds 1 to %d changes", changesMax))
	case !strings.Contains(by, "@"):
		return Changed{}, AskError("by is the email address of the person who asks")
	}
	s := m.Sheds.Current()
	in, err := m.groupsOf(ctx, s, changes)
	if err != nil {
		return Changed{}, err
	}
	out := Changed{Laptop: []string{}}
	var asked *Ask
	var over []Ask
	err = m.Store.change(ctx, func(l *ledger) error {
		// A second try of the whole change starts from nothing.
		out.Changed, out.Asked, asked, over = false, nil, nil, nil
		waiting, err := l.waiting(ctx)
		if err != nil {
			return err
		}
		ask := Ask{ID: newID(), AskedAt: time.Now().UTC(), By: by, Why: why, State: Waiting}
		for _, c := range changes {
			c.Person = strings.ToLower(c.Person)
			after, moved, err := l.after(s, c, in[subject(c)])
			if err != nil {
				return err
			}
			if !c.Give {
				if over, err = l.takeBack(ctx, waiting, c, over); err != nil {
					return err
				}
			}
			if !moved {
				continue
			}
			if reason := s.SecondYes(c, in[subject(c)]); reason != "" {
				if i := slices.IndexFunc(waiting, func(a Ask) bool {
					return slices.ContainsFunc(a.Changes, func(w shed.Change) bool { return sameTool(w, c) })
				}); i >= 0 {
					out.Asked = &waiting[i]
					continue
				}
				ask.Changes = append(ask.Changes, c)
				if !slices.Contains(ask.Reasons, reason) {
					ask.Reasons = append(ask.Reasons, reason)
				}
				continue
			}
			if err := l.press(ctx, after, c, by, why, ""); err != nil {
				return err
			}
			out.Changed = true
		}
		if len(ask.Changes) == 0 {
			return nil
		}
		if m.Asker == nil {
			return shed.Refused(strings.Join(ask.Reasons, " ") + " So " + ErrNoAsker.Error())
		}
		asked = &ask
		return l.open(ctx, ask)
	})
	if err != nil {
		return Changed{}, err
	}
	for _, a := range over {
		m.withdraw(ctx, a)
	}
	if asked != nil {
		m.ask(ctx, s, asked)
		out.Asked = asked
	}
	out.Laptop, err = m.laptopWaits(ctx, s, changes, out.Asked)
	return out, err
}

// after is the grants once c is made on top of l's, and whether they
// move. in is the groups its person is in.
func (l *ledger) after(s *shed.Shed, c shed.Change, in map[string]bool) (shed.Grants, bool, error) {
	next, err := s.With(l.list).Apply([]shed.Change{c}, func(string) (map[string]bool, error) { return in, nil })
	if err != nil {
		return shed.Grants{}, false, err
	}
	was := shed.Grants{Given: orEmpty(l.list.Given), Taken: orEmpty(l.list.Taken)}
	return next, !reflect.DeepEqual(shed.Grants{Given: orEmpty(next.Given), Taken: orEmpty(next.Taken)}, was), nil
}

// takeBack ends each waiting give that c takes back, and answers over
// with those nobody should decide any more.
func (l *ledger) takeBack(ctx context.Context, waiting []Ask, c shed.Change, over []Ask) ([]Ask, error) {
	for i := range waiting {
		a := &waiting[i]
		left := slices.DeleteFunc(slices.Clone(a.Changes), func(w shed.Change) bool { return sameTool(w, c) })
		if len(left) == len(a.Changes) {
			continue
		}
		if len(left) > 0 {
			if err := l.narrow(ctx, a.ID, left); err != nil {
				return over, err
			}
			a.Changes = left
			continue
		}
		if err := endAsk(ctx, l.tx, a.ID, Withdrawn, "taken back before it was decided", ""); err != nil {
			return over, err
		}
		over = append(over, *a)
		a.Changes = nil
	}
	return over, nil
}

func sameTool(a, b shed.Change) bool {
	return subject(a) == subject(b) && a.Tool == b.Tool && a.Shelf == b.Shelf
}

func subject(c shed.Change) string { return strings.ToLower(c.Person + "|" + c.Group) }

// Accept makes the changes of an ask that got its yes, once. It takes no
// caller's word for the yes: the approvals say whether they gave one.
func (m *Machines) Accept(ctx context.Context, id, by string) (Ask, error) {
	found, err := readAsks(ctx, m.Store.db, `WHERE id = $1`, id)
	if err != nil {
		return Ask{}, err
	}
	if len(found) == 0 {
		return Ask{}, ErrNotFound
	}
	if found[0].State == Waiting {
		if m.Asker == nil || found[0].Run == "" {
			return Ask{}, fmt.Errorf("%w: nobody was asked", ErrNoYes)
		}
		who, ok, err := m.Asker.Approved(ctx, found[0])
		if err != nil {
			return Ask{}, err
		}
		if !ok {
			m.Log.WarnContext(ctx, "ask.accept.refused", "component", "machines", "ask", id, "run", found[0].Run)
			return Ask{}, ErrNoYes
		}
		by = cmp.Or(who, by)
	}
	s := m.Sheds.Current()
	in, err := m.groupsOf(ctx, s, found[0].Changes)
	if err != nil {
		return Ask{}, err
	}
	var a Ask
	err = m.Store.change(ctx, func(l *ledger) error {
		now, err := readAsks(ctx, l.tx, `WHERE id = $1`, id)
		if err != nil {
			return err
		}
		switch a = now[0]; a.State {
		case Done:
			return nil
		case Waiting:
		default:
			return fmt.Errorf("%w: it was %s", ErrOver, a.State)
		}
		for _, c := range a.Changes {
			after, moved, err := l.after(s, c, in[subject(c)])
			if err != nil {
				return err
			}
			if !moved {
				continue
			}
			if err := l.press(ctx, after, c, a.By, a.Why, a.ID); err != nil {
				return err
			}
		}
		a.State, a.DecidedBy = Done, by
		return endAsk(ctx, l.tx, a.ID, Done, "", by)
	})
	return a, err
}

// ask sends an ask that was written down. One the approvals refuse ends
// there, saying why: nothing waits that nobody can decide.
func (m *Machines) ask(ctx context.Context, s *shed.Shed, a *Ask) {
	run, url, err := m.Asker.Ask(ctx, *a, askTitle(s, a.Changes), askLines(s, a.Changes))
	if err != nil {
		a.State, a.Note = Failed, err.Error()
		m.Log.Error("ask.failed", "component", "machines", "ask", a.ID, "error", err.Error())
		if err := m.Store.AskEnded(context.WithoutCancel(ctx), a.ID, Failed, a.Note); err != nil {
			m.Log.Error("ask.unwritten", "component", "machines", "ask", a.ID, "error", err.Error())
		}
		return
	}
	a.Run, a.URL = run, url
	if err := m.Store.AskSent(context.WithoutCancel(ctx), a.ID, run, url); err != nil {
		m.Log.Error("ask.unwritten", "component", "machines", "ask", a.ID, "error", err.Error())
	}
}

func (m *Machines) withdraw(ctx context.Context, a Ask) {
	if m.Asker == nil || a.Run == "" {
		return
	}
	if err := m.Asker.Withdraw(ctx, a); err != nil {
		m.Log.Warn("ask.withdraw.failed", "component", "machines", "ask", a.ID, "error", err.Error())
	}
}

// askTitle says in one line what a yes does.
func askTitle(s *shed.Shed, changes []shed.Change) string {
	lines := askLines(s, changes)
	if len(lines) == 1 {
		return lines[0]
	}
	return fmt.Sprintf("%s, and %d more", lines[0], len(lines)-1)
}

func askLines(s *shed.Shed, changes []shed.Change) []string {
	out := make([]string, len(changes))
	for i, c := range changes {
		who := c.Person
		if who == "" {
			who = "the group " + cmp.Or(c.Name, c.Group)
		}
		out[i] = "Give " + toolName(s, c) + " to " + who
	}
	return out
}

func toolName(s *shed.Shed, c shed.Change) string {
	if t, err := s.Tool(c.Tool); c.Tool != "" && err == nil {
		return t.Name
	}
	return cmp.Or(c.Shelf, c.Tool)
}

// groupsOf reads the groups of each person changes name, by subject. A
// group is in itself.
func (m *Machines) groupsOf(ctx context.Context, s *shed.Shed, changes []shed.Change) (map[string]map[string]bool, error) {
	out := map[string]map[string]bool{}
	for _, c := range changes {
		key := subject(c)
		if _, done := out[key]; done {
			continue
		}
		if c.Person == "" {
			out[key] = map[string]bool{strings.ToLower(c.Group): true}
			continue
		}
		in, err := m.memberOf(ctx, s, c.Person, s.ForGroups()...)
		if err != nil {
			return nil, err
		}
		out[key] = in
	}
	return out, nil
}

// laptopWaits names each changed tool that a computer Tender does not
// keep yet will not follow. asked is left out: nothing changed there.
func (m *Machines) laptopWaits(ctx context.Context, s *shed.Shed, changes []shed.Change, asked *Ask) ([]string, error) {
	var people []string
	for _, c := range changes {
		if c.Group != "" {
			people = nil
			break
		}
		people = append(people, c.Person)
	}
	unkept, err := m.Store.Unkept(ctx, people)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, c := range changes {
		if c.Tool == "" || !unkept[strings.ToLower(c.Person)] {
			continue
		}
		if asked != nil && slices.ContainsFunc(asked.Changes, func(w shed.Change) bool { return sameTool(w, c) }) {
			continue
		}
		if name := toolName(s, c); !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out, nil
}

func newID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func orEmpty(g []shed.Grant) []shed.Grant {
	if g == nil {
		return []shed.Grant{}
	}
	return g
}
