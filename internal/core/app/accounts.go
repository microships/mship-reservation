package app

import (
	"context"
	"errors"
	"time"

	"github.com/microships/mship-reservation/internal/core"
	"github.com/microships/mship-reservation/internal/core/ports"
)

// CreateUser is the only operation that accepts a verified external identity
// without a prior local membership. A retry preserves the ID and both roles.
func (c Commands) CreateUser(ctx context.Context, who core.Identity) (core.User, bool, error) {
	if !who.Valid() {
		return core.User{}, false, core.ErrForbidden
	}
	return c.Directory.Register(ctx, who, c.NewID())
}

func (q Queries) Actor(ctx context.Context, who core.Identity) (core.User, error) {
	if !who.Valid() {
		return core.User{}, core.ErrForbidden
	}
	u, err := q.Directory.User(ctx, who)
	if errors.Is(err, ports.ErrNotFound) || err == nil && (u.ID == "" || !u.Reserver) {
		return core.User{}, core.ErrForbidden
	}
	return u, err
}

func (c Commands) BecomeOfferer(ctx context.Context, actor core.User) (core.User, error) {
	if !actor.Reserver || actor.ID == "" {
		return core.User{}, core.ErrForbidden
	}
	if err := c.Directory.GrantOfferer(ctx, actor.ID); err != nil {
		return core.User{}, err
	}
	actor.Offerer = true
	return actor, nil
}

func (c Commands) PublishTimeline(ctx context.Context, actor core.User, offered core.Interval, separation time.Duration) (core.Timeline, error) {
	t, err := core.Offer(c.NewID(), actor, offered, separation)
	if err != nil {
		return core.Timeline{}, err
	}
	if err := c.Directory.Publish(ctx, t); err != nil {
		return core.Timeline{}, err
	}
	return t, nil
}

func (q Queries) ListTimelines(ctx context.Context, actor core.User) ([]core.Timeline, error) {
	if !actor.Reserver || actor.ID == "" {
		return nil, core.ErrForbidden
	}
	return q.Directory.Timelines(ctx)
}
