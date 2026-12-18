package trip

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/freyliee/template/internal/infra/postgres/transaction"
)

func (t *TripRepository) RegisterCommand(ctx context.Context, commandID, tripID uuid.UUID) (bool, error) {
	executor := transaction.ExecutorFromContext(ctx, t.pool)
	tag, err := executor.Exec(ctx, `
  INSERT INTO processed_commands (command_id, trip_id)
  VALUES ($1, $2)
  ON CONFLICT (command_id) DO NOTHING`, commandID, tripID)
	if err != nil {
		return false, fmt.Errorf("register command: %w", err)
	}

	return tag.RowsAffected() == 1, nil
}
