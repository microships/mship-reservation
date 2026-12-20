package main

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"path/filepath"
	"time"

	"github.com/google/uuid"
	"github.com/microships/mship-auth/pkg/authhttp"
	"github.com/microships/mship-reservation/cmd/reservation/assembly"
	"github.com/microships/mship-reservation/internal/entry"
	"github.com/microships/mship-reservation/internal/entry/httpapi"
	"github.com/microships/mship-reservation/internal/exit/local"
	"github.com/microships/mship-reservation/internal/exit/sqlite"
)

type runtime struct {
	address string
	handler http.Handler
	worker  entry.Worker
	store   *sqlite.Store
}

func openLocal(ctx context.Context, dir string, plan assembly.Plan) (*runtime, error) {
	if plan.Environment != "local" {
		return nil, errors.New("the demo server requires the local profile")
	}
	origin, err := url.Parse(plan.Origin)
	if err != nil || origin.Scheme != "http" || origin.Hostname() != "127.0.0.1" || origin.Port() == "" || origin.User != nil || origin.Path != "" || origin.RawQuery != "" || origin.Fragment != "" {
		return nil, errors.New("expected a local http://127.0.0.1:port origin")
	}
	// All primary consumers share this one instance. Assembly validates that
	// their configured paths agree before opening the database.
	binding, err := plan.Lookup("exit.writer")
	if err != nil || binding.AKey != "sqliteMain" {
		return nil, errors.New("local writer must use sqliteMain")
	}
	db, err := sqlite.Open(ctx, filepath.Join(dir, binding.AValue["path"]))
	if err != nil {
		return nil, err
	}
	ready := false
	defer func() {
		if !ready {
			db.Close()
		}
	}()
	fixed := func(adapter any) assembly.Factory {
		return func(assembly.FKey, assembly.FValue) (any, error) { return adapter, nil }
	}
	app, err := plan.Assemble(assembly.Host{
		Now: time.Now, NewID: uuid.NewString,
		Adapters: map[string]assembly.Factory{
			"authJWKS": func(_ assembly.FKey, v assembly.FValue) (any, error) {
				return authhttp.New(v.AValue["issuer"], v.AValue["audience"])
			},
			"sqliteMain":       fixed(db),
			"mockCatalog":      fixed(local.Catalog{}),
			"localCoordinator": fixed(new(local.Coordinator)),
			"discard":          fixed(local.Discard{}),
		},
	})
	if err != nil {
		return nil, err
	}
	ready = true
	return &runtime{
		address: origin.Host, store: db, handler: httpapi.New(app.Commands, app.Queries, app.RequireToken),
		worker: entry.Worker{Directory: app.Directory, Actions: app.Maintenance, Reader: app.CommandReader, Events: app.Outbox, Notifier: app.Notifier},
	}, nil
}
