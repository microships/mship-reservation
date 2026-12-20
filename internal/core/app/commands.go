// Package app coordinates reservation use cases. The core owns all decisions.
package app

import (
	"context"
	"time"

	"github.com/microships/mship-reservation/internal/core"
	"github.com/microships/mship-reservation/internal/core/ports"
)

var (
	_ ports.Commands    = Commands{}
	_ ports.Maintenance = Commands{}
)

// Commands has no query-side reader. Now is for early validation only.
// The transaction supplies the authoritative clock and revision.
type Commands struct {
	Directory ports.Directory
	STC       core.STC
	Reader    ports.Reader // Primary reads outside a transaction.
	Writer    ports.Writer
	Locks     ports.Coordinator
	Catalog   ports.ServiceCatalog
	NewID     func() string
	Now       func() time.Time
}

func (c Commands) Propose(ctx context.Context, actor core.User, timelineID, serviceID string, start time.Time) (core.Reservation, error) {
	now := c.Now()
	if err := c.STC.CheckProposal(start, now); err != nil {
		return core.Reservation{}, err
	}
	t, err := c.Reader.Timeline(ctx, timelineID)
	if err != nil {
		return core.Reservation{}, err
	}
	service, err := c.Catalog.Lookup(ctx, t.OwnerID, serviceID)
	if err != nil {
		return core.Reservation{}, err
	}
	if service.ID != serviceID {
		return core.Reservation{}, core.ErrInvalid
	}
	id := c.NewID()
	candidate, err := t.Prepare(id, actor, service, start, now, c.STC)
	if err != nil {
		return core.Reservation{}, err
	}
	release, err := c.Locks.AcquireReservation(ctx, id)
	if err != nil {
		return core.Reservation{}, err
	}
	defer release()
	claim := candidate.Footprint()
	return c.transact(ctx, t, claim, func(tx ports.Tx) (core.Reservation, error) {
		view, err := tx.Availability(ctx, claim, 0)
		if err != nil {
			return core.Reservation{}, err
		}
		d, err := tx.Decide(ctx, t.ID)
		if err != nil {
			return core.Reservation{}, err
		}
		r, err := candidate.Admit(d, view.Occupants)
		if err != nil {
			return core.Reservation{}, err
		}
		return r, tx.Save(ctx, 0, r)
	})
}

func (c Commands) Confirm(ctx context.Context, actor core.User, id string) (core.Reservation, error) {
	return c.update(ctx, id, func(tx ports.Tx, t core.Timeline, r core.Reservation, claim core.Footprint) (core.Reservation, error) {
		view, err := tx.Availability(ctx, claim, r.CreatedRevision)
		if err != nil {
			return core.Reservation{}, err
		}
		d, err := tx.Decide(ctx, t.ID)
		if err != nil {
			return core.Reservation{}, err
		}
		change, err := r.Confirm(t, actor, d, view)
		if err != nil {
			return core.Reservation{}, err
		}
		return change.Reservation, tx.SaveChange(ctx, r.Revision, change)
	})
}

func (c Commands) Reject(ctx context.Context, actor core.User, id string) (core.Reservation, error) {
	return c.transition(ctx, id, func(r core.Reservation, t core.Timeline, d core.Decision) (core.Reservation, error) {
		return r.Reject(t, actor, d)
	})
}

func (c Commands) Cancel(ctx context.Context, actor core.User, id string) (core.Reservation, error) {
	return c.transition(ctx, id, func(r core.Reservation, t core.Timeline, d core.Decision) (core.Reservation, error) {
		return r.Cancel(t, actor, d)
	})
}

func (c Commands) Expire(ctx context.Context, id string) error {
	_, err := c.transition(ctx, id, core.Reservation.Expire)
	return err
}

func (c Commands) Finish(ctx context.Context, id string) error {
	_, err := c.transition(ctx, id, core.Reservation.Finish)
	return err
}

// Reconcile consumes a trusted confirmation. Each candidate commits separately
// so delivery can resume after any failure by replaying the same event.
func (c Commands) Reconcile(ctx context.Context, event core.Event) error {
	if err := event.ValidateConfirmation(); err != nil {
		return err
	}
	ids, err := c.Reader.Candidates(ctx, event)
	if err != nil {
		return err
	}
	for _, id := range ids {
		_, err := c.update(ctx, id, func(tx ports.Tx, t core.Timeline, r core.Reservation, _ core.Footprint) (core.Reservation, error) {
			d, err := tx.Decide(ctx, t.ID)
			if err != nil {
				return core.Reservation{}, err
			}
			change, err := r.Reconcile(t, d, event)
			if err != nil || change == nil {
				return r, err
			}
			return change.Reservation, tx.SaveChange(ctx, r.Revision, *change)
		})
		if err != nil {
			return err
		}
	}
	return nil
}
