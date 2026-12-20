package assembly

import (
	"errors"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/microships/mship-reservation/internal/core/app"
	"github.com/microships/mship-reservation/internal/core/ports"
)

// Resolve is supplied by the host. It is only called for authorized storage and verifier names.
type Resolve func(environment, name string) (string, bool)

// Inject delivers a private copy of each binding, exits before entries.
// Resolve every required input once before handing anything to a factory.
func (p Plan) Inject(resolve Resolve, bind func(FKey, FValue) error) error {
	if len(p.plugs) != len(contracts) || bind == nil {
		return errors.New("missing assembly plan or binding function")
	}
	keys := slices.Sorted(maps.Keys(p.plugs))
	// Qualified exit keys sort after entry keys.
	slices.Reverse(keys)
	values := make(map[FKey]FValue, len(keys))
	inputs := make(map[string]string)
	for _, key := range keys {
		value, _ := p.Lookup(key)
		for _, param := range []string{"dsn", "issuer", "audience"} {
			token := value.AValue[param]
			if !strings.HasPrefix(token, "$") {
				continue
			}
			name := strings.TrimPrefix(token, "$")
			if _, ok := inputs[name]; !ok {
				if resolve == nil {
					return fmt.Errorf("%s: missing input resolver", key)
				}
				input, found := resolve(p.Environment, name)
				if !found || input == "" {
					return fmt.Errorf("%s: missing %s", key, name)
				}
				inputs[name] = input
			}
			value.AValue[param] = inputs[name]
		}
		values[key] = value
	}
	for _, key := range keys {
		if err := bind(key, values[key]); err != nil {
			// Adapter errors can include a resolved DSN.
			return fmt.Errorf("%s: failed to bind %s", key, p.plugs[key].AKey)
		}
	}
	return nil
}

// Factory receives only its own port and parameters. The host owns the
// lifetime of shared pools and closes resources on failure or shutdown.
type Factory func(FKey, FValue) (any, error)

type Host struct {
	Adapters map[string]Factory
	Resolve  Resolve
	Now      func() time.Time
	NewID    func() string
}

// Application supplies typed methods to the HTTP and maintenance adapters.
// A worker can consume the outbox and notify without exposing maintenance over HTTP.
type Application struct {
	ports.Commands
	ports.Queries
	ports.Maintenance
	Directory     ports.Directory
	RequireToken  func(http.Handler) http.Handler
	CommandReader ports.Reader
	Outbox        ports.Outbox
	Notifier      ports.Notifier
	entries       map[FKey]any
}

// Entry looks up a bound Go method by its inventory key. Use the typed
// interfaces directly when the caller already knows the operation.
func (a Application) Entry(key FKey) (any, bool) {
	method, ok := a.entries[key]
	return method, ok
}

func (p Plan) Assemble(h Host) (Application, error) {
	if h.Now == nil || h.NewID == nil {
		return Application{}, errors.New("missing clock or ID generator")
	}
	for k, v := range p.plugs {
		if strings.HasPrefix(string(k), "exit.") && h.Adapters[v.AKey] == nil {
			return Application{}, fmt.Errorf("%s: unregistered adapter %s", k, v.AKey)
		}
	}
	commands := app.Commands{STC: p.STC, Now: h.Now, NewID: h.NewID}
	var queries app.Queries
	result := Application{Commands: &commands, Maintenance: &commands, Queries: &queries, entries: make(map[FKey]any)}
	methods := map[FKey]any{
		"entry.createUser": result.CreateUser, "entry.becomeOfferer": result.BecomeOfferer,
		"entry.publishTimeline": result.PublishTimeline, "entry.listTimelines": result.ListTimelines,
		"entry.propose": result.Propose, "entry.confirm": result.Confirm,
		"entry.reject": result.Reject, "entry.cancel": result.Cancel,
		"entry.availability": result.Availability, "entry.reservations": result.Reservations,
		"entry.expire": result.Expire, "entry.finish": result.Finish, "entry.reconcile": result.Reconcile,
	}
	err := p.Inject(h.Resolve, func(k FKey, v FValue) error {
		if strings.HasPrefix(string(k), "entry.") {
			method, ok := methods[k]
			if !ok {
				return errors.New("unregistered entry")
			}
			result.entries[k] = method
			return nil
		}
		instance, err := h.Adapters[v.AKey](k, v)
		if err != nil {
			return err
		}
		// A nil pointer inside an interface can pass a type assertion.
		if instance == nil || (reflect.ValueOf(instance).Kind() == reflect.Pointer && reflect.ValueOf(instance).IsNil()) {
			return errors.New("nil adapter")
		}
		var ok bool
		switch k {
		case "exit.tokenVerifier":
			result.RequireToken, ok = instance.(func(http.Handler) http.Handler)
			ok = ok && result.RequireToken != nil
		case "exit.directory":
			result.Directory, ok = instance.(ports.Directory)
			queries.Directory = result.Directory
			commands.Directory = result.Directory
		case "exit.writer":
			commands.Writer, ok = instance.(ports.Writer)
		case "exit.commandReader":
			commands.Reader, ok = instance.(ports.Reader)
			result.CommandReader = commands.Reader
		case "exit.availabilityReader":
			queries.AvailabilityReader, ok = instance.(ports.Reader)
		case "exit.reservationsReader":
			queries.ReservationsReader, ok = instance.(ports.Reader)
		case "exit.coordinator":
			commands.Locks, ok = instance.(ports.Coordinator)
		case "exit.serviceCatalog":
			commands.Catalog, ok = instance.(ports.ServiceCatalog)
		case "exit.outbox":
			result.Outbox, ok = instance.(ports.Outbox)
		case "exit.notifier":
			result.Notifier, ok = instance.(ports.Notifier)
		}
		if !ok {
			return errors.New("incompatible adapter implementation")
		}
		return nil
	})
	if err != nil {
		return Application{}, err
	}
	return result, nil
}
