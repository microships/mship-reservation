package sqlite

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/microships/mship-reservation/internal/core"
	"github.com/microships/mship-reservation/internal/core/ports"
)

var _ ports.Directory = (*Store)(nil)

func user(ctx context.Context, db source, who core.Identity) (core.User, error) {
	var u core.User
	err := db.QueryRowContext(ctx, `SELECT u.id,
        EXISTS(SELECT 1 FROM user_roles WHERE user_id=u.id AND role='reserver'),
        EXISTS(SELECT 1 FROM user_roles WHERE user_id=u.id AND role='offerer')
        FROM users u WHERE issuer=? AND subject=?`, who.Issuer, who.Subject).Scan(&u.ID, &u.Reserver, &u.Offerer)
	return u, notFound(err)
}

func (s *Store) User(ctx context.Context, who core.Identity) (core.User, error) {
	return user(ctx, s.db, who)
}

func (s *Store) Register(ctx context.Context, who core.Identity, id string) (core.User, bool, error) {
	if !who.Valid() || id == "" {
		return core.User{}, false, core.ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return core.User{}, false, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `INSERT INTO users(id,issuer,subject) VALUES(?,?,?)
        ON CONFLICT(issuer,subject) DO NOTHING`, id, who.Issuer, who.Subject)
	if err != nil {
		return core.User{}, false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return core.User{}, false, err
	}
	if n == 1 {
		if _, err = tx.ExecContext(ctx, `INSERT INTO user_roles(user_id,role) VALUES(?,'reserver')`, id); err != nil {
			return core.User{}, false, err
		}
	}
	u, err := user(ctx, tx, who)
	if err != nil {
		return core.User{}, false, err
	}
	if err = tx.Commit(); err != nil {
		return core.User{}, false, err
	}
	return u, n == 1, nil
}

func (s *Store) GrantOfferer(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO user_roles(user_id,role) VALUES(?,'offerer')
        ON CONFLICT(user_id,role) DO NOTHING`, id)
	return err
}

func (s *Store) Publish(ctx context.Context, t core.Timeline) error {
	if err := t.Validate(); err != nil {
		return err
	}
	data, err := json.Marshal(t)
	if err != nil {
		return err
	}
	// One statement checks ownership eligibility and enforces the unique owner.
	result, err := s.db.ExecContext(ctx, `INSERT INTO timelines(id,owner_id,data)
        SELECT ?,user_id,? FROM user_roles WHERE user_id=? AND role='offerer'
        ON CONFLICT(owner_id) DO NOTHING`, t.ID, data, t.OwnerID)
	if err = one(result, err); errors.Is(err, core.ErrRevision) {
		return core.ErrConflict
	}
	return err
}

func (s *Store) Timelines(ctx context.Context) ([]core.Timeline, error) {
	return list[core.Timeline](ctx, s.db, "SELECT data FROM timelines ORDER BY id")
}
