package machines

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/orchard-suite/toolshed/internal/shed"
)

// Granted is the reviewed shed beside what administrators gave and took,
// read from the store each time it is asked, so a press holds at once on
// every copy of the hub. When the store does not answer it holds what it
// read last.
type Granted struct {
	Reviewed Sheds
	Store    *Store
	Log      *slog.Logger

	mu     sync.Mutex
	base   *shed.Shed
	serial int64
	list   shed.Grants
	now    *shed.Shed
}

// storeWait is how long one read of the grants may take.
const storeWait = 2 * time.Second

// OpenGranted reads the grants once, so a hub never serves a shed that is
// missing what was taken.
func OpenGranted(ctx context.Context, reviewed Sheds, store *Store, log *slog.Logger) (*Granted, error) {
	g := &Granted{Reviewed: reviewed, Store: store, Log: log}
	list, serial, err := readGrants(ctx, store.db, "")
	if err != nil {
		return nil, err
	}
	g.list, g.serial = list, serial
	return g, nil
}

// Current is the shed in effect.
func (g *Granted) Current() *shed.Shed {
	base := g.Reviewed.Current()
	ctx, cancel := context.WithTimeout(context.Background(), storeWait)
	defer cancel()
	list, serial, err := readGrants(ctx, g.Store.db, "")
	g.mu.Lock()
	defer g.mu.Unlock()
	switch {
	case err != nil:
		g.Log.Warn("grants.unread", "component", "machines", "error", err.Error(), "keeps", g.serial)
	case serial > g.serial:
		g.list, g.serial, g.now = list, serial, nil
	}
	if g.now == nil || g.base != base {
		g.base, g.now = base, base.With(g.list)
	}
	return g.now
}

type querier interface {
	QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row
	QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error)
	ExecContext(ctx context.Context, q string, args ...any) (sql.Result, error)
}

func readGrants(ctx context.Context, db querier, lock string) (shed.Grants, int64, error) {
	var g shed.Grants
	var serial int64
	var raw []byte
	if err := db.QueryRowContext(ctx, `SELECT serial, list FROM grants`+lock).Scan(&serial, &raw); err != nil {
		return g, 0, err
	}
	return g, serial, json.Unmarshal(raw, &g)
}

// AskState is how a change that needs a second yes stands.
type AskState string

const (
	Waiting   AskState = "waiting"
	Done      AskState = "done"
	Declined  AskState = "declined"
	Withdrawn AskState = "withdrawn"
	Failed    AskState = "failed"
)

// Ask is changes that wait for a second yes, and why they do.
type Ask struct {
	ID        string        `json:"id"`
	AskedAt   time.Time     `json:"askedAt"`
	By        string        `json:"by"`
	Why       string        `json:"why,omitempty"`
	Changes   []shed.Change `json:"changes"`
	Reasons   []string      `json:"reasons"`
	State     AskState      `json:"state"`
	Run       string        `json:"run,omitempty"`
	URL       string        `json:"url,omitempty"`
	Note      string        `json:"note,omitempty"`
	DecidedBy string        `json:"decidedBy,omitempty"`
}

const askColumns = `id, asked_at, asked_by, why, changes, reasons, state, run, url, note, decided_by`

func readAsks(ctx context.Context, db querier, where string, args ...any) ([]Ask, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+askColumns+` FROM asks `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Ask{}
	for rows.Next() {
		var a Ask
		var changes, reasons []byte
		if err := rows.Scan(&a.ID, &a.AskedAt, &a.By, &a.Why, &changes, &reasons, &a.State, &a.Run, &a.URL, &a.Note, &a.DecidedBy); err != nil {
			return nil, err
		}
		if err := errors.Join(json.Unmarshal(changes, &a.Changes), json.Unmarshal(reasons, &a.Reasons)); err != nil {
			return nil, err
		}
		a.AskedAt = a.AskedAt.UTC()
		out = append(out, a)
	}
	return out, rows.Err()
}

// Asks reads the changes that wait for a second yes, oldest first.
func (s *Store) Asks(ctx context.Context) ([]Ask, error) {
	return readAsks(ctx, s.db, `WHERE state = 'waiting' ORDER BY asked_at, id`)
}

// AskSent writes down the run an ask is decided on.
func (s *Store) AskSent(ctx context.Context, id, run, url string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE asks SET run = $2, url = $3 WHERE id = $1`, id, run, url)
	return err
}

// AskEnded ends an ask that still waits, with nothing changed.
func (s *Store) AskEnded(ctx context.Context, id string, state AskState, note string) error {
	return endAsk(ctx, s.db, id, state, note, "")
}

func endAsk(ctx context.Context, db querier, id string, state AskState, note, by string) error {
	_, err := db.ExecContext(ctx, `UPDATE asks SET state = $2, note = $3, decided_by = $4, decided_at = now() WHERE id = $1 AND state = 'waiting'`, id, state, note, by)
	return err
}

// ledger is one open change to the grants: nobody else changes them until
// it ends.
type ledger struct {
	tx     *sql.Tx
	list   shed.Grants
	serial int64
	moved  bool
}

// change runs fn holding the grants, and keeps what it did only when it
// answers no error.
func (s *Store) change(ctx context.Context, fn func(*ledger) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	l := &ledger{tx: tx}
	if l.list, l.serial, err = readGrants(ctx, tx, ` FOR UPDATE`); err != nil {
		return err
	}
	if err := fn(l); err != nil {
		return err
	}
	if l.moved {
		raw, err := json.Marshal(l.list)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE grants SET serial = serial + 1, list = $1`, raw); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// press writes down one change that was made, and the list after it.
func (l *ledger) press(ctx context.Context, after shed.Grants, c shed.Change, by, why, ask string) error {
	l.list, l.moved = after, true
	_, err := l.tx.ExecContext(ctx, `INSERT INTO presses (by, why, person, grp, grp_name, tool, shelf, give, ask) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, NULLIF($9, ''))`,
		by, why, strings.ToLower(c.Person), strings.ToLower(c.Group), c.Name, c.Tool, c.Shelf, c.Give, ask)
	return err
}

func (l *ledger) waiting(ctx context.Context) ([]Ask, error) {
	return readAsks(ctx, l.tx, `WHERE state = 'waiting' ORDER BY asked_at, id`)
}

func (l *ledger) open(ctx context.Context, a Ask) error {
	changes, err := json.Marshal(a.Changes)
	if err != nil {
		return err
	}
	reasons, err := json.Marshal(a.Reasons)
	if err != nil {
		return err
	}
	_, err = l.tx.ExecContext(ctx, `INSERT INTO asks (id, asked_by, why, changes, reasons) VALUES ($1, $2, $3, $4, $5)`, a.ID, a.By, a.Why, changes, reasons)
	return err
}

func (l *ledger) narrow(ctx context.Context, id string, changes []shed.Change) error {
	raw, err := json.Marshal(changes)
	if err != nil {
		return err
	}
	_, err = l.tx.ExecContext(ctx, `UPDATE asks SET changes = $2 WHERE id = $1`, id, raw)
	return err
}

// Press is the newest change made to one tool of one person or group.
type Press struct {
	Tool  string    `json:"tool,omitempty"`
	Shelf string    `json:"shelf,omitempty"`
	Give  bool      `json:"give"`
	By    string    `json:"by"`
	At    time.Time `json:"at"`
	Why   string    `json:"why,omitempty"`
}

// Presses reads the newest press on each tool of each of people and of
// groups, by lower-case address or id.
func (s *Store) Presses(ctx context.Context, people, groups []string) (map[string][]Press, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT who, tool, shelf, give, by, at, why FROM (
  SELECT DISTINCT ON (person, grp, tool, shelf) person || grp AS who, tool, shelf, give, by, at, why
  FROM presses WHERE (person <> '' AND person = ANY($1)) OR (grp <> '' AND grp = ANY($2))
  ORDER BY person, grp, tool, shelf, serial DESC) newest
ORDER BY at DESC`, lower(people), lower(groups))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]Press{}
	for rows.Next() {
		var who string
		var p Press
		if err := rows.Scan(&who, &p.Tool, &p.Shelf, &p.Give, &p.By, &p.At, &p.Why); err != nil {
			return nil, err
		}
		p.At = p.At.UTC()
		out[who] = append(out[who], p)
	}
	return out, rows.Err()
}

func lower(list []string) []string {
	out := slices.Clone(list)
	for i := range out {
		out[i] = strings.ToLower(out[i])
	}
	return out
}

// keptFor is how lately a machine must have asked for its tools to count
// as one that follows a press by itself.
const keptFor = "30 days"

// Unkept reads whether each of people has a machine that reports and that
// Tender does not keep the tools of. No people is everyone, under "".
func (s *Store) Unkept(ctx context.Context, people []string) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT DISTINCT lower(m.person) FROM machines m
WHERE (cardinality($1::text[]) = 0 OR lower(m.person) = ANY($1))
  AND NOT EXISTS (SELECT 1 FROM keepers k WHERE k.machine = m.id AND k.asked_at > now() - $2::interval)`, append([]string{}, lower(people)...), keptFor)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out[p], out[""] = true, true
	}
	return out, rows.Err()
}

// Kept writes down that machine asked for its person's tools, and the
// list it was answered from.
func (s *Store) Kept(ctx context.Context, machine, person string, list int64) error {
	_, err := s.db.ExecContext(ctx, `
INSERT INTO keepers (machine, person, list) VALUES ($1, $2, $3)
ON CONFLICT (machine) DO UPDATE SET person = EXCLUDED.person, list = EXCLUDED.list, asked_at = now()`, machine, person, list)
	return err
}
