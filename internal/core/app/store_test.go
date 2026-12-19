package app_test

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/microships/mship-reservation/internal/core"
	"github.com/microships/mship-reservation/internal/core/app"
	"github.com/microships/mship-reservation/internal/core/ports"
	"github.com/microships/mship-reservation/internal/exit/local"
)

var missing = errors.New("missing fixture record")

// A single-timeline primary. Transactions work on private copies, including
// the event log, and publish both only after a successful callback and commit.
type store struct {
	mu        sync.Mutex
	tl        core.Timeline
	rows      map[string]core.Reservation
	events    []core.Event
	revision  uint64
	now       time.Time
	commitErr error
}

func (s *store) Timeline(_ context.Context, id string) (core.Timeline, error) {
	if s.tl.ID != id {
		return core.Timeline{}, missing
	}
	return s.tl, nil
}

func (s *store) Reservation(_ context.Context, id string) (core.Reservation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.rows[id]
	if !ok {
		return core.Reservation{}, missing
	}
	return r, nil
}

func (s *store) Snapshot(ctx context.Context, id string) (core.Timeline, []core.Reservation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, err := s.Timeline(ctx, id)
	if err != nil {
		return core.Timeline{}, nil, err
	}
	return t, slices.Collect(maps.Values(s.rows)), nil
}

func (s *store) Candidates(_ context.Context, e core.Event) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tl.ID != e.TimelineID {
		return nil, missing
	}
	// Deliberately overselect to exercise the authoritative eligibility check.
	return slices.Sorted(maps.Keys(s.rows)), nil
}

func (s *store) clone() *store {
	return &store{tl: s.tl, rows: maps.Clone(s.rows), events: slices.Clone(s.events), revision: s.revision, now: s.now}
}

type transaction struct{ *store }

func (s *store) Transact(ctx context.Context, apply func(ports.Tx) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.clone()
	if err := apply(transaction{next}); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.commitErr != nil {
		return s.commitErr
	}
	s.rows, s.events, s.revision = next.rows, next.events, next.revision
	return nil
}

func (tx transaction) Decide(ctx context.Context, id string) (core.Decision, error) {
	if _, err := tx.Timeline(ctx, id); err != nil {
		return core.Decision{}, err
	}
	return core.Decision{Now: tx.now, Revision: tx.revision + 1}, nil
}

func (tx transaction) Availability(ctx context.Context, claim core.Footprint, since uint64) (core.Evidence, error) {
	t, rows, err := tx.Snapshot(ctx, claim.TimelineID)
	if err != nil {
		return core.Evidence{}, err
	}
	var view core.Evidence
	for _, r := range rows {
		if r.State.Family() != core.Occupancy {
			continue
		}
		block, err := r.Footprint(t)
		if err != nil {
			return core.Evidence{}, err
		}
		if claim.Conflicts(block) {
			view.Occupants = append(view.Occupants, r)
		}
	}
	for _, e := range tx.events {
		if since == 0 || e.Kind != core.ReservationConfirmed || e.Revision <= since {
			continue
		}
		block, err := t.Footprint(e.Interval)
		if err != nil {
			return core.Evidence{}, err
		}
		if claim.Conflicts(block) {
			view.Confirmations = append(view.Confirmations, e)
		}
	}
	return view, nil
}

func (tx transaction) save(expected uint64, r core.Reservation) error {
	if tx.rows[r.ID].Revision != expected || tx.revision+1 != r.Revision {
		return core.ErrRevision
	}
	tx.rows[r.ID] = r
	tx.revision = r.Revision
	return nil
}

func (tx transaction) Save(_ context.Context, expected uint64, r core.Reservation) error {
	if r.State == core.Confirmed || r.State == core.Invalidated {
		return errors.New("event required")
	}
	return tx.save(expected, r)
}

func (tx transaction) SaveChange(_ context.Context, expected uint64, change core.Change) error {
	if err := tx.save(expected, change.Reservation); err != nil {
		return err
	}
	tx.events = append(tx.events, change.Event)
	return nil
}

type catalog struct{ service core.Service }

func (c *catalog) Lookup(_ context.Context, owner, id string) (core.Service, error) {
	if owner != c.service.OffererID || id != c.service.ID {
		return core.Service{}, missing
	}
	return c.service, nil
}

type fixture struct {
	*store
	locks        local.Coordinator
	catalog      catalog
	owner, guest core.User
	commands     app.Commands
}

func newFixture(t *testing.T, separation time.Duration) *fixture {
	t.Helper()
	now := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	owner := core.User{ID: "O", Offerer: true}
	tl, err := core.Offer("T", owner, core.Interval{Start: now, End: now.Add(120 * time.Hour)}, separation)
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{
		store: &store{tl: tl, now: now, rows: map[string]core.Reservation{}},
		owner: owner, guest: core.User{ID: "U", Reserver: true},
		catalog: catalog{core.Service{ID: "S", OffererID: owner.ID, Duration: time.Hour}},
	}
	var seq atomic.Int32
	f.commands = app.Commands{
		Reader: f.store, Writer: f.store, Locks: &f.locks, Catalog: &f.catalog,
		NewID: func() string { return string('a' + seq.Add(1) - 1) },
		Now:   func() time.Time { return f.now },
	}
	return f
}

func (f *fixture) propose(t *testing.T, offset time.Duration) core.Reservation {
	t.Helper()
	r, err := f.commands.Propose(t.Context(), f.guest, f.tl.ID, "S", f.now.Add(offset))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func setup(t *testing.T, offset time.Duration) *fixture {
	t.Helper()
	f := newFixture(t, 0)
	f.propose(t, time.Hour)
	f.propose(t, time.Hour+offset)
	return f
}
