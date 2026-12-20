package assembly_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/microships/mship-reservation/cmd/reservation/assembly"
	"github.com/microships/mship-reservation/internal/core"
)

func cleanEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{"MSA_ENV", "STC_PROPOSAL", "STC_CONFIRMED"} {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
}

func project(t *testing.T, manifest string, profiles map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, ".mship")
	if err := os.MkdirAll(filepath.Join(root, "variables"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "mship.toml"), []byte("name='mship-reservation'\nversion='0.2.0'\nmsa='0.4.0'\nformat=3\n"+manifest), 0644); err != nil {
		t.Fatal(err)
	}
	for env, text := range profiles {
		if err := os.WriteFile(filepath.Join(root, "variables", env+".env"), []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestProjectProfiles(t *testing.T) {
	cleanEnv(t)
	for _, env := range []string{"local", "stage", "production"} {
		t.Setenv("MSA_ENV", env)
		if _, err := assembly.LoadSTC("../../.."); err != nil {
			t.Fatal(env, err)
		}
	}
}

func TestProfileSelection(t *testing.T) {
	cleanEnv(t)
	settings := map[string]string{
		"local":      "# A comment\r\nSTC_PROPOSAL=0s\r\nSTC_CONFIRMED=30m\r\n",
		"stage":      "STC_PROPOSAL=24h\nSTC_CONFIRMED=24h",
		"production": "STC_PROPOSAL=2h\nSTC_CONFIRMED=1h30m\n",
	}
	check := func(dir string, proposal, confirmed time.Duration) {
		t.Helper()
		got, err := assembly.LoadSTC(dir)
		if err != nil || got != (core.STC{ProposalWindow: proposal, ConfirmationLead: confirmed}) {
			t.Fatal(got, err)
		}
	}
	check(project(t, "", settings), 0, 30*time.Minute)
	dir := project(t, `env="stage"`, settings)
	check(dir, 24*time.Hour, 24*time.Hour)
	t.Setenv("MSA_ENV", "production")
	check(dir, 2*time.Hour, 90*time.Minute)
	t.Setenv("STC_PROPOSAL", "15m")
	check(dir, 15*time.Minute, 90*time.Minute)
	t.Setenv("STC_CONFIRMED", "0s")
	check(dir, 15*time.Minute, 0)
}

func TestInvalidProfile(t *testing.T) {
	cleanEnv(t)
	const config = "STC_PROPOSAL=24h\nSTC_CONFIRMED=24h\n"
	for _, bad := range []string{"", "STC_PROPOSAL=24h", config + "MSA_ENV=stage", config + "#\x00", config + "#\xff", "STC_PROPOSAL= 24h\nSTC_CONFIRMED=0s", config + "TYPO=1m", config + "STC_PROPOSAL=1h", config + "STC_PROPOSAL", "STC_PROPOSAL=-1h\nSTC_CONFIRMED=0s"} {
		if _, err := assembly.LoadSTC(project(t, "", map[string]string{"local": bad})); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	dir := project(t, "", map[string]string{"local": config})
	for _, env := range []string{"prod", "unknown", "stage", "../local"} {
		t.Setenv("MSA_ENV", env)
		if _, err := assembly.LoadSTC(dir); err == nil {
			t.Fatal("unexpected fallback", env)
		}
	}
	t.Setenv("MSA_ENV", "local")
	for _, key := range []string{"STC_PROPOSAL", "STC_CONFIRMED"} {
		for _, bad := range []string{"", "24", "-1h", "999999999999h"} {
			t.Setenv(key, bad)
			if _, err := assembly.LoadSTC(dir); err == nil || !strings.Contains(err.Error(), key) {
				t.Fatal(key, bad, err)
			}
		}
		t.Setenv(key, "1h")
	}
}

func TestReadOnlySelectedEnvironment(t *testing.T) {
	cleanEnv(t)
	dir := project(t, `env="stage"`, map[string]string{
		"local":      "invalid",
		"stage":      "STC_PROPOSAL=2h\nSTC_CONFIRMED=30m",
		"production": "STC_PROPOSAL=24h",
	})
	got, err := assembly.LoadSTC(dir)
	if err != nil || got.ProposalWindow != 2*time.Hour || got.ConfirmationLead != 30*time.Minute {
		t.Fatal(got, err)
	}
	if _, ok := os.LookupEnv("STC_PROPOSAL"); ok {
		t.Fatal("loading the file changed the process environment")
	}
}

func TestRejectMixedAssembly(t *testing.T) {
	cleanEnv(t)
	for _, file := range []string{"configs/adapters.toml", "mua.toml", "env/local.env", "variables/prod.env", "config/entry/plugs/prod.toml"} {
		t.Run(file, func(t *testing.T) {
			dir := project(t, "", map[string]string{"local": "STC_PROPOSAL=24h\nSTC_CONFIRMED=24h\n"})
			legacy := filepath.Join(dir, ".mship", file)
			if err := os.MkdirAll(filepath.Dir(legacy), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(legacy, nil, 0644); err != nil {
				t.Fatal(err)
			}
			if _, err := assembly.LoadSTC(dir); err == nil {
				t.Fatal("mixed layout accepted")
			}
		})
	}
}
