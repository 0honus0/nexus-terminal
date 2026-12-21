package marketplace

import (
	"context"

	"github.com/uptrace/bun"
)

func initSchema(ctx context.Context, tx bun.Tx) error {
	if err := initInstallations(ctx, tx); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, attemptsSchema); err != nil {
		return err
	}
	return initRepositories(ctx, tx)
}
