package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/microships/mship-reservation/internal/core"
	"github.com/microships/mship-reservation/internal/core/ports"
)

type source interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}
type reader struct{ source }

func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ports.ErrNotFound
	}
	return err
}

func load[T any](row interface{ Scan(...any) error }) (T, error) {
	var data []byte
	var v T
	if err := row.Scan(&data); err != nil {
		return v, notFound(err)
	}
	err := json.Unmarshal(data, &v)
	return v, err
}

func list[T any](ctx context.Context, db source, query string, args ...any) ([]T, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []T
	for rows.Next() {
		v, err := load[T](rows)
		if err != nil {
			return nil, err
		}
		items = append(items, v)
	}
	return items, rows.Err()
}

func (r reader) Timeline(ctx context.Context, id string) (core.Timeline, error) {
	return load[core.Timeline](r.QueryRowContext(ctx, "SELECT data FROM timelines WHERE id=?", id))
}
func (r reader) Reservation(ctx context.Context, id string) (core.Reservation, error) {
	return load[core.Reservation](r.QueryRowContext(ctx, "SELECT data FROM reservations WHERE id=?", id))
}
func (r reader) Snapshot(ctx context.Context, id string) (core.Timeline, []core.Reservation, error) {
	// The timeline is immutable. One SELECT snapshots all mutable rows.
	t, err := r.Timeline(ctx, id)
	if err != nil {
		return t, nil, err
	}
	items, err := list[core.Reservation](ctx, r, "SELECT data FROM reservations WHERE timeline_id=? ORDER BY created_revision", id)
	return t, items, err
}
func (r reader) Candidates(ctx context.Context, e core.Event) ([]string, error) {
	rows, err := r.QueryContext(ctx, "SELECT id FROM reservations WHERE timeline_id=? AND state=? AND created_revision<? ORDER BY created_revision", e.TimelineID, core.Proposed, e.Revision)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// Return a superset of conflicts. Interval and spacing rules stay in core.
func (t transaction) Availability(ctx context.Context, claim core.Footprint, since uint64) (core.Evidence, error) {
	rows, err := list[core.Reservation](ctx, t, "SELECT data FROM reservations WHERE timeline_id=? AND state=?", claim.TimelineID, core.Confirmed)
	if err != nil {
		return core.Evidence{}, err
	}
	view := core.Evidence{Occupants: rows}
	if since != 0 {
		view.Confirmations, err = list[core.Event](ctx, t, "SELECT data FROM events WHERE timeline_id=? AND revision>? AND kind=?", claim.TimelineID, since, core.ReservationConfirmed)
	}
	return view, err
}
