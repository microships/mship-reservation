// Package core defines reservation decisions. Callers supply all data and time.
package core

import (
	"errors"
	"slices"
	"time"
)

var (
	ErrInvalid    = errors.New("invalid reservation data")
	ErrForbidden  = errors.New("actor cannot perform this operation")
	ErrOutside    = errors.New("interval outside offered timeline")
	ErrConflict   = errors.New("incompatible reservation")
	ErrDeadline   = errors.New("time constraint violated")
	ErrTransition = errors.New("invalid state transition")
	ErrRevision   = errors.New("stale timeline revision")
)

// Interval includes Start and excludes End.
type Interval struct{ Start, End time.Time }

func (i Interval) Valid() bool { return i.Start.Before(i.End) }

func (i Interval) Contains(other Interval) bool {
	return other.Valid() && !other.Start.Before(i.Start) && !other.End.After(i.End)
}

func (i Interval) Overlaps(other Interval) bool {
	return i.Valid() && other.Valid() && i.Start.Before(other.End) && other.Start.Before(i.End)
}

// STC holds the engine's state time constraints. A proposal snapshots both
// margins so later deployments cannot change its approval window.
type STC struct {
	ProposalWindow   time.Duration
	ConfirmationLead time.Duration
}

func (s STC) deadline(start time.Time) time.Time { return start.Add(-s.ConfirmationLead) }

func (s STC) CheckProposal(start, now time.Time) error {
	if s.ProposalWindow < 0 || s.ConfirmationLead < 0 || now.IsZero() {
		return ErrInvalid
	}
	deadline := s.deadline(start)
	if !now.Before(deadline) || now.Add(s.ProposalWindow).After(deadline) {
		return ErrDeadline
	}
	return nil
}

type Timeline struct {
	ID         string
	OwnerID    string
	Offered    Interval
	Separation time.Duration
}

// Offer fixes a timeline and its separation. The store enforces owner uniqueness.
func Offer(id string, owner User, window Interval, separation time.Duration) (Timeline, error) {
	if !owner.Offerer {
		return Timeline{}, ErrForbidden
	}
	t := Timeline{ID: id, OwnerID: owner.ID, Offered: window, Separation: separation}
	if err := t.Validate(); err != nil {
		return Timeline{}, err
	}
	return t, nil
}

func (t Timeline) Validate() error {
	if t.ID == "" || t.OwnerID == "" || !t.Offered.Valid() || t.Separation < 0 {
		return ErrInvalid
	}
	return nil
}

// Footprint is a temporary claim in a specific timeline's coordination space.
// It may extend beyond the offered end. Only one side gets the buffer.
type Footprint struct {
	TimelineID string
	Window     Interval
}

func (a Footprint) Conflicts(b Footprint) bool {
	return a.TimelineID == b.TimelineID && a.Window.Overlaps(b.Window)
}

func (t Timeline) Footprint(i Interval) (Footprint, error) {
	if err := t.Validate(); err != nil {
		return Footprint{}, err
	}
	if !i.Valid() {
		return Footprint{}, ErrInvalid
	}
	if !t.Offered.Contains(i) {
		return Footprint{}, ErrOutside
	}
	return t.footprint(i), nil
}

func (t Timeline) footprint(i Interval) Footprint {
	return Footprint{t.ID, Interval{i.Start, i.End.Add(t.Separation)}}
}

// occupied selects only this timeline and rejects unknown states rather than
// silently exposing time that a newer state might occupy.
func (t Timeline) occupied(rows []Reservation) ([]Interval, error) {
	if err := t.Validate(); err != nil {
		return nil, err
	}
	var blocks []Interval
	for _, r := range rows {
		if r.TimelineID != t.ID {
			continue
		}
		switch r.State.Family() {
		case Occupancy:
			if !t.Offered.Contains(r.Interval) {
				return nil, ErrInvalid
			}
			blocks = append(blocks, r.Interval)
		case Proposal, History:
		default:
			return nil, ErrInvalid
		}
	}
	return blocks, nil
}

// Available applies spacing and containment. It does not evaluate lead time.
func (t Timeline) Available(i Interval, rows []Reservation) error {
	target, err := t.Footprint(i)
	if err != nil {
		return err
	}
	blocks, err := t.occupied(rows)
	if err != nil {
		return err
	}
	for _, block := range blocks {
		if target.Conflicts(t.footprint(block)) {
			return ErrConflict
		}
	}
	return nil
}

// Gaps returns maximal bookable windows in chronological order. A candidate
// fitting inside a gap already satisfies separation from both neighbours.
func (t Timeline) Gaps(rows []Reservation) ([]Interval, error) {
	blocks, err := t.occupied(rows)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(blocks, func(a, b Interval) int { return a.Start.Compare(b.Start) })
	cursor := t.Offered.Start
	var gaps []Interval
	for _, block := range blocks {
		left := block.Start.Add(-t.Separation)
		right := block.End.Add(t.Separation)
		if cursor.Before(left) {
			gaps = append(gaps, Interval{cursor, left})
		}
		if cursor.Before(right) {
			cursor = right
		}
	}
	if cursor.Before(t.Offered.End) {
		gaps = append(gaps, Interval{cursor, t.Offered.End})
	}
	return gaps, nil
}
