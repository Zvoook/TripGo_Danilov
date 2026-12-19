package trip

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/Zvoook/TripGo_Danilov/internal/infra/postgres"
)

// CommandExists сообщает, обрабатывали ли эту команду раньше.
// Вызов должен идти в той же транзакции, что и создание поездки.
func (r *Repository) CommandExists(ctx context.Context, commandID uuid.UUID) (bool, error) {
	queryCtx, cancel := context.WithTimeout(ctx, r.queryTimeout)
	defer cancel()

	// Блокировка живёт до конца транзакции и сериализует одинаковый command_id.
	executor := postgres.ExecutorFromContext(queryCtx, r.pool)
	if _, err := executor.Exec(queryCtx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", commandID.String()); err != nil {
		return false, fmt.Errorf("lock command: %w", err)
	}

	const query = `SELECT EXISTS(SELECT 1 FROM processed_commands WHERE command_id = $1)`
	var exists bool
	if err := executor.QueryRow(queryCtx, query, commandID).Scan(&exists); err != nil {
		return false, fmt.Errorf("lookup processed command: %w", err)
	}
	return exists, nil
}

// SaveCommand вставляет идентификатор команды. false значит, что такая строка уже есть.
func (r *Repository) SaveCommand(ctx context.Context, commandID, tripID uuid.UUID) (bool, error) {
	queryCtx, cancel := context.WithTimeout(ctx, r.queryTimeout)
	defer cancel()

	const query = `
		INSERT INTO processed_commands (command_id, trip_id)
		VALUES ($1, $2)
		ON CONFLICT (command_id) DO NOTHING`

	executor := postgres.ExecutorFromContext(queryCtx, r.pool)
	tag, err := executor.Exec(queryCtx, query, commandID, tripID)
	if err != nil {
		return false, fmt.Errorf("insert processed command: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}
