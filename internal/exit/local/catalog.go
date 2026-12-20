package local

import (
	"context"
	"time"

	"github.com/microships/mship-reservation/internal/core"
	"github.com/microships/mship-reservation/internal/core/ports"
)

// Catalog supplies one deterministic service for every published timeline.
type Catalog struct{}

func (Catalog) Lookup(_ context.Context, owner, id string) (core.Service, error) {
	if owner == "" || id != "consultation" {
		return core.Service{}, ports.ErrNotFound
	}
	return core.Service{ID: id, OffererID: owner, Name: "Consultation", Duration: time.Hour}, nil
}

type Discard struct{}

func (Discard) Notify(context.Context, core.Event) error { return nil }
