package settings

import (
	"context"
	"database/sql"
	"encoding/json"
	"maps"
)

// Export reads the owner's value from the same snapshot as the other data.
// The revision belongs to this installation and never travels with the value.
func Export(ctx context.Context, tx *sql.Tx) (string, error) {
	var value string
	err := tx.QueryRowContext(ctx, "SELECT value FROM preferences WHERE id='owner'").Scan(&value)
	return value, err
}

// Restore writes a complete snapshot atomically with related data. Take the
// settings lock before opening the transaction, just as update does before
// using the single SQLite connection. The callback must use the supplied
// transaction for its checks and writes, leaving commit and publication here.
func (s *Service) Restore(ctx context.Context, values map[string]any, apply func(*sql.Tx) error) error {
	if !validSettings(values, false) {
		return errInvalid
	}
	values = maps.Clone(values)
	raw, err := json.Marshal(values)
	if err != nil {
		return err
	}
	s.write.Lock()
	defer s.write.Unlock()
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := apply(tx); err != nil {
		return err
	}
	saved := snapshot{Preferences: values}
	if err := tx.QueryRowContext(ctx, "UPDATE preferences SET value=?, revision=revision+1 WHERE id='owner' RETURNING revision", string(raw)).Scan(&saved.Revision); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.Publish(PluginID, "preferences", saved)
	return nil
}
