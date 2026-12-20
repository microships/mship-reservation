package main

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/microships/mship-reservation/cmd/reservation/assembly"
	"github.com/microships/mship-reservation/internal/core/ports"
	"github.com/microships/mship-reservation/internal/entry/httpapi"
)

// Serve ephemeral public keys and exercise the same verifier as the HTTP binary.
// Copy only the public local inputs and replace the issuer with the test server.
type testService struct {
	*runtime
	dir               string
	issuer            *httptest.Server
	key               *rsa.PrivateKey
	tokens            map[string]string
	ownerID, timeline string
}

func (s *testService) sign(t *testing.T, sub, issuer, audience string, expiry time.Time) string {
	t.Helper()
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.RegisteredClaims{
		Subject: sub, Issuer: issuer, Audience: jwt.ClaimStrings{audience},
		IssuedAt: jwt.NewNumericDate(time.Now().Add(-time.Hour)), ExpiresAt: jwt.NewNumericDate(expiry),
	})
	token.Header["kid"] = "local-test"
	token.Header["typ"] = "at+jwt"
	raw, err := token.SignedString(s.key)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func newService(t *testing.T) *testService {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	jwks := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/.well-known/jwks.json" || r.Header.Get("Authorization") != "" {
			http.Error(w, "bad public key request", 400)
			return
		}
		fmt.Fprintf(w, `{"keys":[{"kid":"local-test","kty":"RSA","use":"sig","alg":"RS256","e":"AQAB","n":"%s"}]}`, base64.RawURLEncoding.EncodeToString(key.N.Bytes()))
	}))
	t.Cleanup(jwks.Close)
	s := &testService{dir: t.TempDir(), issuer: jwks, key: key, tokens: map[string]string{}}
	for _, name := range []string{"owner", "alice", "bob", "new"} {
		s.tokens[name] = s.sign(t, name, jwks.URL, "mship-auth-local", time.Now().Add(time.Hour))
	}
	for _, file := range []string{"mship.toml",
		"variables/local.env",
		"config/entry/ports.toml",
		"config/entry/adapters.toml",
		"config/entry/plugs/local.toml",
		"config/exit/ports.toml",
		"config/exit/adapters.toml",
		"config/exit/plugs/local.toml"} {
		data, err := os.ReadFile(filepath.Join("../../.mship", file))
		if err != nil {
			t.Fatal(err)
		}
		text := strings.ReplaceAll(string(data), "http://127.0.0.1:8082", jwks.URL)
		path := filepath.Join(s.dir, ".mship", file)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("MSA_ENV", "local")
	t.Setenv("STC_CONFIRMED", "24h")
	t.Setenv("STC_PROPOSAL", "24h")
	return s.reopen(t)
}

func (s testService) reopen(t *testing.T) *testService {
	t.Helper()
	plan, err := assembly.Load(s.dir)
	if err != nil {
		t.Fatal(err)
	}
	rt, err := openLocal(t.Context(), s.dir, plan)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rt.store.Close() })
	s.runtime = rt
	return &s
}

func request(s *testService, method, path, actor, body string) *httptest.ResponseRecorder {
	var req *http.Request
	if body != "" {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	} else {
		req = httptest.NewRequest(method, path, nil)
	}
	if actor != "" {
		req.Header.Set("Authorization", "Bearer "+s.tokens[actor])
	}
	w := httptest.NewRecorder()
	s.handler.ServeHTTP(w, req)
	return w
}

func (s *testService) expect(t *testing.T, method, path, actor, body string, status int) string {
	t.Helper()
	w := request(s, method, path, actor, body)
	if w.Code != status {
		t.Fatalf("%s %s as %s got %d want %d: %s", method, path, actor, w.Code, status, w.Body.String())
	}
	return w.Body.String()
}

func responseID(t *testing.T, body string) string {
	t.Helper()
	var record struct{ ID string }
	if err := json.Unmarshal([]byte(body), &record); err != nil || record.ID == "" {
		t.Fatal(body)
	}
	return record.ID
}

func offerBody() string {
	now := time.Now().UTC()
	return fmt.Sprintf(`{"start_at":%q,"end_at":%q,"separation":"0s"}`, now.Format(time.RFC3339), now.AddDate(1, 0, 0).Format(time.RFC3339))
}

func start(t *testing.T) *testService {
	t.Helper()
	s := newService(t)
	for _, name := range []string{"owner", "alice", "bob"} {
		id := responseID(t, s.expect(t, "POST", "/v1/users", name, "", 201))
		if name == "owner" {
			s.ownerID = id
		}
	}
	s.expect(t, "POST", "/v1/users/me/offerer", "owner", "", 200)
	s.timeline = responseID(t, s.expect(t, "POST", "/v1/timelines", "owner", offerBody(), 201))
	return s
}

func TestBearerBoundary(t *testing.T) {
	s := newService(t)
	for name, route := range httpapi.Routes {
		s.expect(t, route.Method, route.Path, "", "", 401)
		if name != "createUser" {
			s.expect(t, route.Method, route.Path, "new", "", 403)
		}
	}
	future := time.Now().Add(time.Hour)
	for _, raw := range []string{"invalid",
		s.sign(t, "alice", "https://other.invalid", "mship-auth-local", future),
		s.sign(t, "alice", s.issuer.URL, "other", future),
		s.sign(t, "alice", s.issuer.URL, "mship-auth-local", time.Now().Add(-time.Minute)),
		s.sign(t, "", s.issuer.URL, "mship-auth-local", future),
	} {
		s.tokens["bad"] = raw
		s.expect(t, "POST", "/v1/users", "bad", "", 401)
	}
	// A token with valid claims signed by an unrelated issuer key must fail.
	foreign := newService(t)
	s.tokens["foreign"] = foreign.sign(t, "alice", s.issuer.URL, "mship-auth-local", future)
	s.expect(t, "POST", "/v1/users", "foreign", "", 401)
	s.expect(t, "POST", "/v1/users", "alice", `{"role":"offerer"}`, 400)
	s.expect(t, "POST", "/v1/users", "alice", `{"actor_id":"owner"}`, 400)
	s.expect(t, "GET", "/v1/timelines", "alice", "", 403)
	s.issuer.Close()
	s.reopen(t).expect(t, "POST", "/v1/users", "alice", "", 503)
}

func TestConcurrentRegistrationAndRoles(t *testing.T) {
	s := newService(t)
	other := s.reopen(t)
	responses := make(chan *httptest.ResponseRecorder, 2)
	for _, host := range []*testService{s, other} {
		go func() { responses <- request(host, "POST", "/v1/users", "alice", "") }()
	}
	a, b := <-responses, <-responses
	if a.Code == 200 {
		a, b = b, a
	}
	if a.Code != 201 || b.Code != 200 || a.Body.String() != b.Body.String() || !strings.Contains(a.Body.String(), `"roles":["reserver"]`) {
		t.Fatal(a.Code, b.Code, a.Body, b.Body)
	}
	id := responseID(t, a.Body.String())
	s.expect(t, "POST", "/v1/timelines", "alice", offerBody(), 403)
	s.expect(t, "POST", "/v1/users/me/offerer", "alice", `{"user_id":"bob"}`, 400)
	for range 2 {
		s.expect(t, "POST", "/v1/users/me/offerer", "alice", "", 200)
	}
	s.tokens["renewed"] = s.sign(t, "alice", s.issuer.URL, "mship-auth-local", time.Now().Add(2*time.Hour))
	body := s.reopen(t).expect(t, "POST", "/v1/users", "renewed", "", 200)
	if responseID(t, body) != id || !strings.Contains(body, `"roles":["reserver","offerer"]`) {
		t.Fatal(body)
	}
	s.expect(t, "POST", "/v1/timelines", "alice", strings.Replace(offerBody(), "0s", "-1s", 1), 400)
	s.expect(t, "POST", "/v1/timelines", "alice", offerBody(), 201)
	other.expect(t, "POST", "/v1/timelines", "alice", offerBody(), 409)
}

func TestPrivateHistoryAndPublication(t *testing.T) {
	s := start(t)
	s.expect(t, "POST", "/v1/users/me/offerer", "bob", "", 200)
	second := responseID(t, s.expect(t, "POST", "/v1/timelines", "bob", offerBody(), 201))
	listed := s.expect(t, "GET", "/v1/timelines", "alice", "", 200)
	if !strings.Contains(listed, s.timeline) || !strings.Contains(listed, second) || strings.Contains(listed, "subject") {
		t.Fatal(listed)
	}
	at := time.Now().Add(72 * time.Hour)
	a := propose(t, s, "alice", at)
	b := propose(t, s, "bob", at)
	s.expect(t, "POST", a+"/confirm", "bob", "", 403)
	s.expect(t, "POST", a+"/reject", "bob", "", 403)
	s.expect(t, "POST", a+"/cancel", "bob", "", 403)
	s.expect(t, "POST", a+"/confirm", "alice", `{"actor_id":"owner"}`, 400)
	s.expect(t, "POST", a+"/confirm", "owner", "", 200)
	path := "/v1/timelines/" + s.timeline + "/reservations"
	for name, want := range map[string]string{"alice": a, "bob": b} {
		body := s.expect(t, "GET", path, name, "", 200)
		var rows []struct{ ID string }
		if json.Unmarshal([]byte(body), &rows) != nil || len(rows) != 1 || rows[0].ID != strings.TrimPrefix(want, "/v1/reservations/") {
			t.Fatal(body)
		}
	}
	if got := s.expect(t, "GET", path, "owner", "", 200); strings.Count(got, `"id":`) != 2 {
		t.Fatal(got)
	}
}

type recordingSweep struct {
	ports.Maintenance
	expired []string
}

func (m *recordingSweep) Expire(_ context.Context, id string) error {
	m.expired = append(m.expired, id)
	return nil
}

func TestWorkerFindsNewTimelines(t *testing.T) {
	s := start(t)
	s.expect(t, "POST", "/v1/users/me/offerer", "bob", "", 200)
	other := responseID(t, s.expect(t, "POST", "/v1/timelines", "bob", offerBody(), 201))
	first := s.timeline
	var want []string
	for _, id := range []string{first, other} {
		s.timeline = id
		path := propose(t, s, "alice", time.Now().Add(72*time.Hour))
		want = append(want, strings.TrimPrefix(path, "/v1/reservations/"))
	}
	recorder := &recordingSweep{Maintenance: s.worker.Actions}
	s.worker.Actions = recorder
	if err := s.worker.SweepAll(t.Context(), time.Now().Add(60*time.Hour)); err != nil {
		t.Fatal(err)
	}
	slices.Sort(want)
	slices.Sort(recorder.expired)
	if !slices.Equal(want, recorder.expired) {
		t.Fatal(recorder.expired, want)
	}
}
