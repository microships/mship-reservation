// Package sqlite implements authoritative storage and outbox delivery for local use.
package sqlite

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/microships/mship-reservation/internal/core"
	"github.com/microships/mship-reservation/internal/core/ports"
	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schema string

type Store struct {
	reader
	db *sql.DB
}

var (
	_ ports.Writer = (*Store)(nil)
	_ ports.Outbox = (*Store)(nil)
)

func Open(ctx context.Context, path string) (*Store, error) {
	full, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
		return nil, err
	}
	// Acquire SQLite's write reservation before making authoritative reads.
	u := url.URL{Scheme: "file", Path: full, RawQuery: "_txlock=immediate&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(ctx, schema); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{reader{db}, db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

// Seed preserves the original immutable offer when the local service restarts.
func (s *Store) Seed(ctx context.Context, t core.Timeline) error {
	if err := t.Validate(); err != nil {
		return err
	}
	data, err := json.Marshal(t)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, "INSERT INTO timelines(id,owner_id,data) VALUES(?,?,?) ON CONFLICT(id) DO NOTHING", t.ID, t.OwnerID, data)
	return err
}

func (s *Store) Transact(ctx context.Context, apply func(ports.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := apply(transaction{reader{tx}, tx}); err != nil {
		return err
	}
	return tx.Commit()
}

type transaction struct {
	reader
	tx *sql.Tx
}

func (t transaction) Decide(ctx context.Context, id string) (core.Decision, error) {
	var revision uint64
	err := t.tx.QueryRowContext(ctx, "SELECT revision+1 FROM timelines WHERE id=?", id).Scan(&revision)
	if err != nil {
		return core.Decision{}, notFound(err)
	}
	return core.Decision{Now: time.Now().UTC(), Revision: revision}, nil
}

func (t transaction) Save(ctx context.Context, expected uint64, r core.Reservation) error {
	if r.State == core.Confirmed || r.State == core.Invalidated {
		return core.ErrInvalid
	}
	return t.save(ctx, expected, r)
}

func (t transaction) SaveChange(ctx context.Context, expected uint64, c core.Change) error {
	r, e := c.Reservation, c.Event
	valid := r.State == core.Confirmed && e.Kind == core.ReservationConfirmed || r.State == core.Invalidated && e.Kind == core.ReservationInvalidated
	if !valid || e.ID == "" || e.TimelineID != r.TimelineID || e.ReservationID != r.ID || e.Revision != r.Revision || e.Interval != r.Interval {
		return core.ErrInvalid
	}
	if err := t.save(ctx, expected, r); err != nil {
		return err
	}
	data, err := json.Marshal(e)
	if err != nil {
		return err
	}
	_, err = t.tx.ExecContext(ctx, "INSERT INTO events(id,timeline_id,revision,kind,data) VALUES(?,?,?,?,?)", e.ID, e.TimelineID, e.Revision, e.Kind, data)
	return err
}

func (t transaction) save(ctx context.Context, expected uint64, r core.Reservation) error {
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if err := one(t.tx.ExecContext(ctx, "UPDATE timelines SET revision=? WHERE id=? AND revision+1=?", r.Revision, r.TimelineID, r.Revision)); err != nil {
		return err
	}
	if expected == 0 {
		return one(t.tx.ExecContext(ctx, `INSERT INTO reservations(id,timeline_id,created_revision,revision,state,data)
			VALUES(?,?,?,?,?,?) ON CONFLICT(id) DO NOTHING`, r.ID, r.TimelineID, r.CreatedRevision, r.Revision, r.State, data))
	}
	return one(t.tx.ExecContext(ctx, `UPDATE reservations SET revision=?,state=?,data=?
		WHERE id=? AND timeline_id=? AND revision=?`, r.Revision, r.State, data, r.ID, r.TimelineID, expected))
}

func one(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return core.ErrRevision
	}
	return nil
}

func (s *Store) Next(ctx context.Context) (core.Event, error) {
	e, err := load[core.Event](s.db.QueryRowContext(ctx, "SELECT data FROM events WHERE acked=0 ORDER BY rowid LIMIT 1"))
	if errors.Is(err, ports.ErrNotFound) {
		return e, ports.ErrEmpty
	}
	return e, err
}

func (s *Store) Ack(ctx context.Context, id string) error {
	// Keep acknowledged confirmations for delayed conflict checks.
	return one(s.db.ExecContext(ctx, "UPDATE events SET acked=1 WHERE id=?", id))
}
