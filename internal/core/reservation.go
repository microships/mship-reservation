package core

import "time"

// Identity comes from a verified access token. Subject is scoped to its issuer.
type Identity struct{ Issuer, Subject string }

func (id Identity) Valid() bool { return id.Issuer != "" && id.Subject != "" }

// User holds the local ID and capabilities, independent of the token.
type User struct {
	ID       string
	Offerer  bool
	Reserver bool
}

// Service is copied by value. Metadata is an opaque, immutable catalog value.
type Service struct {
	ID, OffererID               string
	Name, Description, Metadata string
	Duration                    time.Duration
}

type State string

const (
	Proposed    State = "PROPOSED"
	Confirmed   State = "CONFIRMED"
	Canceled    State = "CANCELED"
	Expired     State = "EXPIRED"
	Rejected    State = "REJECTED"
	Invalidated State = "INVALIDATED"
	Completed   State = "COMPLETED"
)

type Family uint8

const (
	Unknown Family = iota
	Proposal
	Occupancy
	History
)

func (s State) Family() Family {
	switch s {
	case Proposed:
		return Proposal
	case Confirmed:
		return Occupancy
	case Canceled, Expired, Rejected, Invalidated, Completed:
		return History
	default:
		return Unknown
	}
}

// Reservation is a value snapshot. A transition returns a new value and
// leaves the input unchanged. Persist the result only when the error is nil.
type Reservation struct {
	ID, TimelineID, ReserverID      string
	Service                         Service
	STC                             STC
	Interval                        Interval
	State                           State
	CreatedAt, ExpiresAt, UpdatedAt time.Time
	CreatedRevision, Revision       uint64
}

// Decision is sampled inside the authoritative transaction after acquisition.
// Revision is allocated monotonically per timeline, not per reservation.
type Decision struct {
	Now      time.Time
	Revision uint64
}

// Candidate holds the service snapshot and lock target across an acquisition.
// It has no persisted state and does not occupy time.
type Candidate struct {
	timeline    Timeline
	reservation Reservation
}

func (t Timeline) Prepare(id string, who User, service Service, start, now time.Time, stc STC) (Candidate, error) {
	if id == "" || who.ID == "" || service.ID == "" || service.Duration <= 0 {
		return Candidate{}, ErrInvalid
	}
	if !who.Reserver || service.OffererID != t.OwnerID {
		return Candidate{}, ErrForbidden
	}
	i := Interval{start, start.Add(service.Duration)}
	if _, err := t.Footprint(i); err != nil {
		return Candidate{}, err
	}
	if err := stc.CheckProposal(start, now); err != nil {
		return Candidate{}, err
	}
	return Candidate{
		timeline: t,
		reservation: Reservation{
			ID:         id,
			TimelineID: t.ID,
			ReserverID: who.ID,
			Service:    service,
			Interval:   i,
			STC:        stc,
			ExpiresAt:  stc.deadline(start),
		},
	}, nil
}

func (c Candidate) Footprint() Footprint { return c.timeline.footprint(c.reservation.Interval) }

// Admit must use the current occupancy, even if an earlier query showed a gap.
func (c Candidate) Admit(d Decision, rows []Reservation) (Reservation, error) {
	r := c.reservation
	if r.ID == "" || d.Now.IsZero() || d.Revision == 0 {
		return Reservation{}, ErrInvalid
	}
	if err := r.STC.CheckProposal(r.Interval.Start, d.Now); err != nil {
		return Reservation{}, err
	}
	if err := c.timeline.Available(r.Interval, rows); err != nil {
		return Reservation{}, err
	}
	r.State = Proposed
	r.CreatedAt, r.UpdatedAt = d.Now, d.Now
	r.CreatedRevision, r.Revision = d.Revision, d.Revision
	return r, nil
}

func (r Reservation) Footprint(t Timeline) (Footprint, error) {
	if t.ID != r.TimelineID {
		return Footprint{}, ErrInvalid
	}
	return t.Footprint(r.Interval)
}

func (r Reservation) validate(t Timeline, d Decision) error {
	if _, err := r.Footprint(t); err != nil {
		return err
	}
	if r.ID == "" || r.ReserverID == "" || r.CreatedRevision == 0 || r.Revision < r.CreatedRevision {
		return ErrInvalid
	}
	if r.Service.ID == "" || r.Service.OffererID != t.OwnerID || r.Service.Duration <= 0 ||
		!r.Interval.Start.Add(r.Service.Duration).Equal(r.Interval.End) {
		return ErrInvalid
	}
	if r.CreatedAt.IsZero() || r.UpdatedAt.Before(r.CreatedAt) || d.Now.Before(r.UpdatedAt) ||
		r.STC.CheckProposal(r.Interval.Start, r.CreatedAt) != nil || !r.ExpiresAt.Equal(r.STC.deadline(r.Interval.Start)) {
		return ErrInvalid
	}
	if d.Revision <= r.Revision {
		return ErrRevision
	}
	return nil
}

func (r Reservation) move(next State, d Decision) Reservation {
	r.State, r.UpdatedAt, r.Revision = next, d.Now, d.Revision
	return r
}

func (r Reservation) review(t Timeline, actor User, d Decision) error {
	if err := r.validate(t, d); err != nil {
		return err
	}
	if !actor.Offerer || actor.ID != t.OwnerID {
		return ErrForbidden
	}
	if r.State != Proposed {
		return ErrTransition
	}
	if !d.Now.Before(r.ExpiresAt) {
		return ErrDeadline
	}
	return nil
}

func (r Reservation) Reject(t Timeline, actor User, d Decision) (Reservation, error) {
	if err := r.review(t, actor, d); err != nil {
		return Reservation{}, err
	}
	return r.move(Rejected, d), nil
}

func (r Reservation) Cancel(t Timeline, actor User, d Decision) (Reservation, error) {
	if err := r.validate(t, d); err != nil {
		return Reservation{}, err
	}
	owner := actor.Offerer && actor.ID == t.OwnerID
	requester := actor.Reserver && actor.ID == r.ReserverID
	if !owner && !requester {
		return Reservation{}, ErrForbidden
	}
	switch r.State {
	case Proposed:
		if !d.Now.Before(r.ExpiresAt) {
			return Reservation{}, ErrDeadline
		}
	case Confirmed:
		if !d.Now.Before(r.Interval.Start) {
			return Reservation{}, ErrDeadline
		}
	default:
		return Reservation{}, ErrTransition
	}
	return r.move(Canceled, d), nil
}

func (r Reservation) Expire(t Timeline, d Decision) (Reservation, error) {
	if err := r.validate(t, d); err != nil {
		return Reservation{}, err
	}
	if r.State != Proposed {
		return Reservation{}, ErrTransition
	}
	if d.Now.Before(r.ExpiresAt) {
		return Reservation{}, ErrDeadline
	}
	return r.move(Expired, d), nil
}

func (r Reservation) Finish(t Timeline, d Decision) (Reservation, error) {
	if err := r.validate(t, d); err != nil {
		return Reservation{}, err
	}
	if r.State != Confirmed {
		return Reservation{}, ErrTransition
	}
	if d.Now.Before(r.Interval.End) {
		return Reservation{}, ErrDeadline
	}
	return r.move(Completed, d), nil
}
