// Package ports separates application contracts from adapter topology.
package ports

import (
	"context"
	"errors"
	"time"

	"github.com/microships/mship-reservation/internal/core"
)

var (
	ErrNotFound = errors.New("record not found")
	ErrEmpty    = errors.New("outbox empty")
)

// Commands receive a trusted actor. The caller cannot choose a duration,
// deadline, resulting state or revision.
type Commands interface {
	CreateUser(context.Context, core.Identity) (core.User, bool, error)
	BecomeOfferer(context.Context, core.User) (core.User, error)
	PublishTimeline(context.Context, core.User, core.Interval, time.Duration) (core.Timeline, error)
	Propose(ctx context.Context, actor core.User, timelineID, serviceID string, start time.Time) (core.Reservation, error)
	Confirm(ctx context.Context, actor core.User, reservationID string) (core.Reservation, error)
	Reject(ctx context.Context, actor core.User, reservationID string) (core.Reservation, error)
	Cancel(ctx context.Context, actor core.User, reservationID string) (core.Reservation, error)
}

type Queries interface {
	Actor(context.Context, core.Identity) (core.User, error)
	ListTimelines(context.Context, core.User) ([]core.Timeline, error)
	Availability(ctx context.Context, actor core.User, timelineID string) ([]core.Interval, error)
	Reservations(ctx context.Context, actor core.User, timelineID string) ([]core.Reservation, error)
}

// Directory is authoritative. Registration and the initial reserver grant
// are atomic. Publication must enforce one timeline per offerer.
type Directory interface {
	Register(ctx context.Context, who core.Identity, id string) (core.User, bool, error)
	User(context.Context, core.Identity) (core.User, error)
	GrantOfferer(context.Context, string) error
	Publish(context.Context, core.Timeline) error
	Timelines(context.Context) ([]core.Timeline, error)
}

type Maintenance interface {
	Expire(ctx context.Context, reservationID string) error
	Finish(ctx context.Context, reservationID string) error
	Reconcile(ctx context.Context, confirmation core.Event) error
}

type ServiceCatalog interface {
	Lookup(ctx context.Context, offererID, serviceID string) (core.Service, error)
}

// Reader describes committed reads. Composition may route queries to a
// lagging replica. Command planning uses a primary reader. Mutations always
// revalidate through the writer transaction.
type Reader interface {
	Timeline(ctx context.Context, id string) (core.Timeline, error)
	Reservation(ctx context.Context, id string) (core.Reservation, error)
	// Snapshot returns the timeline and reservations from one consistent view.
	Snapshot(ctx context.Context, timelineID string) (core.Timeline, []core.Reservation, error)
	// Candidates may overselect. Re-read each candidate before invalidation.
	Candidates(ctx context.Context, confirmation core.Event) ([]string, error)
}

// Writer reads the primary and serializes conflicting changes including
// phantom inserts. It commits only on a successful callback and rolls back
// on failure or cancellation.
type Writer interface {
	Reader
	Transact(ctx context.Context, apply func(Tx) error) error
}

// Tx reads its own writes and lives only for the callback. Decide samples fresh
// time and assigns a distinct, increasing revision per timeline mutation.
type Tx interface {
	Reader
	// Availability reads the primary under the interval claim. Include all
	// conflicting occupancy and, for a nonzero proposal creation revision,
	// later conflicting confirmations even if the winners have since canceled.
	// Filtering may overselect. The core makes the final decision.
	Availability(ctx context.Context, claim core.Footprint, sinceRevision uint64) (core.Evidence, error)
	Decide(ctx context.Context, timelineID string) (core.Decision, error)
	// Save compares the expected revision. Zero means insert only.
	// Reject transitions requiring an event here. Those use SaveChange.
	Save(ctx context.Context, expected uint64, next core.Reservation) error
	// SaveChange also appends the corresponding durable event atomically.
	SaveChange(ctx context.Context, expected uint64, change core.Change) error
}

type Release func()

// Coordinator grants exclusive, cancellation-aware acquisitions. Always take
// the reservation first when both are needed. Release in reverse order, even
// after failed writes. Repeated calls to a release function are harmless.
type Coordinator interface {
	AcquireReservation(ctx context.Context, reservationID string) (Release, error)
	AcquireInterval(ctx context.Context, claim core.Footprint) (Release, error)
}

// Outbox redelivers unacknowledged events. Acknowledgement must preserve the
// confirmation history required by Tx.Availability.
type Outbox interface {
	Next(ctx context.Context) (core.Event, error)
	Ack(ctx context.Context, eventID string) error
}

// Notifier deduplicates deliveries by event ID.
type Notifier interface {
	Notify(ctx context.Context, event core.Event) error
}
