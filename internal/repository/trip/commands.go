package trip

import (
	"context"

	"github.com/google/uuid"

	"github.com/npapaHAHA/tripgo/internal/infra/postgres/transaction"
)

func (r *TripRepository) CommandProcessed(ctx context.Context, id uuid.UUID) (bool, error) {
	executor := transaction.Executor(ctx, r.pool)
	if _, err := executor.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", id.String()); err != nil {
		return false, err
	}
	var exists bool
	err := executor.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM processed_commands WHERE command_id=$1)", id).Scan(&exists)
	return exists, err
}

func (r *TripRepository) SaveCommand(ctx context.Context, commandID, tripID uuid.UUID) error {
	_, err := transaction.Executor(ctx, r.pool).Exec(ctx, "INSERT INTO processed_commands(command_id,trip_id) VALUES($1,$2)", commandID, tripID)
	return err
}
