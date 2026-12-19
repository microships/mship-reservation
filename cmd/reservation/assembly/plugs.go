package assembly

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/microships/mship-reservation/internal/core"
	"github.com/microships/mship-reservation/internal/entry/httpapi"
)

// FKey is the direction-qualified port key, e.g. "exit.availabilityReader".
type FKey string

// FValue is an adapter selection. Reservation currently uses string parameters.
// Public lookups preserve secret references.
type FValue struct {
	AKey   string
	AValue map[string]string
}

type Plan struct {
	Environment string
	Origin      string
	STC         core.STC
	plugs       map[FKey]FValue
}

func (p Plan) Lookup(key FKey) (FValue, error) {
	value, ok := p.plugs[key]
	if !ok {
		return FValue{}, fmt.Errorf("unknown port %s", key)
	}
	value.AValue = maps.Clone(value.AValue)
	return value, nil
}

type port struct {
	Contract, Description, Transport, Method, Path string
	Body                                           []string
	Operations                                     []string
}
type adapter struct {
	Direction, Transport string
	Implements           []string
	Params               map[string]string
}

type bindings map[string]map[string]string

// Load validates the public assembly before any adapter or secret lookup.
func Load(dir string) (Plan, error) {
	root, m, err := openProject(dir)
	if err != nil {
		return Plan{}, err
	}
	defer root.Close()
	if m.Name != "mship-reservation" || m.Version != "0.1.0" || m.MSA != "0.2.0" || m.Format != 2 {
		return Plan{}, errors.New("unsupported Reservation release or assembly format")
	}
	stc, err := loadSTC(root, m.Env)
	if err != nil {
		return Plan{}, err
	}
	p := Plan{Environment: m.Env, STC: stc, plugs: make(map[FKey]FValue)}
	if err := p.loadPlugs(root); err != nil {
		return Plan{}, err
	}
	return p, nil
}

func (p *Plan) loadPlugs(root *os.Root) error {
	var entries, exits map[string]port
	var catalog map[string]adapter
	var plugs struct{ Entry, Exit bindings }
	for _, f := range []struct {
		file   string
		target any
	}{
		{"ports/entries", &entries}, {"ports/exits", &exits}, {"adapters", &catalog}, {"plugs/" + p.Environment, &plugs},
	} {
		if err := decode(root, "configs/"+f.file+".toml", f.target); err != nil {
			return err
		}
	}
	for _, group := range []struct {
		direction string
		ports     map[string]port
		bindings  bindings
	}{
		{"entry", entries, plugs.Entry}, {"exit", exits, plugs.Exit},
	} {
		if len(group.ports) != len(group.bindings) {
			return fmt.Errorf("%s plugs differ from inventory", group.direction)
		}
		for name, decl := range group.ports {
			key := FKey(group.direction + "." + name)
			params := group.bindings[name]
			selection := FValue{AKey: params["adapter"], AValue: params}
			delete(params, "adapter")
			a, ok := catalog[selection.AKey]
			if !ok || a.Direction != group.direction || a.Transport != decl.Transport || !slices.Contains(a.Implements, decl.Contract) {
				return fmt.Errorf("%s: incompatible or missing adapter", key)
			}
			if err := validate(key, decl, a, selection); err != nil {
				return fmt.Errorf("%s: %w", key, err)
			}
			if selection.AKey == "httpServer" {
				origin := params["origin"]
				if p.Origin != "" && p.Origin != origin {
					return errors.New("entries require one shared origin")
				}
				p.Origin = origin
			}
			p.plugs[key] = selection
		}
	}
	if len(p.plugs) != len(contracts) {
		return errors.New("incomplete Reservation inventory")
	}
	writer := p.plugs["exit.writer"]
	for _, key := range []FKey{"exit.commandReader", "exit.availabilityReader", "exit.reservationsReader", "exit.outbox"} {
		v := p.plugs[key]
		if v.AKey != "replica" && (v.AKey != writer.AKey || !maps.Equal(v.AValue, writer.AValue)) {
			return fmt.Errorf("%s must share the writer's primary", key)
		}
	}
	return nil
}

// These are the application contracts the host can actually supply or consume.
// Adapter declarations alone cannot grant an exit access to a private name.
var contracts = map[FKey]string{
	"entry.propose": "Propose", "entry.confirm": "Confirm", "entry.reject": "Reject", "entry.cancel": "Cancel",
	"entry.availability": "Availability", "entry.reservations": "Reservations",
	"entry.expire": "Expire", "entry.finish": "Finish", "entry.reconcile": "Reconcile",
	"exit.writer": "Writer", "exit.commandReader": "CommandReader",
	"exit.availabilityReader": "Reader", "exit.reservationsReader": "Reader",
	"exit.outbox": "Outbox", "exit.serviceCatalog": "ServiceCatalog",
	"exit.coordinator": "Coordinator", "exit.notifier": "Notifier",
}

var operations = map[string][]string{
	"CommandReader": {"timeline", "reservation", "candidates", "snapshot"},
	"Reader":        {"snapshot"}, "Writer": {"transact"}, "Outbox": {"next", "ack"},
	"ServiceCatalog": {"lookup"}, "Coordinator": {"acquireReservation", "acquireInterval"},
	"Notifier": {"notify"},
}

func validate(key FKey, d port, a adapter, v FValue) error {
	if d.Contract == "" || contracts[key] != d.Contract || len(v.AValue) != len(a.Params) {
		return errors.New("unexpected contract or parameters")
	}
	if a.Direction == "entry" {
		if route, ok := httpapi.Routes[strings.TrimPrefix(string(key), "entry.")]; ok {
			if v.AKey != "httpServer" || d.Transport != "http" || d.Method != route.Method || d.Path != route.Path || !slices.Equal(d.Body, route.Body) || a.Params["origin"] != "string" || len(v.AValue) != 1 || v.AValue["origin"] == "" {
				return errors.New("incompatible HTTP binding")
			}
			return nil
		}
		if d.Method != "" || d.Path != "" || len(d.Body) != 0 || v.AKey != "goMethods" || d.Transport != "inProcess" || len(v.AValue) != 0 {
			return errors.New("expected in-process entry")
		}
		return nil
	}
	if d.Transport != "" || !slices.Equal(slices.Sorted(slices.Values(d.Operations)), slices.Sorted(slices.Values(operations[d.Contract]))) {
		return errors.New("invalid exit operations or transport")
	}
	switch d.Contract {
	case "Reader", "CommandReader", "Writer", "Outbox":
		switch v.AKey {
		case "sqliteMain":
			path := v.AValue["path"]
			if len(v.AValue) == 1 && a.Params["path"] == "string" && filepath.IsLocal(path) && !strings.HasPrefix(path, "$") {
				return nil
			}
		case "main", "replica":
			ref := "$MAIN_DSN"
			if v.AKey == "replica" {
				if d.Contract != "Reader" {
					return errors.New("requires primary")
				}
				ref = "$REPLICA_DSN"
			}
			if len(v.AValue) == 1 && a.Params["dsn"] == "secret" && v.AValue["dsn"] == ref {
				return nil
			}
		}
		return errors.New("invalid storage adapter or parameters")
	default:
		if len(v.AValue) != 0 {
			return errors.New("unexpected adapter inputs")
		}
		return nil
	}
}
