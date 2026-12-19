// Package httpapi maps HTTP requests to the reservation command and query ports.
package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"slices"
	"time"

	"github.com/microships/mship-reservation/internal/core"
	"github.com/microships/mship-reservation/internal/core/ports"
)

type Route struct {
	Method, Path string
	Body         []string
}

// Routes is also checked against the public MUA inventory at assembly.
var Routes = map[string]Route{
	"propose":      {"POST", "/v1/timelines/{timeline_id}/proposals", []string{"actor_id", "service_id", "start_at"}},
	"confirm":      {"POST", "/v1/reservations/{reservation_id}/confirm", []string{"actor_id"}},
	"reject":       {"POST", "/v1/reservations/{reservation_id}/reject", []string{"actor_id"}},
	"cancel":       {"POST", "/v1/reservations/{reservation_id}/cancel", []string{"actor_id"}},
	"availability": {"GET", "/v1/timelines/{timeline_id}/availability", nil},
	"reservations": {"GET", "/v1/timelines/{timeline_id}/reservations", nil},
}

// Actor resolves a trusted identity. The local host supplies fixture identities.
type Actor func(*http.Request, string) (core.User, error)

type handler struct {
	commands ports.Commands
	queries  ports.Queries
	actor    Actor
}

func New(commands ports.Commands, queries ports.Queries, actor Actor) http.Handler {
	h := handler{commands, queries, actor}
	mux := http.NewServeMux()
	for name, route := range Routes {
		mux.HandleFunc(route.Method+" "+route.Path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			if r.URL.RawQuery != "" {
				fail(w, core.ErrInvalid)
				return
			}
			if route.Method == "GET" {
				h.query(w, r, name)
				return
			}
			h.command(w, r, name, route)
		})
	}
	return mux
}

func (h handler) query(w http.ResponseWriter, r *http.Request, name string) {
	id := r.PathValue("timeline_id")
	if name == "availability" {
		gaps, err := h.queries.Availability(r.Context(), id)
		if err != nil {
			fail(w, err)
			return
		}
		out := make([]window, len(gaps))
		for i, gap := range gaps {
			out[i] = window{gap.Start, gap.End}
		}
		respond(w, http.StatusOK, out)
		return
	}
	rows, err := h.queries.Reservations(r.Context(), id)
	if err != nil {
		fail(w, err)
		return
	}
	out := make([]reservation, len(rows))
	for i, row := range rows {
		out[i] = present(row)
	}
	respond(w, http.StatusOK, out)
}

// Reject repeated keys before decoding into a map can silently overwrite them.
func readFields(dec *json.Decoder, fields []string) (map[string]string, error) {
	if token, err := dec.Token(); err != nil || token != json.Delim('{') {
		return nil, core.ErrInvalid
	}
	values := make(map[string]string, len(fields))
	for dec.More() {
		token, err := dec.Token()
		key, ok := token.(string)
		if err != nil || !ok || !slices.Contains(fields, key) || values[key] != "" {
			return nil, core.ErrInvalid
		}
		var value string
		if err := dec.Decode(&value); err != nil || value == "" {
			return nil, core.ErrInvalid
		}
		values[key] = value
	}
	if token, err := dec.Token(); err != nil || token != json.Delim('}') || len(values) != len(fields) || dec.Decode(new(any)) != io.EOF {
		return nil, core.ErrInvalid
	}
	return values, nil
}

func (h handler) command(w http.ResponseWriter, r *http.Request, name string, route Route) {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		respond(w, 415, problem{"expected application/json"})
		return
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	body, err := readFields(dec, route.Body)
	if err != nil {
		fail(w, err)
		return
	}
	actor, err := h.actor(r, body["actor_id"])
	if err != nil {
		fail(w, err)
		return
	}
	var result core.Reservation
	status := http.StatusOK
	id := r.PathValue("reservation_id")
	switch name {
	case "propose":
		start, parseErr := time.Parse(time.RFC3339Nano, body["start_at"])
		if parseErr != nil {
			fail(w, core.ErrInvalid)
			return
		}
		result, err = h.commands.Propose(r.Context(), actor, r.PathValue("timeline_id"), body["service_id"], start.UTC())
		status = http.StatusCreated
	case "confirm":
		result, err = h.commands.Confirm(r.Context(), actor, id)
	case "reject":
		result, err = h.commands.Reject(r.Context(), actor, id)
	case "cancel":
		result, err = h.commands.Cancel(r.Context(), actor, id)
	default:
		fail(w, core.ErrInvalid)
		return
	}
	if err != nil {
		fail(w, err)
		return
	}
	respond(w, status, present(result))
}

type window struct {
	Start time.Time `json:"start_at"`
	End   time.Time `json:"end_at"`
}
type reservation struct {
	ID       string     `json:"id"`
	Timeline string     `json:"timeline_id"`
	Reserver string     `json:"reserver_id"`
	Service  string     `json:"service_id"`
	State    core.State `json:"state"`
	window
	Expires  time.Time `json:"expires_at"`
	Revision uint64    `json:"revision"`
}

func present(r core.Reservation) reservation {
	return reservation{r.ID, r.TimelineID, r.ReserverID, r.Service.ID, r.State, window{r.Interval.Start, r.Interval.End}, r.ExpiresAt, r.Revision}
}

type problem struct {
	Error string `json:"error"`
}

func fail(w http.ResponseWriter, err error) {
	for target, status := range map[error]int{
		core.ErrInvalid: 400, core.ErrForbidden: 403, ports.ErrNotFound: 404,
		core.ErrConflict: 409, core.ErrTransition: 409, core.ErrRevision: 409,
		core.ErrOutside: 422, core.ErrDeadline: 422,
	} {
		if errors.Is(err, target) {
			respond(w, status, problem{target.Error()})
			return
		}
	}
	respond(w, 500, problem{"internal error"})
}

func respond(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
