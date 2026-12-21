package settings

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/0honus0/nexus-terminal/backend/internal/plugin/store/api"
)

// Export reads the owner's value from the same snapshot as the other data.
// The revision belongs to this installation and never travels with the value.
func (s *Service) Export(ctx context.Context, tx *sql.Tx) (string, error) {
	var value string
	row := preferenceRow{ID: ownerID}
	err := s.app.Host.DB.ORM().NewSelect().Conn(tx).Model(&row).Column("value").WherePK().Scan(ctx, &value)
	return value, err
}

// Validate checks the same complete value used for persisted preferences.
func (*Service) Validate(value string) error {
	_, err := parse([]byte(value))
	return err
}

func (s *Service) CheckRestore(ctx context.Context, tx *sql.Tx) error {
	return s.app.Host.DB.CheckReplacement(ctx, tx, "preferences")
}

func (*Service) DocumentVersion() int { return 1 }

func (*Service) DocumentName() string { return "preferences" }

// WithRestore serializes with ordinary updates before the caller acquires
// the SQLite connection. The caller must execute write once and return the
// transaction's commit result. Keep the lock through publication.
func (s *Service) WithRestore(ctx context.Context, value string, commit func(write storeapi.WriteRestore) error) error {
	values, err := parse([]byte(value))
	if err != nil {
		return err
	}
	raw, err := json.Marshal(values)
	if err != nil {
		return err
	}
	s.write.Lock()
	defer s.write.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	saved := snapshot{Preferences: values}
	write := func(tx *sql.Tx) error {
		if saved.Revision != 0 {
			return errInvalid
		}
		return s.preferenceUpdate(string(raw)).Conn(tx).Scan(ctx, &saved.Revision)
	}
	if err := commit(write); err != nil {
		return err
	}
	if saved.Revision == 0 {
		return errInvalid
	}
	s.publish(saved)
	return nil
}
