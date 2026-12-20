// Package entry starts trusted maintenance flows independently of HTTP.
package entry

import (
	"context"
	"errors"
	"time"

	"github.com/microships/mship-reservation/internal/core"
	"github.com/microships/mship-reservation/internal/core/ports"
)

type Worker struct {
	Directory ports.Directory
	Actions   ports.Maintenance
	Reader    ports.Reader
	Events    ports.Outbox
	Notifier  ports.Notifier
}

// Drain processes a bounded batch so an active queue cannot starve expiry.
func (w Worker) Drain(ctx context.Context) error {
	for range 100 {
		event, err := w.Events.Next(ctx)
		if errors.Is(err, ports.ErrEmpty) {
			return nil
		}
		if err != nil {
			return err
		}
		switch event.Kind {
		case core.ReservationConfirmed:
			err = w.Actions.Reconcile(ctx, event)
		case core.ReservationInvalidated:
			err = w.Notifier.Notify(ctx, event)
		default:
			return core.ErrInvalid
		}
		if err != nil {
			return err
		}
		if err = w.Events.Ack(ctx, event.ID); err != nil {
			return err
		}
	}
	return nil
}

// SweepAll also sees timelines published since startup.
func (w Worker) SweepAll(ctx context.Context, now time.Time) error {
	timelines, err := w.Directory.Timelines(ctx)
	if err != nil {
		return err
	}
	var failures []error
	for _, t := range timelines {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := w.Sweep(ctx, t.ID, now); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// Sweep selects candidates. Each command rechecks the current state and clock.
func (w Worker) Sweep(ctx context.Context, timelineID string, now time.Time) error {
	_, rows, err := w.Reader.Snapshot(ctx, timelineID)
	if err != nil {
		return err
	}
	for _, r := range rows {
		switch {
		case r.State == core.Proposed && !now.Before(r.ExpiresAt):
			err = w.Actions.Expire(ctx, r.ID)
		case r.State == core.Confirmed && !now.Before(r.Interval.End):
			err = w.Actions.Finish(ctx, r.ID)
		default:
			continue
		}
		if err != nil && !errors.Is(err, core.ErrTransition) {
			return err
		}
	}
	return nil
}
