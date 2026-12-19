package core

import (
	"testing"
	"time"
)

var (
	owner = User{ID: "owner", Offerer: true}
	guest = User{ID: "guest", Reserver: true}
)

func service() Service {
	return Service{ID: "service", OffererID: owner.ID, Duration: time.Hour, Name: "lesson", Metadata: "USD 20"}
}
func proposal(t *testing.T, tl Timeline, id string, start time.Time, rev uint64) Reservation {
	t.Helper()
	c, err := tl.Prepare(id, guest, service(), start, epoch, margins)
	if err != nil {
		t.Fatal(err)
	}
	p, err := c.Admit(Decision{epoch, rev}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return p
}
func confirm(t *testing.T, tl Timeline, p Reservation, rev uint64) Change {
	t.Helper()
	c, err := p.Confirm(tl, owner, Decision{hour(1), rev}, Evidence{})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestProposalWindowAndSnapshot(t *testing.T) {
	tl := calendar()
	s := service()
	dual := User{ID: "both", Offerer: true, Reserver: true}
	c, err := tl.Prepare("A", dual, s, hour(72), epoch, margins)
	if err != nil {
		t.Fatal(err)
	}
	s.Duration = 2 * time.Hour
	s.Metadata = "USD 50"
	p, err := c.Admit(Decision{hour(24), 1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if p.Service != service() || p.Interval != slot(72, 73) || p.ExpiresAt != hour(48) || p.CreatedAt != hour(24) || p.State.Family() != Proposal {
		t.Fatalf("%+v", p)
	}
	if c.Footprint().Window != p.Interval {
		t.Fatal("wrong footprint")
	}
	if _, err = c.Admit(Decision{hour(24).Add(time.Nanosecond), 1}, nil); err != ErrDeadline {
		t.Fatal("stale pre-lock time", err)
	}
	if _, err = tl.Prepare("B", guest, s, hour(48).Add(-time.Nanosecond), epoch, margins); err != ErrDeadline {
		t.Fatal(err)
	}
	if _, err = tl.Prepare("B", guest, s, epoch, epoch, STC{}); err != ErrDeadline {
		t.Fatal("empty approval window", err)
	}
}

func TestProposalGuards(t *testing.T) {
	tl := calendar()
	s := service()
	if _, err := tl.Prepare("A", owner, s, hour(72), epoch, margins); err != ErrForbidden {
		t.Fatal(err)
	}
	s.OffererID = "other"
	if _, err := tl.Prepare("A", guest, s, hour(72), epoch, margins); err != ErrForbidden {
		t.Fatal(err)
	}
	s = service()
	s.Duration = 0
	if _, err := tl.Prepare("A", guest, s, hour(72), epoch, margins); err != ErrInvalid {
		t.Fatal(err)
	}
	if _, err := tl.Prepare("A", guest, service(), hour(120), epoch, margins); err != ErrOutside {
		t.Fatal(err)
	}
}

func TestPrimaryOverridesStaleCalendar(t *testing.T) {
	tl := calendar()
	a := proposal(t, tl, "A", hour(72), 1)
	b, err := tl.Prepare("B", guest, service(), hour(72), epoch, margins)
	if err != nil {
		t.Fatal(err)
	}
	pending, err := b.Admit(Decision{epoch, 2}, []Reservation{a})
	if err != nil {
		t.Fatal("proposals can coexist", err)
	}
	winner := confirm(t, tl, a, 3)
	stale := []Reservation{a, pending}
	live := []Reservation{winner.Reservation, pending}
	if err = tl.Available(b.Footprint().Window, stale); err != nil {
		t.Fatal(err)
	}
	if _, err = b.Admit(Decision{hour(2), 4}, live); err != ErrConflict {
		t.Fatal(err)
	}
	if _, err = pending.Confirm(tl, owner, Decision{hour(2), 4}, Evidence{Occupants: live}); err != ErrConflict {
		t.Fatal(err)
	}
}

func TestDeadlineAndTerminalStates(t *testing.T) {
	tl := calendar()
	p := proposal(t, tl, "A", hour(72), 1)
	at := Decision{p.ExpiresAt, 2}
	before := Decision{p.ExpiresAt.Add(-time.Nanosecond), 2}
	if _, err := p.Confirm(tl, owner, before, Evidence{}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Confirm(tl, owner, at, Evidence{}); err != ErrDeadline {
		t.Fatal(err)
	}
	if _, err := p.Expire(tl, before); err != ErrDeadline {
		t.Fatal(err)
	}
	if _, err := p.Reject(tl, owner, at); err != ErrDeadline {
		t.Fatal(err)
	}
	if _, err := p.Cancel(tl, guest, at); err != ErrDeadline {
		t.Fatal(err)
	}
	expired, err := p.Expire(tl, at)
	if err != nil || expired.State != Expired {
		t.Fatal(err)
	}
	rejected, err := p.Reject(tl, owner, before)
	if err != nil || rejected.State != Rejected {
		t.Fatal(err)
	}
	if _, err := p.Finish(tl, at); err != ErrTransition {
		t.Fatal(err)
	}
	if _, err := p.Reject(tl, guest, before); err != ErrForbidden {
		t.Fatal(err)
	}
	if _, err := p.Confirm(tl, User{ID: "other", Offerer: true}, before, Evidence{}); err != ErrForbidden {
		t.Fatal(err)
	}
	if _, err := p.Confirm(tl, owner, Decision{epoch, 1}, Evidence{}); err != ErrRevision {
		t.Fatal(err)
	}
	c := confirm(t, tl, p, 2).Reservation
	if _, err := c.Finish(tl, Decision{c.Interval.End.Add(-1), 3}); err != ErrDeadline {
		t.Fatal(err)
	}
	completed, err := c.Finish(tl, Decision{c.Interval.End, 3})
	if err != nil || completed.State != Completed {
		t.Fatal(err)
	}
	for _, s := range []State{Rejected, Expired, Completed, Canceled, Invalidated} {
		terminal := p
		terminal.State = s
		if _, err := terminal.Confirm(tl, owner, before, Evidence{}); err != ErrTransition {
			t.Fatal(s, err)
		}
		if _, err := terminal.Cancel(tl, guest, before); err != ErrTransition {
			t.Fatal(s, err)
		}
		if _, err := terminal.Expire(tl, at); err != ErrTransition {
			t.Fatal(s, err)
		}
		if _, err := terminal.Reject(tl, owner, before); err != ErrTransition {
			t.Fatal(s, err)
		}
		if _, err := terminal.Finish(tl, at); err != ErrTransition {
			t.Fatal(s, err)
		}
	}
}

func TestCancellation(t *testing.T) {
	tl := calendar()
	p := proposal(t, tl, "A", hour(72), 1)
	c := confirm(t, tl, p, 2).Reservation
	for _, actor := range []User{owner, guest} {
		if pending, err := p.Cancel(tl, actor, Decision{epoch, 2}); err != nil || pending.State != Canceled {
			t.Fatal(err)
		}
		canceled, err := c.Cancel(tl, actor, Decision{hour(72).Add(-1), 3})
		if err != nil || canceled.State != Canceled {
			t.Fatal(actor, err)
		}
		if err := tl.Available(c.Interval, []Reservation{canceled}); err != nil {
			t.Fatal(err)
		}
		for _, now := range []time.Time{hour(72), hour(73)} {
			if _, err := c.Cancel(tl, actor, Decision{now, 3}); err != ErrDeadline {
				t.Fatal(actor, err)
			}
		}
	}
	for _, actor := range []User{{ID: "other", Reserver: true, Offerer: true}, {ID: owner.ID, Reserver: true}, {ID: guest.ID, Offerer: true}} {
		if _, err := c.Cancel(tl, actor, Decision{hour(2), 3}); err != ErrForbidden {
			t.Fatal(err)
		}
	}
}

func TestDelayedConfirmation(t *testing.T) {
	tl := calendar()
	tl.Separation = 15 * time.Minute
	a := proposal(t, tl, "A", hour(73), 1)
	b := proposal(t, tl, "B", hour(72), 2)
	change := confirm(t, tl, b, 3)
	e := change.Event
	if e.Kind != ReservationConfirmed || e.ID == "" || e.Revision != 3 || e.Interval != b.Interval {
		t.Fatal(e)
	}
	canceled, err := change.Reservation.Cancel(tl, guest, Decision{hour(2), 4})
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := tl.Prepare("C", guest, service(), hour(73), hour(3), margins)
	if err != nil {
		t.Fatal(err)
	}
	c, err := fresh.Admit(Decision{hour(3), 5}, []Reservation{canceled})
	if err != nil {
		t.Fatal(err)
	}
	d := Decision{hour(4), 6}
	evidence := Evidence{Confirmations: []Event{e}}
	if _, err := a.Confirm(tl, owner, d, evidence); err != ErrConflict {
		t.Fatal("earlier loser revived", err)
	}
	if _, err := c.Confirm(tl, owner, d, evidence); err != nil {
		t.Fatal("new proposal blocked", err)
	}
	if next, err := c.Reconcile(tl, d, e); next != nil || err != nil {
		t.Fatal("invalidated new proposal", err)
	}
	next, err := a.Reconcile(tl, d, e)
	if err != nil || next == nil || next.Reservation.State != Invalidated || next.Event.Kind != ReservationInvalidated || next.Event.ID == e.ID {
		t.Fatal(next, err)
	}
	if again, err := next.Reservation.Reconcile(tl, d, e); again != nil || err != nil {
		t.Fatal("duplicate", again, err)
	}
	for _, modify := range []func(*Event){
		func(x *Event) { x.TimelineID = "other" },
		func(x *Event) { x.Interval = slot(80, 81) },
		func(x *Event) { x.ReservationID = a.ID },
	} {
		copy := e
		modify(&copy)
		if next, err := a.Reconcile(tl, d, copy); next != nil || err != nil {
			t.Fatal(next, err)
		}
	}
}

func TestOfferAndSnapshotGuards(t *testing.T) {
	if _, err := Offer("T", guest, slot(0, 120), 0); err != ErrForbidden {
		t.Fatal(err)
	}
	if _, err := Offer("T", owner, slot(1, 1), 0); err != ErrInvalid {
		t.Fatal(err)
	}
	tl, err := Offer("T", owner, slot(0, 120), 0)
	if err != nil {
		t.Fatal(err)
	}
	p := proposal(t, tl, "A", hour(72), 1)
	d := Decision{hour(1), 2}
	for _, edit := range []func(*Reservation){
		func(r *Reservation) { r.CreatedRevision = 0 },
		func(r *Reservation) { r.ExpiresAt = r.ExpiresAt.Add(time.Second) },
		func(r *Reservation) { r.Service.Duration++ },
		func(r *Reservation) { r.TimelineID = "other" },
		func(r *Reservation) { r.UpdatedAt = hour(2) },
	} {
		bad := p
		edit(&bad)
		if _, err := bad.Confirm(tl, owner, d, Evidence{}); err != ErrInvalid {
			t.Fatal(bad, err)
		}
	}
	if _, err := (Candidate{}).Admit(d, nil); err != ErrInvalid {
		t.Fatal(err)
	}
	if _, err := p.Cancel(tl, owner, Decision{epoch, 1}); err != ErrRevision {
		t.Fatal(err)
	}
	if _, err := p.Expire(tl, Decision{p.ExpiresAt, 1}); err != ErrRevision {
		t.Fatal(err)
	}
	if _, err := p.Finish(tl, Decision{p.Interval.End, 1}); err != ErrRevision {
		t.Fatal(err)
	}
}

func TestInvalidConfirmationEvidence(t *testing.T) {
	tl := calendar()
	a := proposal(t, tl, "A", hour(72), 1)
	b := proposal(t, tl, "B", hour(72), 2)
	event := confirm(t, tl, b, 3).Event
	if _, err := a.Reconcile(tl, Decision{hour(2), 3}, event); err != ErrRevision {
		t.Fatal(err)
	}
	if _, err := a.Reconcile(tl, Decision{hour(-1), 4}, event); err != ErrInvalid {
		t.Fatal(err)
	}
	bad := event
	bad.Kind = ReservationInvalidated
	if _, err := a.Confirm(tl, owner, Decision{hour(2), 4}, Evidence{Confirmations: []Event{bad}}); err != ErrInvalid {
		t.Fatal(err)
	}
	bad = event
	bad.Interval = slot(120, 121)
	if _, err := a.Reconcile(tl, Decision{hour(2), 4}, bad); err != ErrOutside {
		t.Fatal(err)
	}
	tl.ID = "wrong"
	if _, err := a.Reconcile(tl, Decision{hour(2), 4}, event); err != ErrInvalid {
		t.Fatal(err)
	}
}
