package app

import (
	"context"

	"github.com/microships/mship-reservation/internal/core"
	"github.com/microships/mship-reservation/internal/core/ports"
)

var _ ports.Queries = Queries{}

// Queries uses one committed snapshot per request, possibly from a replica.
type Queries struct {
	AvailabilityReader ports.Reader
	ReservationsReader ports.Reader
}

func (q Queries) Availability(ctx context.Context, timelineID string) ([]core.Interval, error) {
	t, rows, err := q.AvailabilityReader.Snapshot(ctx, timelineID)
	if err != nil {
		return nil, err
	}
	return t.Gaps(rows)
}

func (q Queries) Reservations(ctx context.Context, timelineID string) ([]core.Reservation, error) {
	_, rows, err := q.ReservationsReader.Snapshot(ctx, timelineID)
	return rows, err
}
