package local

import (
	"context"
	"time"

	"github.com/microships/mship-reservation/internal/core"
	"github.com/microships/mship-reservation/internal/core/ports"
)

// Catalog supplies one deterministic service for the local timeline.
type Catalog struct{ OwnerID string }

func (c Catalog) Lookup(_ context.Context, owner, id string) (core.Service, error) {
	if owner != c.OwnerID || id != "consultation" {
		return core.Service{}, ports.ErrNotFound
	}
	return core.Service{ID: id, OffererID: owner, Name: "Consultation", Duration: time.Hour}, nil
}

type Discard struct{}

func (Discard) Notify(context.Context, core.Event) error { return nil }
