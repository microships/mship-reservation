package app_test

import (
	"context"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/microships/mship-reservation/cmd/reservation/assembly"
	"github.com/microships/mship-reservation/internal/core"
	"github.com/microships/mship-reservation/internal/exit/sqlite"
)

type delivery struct {
	store *store
	acked map[string]bool
}

func (d *delivery) Next(_ context.Context) (core.Event, error) {
	for _, e := range d.store.events {
		if !d.acked[e.ID] {
			return e, nil
		}
	}
	return core.Event{}, missing
}
func (d *delivery) Ack(_ context.Context, id string) error   { d.acked[id] = true; return nil }
func (d *delivery) Notify(context.Context, core.Event) error { return nil }

func simulatedHost(t *testing.T, f *fixture) assembly.Host {
	t.Helper()
	directory, err := sqlite.Open(t.Context(), t.TempDir()+"/directory.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { directory.Close() })
	queue := &delivery{store: f.store, acked: map[string]bool{}}
	main := func(key assembly.FKey, _ assembly.FValue) (any, error) {
		if key == "exit.directory" {
			return directory, nil
		}
		if key == "exit.outbox" {
			return queue, nil
		}
		return f.store, nil
	}
	fixed := func(v any) assembly.Factory {
		return func(assembly.FKey, assembly.FValue) (any, error) { return v, nil }
	}
	return assembly.Host{
		Adapters: map[string]assembly.Factory{
			"authJWKS":   fixed(func(http.Handler) http.Handler { panic("unexpected HTTP in assembly test") }),
			"sqliteMain": main, "main": main, "replica": fixed(f.store.clone()),
			"mockCatalog": fixed(&f.catalog), "hostCatalog": fixed(&f.catalog),
			"localCoordinator": fixed(&f.locks), "sharedCoordinator": fixed(&f.locks),
			"discard": fixed(queue),
		},
		Now: f.commands.Now, NewID: f.commands.NewID,
		Resolve: func(env, name string) (string, bool) { return "simulated-" + env + "-" + name, true },
	}
}

func loadProfile(t *testing.T, env string) assembly.Plan {
	t.Helper()
	t.Setenv("MSA_ENV", env)
	t.Setenv("STC_CONFIRMED", "24h")
	t.Setenv("STC_PROPOSAL", "24h")
	p, err := assembly.Load("../../..")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestAssembledReservation(t *testing.T) {
	for _, env := range []string{"local", "stage", "production"} {
		t.Run(env, func(t *testing.T) {
			ctx := t.Context()
			f := newFixture(t, 0)
			plan := loadProfile(t, env)
			a, err := plan.Assemble(simulatedHost(t, f))
			if err != nil {
				t.Fatal(err)
			}
			for _, key := range []assembly.FKey{"entry.createUser", "entry.becomeOfferer", "entry.publishTimeline", "entry.listTimelines", "entry.propose", "entry.confirm", "entry.reject", "entry.cancel", "entry.expire", "entry.finish", "entry.reconcile", "entry.availability", "entry.reservations"} {
				if fn, ok := a.Entry(key); !ok || fn == nil {
					t.Fatal(key)
				}
			}
			if _, ok := a.Entry("exit.writer"); ok {
				t.Fatal("exit exposed as entry")
			}
			fn, _ := a.Entry("entry.propose")
			propose := fn.(func(context.Context, core.User, string, string, time.Time) (core.Reservation, error))
			start := f.now.Add(72 * time.Hour)
			r, err := propose(ctx, f.guest, "T", "S", start)
			if err != nil || !r.ExpiresAt.Equal(start.Add(-24*time.Hour)) {
				t.Fatal(r, err)
			}
			pending, err := propose(ctx, f.guest, "T", "S", start)
			if err != nil {
				t.Fatal(err)
			}
			winner, err := a.Confirm(ctx, f.owner, r.ID)
			if err != nil {
				t.Fatal(err)
			}
			gaps, err := a.Availability(ctx, f.guest, "T")
			if err != nil {
				t.Fatal(err)
			}
			calendar, _ := plan.Lookup("exit.availabilityReader")
			if slices.Equal(gaps, []core.Interval{f.tl.Offered}) != (calendar.AKey == "replica") {
				t.Fatal(gaps)
			}
			if _, err := a.Confirm(ctx, f.owner, pending.ID); err != core.ErrConflict {
				t.Fatal(err)
			}
			event, err := a.Outbox.Next(ctx)
			if err != nil || event.ReservationID != r.ID {
				t.Fatal(event, err)
			}
			if err := a.Reconcile(ctx, event); err != nil {
				t.Fatal(err)
			}
			if err := a.Outbox.Ack(ctx, event.ID); err != nil {
				t.Fatal(err)
			}
			rows, err := a.Reservations(ctx, f.owner, "T")
			history, _ := plan.Lookup("exit.reservationsReader")
			if history.AKey == "replica" {
				if err != nil || len(rows) != 0 {
					t.Fatal(rows, err)
				}
				return
			}
			if err != nil || len(rows) != 2 || !slices.Contains(rows, winner) || !slices.ContainsFunc(rows, func(r core.Reservation) bool { return r.ID == pending.ID && r.State == core.Invalidated }) {
				t.Fatal(rows, err)
			}
		})
	}
}

func TestRejectMissingOrWrongFactory(t *testing.T) {
	p := loadProfile(t, "local")
	h := simulatedHost(t, newFixture(t, 0))
	delete(h.Adapters, "sqliteMain")
	if _, err := p.Assemble(h); err == nil {
		t.Fatal("missing factory")
	}
	h.Adapters["sqliteMain"] = func(assembly.FKey, assembly.FValue) (any, error) { return "wrong type", nil }
	if _, err := p.Assemble(h); err == nil {
		t.Fatal("wrong exit implementation")
	}
	h.Adapters["sqliteMain"] = func(assembly.FKey, assembly.FValue) (any, error) { return (*store)(nil), nil }
	if _, err := p.Assemble(h); err == nil {
		t.Fatal("nil adapter")
	}
}
