package machines

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/orchard-suite/toolshed/internal/shed"
)

// Move is a person whose groups changed, and what that gave and took:
// tools by id, shelf tools by name.
type Move struct {
	Serial int64     `json:"serial"`
	At     time.Time `json:"at"`
	Person string    `json:"person"`
	Gained []string  `json:"gained"`
	Lost   []string  `json:"lost"`
}

// Moves reads moves after a serial, oldest first.
func (s *Store) Moves(ctx context.Context, after int64, limit int) ([]Move, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT serial, at, person, gained, lost FROM moves WHERE serial > $1 ORDER BY serial LIMIT $2`, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Move{}
	for rows.Next() {
		var m Move
		var gained, lost []byte
		if err := rows.Scan(&m.Serial, &m.At, &m.Person, &gained, &lost); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(gained, &m.Gained); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(lost, &m.Lost); err != nil {
			return nil, err
		}
		m.At = m.At.UTC()
		out = append(out, m)
	}
	return out, rows.Err()
}

// belongs reads each known person's groups as last read: which of the
// shed's groups they were in, and which they were not.
func (s *Store) belongs(ctx context.Context) (map[string]map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT person, groups FROM belongs
UNION ALL SELECT DISTINCT p, '{}'::jsonb FROM (SELECT lower(person) AS p FROM machines UNION SELECT person FROM presses WHERE person <> '') seen
WHERE p <> '' AND NOT EXISTS (SELECT 1 FROM belongs WHERE person = p)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]map[string]bool{}
	for rows.Next() {
		var person string
		var raw []byte
		if err := rows.Scan(&person, &raw); err != nil {
			return nil, err
		}
		in := map[string]bool{}
		if err := json.Unmarshal(raw, &in); err != nil {
			return nil, err
		}
		out[person] = in
	}
	return out, rows.Err()
}

// Know starts watching the groups of people not seen before.
func (s *Store) Know(ctx context.Context, people []string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO belongs (person, groups) SELECT DISTINCT p, '{}'::jsonb FROM unnest($1::text[]) p ON CONFLICT DO NOTHING`, append([]string{}, lower(people)...))
	return err
}

// belonging is a person's groups as read now, and what a change of them gave
// and took.
type belonging struct {
	person       string
	in           map[string]bool
	gained, lost []string
}

// moved keeps what one pass read, all or none, so whoever reads moves
// never sees half a pass: a person known by two addresses moved at both.
func (s *Store) moved(ctx context.Context, pass []belonging) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, r := range pass {
		groups, err := json.Marshal(r.in)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO belongs (person, groups) VALUES ($1, $2) ON CONFLICT (person) DO UPDATE SET groups = EXCLUDED.groups, read_at = now()`, r.person, groups); err != nil {
			return err
		}
		if len(r.gained)+len(r.lost) == 0 {
			continue
		}
		g, err := json.Marshal(r.gained)
		if err != nil {
			return err
		}
		l, err := json.Marshal(r.lost)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO moves (person, gained, lost) VALUES ($1, $2, $3)`, r.person, g, l); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// alone runs fn when no other copy of the hub runs the same job.
func (s *Store) alone(ctx context.Context, job int64, fn func(context.Context) error) error {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	var got bool
	if err := conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock($1)`, job).Scan(&got); err != nil || !got {
		return err
	}
	defer conn.ExecContext(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock($1)`, job)
	return fn(ctx)
}

const (
	movesJob = 8675310
	asksJob  = 8675311
	// movesEvery is how often people's groups are read for a change, and
	// asksEvery how often a waiting ask's run is.
	movesEvery = 5 * time.Minute
	asksEvery  = time.Minute
	// sentWithin is how long an ask may wait with no run before it counts
	// as one that was never sent.
	sentWithin = 5 * time.Minute
)

// Watch reads people's groups and the runs that asks wait on, each on its
// own timer, until ctx ends.
func (m *Machines) Watch(ctx context.Context) {
	moves, asks := time.NewTicker(movesEvery), time.NewTicker(asksEvery)
	defer moves.Stop()
	defer asks.Stop()
	for {
		var job string
		var err error
		select {
		case <-ctx.Done():
			return
		case <-moves.C:
			job, err = "moves", m.Store.alone(ctx, movesJob, m.ReadMoves)
		case <-asks.C:
			job, err = "asks", m.Store.alone(ctx, asksJob, m.ReadAsks)
		}
		if err != nil && ctx.Err() == nil {
			m.Log.Error("watch.failed", "component", "machines", "job", job, "error", err.Error())
		}
	}
}

// ReadMoves reads the groups of every person known here, and writes down
// what a change of them gave and took. Their packs follow the directory
// by themselves; this is only so somebody is told.
func (m *Machines) ReadMoves(ctx context.Context) error {
	if m.Members == nil {
		return nil
	}
	s := m.Sheds.Current()
	known, err := m.Store.belongs(ctx)
	if err != nil {
		return err
	}
	groups := allGroups(s)
	var pass []belonging
	for _, person := range slices.Sorted(maps.Keys(known)) {
		was := known[person]
		in, err := m.memberOf(ctx, s, person)
		if err != nil {
			// One person the directory cannot answer for never hides the rest.
			m.Log.Warn("moves.unread", "component", "machines", "error", err.Error())
			continue
		}
		now := map[string]bool{}
		before := map[string]bool{}
		changed := false
		for _, g := range groups {
			now[g] = in[g]
			wasIn, seen := was[g]
			if !seen {
				wasIn = in[g]
			}
			if wasIn {
				before[g] = true
			}
			changed = changed || wasIn != in[g]
		}
		if maps.Equal(was, now) {
			continue
		}
		gained, lost := []string{}, []string{}
		if changed {
			gained, lost = differ(held(s, person, before), held(s, person, in))
		}
		pass = append(pass, belonging{person: person, in: now, gained: gained, lost: lost})
	}
	if ctx.Err() != nil || len(pass) == 0 {
		return ctx.Err()
	}
	return m.Store.moved(ctx, pass)
}

// held is every tool a person in groups holds, on a laptop or in a
// session.
func held(s *shed.Shed, person string, in map[string]bool) []string {
	var out []string
	for _, target := range []string{shed.Laptop, shed.Session} {
		for _, h := range s.Holds(target, person, in) {
			for _, t := range h.Tools {
				out = append(out, t.ID())
			}
			for _, st := range h.Shelf {
				out = append(out, st.Tool)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func differ(before, after []string) (gained, lost []string) {
	gained, lost = []string{}, []string{}
	for _, t := range after {
		if !slices.Contains(before, t) {
			gained = append(gained, t)
		}
	}
	for _, t := range before {
		if !slices.Contains(after, t) {
			lost = append(lost, t)
		}
	}
	return gained, lost
}

func allGroups(s *shed.Shed) []string { return s.Groups(shed.Session, shed.Laptop) }

// ReadAsks ends each waiting ask whose run ended without a yes, so a
// decline is known here though nothing calls to say so.
func (m *Machines) ReadAsks(ctx context.Context) error {
	if m.Asker == nil {
		return nil
	}
	waiting, err := m.Store.Asks(ctx)
	if err != nil {
		return err
	}
	for _, a := range waiting {
		state, note := Waiting, ""
		if a.Run == "" {
			if time.Since(a.AskedAt) < sentWithin {
				continue
			}
			state, note = Failed, "it never reached the approvals"
		} else if state, note, err = m.Asker.Ended(ctx, a); err != nil {
			m.Log.Warn("ask.unread", "component", "machines", "ask", a.ID, "error", err.Error())
			continue
		}
		if state == Waiting {
			continue
		}
		if err := m.Store.AskEnded(ctx, a.ID, state, strings.TrimSpace(note)); err != nil {
			return err
		}
	}
	return ctx.Err()
}
