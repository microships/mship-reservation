package app_test

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/microships/mship-reservation/internal/core"
	"github.com/microships/mship-reservation/internal/exit/local"
)

func TestCoordinator(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lock := new(local.Coordinator)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		now := time.Now()
		tl := core.Timeline{ID: "room", OwnerID: "host", Offered: core.Interval{Start: now, End: now.Add(24 * time.Hour)}, Separation: time.Minute}
		footprint := func(offset time.Duration) core.Footprint {
			start := now.Add(offset)
			f, err := tl.Footprint(core.Interval{Start: start, End: start.Add(time.Hour)})
			if err != nil {
				t.Fatal(err)
			}
			return f
		}
		release, err := lock.AcquireInterval(ctx, footprint(0))
		if err != nil {
			t.Fatal(err)
		}
		other, err := lock.AcquireInterval(ctx, footprint(time.Hour+time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		other()
		blocked := make(chan error, 1)
		go func() {
			unlock, err := lock.AcquireInterval(ctx, footprint(time.Hour))
			if err == nil {
				unlock()
			}
			blocked <- err
		}()
		synctest.Wait()
		select {
		case <-blocked:
			t.Fatal("admitted during separation")
		default:
		}
		cancel()
		if err := <-blocked; !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		release()
		release()
		retry, err := lock.AcquireInterval(t.Context(), footprint(time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		retry()
	})
}

func race(t *testing.T, f *fixture, secondID string, cancel bool) []error {
	t.Helper()
	ctx, stop := context.WithTimeout(t.Context(), 3*time.Second)
	defer stop()
	start := make(chan struct{})
	results := make(chan error, 2)
	go func() {
		<-start
		_, err := f.commands.Confirm(ctx, f.owner, "a")
		results <- err
	}()
	second := f.commands.Confirm
	if cancel {
		second = f.commands.Cancel
	}
	go func() {
		<-start
		_, err := second(ctx, f.owner, secondID)
		results <- err
	}()
	close(start)
	return []error{<-results, <-results}
}

func TestConcurrentConfirmations(t *testing.T) {
	for _, offset := range []time.Duration{0, time.Hour - time.Millisecond, time.Hour, 2 * time.Hour} {
		f := setup(t, offset)
		conflicts := 0
		for _, err := range race(t, f, "b", false) {
			if err == core.ErrConflict {
				conflicts++
			} else if err != nil {
				t.Fatal(err)
			}
		}
		want := 0
		if offset < time.Hour {
			want = 1
		}
		if conflicts != want || len(f.events) != 2-want {
			t.Fatalf("%v: %d conflicts, %d events", offset, conflicts, len(f.events))
		}
	}
}

func TestConfirmRacingCancellation(t *testing.T) {
	f := setup(t, 0)
	for _, err := range race(t, f, "a", true) {
		if err != nil && err != core.ErrTransition {
			t.Fatal(err)
		}
	}
	// Cancellation can follow a successful confirmation before the start.
	// If cancellation won first, no confirmation event may exist.
	if f.rows["a"].State != core.Canceled || uint64(len(f.events))+3 != f.revision {
		t.Fatal(f.rows, f.events)
	}
}

func TestWriteFailureReleasesBothClaims(t *testing.T) {
	f := setup(t, 0)
	fail := errors.New("simulated rollback")
	f.commitErr = fail
	if got, err := f.commands.Confirm(t.Context(), f.owner, "a"); err != fail || got != (core.Reservation{}) {
		t.Fatal(err)
	}
	if f.rows["a"].State != core.Proposed || len(f.events) != 0 || f.revision != 2 {
		t.Fatal("partial write")
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	f.commitErr = nil
	if _, err := f.commands.Confirm(ctx, f.owner, "a"); err != nil {
		t.Fatal(err)
	}
}

func TestCanceledIntervalWaitReleasesReservation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := setup(t, 0)
		window, err := f.rows["a"].Footprint(f.tl)
		if err != nil {
			t.Fatal(err)
		}
		release, err := f.locks.AcquireInterval(t.Context(), window)
		if err != nil {
			t.Fatal(err)
		}
		defer release()

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 1)
		go func() {
			_, err := f.commands.Confirm(ctx, f.owner, "a")
			done <- err
		}()
		synctest.Wait()
		if f.locks.Active() != 2 {
			t.Fatal("expected reservation held while waiting on interval")
		}
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		if f.locks.Active() != 1 || f.rows["a"].State != core.Proposed {
			t.Fatal("canceled command left a claim or changed the proposal")
		}
		release()
		if _, err := f.commands.Confirm(t.Context(), f.owner, "a"); err != nil {
			t.Fatal(err)
		}
	})
}
