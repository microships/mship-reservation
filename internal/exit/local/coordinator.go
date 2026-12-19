package local

import (
	"context"
	"sync"

	"github.com/microships/mship-reservation/internal/core"
	"github.com/microships/mship-reservation/internal/core/ports"
)

// A waiter retries after a conflicting owner releases.
// The domain alone defines whether two footprints conflict.
type claim struct {
	id       string
	interval core.Footprint
}

func (a claim) conflicts(b claim) bool {
	if a.id != "" || b.id != "" {
		return a.id != "" && a.id == b.id
	}
	return a.interval.Conflicts(b.interval)
}

type Coordinator struct {
	mu   sync.Mutex
	held map[chan struct{}]claim
}

var _ ports.Coordinator = (*Coordinator)(nil)

func (c *Coordinator) AcquireReservation(ctx context.Context, id string) (ports.Release, error) {
	if id == "" {
		return nil, core.ErrInvalid
	}
	return c.acquire(ctx, claim{id: id})
}

func (c *Coordinator) AcquireInterval(ctx context.Context, f core.Footprint) (ports.Release, error) {
	if f.TimelineID == "" || !f.Window.Valid() {
		return nil, core.ErrInvalid
	}
	return c.acquire(ctx, claim{interval: f})
}

func (c *Coordinator) acquire(ctx context.Context, want claim) (ports.Release, error) {
	for {
		c.mu.Lock()
		if err := ctx.Err(); err != nil {
			c.mu.Unlock()
			return nil, err
		}
		var wait chan struct{}
		for done, existing := range c.held {
			if want.conflicts(existing) {
				wait = done
				break
			}
		}
		if wait == nil {
			done := make(chan struct{})
			if c.held == nil {
				c.held = make(map[chan struct{}]claim)
			}
			c.held[done] = want
			c.mu.Unlock()
			return sync.OnceFunc(func() {
				c.mu.Lock()
				defer c.mu.Unlock()
				delete(c.held, done)
				close(done)
			}), nil
		}
		c.mu.Unlock()
		select {
		case <-wait:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// Active returns the number of acquired claims, including reservation IDs.
func (c *Coordinator) Active() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.held)
}
