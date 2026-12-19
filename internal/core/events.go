package core

import "fmt"

type EventKind string

const (
	ReservationConfirmed   EventKind = "ReservationConfirmed"
	ReservationInvalidated EventKind = "ReservationInvalidated"
)

// Event captures the committed interval even when the winner later cancels.
type Event struct {
	ID                        string
	Kind                      EventKind
	ReservationID, TimelineID string
	Interval                  Interval
	Revision                  uint64
}

// Change must be persisted together or rolled back together.
type Change struct {
	Reservation Reservation
	Event       Event
}

func (r Reservation) change(kind EventKind) Change {
	return Change{
		Reservation: r,
		Event: Event{
			ID:            fmt.Sprintf("%s:%d", r.TimelineID, r.Revision),
			Kind:          kind,
			TimelineID:    r.TimelineID,
			ReservationID: r.ID,
			Interval:      r.Interval,
			Revision:      r.Revision,
		},
	}
}

// Evidence comes from the same authoritative transaction. Confirmations
// includes canceled winners since proposal creation, even after outbox delivery.
type Evidence struct {
	Occupants     []Reservation
	Confirmations []Event
}

func (r Reservation) Confirm(t Timeline, actor User, d Decision, evidence Evidence) (Change, error) {
	if err := r.review(t, actor, d); err != nil {
		return Change{}, err
	}
	if err := t.Available(r.Interval, evidence.Occupants); err != nil {
		return Change{}, err
	}
	for _, e := range evidence.Confirmations {
		conflict, err := r.lostTo(t, e)
		if err != nil {
			return Change{}, err
		}
		if conflict {
			return Change{}, ErrConflict
		}
	}
	return r.move(Confirmed, d).change(ReservationConfirmed), nil
}

// ValidateConfirmation checks the payload even when there are no candidates.
func (e Event) ValidateConfirmation() error {
	if e.Kind != ReservationConfirmed || e.ID == "" || e.ReservationID == "" || e.TimelineID == "" || e.Revision == 0 || !e.Interval.Valid() {
		return ErrInvalid
	}
	return nil
}

func (r Reservation) lostTo(t Timeline, e Event) (bool, error) {
	if err := e.ValidateConfirmation(); err != nil {
		return false, err
	}
	if r.TimelineID != t.ID {
		return false, ErrInvalid
	}
	if e.TimelineID != t.ID || e.ReservationID == r.ID || e.Revision <= r.CreatedRevision || r.State != Proposed {
		return false, nil
	}
	eventRange, err := t.Footprint(e.Interval)
	if err != nil {
		return false, err
	}
	return eventRange.Conflicts(t.footprint(r.Interval)), nil
}

// Reconcile returns nil for an irrelevant or already processed event.
// The caller must re-read the proposal under lock before invoking it.
func (r Reservation) Reconcile(t Timeline, d Decision, e Event) (*Change, error) {
	lost, err := r.lostTo(t, e)
	if err != nil || !lost {
		return nil, err
	}
	if err := r.validate(t, d); err != nil {
		return nil, err
	}
	if d.Revision <= e.Revision {
		return nil, ErrRevision
	}
	change := r.move(Invalidated, d).change(ReservationInvalidated)
	return &change, nil
}
