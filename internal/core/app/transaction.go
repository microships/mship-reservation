package app

import (
	"context"

	"github.com/microships/mship-reservation/internal/core"
	"github.com/microships/mship-reservation/internal/core/ports"
)

type decision func(core.Reservation, core.Timeline, core.Decision) (core.Reservation, error)

// transition handles state changes that do not emit an event.
func (c Commands) transition(ctx context.Context, id string, decide decision) (core.Reservation, error) {
	return c.update(ctx, id, func(tx ports.Tx, t core.Timeline, r core.Reservation, _ core.Footprint) (core.Reservation, error) {
		d, err := tx.Decide(ctx, t.ID)
		if err != nil {
			return core.Reservation{}, err
		}
		next, err := decide(r, t, d)
		if err != nil {
			return core.Reservation{}, err
		}
		return next, tx.Save(ctx, r.Revision, next)
	})
}

type mutation func(ports.Tx, core.Timeline, core.Reservation, core.Footprint) (core.Reservation, error)

// update always acquires the reservation before its interval. The first read
// locates the lock target. Only the second read feeds the decision.
func (c Commands) update(ctx context.Context, id string, apply mutation) (core.Reservation, error) {
	release, err := c.Locks.AcquireReservation(ctx, id)
	if err != nil {
		return core.Reservation{}, err
	}
	defer release()
	before, err := c.Reader.Reservation(ctx, id)
	if err != nil {
		return core.Reservation{}, err
	}
	t, err := c.Reader.Timeline(ctx, before.TimelineID)
	if err != nil {
		return core.Reservation{}, err
	}
	claim, err := before.Footprint(t)
	if err != nil {
		return core.Reservation{}, err
	}
	return c.transact(ctx, t, claim, func(tx ports.Tx) (core.Reservation, error) {
		current, err := tx.Reservation(ctx, id)
		if err != nil {
			return core.Reservation{}, err
		}
		if current.ID != id || current.Revision != before.Revision || current.TimelineID != t.ID ||
			!current.Interval.Start.Equal(before.Interval.Start) || !current.Interval.End.Equal(before.Interval.End) {
			return core.Reservation{}, core.ErrRevision
		}
		return apply(tx, t, current, claim)
	})
}

// transact holds the interval until commit or rollback. An adapter can fail
// after the callback returns, so never expose a tentative result on error.
func (c Commands) transact(ctx context.Context, offer core.Timeline, claim core.Footprint, apply func(ports.Tx) (core.Reservation, error)) (core.Reservation, error) {
	release, err := c.Locks.AcquireInterval(ctx, claim)
	if err != nil {
		return core.Reservation{}, err
	}
	defer release()
	var result core.Reservation
	err = c.Writer.Transact(ctx, func(tx ports.Tx) error {
		current, err := tx.Timeline(ctx, offer.ID)
		if err != nil {
			return err
		}
		// An acquisition is valid only for the immutable offer used to plan it.
		if current.ID != offer.ID || current.OwnerID != offer.OwnerID || current.Separation != offer.Separation ||
			!current.Offered.Start.Equal(offer.Offered.Start) || !current.Offered.End.Equal(offer.Offered.End) {
			return core.ErrRevision
		}
		result, err = apply(tx)
		return err
	})
	if err != nil {
		return core.Reservation{}, err
	}
	return result, nil
}
