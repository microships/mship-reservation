package app_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/microships/mship-reservation/internal/core"
	"github.com/microships/mship-reservation/internal/core/app"
	"github.com/microships/mship-reservation/internal/core/ports"
)

func TestStaleQueryCannotAuthorizeCommands(t *testing.T) {
	ctx := t.Context()
	f := setup(t, 0)
	lagging := f.store.clone()
	replica := app.Queries{AvailabilityReader: lagging, ReservationsReader: lagging}
	primary := app.Queries{AvailabilityReader: f.store, ReservationsReader: f.store}
	a := f.rows["a"]
	f.catalog.service.Duration = 30 * time.Minute
	winner, err := f.commands.Confirm(ctx, f.owner, a.ID)
	if err != nil || winner.Service != a.Service || winner.Interval != a.Interval {
		t.Fatal("confirmation lost the original snapshot", winner, err)
	}
	if gaps, err := replica.Availability(ctx, f.guest, "T"); err != nil || !slices.Equal(gaps, []core.Interval{f.tl.Offered}) {
		t.Fatal(gaps, err)
	}
	want := []core.Interval{{Start: f.now, End: a.Interval.Start}, {Start: a.Interval.End, End: f.tl.Offered.End}}
	if gaps, err := primary.Availability(ctx, f.guest, "T"); err != nil || !slices.Equal(gaps, want) {
		t.Fatal(gaps, err)
	}
	if _, err := f.commands.Propose(ctx, f.guest, "T", "S", a.Interval.Start); err != core.ErrConflict {
		t.Fatal(err)
	}
	if _, err := f.commands.Confirm(ctx, f.owner, "b"); err != core.ErrConflict {
		t.Fatal(err)
	}
	rows, err := primary.Reservations(ctx, f.owner, "T")
	if err != nil || len(rows) != 2 || !slices.Contains(rows, winner) || f.revision != 3 {
		t.Fatal(rows, err)
	}
}

func TestDelayedEventAfterCancellation(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, 15*time.Minute)
	a := f.propose(t, 2*time.Hour)
	b := f.propose(t, time.Hour)
	unrelated := f.propose(t, 2*time.Hour+15*time.Minute)
	if _, err := f.commands.Confirm(ctx, f.owner, b.ID); err != nil {
		t.Fatal(err)
	}
	event := f.events[0]
	if _, err := f.commands.Cancel(ctx, f.guest, b.ID); err != nil {
		t.Fatal(err)
	}
	fresh := f.propose(t, 2*time.Hour)
	if _, err := f.commands.Confirm(ctx, f.owner, a.ID); err != core.ErrConflict {
		t.Fatal("lost proposal revived before delivery", err)
	}
	for range 2 {
		if err := f.commands.Reconcile(ctx, event); err != nil {
			t.Fatal(err)
		}
	}
	if len(f.events) != 2 || f.events[1].Kind != core.ReservationInvalidated || f.events[1].ReservationID != a.ID ||
		f.rows[a.ID].State != core.Invalidated || f.rows[b.ID].State != core.Canceled ||
		f.rows[unrelated.ID] != unrelated || f.rows[fresh.ID] != fresh {
		t.Fatal(f.rows, f.events)
	}
	if _, err := f.commands.Confirm(ctx, f.owner, fresh.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.commands.Reconcile(ctx, f.events[1]); err != core.ErrInvalid {
		t.Fatal(err)
	}
}

func TestRejectExpireAndFinish(t *testing.T) {
	ctx := t.Context()
	f := setup(t, 0)
	c := f.propose(t, 3*time.Hour)
	if _, err := f.commands.Reject(ctx, f.guest, "a"); err != core.ErrForbidden {
		t.Fatal(err)
	}
	if r, err := f.commands.Reject(ctx, f.owner, "a"); err != nil || r.State != core.Rejected {
		t.Fatal(r, err)
	}
	if err := f.commands.Expire(ctx, "b"); err != core.ErrDeadline {
		t.Fatal(err)
	}
	if _, err := f.commands.Confirm(ctx, f.owner, c.ID); err != nil {
		t.Fatal(err)
	}
	f.now = f.rows["b"].ExpiresAt
	if err := f.commands.Expire(ctx, "b"); err != nil || f.rows["b"].State != core.Expired {
		t.Fatal(err)
	}
	if err := f.commands.Finish(ctx, c.ID); err != core.ErrDeadline {
		t.Fatal(err)
	}
	f.now = c.Interval.End
	if err := f.commands.Finish(ctx, c.ID); err != nil || f.rows[c.ID].State != core.Completed {
		t.Fatal(err)
	}
	if len(f.events) != 1 || f.locks.Active() != 0 {
		t.Fatal("unexpected event or lock")
	}
}

func TestDeadlinePassesDuringAcquisition(t *testing.T) {
	for _, action := range []string{"propose", "confirm"} {
		t.Run(action, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFixture(t, 0)
				f.commands.STC.ConfirmationLead = time.Hour
				a := f.propose(t, 2*time.Hour)
				claim, err := a.Footprint(f.tl)
				if err != nil {
					t.Fatal(err)
				}
				release, err := f.locks.AcquireInterval(t.Context(), claim)
				if err != nil {
					t.Fatal(err)
				}
				defer release()
				done := make(chan error, 1)
				go func() {
					var err error
					if action == "propose" {
						_, err = f.commands.Propose(t.Context(), f.guest, "T", "S", a.Interval.Start)
					} else {
						_, err = f.commands.Confirm(t.Context(), f.owner, a.ID)
					}
					done <- err
				}()
				synctest.Wait()
				select {
				case err := <-done:
					t.Fatal("command did not wait", err)
				default:
				}
				f.now = a.ExpiresAt
				release()
				if err := <-done; err != core.ErrDeadline || len(f.rows) != 1 || f.rows[a.ID] != a || len(f.events) != 0 || f.locks.Active() != 0 {
					t.Fatal(err, f.rows, f.events)
				}
			})
		})
	}
}

func TestMissingRecordsAndDuplicateID(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, 0)
	q := app.Queries{AvailabilityReader: f.store, ReservationsReader: f.store}
	if _, err := q.Availability(ctx, f.guest, "unknown"); err != missing {
		t.Fatal(err)
	}
	if _, err := f.commands.Propose(ctx, f.guest, "unknown", "S", f.now.Add(time.Hour)); err != missing {
		t.Fatal(err)
	}
	if _, err := f.commands.Propose(ctx, f.guest, "T", "unknown", f.now.Add(time.Hour)); err != missing {
		t.Fatal(err)
	}
	if _, err := f.commands.Cancel(ctx, f.owner, "unknown"); err != missing {
		t.Fatal(err)
	}
	if _, err := f.commands.Propose(ctx, f.owner, "T", "S", f.now.Add(time.Hour)); err != core.ErrForbidden {
		t.Fatal(err)
	}
	a := f.propose(t, time.Hour)
	f.commands.NewID = func() string { return a.ID }
	if r, err := f.commands.Propose(ctx, f.guest, "T", "S", f.now.Add(2*time.Hour)); err != core.ErrRevision || r != (core.Reservation{}) {
		t.Fatal(r, err)
	}
	if f.locks.Active() != 0 || f.rows[a.ID] != a {
		t.Fatal("leaked claim or overwritten proposal")
	}
}

func TestReconciliationRollbackAndRetry(t *testing.T) {
	f := setup(t, 0)
	ctx := t.Context()
	if _, err := f.commands.Confirm(ctx, f.owner, "b"); err != nil {
		t.Fatal(err)
	}
	e := f.events[0]
	f.commitErr = errors.New("commit failed")
	if err := f.commands.Reconcile(ctx, e); err != f.commitErr || len(f.events) != 1 || f.rows["a"].State != core.Proposed || f.locks.Active() != 0 {
		t.Fatal(err, f.rows, f.events)
	}
	f.commitErr = nil
	if err := f.commands.Reconcile(ctx, e); err != nil || len(f.events) != 2 || f.rows["a"].State != core.Invalidated {
		t.Fatal(err, f.rows, f.events)
	}
}

// Simulate a primary whose authoritative transaction no longer matches the
// reads used to plan the acquisition.
type changedPrimary struct {
	ports.Reader
	actual *store
}

func (p changedPrimary) Transact(ctx context.Context, apply func(ports.Tx) error) error {
	return p.actual.Transact(ctx, apply)
}

func TestStaleAcquisitionPlan(t *testing.T) {
	for _, change := range []string{"separation", "revision", "interval"} {
		t.Run(change, func(t *testing.T) {
			f := setup(t, 0)
			actual := f.store.clone()
			r := actual.rows["a"]
			switch change {
			case "separation":
				actual.tl.Separation = time.Minute
			case "revision":
				actual.revision++
				r.Revision = actual.revision
			case "interval":
				r.Interval.Start = r.Interval.Start.Add(time.Minute)
				r.Interval.End = r.Interval.End.Add(time.Minute)
			}
			actual.rows["a"] = r
			f.commands.Writer = changedPrimary{Reader: f.store, actual: actual}
			if _, err := f.commands.Confirm(t.Context(), f.owner, "a"); err != core.ErrRevision {
				t.Fatal(err)
			}
			if f.locks.Active() != 0 || actual.rows["a"] != r || len(actual.events) != 0 {
				t.Fatal("stale claim leaked a lock or committed a change")
			}
		})
	}
}
