package app

import (
	"context"

	"github.com/microships/mship-reservation/internal/core"
	"github.com/microships/mship-reservation/internal/core/ports"
)

var _ ports.Queries = Queries{}

// Queries uses one committed snapshot per request, possibly from a replica.
type Queries struct {
	Directory          ports.Directory
	AvailabilityReader ports.Reader
	ReservationsReader ports.Reader
}

func (q Queries) Availability(ctx context.Context, actor core.User, timelineID string) ([]core.Interval, error) {
	if !actor.Reserver || actor.ID == "" {
		return nil, core.ErrForbidden
	}
	t, rows, err := q.AvailabilityReader.Snapshot(ctx, timelineID)
	if err != nil {
		return nil, err
	}
	return t.Gaps(rows)
}

func (q Queries) Reservations(ctx context.Context, actor core.User, timelineID string) ([]core.Reservation, error) {
	if actor.ID == "" || (!actor.Reserver && !actor.Offerer) {
		return nil, core.ErrForbidden
	}
	t, rows, err := q.ReservationsReader.Snapshot(ctx, timelineID)
	if err != nil {
		return nil, err
	}
	if actor.Offerer && actor.ID == t.OwnerID {
		return rows, nil
	}
	var own []core.Reservation
	for _, r := range rows {
		if actor.Reserver && actor.ID == r.ReserverID {
			own = append(own, r)
		}
	}
	return own, nil
}
