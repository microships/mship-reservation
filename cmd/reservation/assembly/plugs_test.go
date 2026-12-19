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
	for _, env := range []string{"local", "stage", "prod"} {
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
					if exits != 8 || (v.AKey != "goMethods" && v.AKey != "httpServer") {
						t.Fatal(k)
					}
					entries++
				} else {
					exits++
				}
				got[k] = v
				return nil
			})
			if err != nil || entries != 9 || exits != 8 {
				t.Fatal(entries, exits, err)
			}
			for _, key := range []assembly.FKey{"exit.commandReader", "exit.writer", "exit.availabilityReader", "exit.reservationsReader", "exit.outbox"} {
				v := got[key]
				switch {
				case env == "local":
					if v.AKey != "sqliteMain" || v.AValue["path"] != "data/reservation.db" || len(calls) != 0 {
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
	t.Setenv("MSA_ENV", "prod")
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
	for _, file := range []string{"mship.toml", "env/prod.env", "configs/adapters.toml", "configs/ports/entries.toml", "configs/ports/exits.toml", "configs/plugs/prod.toml"} {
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
	t.Setenv("MSA_ENV", "prod")
	const file = "configs/plugs/prod.toml"
	for _, tc := range []struct{ file, old, replacement string }{
		{"configs/ports/entries.toml", "/v1/reservations/{reservation_id}/confirm", "/v1/wrong"},
		{"configs/ports/entries.toml", "actor_id", "role"},
		{file, "[entry.expire]", "[entry.extra]"},
		{file, "[exit.outbox]", "[exit.unknown]"},
		{file, `adapter = "main"`, `adapter = "replica"`},
		{file, `adapter = "main"`, `adapter = "unknown"`},
		{file, "$REPLICA_DSN", "$OTHER_DSN"},
		{file, "$MAIN_DSN", "inline"},
		{file, `adapter = "goMethods"`, `adapter = "main"`},
		{"configs/ports/exits.toml", `contract = "CommandReader"`, `contract = "Reader"`},
		{"configs/ports/exits.toml", `["transact"]`, `["read"]`},
		{"configs/adapters.toml", `dsn = "secret"`, `dsn = "string"`},
	} {
		if _, err := assembly.Load(change(t, tc.file, tc.old, tc.replacement)); err == nil {
			t.Fatal(tc)
		}
	}
	// A different stale-tolerant exit can opt into replicas by changing its plug alone.
	const old = "[exit.reservationsReader]\nadapter = \"main\"\ndsn = \"$MAIN_DSN\""
	const next = "[exit.reservationsReader]\nadapter = \"replica\"\ndsn = \"$REPLICA_DSN\""
	p, err := assembly.Load(change(t, file, old, next))
	if err != nil {
		t.Fatal(err)
	}
	v, err := p.Lookup("exit.reservationsReader")
	if err != nil || v.AKey != "replica" {
		t.Fatal(err, v)
	}
}
