package sqlite_test

import (
	"path/filepath"
	"testing"

	"github.com/microships/mship-reservation/internal/core"
	"github.com/microships/mship-reservation/internal/exit/sqlite"
)

func TestSubjectIsScopedToIssuer(t *testing.T) {
	ctx := t.Context()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "accounts.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a := core.Identity{Issuer: "https://a.example.invalid", Subject: "shared"}
	b := core.Identity{Issuer: "https://b.example.invalid", Subject: a.Subject}
	first, created, err := db.Register(ctx, a, "id-a")
	if err != nil || !created || first.ID != "id-a" || !first.Reserver {
		t.Fatal(first, created, err)
	}
	if err := db.GrantOfferer(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	second, created, err := db.Register(ctx, b, "id-b")
	if err != nil || !created || second.ID != "id-b" || !second.Reserver || second.Offerer {
		t.Fatal(second, created, err)
	}
	again, created, err := db.Register(ctx, a, "unused")
	if err != nil || created || again.ID != first.ID || !again.Offerer || !again.Reserver {
		t.Fatal(again, created, err)
	}
}
