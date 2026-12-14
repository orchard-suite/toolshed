package machines

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/orchard-suite/toolshed/migrations"
	"github.com/orchard-suite/toolshed/reader"
)

// Store is the machines table in Toolshed's own Postgres database.
type Store struct {
	db *sql.DB
}

// Options say where the database is and how Toolshed signs in to it.
type Options struct {
	// URL is a Postgres connection URL.
	URL string
	// Password, when set, gives the password for each new connection: a
	// workload identity's token.
	Password func(context.Context) (string, error)
}

// Open connects. It does not migrate; Migrate does.
func Open(o Options) (*Store, error) {
	cfg, err := pgx.ParseConfig(o.URL)
	if err != nil {
		return nil, fmt.Errorf("DATABASE_URL: %w", err)
	}
	var opts []stdlib.OptionOpenDB
	if o.Password != nil {
		opts = append(opts, stdlib.OptionBeforeConnect(func(ctx context.Context, c *pgx.ConnConfig) error {
			p, err := o.Password(ctx)
			if err != nil {
				return fmt.Errorf("database password: %w", err)
			}
			c.Password = p
			return nil
		}))
	}
	db := stdlib.OpenDB(*cfg, opts...)
	db.SetMaxOpenConns(16)
	db.SetMaxIdleConns(4)
	db.SetConnMaxLifetime(30 * time.Minute)
	return &Store{db: db}, nil
}

// Close closes the pool.
func (s *Store) Close() error { return s.db.Close() }

// Ping says whether the database answers.
func (s *Store) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }

// Migrate applies every migration not yet applied, one copy at a time.
func (s *Store) Migrate(ctx context.Context) (int, error) {
	steps, err := migrations.Steps()
	if err != nil {
		return 0, err
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return 0, err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_lock(8675309)`); err != nil {
		return 0, err
	}
	defer conn.ExecContext(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock(8675309)`)
	if _, err := conn.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (number INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at TIMESTAMPTZ NOT NULL DEFAULT now())`); err != nil {
		return 0, err
	}
	applied := 0
	for _, st := range steps {
		var done bool
		if err := conn.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE number = $1)`, st.Number).Scan(&done); err != nil {
			return applied, err
		}
		if done {
			continue
		}
		tx, err := conn.BeginTx(ctx, nil)
		if err != nil {
			return applied, err
		}
		if _, err := tx.ExecContext(ctx, st.SQL); err != nil {
			tx.Rollback()
			return applied, fmt.Errorf("%s: %w", st.Name, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations (number, name) VALUES ($1, $2)`, st.Number, st.Name); err != nil {
			tx.Rollback()
			return applied, err
		}
		if err := tx.Commit(); err != nil {
			return applied, err
		}
		applied++
	}
	return applied, nil
}

// Put keeps a machine's report in place of its last one, unless the one
// kept was read later. It says whether it kept this one.
func (s *Store) Put(ctx context.Context, m Machine) (bool, error) {
	raw, err := json.Marshal(m.Report)
	if err != nil {
		return false, err
	}
	res, err := s.db.ExecContext(ctx, `
INSERT INTO machines (id, name, person, serial, fingerprint, cert_not_after, os, scanned_at, received_at, report)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
ON CONFLICT (id) DO UPDATE SET
  name = EXCLUDED.name, person = EXCLUDED.person, serial = EXCLUDED.serial,
  fingerprint = EXCLUDED.fingerprint, cert_not_after = EXCLUDED.cert_not_after,
  os = EXCLUDED.os, scanned_at = EXCLUDED.scanned_at, received_at = EXCLUDED.received_at,
  report = EXCLUDED.report
WHERE machines.scanned_at <= EXCLUDED.scanned_at`,
		m.ID, m.Name, m.Person, m.Serial, m.Fingerprint, m.CertNotAfter, m.Report.OS, m.Report.ScannedAt, m.ReceivedAt, raw)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

const columns = `id, name, person, serial, fingerprint, cert_not_after, scanned_at, received_at, report`

// Get reads one machine by its id.
func (s *Store) Get(ctx context.Context, id string) (Machine, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+columns+` FROM machines WHERE id = $1`, id)
	if err != nil {
		return Machine{}, err
	}
	got, err := scan(rows)
	if err != nil {
		return Machine{}, err
	}
	if len(got) == 0 {
		return Machine{}, ErrNotFound
	}
	return got[0], nil
}

// Filter narrows a list of machines.
type Filter struct {
	// Person keeps a person's machines.
	Person string
	// Name keeps machines by their name, without regard to case.
	Name string
	// After is the last id of the page before.
	After string
	Limit int
}

// List reads machines in id order.
func (s *Store) List(ctx context.Context, f Filter) ([]Machine, error) {
	var where []string
	var args []any
	arg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	if f.Person != "" {
		where = append(where, "lower(person) = lower("+arg(f.Person)+")")
	}
	if f.Name != "" {
		where = append(where, "lower(name) = lower("+arg(f.Name)+")")
	}
	if f.After != "" {
		where = append(where, "id > "+arg(f.After))
	}
	q := `SELECT ` + columns + ` FROM machines`
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	q += " ORDER BY id LIMIT " + arg(f.Limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	return scan(rows)
}

// Holding reads, in id order, the machines whose report lists an item
// in list (a report key such as plugins) with every field match names.
func (s *Store) Holding(ctx context.Context, list string, match map[string]string, after string, limit int) ([]Machine, error) {
	want, err := json.Marshal([]map[string]string{match})
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+columns+` FROM machines WHERE report -> $1::text @> $2::jsonb AND id > $3 ORDER BY id LIMIT $4`, list, string(want), after, limit)
	if err != nil {
		return nil, err
	}
	return scan(rows)
}

// Count is how many machines have reported.
func (s *Store) Count(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM machines`).Scan(&n)
	return n, err
}

func scan(rows *sql.Rows) ([]Machine, error) {
	defer rows.Close()
	var out []Machine
	for rows.Next() {
		var m Machine
		var raw []byte
		if err := rows.Scan(&m.ID, &m.Name, &m.Person, &m.Serial, &m.Fingerprint, &m.CertNotAfter, &m.ScannedAt, &m.ReceivedAt, &raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &m.Report); err != nil {
			return nil, fmt.Errorf("machine %s: report: %w", m.ID, err)
		}
		m.CertNotAfter, m.ScannedAt, m.ReceivedAt = m.CertNotAfter.UTC(), m.ScannedAt.UTC(), m.ReceivedAt.UTC()
		out = append(out, m)
	}
	return out, rows.Err()
}

// ErrNotFound is a machine that has never reported.
var ErrNotFound = errors.New("no such machine")

// Machine is a device and its newest report.
type Machine struct {
	ID           string        `json:"id"`
	Name         string        `json:"name"`
	Person       string        `json:"person"`
	Serial       string        `json:"serial"`
	Fingerprint  string        `json:"fingerprint"`
	CertNotAfter time.Time     `json:"certNotAfter"`
	ScannedAt    time.Time     `json:"scannedAt"`
	ReceivedAt   time.Time     `json:"receivedAt"`
	Report       reader.Report `json:"-"`
}
