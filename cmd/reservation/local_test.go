package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/microships/mship-reservation/cmd/reservation/assembly"
	"github.com/microships/mship-reservation/internal/core"
	"github.com/microships/mship-reservation/internal/core/ports"
)

func localPlan(t *testing.T) assembly.Plan {
	t.Helper()
	t.Setenv("MSA_ENV", "local")
	t.Setenv("STC_CONFIRMED", "24h")
	t.Setenv("STC_PROPOSAL", "24h")
	plan, err := assembly.Load("../..")
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

func start(t *testing.T, dir string) *runtime {
	t.Helper()
	rt, err := openLocal(t.Context(), dir, localPlan(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rt.store.Close() })
	return rt
}

func request(rt *runtime, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	rt.handler.ServeHTTP(w, req)
	return w
}

const proposals = "/v1/timelines/demo/proposals"
const byOwner = `{"actor_id":"owner"}`

func propose(t *testing.T, rt *runtime, actor string, start time.Time) string {
	t.Helper()
	payload := fmt.Sprintf(`{"actor_id":%q,"service_id":"consultation","start_at":%q}`, actor, start.Format(time.RFC3339Nano))
	w := request(rt, "POST", proposals, payload)
	var got struct {
		ID    string
		State string
		Start time.Time `json:"start_at"`
		End   time.Time `json:"end_at"`
	}
	if w.Code != 201 || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.ID == "" || got.State != "PROPOSED" || !got.Start.Equal(start) || !got.End.Equal(start.Add(time.Hour)) {
		t.Fatal(w.Code, w.Body.String())
	}
	return "/v1/reservations/" + got.ID
}

func TestConcurrentHTTPConfirmationsAcrossConnections(t *testing.T) {
	dir := t.TempDir()
	// Two hosts share only the database. Their coordinators are independent.
	left, right := start(t, dir), start(t, dir)
	at := time.Now().Add(72 * time.Hour)
	a, b := propose(t, left, "alice", at), propose(t, right, "bob", at)
	if w := request(left, "POST", a+"/confirm", `{"actor_id":"alice"}`); w.Code != 403 {
		t.Fatal(w.Code)
	}
	gate := make(chan struct{})
	results := make(chan int, 2)
	for rt, path := range map[*runtime]string{left: a, right: b} {
		go func() { <-gate; results <- request(rt, "POST", path+"/confirm", byOwner).Code }()
	}
	close(gate)
	codes := []int{<-results, <-results}
	slices.Sort(codes)
	if !slices.Equal(codes, []int{200, 409}) {
		t.Fatal(codes)
	}
	if err := left.worker.Drain(t.Context()); err != nil {
		t.Fatal(err)
	}
	w := request(right, "GET", "/v1/timelines/demo/reservations", "")
	if w.Code != 200 || strings.Count(w.Body.String(), "CONFIRMED") != 1 || strings.Count(w.Body.String(), "INVALIDATED") != 1 {
		t.Fatal(w.Body.String())
	}
	w = request(right, "GET", "/v1/timelines/demo/availability", "")
	var gaps []any
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &gaps) != nil || len(gaps) != 2 {
		t.Fatal(w.Body.String())
	}
}

func TestReopenWithPendingOutbox(t *testing.T) {
	dir := t.TempDir()
	rt := start(t, dir)
	at := time.Now().Add(72 * time.Hour)
	a, b := propose(t, rt, "alice", at), propose(t, rt, "bob", at)
	if w := request(rt, "POST", a+"/confirm", byOwner); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if w := request(rt, "POST", a+"/cancel", `{"actor_id":"alice"}`); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if err := rt.store.Close(); err != nil {
		t.Fatal(err)
	}
	rt = start(t, dir)
	if w := request(rt, "POST", b+"/confirm", byOwner); w.Code != 409 {
		t.Fatal(w.Body.String())
	}
	c := propose(t, rt, "bob", at)
	if err := rt.worker.Drain(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.store.Next(t.Context()); err != ports.ErrEmpty {
		t.Fatal(err)
	}
	if w := request(rt, "POST", c+"/reject", byOwner); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	_, rows, err := rt.store.Snapshot(t.Context(), demo)
	if err != nil || len(rows) != 3 || rows[0].State != core.Canceled || rows[1].State != core.Invalidated || rows[2].State != core.Rejected {
		t.Fatal(rows, err)
	}
}

func TestHTTPBoundaries(t *testing.T) {
	rt := start(t, t.TempDir())
	for _, tc := range []struct {
		method, path, body string
		status             int
	}{
		{"POST", "/v1/reservations/a/expire", byOwner, 404},
		{"POST", "/v1/reservations/a/finish", byOwner, 404},
		{"POST", "/v1/reconcile", byOwner, 404},
		{"GET", proposals, "", 405},
		{"GET", "/v1/timelines/other/availability", "", 404},
		{"POST", proposals, "", 415},
		{"POST", proposals, `{"actor_id":"alice","service_id":"consultation","start_at":"yesterday"}`, 400},
		{"POST", proposals, `{"actor_id":"alice","service_id":"consultation","start_at":"2000-01-01T00:00:00Z"}`, 422},
		{"POST", "/v1/reservations/a/confirm", `{"actor_id":"alice","actor_id":"owner"}`, 400},
		{"POST", "/v1/reservations/a/cancel", `{"actor_id":"bob","state":"CONFIRMED"}`, 400},
		{"POST", "/v1/reservations/a/confirm", `{"actor_id":"unknown"}`, 403},
		{"POST", "/v1/reservations/a/confirm", byOwner, 404},
	} {
		if w := request(rt, tc.method, tc.path, tc.body); w.Code != tc.status {
			t.Errorf("%s %s got %d want %d: %s", tc.method, tc.path, w.Code, tc.status, w.Body.String())
		}
	}
	plan := localPlan(t)
	plan.Origin = "http://0.0.0.0:8083"
	if _, err := openLocal(t.Context(), t.TempDir(), plan); err == nil {
		t.Fatal("nonlocal listener accepted")
	}
	plan.Origin = "http://127.0.0.1:8083"
	plan.Environment = "prod"
	if _, err := openLocal(t.Context(), t.TempDir(), plan); err == nil {
		t.Fatal("demo in production")
	}
}

func TestRollbackLeavesNoConfirmationOrEvent(t *testing.T) {
	rt := start(t, t.TempDir())
	ctx := t.Context()
	path := propose(t, rt, "alice", time.Now().Add(72*time.Hour))
	id := strings.TrimPrefix(path, "/v1/reservations/")
	rollback := errors.New("forced rollback")
	err := rt.store.Transact(ctx, func(tx ports.Tx) error {
		tl, err := tx.Timeline(ctx, demo)
		if err != nil {
			return err
		}
		r, err := tx.Reservation(ctx, id)
		if err != nil {
			return err
		}
		d, err := tx.Decide(ctx, demo)
		if err != nil {
			return err
		}
		change, err := r.Confirm(tl, core.User{ID: "owner", Offerer: true}, d, core.Evidence{})
		if err != nil {
			return err
		}
		if err := tx.SaveChange(ctx, r.Revision, change); err != nil {
			return err
		}
		return rollback
	})
	if err != rollback {
		t.Fatal(err)
	}
	r, err := rt.store.Reservation(ctx, id)
	if err != nil || r.State != core.Proposed || r.Revision != 1 {
		t.Fatal(r, err)
	}
	if _, err := rt.store.Next(ctx); err != ports.ErrEmpty {
		t.Fatal(err)
	}
	if w := request(rt, "POST", path+"/confirm", byOwner); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
}
