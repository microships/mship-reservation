package app_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/microships/mship-reservation/cmd/reservation/assembly"
	"github.com/microships/mship-reservation/internal/core"
	"github.com/microships/mship-reservation/internal/core/ports"
)

func TestSTCSnapshotSurvivesDeployment(t *testing.T) {
	t.Setenv("MSA_ENV", "local")
	t.Setenv("STC_PROPOSAL", "24h")
	t.Setenv("STC_CONFIRMED", "24h")
	f := newFixture(t, 0)
	load := func() {
		t.Helper()
		stc, err := assembly.LoadSTC("../../..")
		if err != nil {
			t.Fatal(err)
		}
		f.commands.STC = stc
	}
	load()
	ctx := t.Context()
	earliest := f.now.Add(48 * time.Hour)
	// A failed preflight must not even reach the timeline or catalog.
	if _, err := f.commands.Propose(ctx, f.guest, "missing", "missing", earliest.Add(-time.Nanosecond)); err != core.ErrDeadline {
		t.Fatal(err)
	}
	first := f.propose(t, 48*time.Hour)
	if !first.ExpiresAt.Equal(f.now.Add(24 * time.Hour)) {
		t.Fatal(first)
	}
	t.Setenv("STC_CONFIRMED", "36h")
	load()
	if _, err := f.commands.Propose(ctx, f.guest, "T", "S", earliest); err != core.ErrDeadline {
		t.Fatal(err)
	}
	second := f.propose(t, 72*time.Hour)
	if !second.ExpiresAt.Equal(f.now.Add(36 * time.Hour)) {
		t.Fatal(second)
	}
	f.now = first.ExpiresAt.Add(-time.Nanosecond)
	if got, err := f.commands.Confirm(ctx, f.owner, first.ID); err != nil || got.STC != first.STC || !got.ExpiresAt.Equal(first.ExpiresAt) {
		t.Fatal(got, err)
	}
	// Passing a proposal's approval deadline does not end confirmed occupancy.
	f.now = first.ExpiresAt
	f.commands.STC = core.STC{}
	if _, err := f.commands.Propose(ctx, f.guest, "T", "S", earliest); err != core.ErrConflict {
		t.Fatal(err)
	}
}

type recordingLocks struct {
	ports.Coordinator
	trace []string
}

func (l *recordingLocks) AcquireReservation(ctx context.Context, id string) (ports.Release, error) {
	release, err := l.Coordinator.AcquireReservation(ctx, id)
	if err != nil {
		return nil, err
	}
	l.trace = append(l.trace, "lock "+id)
	return func() { release(); l.trace = append(l.trace, "unlock "+id) }, nil
}

func (l *recordingLocks) AcquireInterval(ctx context.Context, claim core.Footprint) (ports.Release, error) {
	release, err := l.Coordinator.AcquireInterval(ctx, claim)
	if err != nil {
		return nil, err
	}
	l.trace = append(l.trace, "lock interval")
	return func() { release(); l.trace = append(l.trace, "unlock interval") }, nil
}

func TestProposalAndConfirmationLockOrder(t *testing.T) {
	f := newFixture(t, 0)
	locks := &recordingLocks{Coordinator: &f.locks}
	f.commands.Locks = locks
	check := func(id string) {
		t.Helper()
		if !slices.Equal(locks.trace, []string{"lock " + id, "lock interval", "unlock interval", "unlock " + id}) {
			t.Fatal(locks.trace)
		}
		locks.trace = nil
	}
	r := f.propose(t, time.Hour)
	check(r.ID)
	if _, err := f.commands.Confirm(t.Context(), f.owner, r.ID); err != nil {
		t.Fatal(err)
	}
	check(r.ID)
	if _, err := f.commands.Propose(t.Context(), f.guest, "T", "S", r.Interval.Start); err != core.ErrConflict {
		t.Fatal(err)
	}
	check("b")
}
