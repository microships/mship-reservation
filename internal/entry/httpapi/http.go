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

	"github.com/microships/mship-auth/pkg/authhttp"
	"github.com/microships/mship-reservation/internal/core"
	"github.com/microships/mship-reservation/internal/core/ports"
)

type Route struct {
	Method, Path string
	Body         []string
}

// Routes is also checked against the public MUA inventory at assembly.
var Routes = map[string]Route{
	"createUser":      {"POST", "/v1/users", nil},
	"becomeOfferer":   {"POST", "/v1/users/me/offerer", nil},
	"publishTimeline": {"POST", "/v1/timelines", []string{"start_at", "end_at", "separation"}},
	"listTimelines":   {"GET", "/v1/timelines", nil},
	"propose":         {"POST", "/v1/timelines/{timeline_id}/proposals", []string{"service_id", "start_at"}},
	"confirm":         {"POST", "/v1/reservations/{reservation_id}/confirm", nil},
	"reject":          {"POST", "/v1/reservations/{reservation_id}/reject", nil},
	"cancel":          {"POST", "/v1/reservations/{reservation_id}/cancel", nil},
	"availability":    {"GET", "/v1/timelines/{timeline_id}/availability", nil},
	"reservations":    {"GET", "/v1/timelines/{timeline_id}/reservations", nil},
}

type handler struct {
	commands ports.Commands
	queries  ports.Queries
}

// All HTTP entries share a verifier. The worker has separate in-process ports.
func New(commands ports.Commands, queries ports.Queries, require func(http.Handler) http.Handler) http.Handler {
	h := handler{commands, queries}
	mux := http.NewServeMux()
	for name, route := range Routes {
		mux.HandleFunc(route.Method+" "+route.Path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			claims, ok := authhttp.Claims(r.Context())
			if !ok || claims.Subject == "" || claims.Issuer == "" {
				respond(w, http.StatusUnauthorized, problem{"invalid_token"})
				return
			}
			who := core.Identity{Issuer: claims.Issuer, Subject: claims.Subject}
			if r.URL.RawQuery != "" {
				fail(w, core.ErrInvalid)
				return
			}
			if name == "createUser" {
				if _, err := readBody(w, r, route); err != nil {
					fail(w, err)
					return
				}
				u, created, err := h.commands.CreateUser(r.Context(), who)
				if err != nil {
					fail(w, err)
					return
				}
				status := http.StatusOK
				if created {
					status = http.StatusCreated
				}
				respond(w, status, presentUser(u))
				return
			}
			actor, err := h.queries.Actor(r.Context(), who)
			if err != nil {
				fail(w, err)
				return
			}
			if route.Method == "GET" {
				h.query(w, r, name, actor)
				return
			}
			h.command(w, r, name, route, actor)
		})
	}
	return require(mux)
}

type user struct {
	ID    string   `json:"id"`
	Roles []string `json:"roles"`
}

func presentUser(u core.User) user {
	result := user{ID: u.ID}
	if u.Reserver {
		result.Roles = append(result.Roles, "reserver")
	}
	if u.Offerer {
		result.Roles = append(result.Roles, "offerer")
	}
	return result
}

type timeline struct {
	ID    string `json:"id"`
	Owner string `json:"owner_id"`
	window
	Separation string `json:"separation"`
}

func presentTimeline(t core.Timeline) timeline {
	return timeline{t.ID, t.OwnerID, window{t.Offered.Start, t.Offered.End}, t.Separation.String()}
}

func (h handler) query(w http.ResponseWriter, r *http.Request, name string, actor core.User) {
	if name == "listTimelines" {
		items, err := h.queries.ListTimelines(r.Context(), actor)
		if err != nil {
			fail(w, err)
			return
		}
		out := make([]timeline, len(items))
		for i, t := range items {
			out[i] = presentTimeline(t)
		}
		respond(w, http.StatusOK, out)
		return
	}
	id := r.PathValue("timeline_id")
	if name == "availability" {
		gaps, err := h.queries.Availability(r.Context(), actor, id)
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
	rows, err := h.queries.Reservations(r.Context(), actor, id)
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

var errMediaType = errors.New("expected application/json")

func readBody(w http.ResponseWriter, r *http.Request, route Route) (map[string]string, error) {
	if len(route.Body) == 0 && r.ContentLength == 0 && (r.Body == nil || r.Body == http.NoBody) {
		return nil, nil
	}
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		return nil, errMediaType
	}
	return readFields(json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)), route.Body)
}

func (h handler) command(w http.ResponseWriter, r *http.Request, name string, route Route, actor core.User) {
	body, err := readBody(w, r, route)
	if err != nil {
		fail(w, err)
		return
	}
	var result core.Reservation
	status := http.StatusOK
	id := r.PathValue("reservation_id")
	switch name {
	case "becomeOfferer":
		u, err := h.commands.BecomeOfferer(r.Context(), actor)
		if err != nil {
			fail(w, err)
			return
		}
		respond(w, http.StatusOK, presentUser(u))
		return
	case "publishTimeline":
		start, e1 := time.Parse(time.RFC3339Nano, body["start_at"])
		end, e2 := time.Parse(time.RFC3339Nano, body["end_at"])
		gap, e3 := time.ParseDuration(body["separation"])
		if e1 != nil || e2 != nil || e3 != nil {
			fail(w, core.ErrInvalid)
			return
		}
		t, err := h.commands.PublishTimeline(r.Context(), actor, core.Interval{Start: start.UTC(), End: end.UTC()}, gap)
		if err != nil {
			fail(w, err)
			return
		}
		respond(w, http.StatusCreated, presentTimeline(t))
		return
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
		errMediaType: 415, core.ErrInvalid: 400, core.ErrForbidden: 403, ports.ErrNotFound: 404,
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
