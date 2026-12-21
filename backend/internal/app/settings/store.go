package settings

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/uptrace/bun"
)

const ownerID = "owner"

type preferenceRow struct {
	bun.BaseModel `bun:"table:preferences"`
	ID            string `bun:"id,pk"`
	Revision      int64  `bun:"revision"`
	Value         string `bun:"value"`
}

type layoutRow struct {
	bun.BaseModel `bun:"table:desktop_layout"`
	ID            string `bun:"id,pk"`
	Revision      int64  `bun:"revision"`
	Value         string `bun:"value"`
}

// Revision zero is the unclaimed default. A missing layout has no row.
const schema = `
CREATE TABLE IF NOT EXISTS preferences (
    id TEXT PRIMARY KEY NOT NULL CHECK (id = 'owner'),
    revision INTEGER NOT NULL CHECK (revision >= 0),
    value TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS desktop_layout (
    id TEXT PRIMARY KEY NOT NULL CHECK (id = 'owner'),
    revision INTEGER NOT NULL CHECK (revision > 0),
    value TEXT NOT NULL
);
`

func initSchema(ctx context.Context, tx bun.Tx) error {
	if _, err := tx.ExecContext(ctx, schema); err != nil {
		return err
	}
	value, err := json.Marshal(defaults)
	if err != nil {
		return err
	}
	initial := preferenceRow{ID: ownerID, Value: string(value)}
	if _, err := tx.NewInsert().Model(&initial).On("CONFLICT (id) DO NOTHING").Exec(ctx); err != nil {
		return err
	}
	_, err = readPreferences(ctx, tx)
	return err
}

func readPreferences(ctx context.Context, db bun.IDB) (snapshot, error) {
	row := preferenceRow{ID: ownerID}
	if err := db.NewSelect().Model(&row).WherePK().Scan(ctx); err != nil {
		return snapshot{}, err
	}
	values, err := parse([]byte(row.Value))
	if err != nil {
		return snapshot{}, err
	}
	return snapshot{Revision: row.Revision, Preferences: values}, nil
}

func (s *Service) read(ctx context.Context) (snapshot, error) {
	return readPreferences(ctx, s.app.Host.DB.ORM())
}

// Ordinary writes add a revision predicate. Restore binds the same update
// to the caller's transaction, which already owns the only connection.
func (s *Service) preferenceUpdate(value string) *bun.UpdateQuery {
	return s.app.Host.DB.ORM().NewUpdate().
		Model(&preferenceRow{ID: ownerID}).
		WherePK().
		Set("value = ?", value).
		Set("revision = revision + 1").
		Returning("revision")
}

func (s *Service) savePreferences(ctx context.Context, expected int64, values map[string]any) (int64, error) {
	raw, err := json.Marshal(values)
	if err != nil {
		return 0, err
	}
	var revision int64
	err = s.preferenceUpdate(string(raw)).Where("revision = ?", expected).Scan(ctx, &revision)
	return revision, err
}

func (s *Service) readLayout(ctx context.Context) (layoutSnapshot, error) {
	row := layoutRow{ID: ownerID}
	err := s.app.Host.DB.ORM().NewSelect().Model(&row).WherePK().Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return layoutSnapshot{}, nil
	}
	if err != nil {
		return layoutSnapshot{}, err
	}
	saved := layoutSnapshot{Revision: row.Revision}
	if json.Unmarshal([]byte(row.Value), &saved.Layout) != nil || !validLayout(saved.Layout) {
		return layoutSnapshot{}, errInvalid
	}
	return saved, nil
}

// A concurrent first insert and a stale update both return sql.ErrNoRows.
// The caller then supplies the latest committed layout in the conflict response.
func (s *Service) storeLayout(ctx context.Context, input layoutSnapshot) (int64, error) {
	raw, err := json.Marshal(input.Layout)
	if err != nil {
		return 0, err
	}
	row := layoutRow{ID: ownerID, Revision: 1, Value: string(raw)}
	var revision int64
	err = s.app.Host.DB.ORM().NewInsert().Model(&row).
		On("CONFLICT (id) DO UPDATE").
		Set("value = excluded.value").
		Set("revision = revision + 1").
		Where("revision = ?", input.Revision).
		Returning("revision").Scan(ctx, &revision)
	return revision, err
}
