package assembly_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/microships/mship-reservation/cmd/reservation/assembly"
)

func TestInjectProfiles(t *testing.T) {
	for _, env := range []string{"local", "stage", "production"} {
		t.Run(env, func(t *testing.T) {
			cleanEnv(t)
			t.Setenv("MSA_ENV", env)
			p, err := assembly.Load("../../..")
			if err != nil {
				t.Fatal(err)
			}
			calls := map[string]int{}
			resolve := func(environment, name string) (string, bool) {
				if environment != env {
					t.Fatal(environment)
				}
				calls[name]++
				return "fake-" + name, true
			}
			got := map[assembly.FKey]assembly.FValue{}
			entries, exits := 0, 0
			err = p.Inject(resolve, func(k assembly.FKey, v assembly.FValue) error {
				if _, dup := got[k]; dup {
					t.Fatal(k)
				}
				if strings.HasPrefix(string(k), "entry.") {
					if exits != 10 || (v.AKey != "goMethods" && v.AKey != "httpServer") {
						t.Fatal(k)
					}
					entries++
				} else {
					exits++
				}
				got[k] = v
				return nil
			})
			if err != nil || entries != 13 || exits != 10 {
				t.Fatal(entries, exits, err)
			}
			for _, key := range []assembly.FKey{"exit.commandReader", "exit.writer", "exit.availabilityReader", "exit.reservationsReader", "exit.outbox", "exit.directory"} {
				v := got[key]
				switch {
				case env == "local":
					if v.AKey != "sqliteMain" || v.AValue["path"] != "data/reservation-users.db" || len(calls) != 0 {
						t.Fatal(key, v)
					}
				case v.AKey == "replica":
					if (key != "exit.availabilityReader" && key != "exit.reservationsReader") || v.AValue["dsn"] != "fake-REPLICA_DSN" || calls["REPLICA_DSN"] != 1 {
						t.Fatal(key, v)
					}
				default:
					if v.AKey != "main" || v.AValue["dsn"] != "fake-MAIN_DSN" || calls["MAIN_DSN"] != 1 {
						t.Fatal(key, v)
					}
				}
			}
			if env != "local" {
				auth := got["exit.tokenVerifier"].AValue
				if auth["issuer"] != "fake-AUTH_ISSUER" || auth["audience"] != "fake-AUTH_AUDIENCE" || calls["AUTH_ISSUER"] != 1 || calls["AUTH_AUDIENCE"] != 1 {
					t.Fatal(auth, calls)
				}
			}
			got["exit.writer"].AValue["dsn"] = "modified"
			public, err := p.Lookup("exit.writer")
			if err != nil || (env != "local" && public.AValue["dsn"] != "$MAIN_DSN") || public.AValue["dsn"] == "modified" {
				t.Fatal(public, err)
			}
			if _, err := p.Lookup("exit.unknown"); err == nil {
				t.Fatal("unknown port")
			}
		})
	}
}

func TestInjectionFailure(t *testing.T) {
	cleanEnv(t)
	t.Setenv("MSA_ENV", "production")
	p, err := assembly.Load("../../..")
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	bind := func(assembly.FKey, assembly.FValue) error { calls++; return errors.New("private-detail") }
	err = p.Inject(func(_, name string) (string, bool) { return "fake", name == "MAIN_DSN" }, bind)
	if err == nil || calls != 0 {
		t.Fatal("partial binding", calls, err)
	}
	err = p.Inject(func(_, _ string) (string, bool) { return "private-detail", true }, bind)
	if err == nil || calls != 1 || strings.Contains(err.Error(), "private-detail") {
		t.Fatal("factory error handling")
	}
}

// Copy only the public declarations, never the project's private inputs.
func change(t *testing.T, name, old, replacement string) string {
	t.Helper()
	dir := t.TempDir()
	for _, file := range []string{"mship.toml",
		"variables/production.env",
		"config/entry/ports.toml",
		"config/entry/adapters.toml",
		"config/entry/plugs/production.toml",
		"config/exit/ports.toml",
		"config/exit/adapters.toml",
		"config/exit/plugs/production.toml"} {
		data, err := os.ReadFile(filepath.Join("../../../.mship", file))
		if err != nil {
			t.Fatal(err)
		}
		if file == name {
			if !strings.Contains(string(data), old) {
				t.Fatal("fixture no longer matches", name)
			}
			data = []byte(strings.Replace(string(data), old, replacement, 1))
		}
		dst := filepath.Join(dir, ".mship", file)
		if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, data, 0644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestPlugValidation(t *testing.T) {
	cleanEnv(t)
	t.Setenv("MSA_ENV", "production")
	const file = "config/exit/plugs/production.toml"
	for _, tc := range []struct{ file, old, replacement string }{
		{"config/entry/ports.toml", "/v1/reservations/{reservation_id}/confirm", "/v1/wrong"},
		{"config/entry/ports.toml", "service_id", "actor_id"},
		{"config/entry/plugs/production.toml", "[expire]", "[extra]"},
		{file, "[outbox]", "[unknown]"},
		{file, `adapter = "main"`, `adapter = "replica"`},
		{file, `adapter = "main"`, `adapter = "unknown"`},
		{file, "$REPLICA_DSN", "$OTHER_DSN"},
		{file, "$MAIN_DSN", "inline"},
		{file, "$AUTH_ISSUER", "$MAIN_DSN"},
		{file, "$AUTH_AUDIENCE", "$REPLICA_DSN"},
		{"config/entry/plugs/production.toml", `adapter = "goMethods"`, `adapter = "main"`},
		{"config/exit/ports.toml", `contract = "CommandReader"`, `contract = "Reader"`},
		{"config/exit/ports.toml", `["transact"]`, `["read"]`},
		{"config/exit/adapters.toml", `dsn = "secret"`, `dsn = "string"`},
	} {
		if _, err := assembly.Load(change(t, tc.file, tc.old, tc.replacement)); err == nil {
			t.Fatal(tc)
		}
	}
	// A different stale-tolerant exit can opt into replicas by changing its plug alone.
	const old = "[reservationsReader]\nadapter = \"main\"\ndsn = \"$MAIN_DSN\""
	const next = "[reservationsReader]\nadapter = \"replica\"\ndsn = \"$REPLICA_DSN\""
	p, err := assembly.Load(change(t, file, old, next))
	if err != nil {
		t.Fatal(err)
	}
	v, err := p.Lookup("exit.reservationsReader")
	if err != nil || v.AKey != "replica" {
		t.Fatal(err, v)
	}
}
