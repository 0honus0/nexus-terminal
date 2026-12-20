package settings

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/0honus0/nexus-terminal/backend/internal/platform/storage"
)

// Export reads the owner's value from the same snapshot as the other data.
// The revision belongs to this installation and never travels with the value.
func Export(ctx context.Context, tx *sql.Tx) (string, error) {
	var value string
	err := tx.QueryRowContext(ctx, "SELECT value FROM preferences WHERE id='owner'").Scan(&value)
	return value, err
}

// Validate checks the same complete value used for persisted preferences.
func Validate(value string) error {
	_, err := parse([]byte(value))
	return err
}

func CheckRestore(ctx context.Context, tx *sql.Tx) error {
	return storage.CheckReplacement(ctx, tx, "preferences")
}

// WriteRestore applies the validated preferences in the caller's transaction.
type WriteRestore func(*sql.Tx) error

// WithRestore serializes with ordinary updates before the caller acquires
// the SQLite connection. The caller must execute write once and return the
// transaction's commit result. Keep the lock through publication.
func (s *Service) WithRestore(ctx context.Context, value string, commit func(write WriteRestore) error) error {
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
		return tx.QueryRowContext(ctx, "UPDATE preferences SET value=?, revision=revision+1 WHERE id='owner' RETURNING revision", string(raw)).Scan(&saved.Revision)
	}
	if err := commit(write); err != nil {
		return err
	}
	if saved.Revision == 0 {
		return errInvalid
	}
	s.Publish(PluginID, "preferences", saved)
	return nil
}
