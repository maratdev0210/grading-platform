package outbox

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Publisher interface {
	Publish(context.Context, string, []byte) error
}

type PostgresStore struct {
	pool *pgxpool.Pool
}

func NewPostgresStore(pool *pgxpool.Pool) *PostgresStore {
	return &PostgresStore{pool: pool}
}

// DeliverOne keeps the row locked until RabbitMQ confirms delivery. Another
// publisher can process other rows through SKIP LOCKED.
func (s *PostgresStore) DeliverOne(ctx context.Context, publisher Publisher) (bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("begin outbox delivery: %w", err)
	}
	defer tx.Rollback(ctx)
	var id string
	var payload []byte
	err = tx.QueryRow(ctx, `SELECT id::text, payload::text
		FROM submissions.outbox_events
		WHERE published_at IS NULL
		ORDER BY created_at, id
		FOR UPDATE SKIP LOCKED LIMIT 1`).Scan(&id, &payload)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("claim outbox event: %w", err)
	}
	publishErr := publisher.Publish(ctx, id, payload)
	if publishErr == nil {
		_, err = tx.Exec(ctx, `UPDATE submissions.outbox_events
			SET published_at=now(), publish_attempts=publish_attempts+1 WHERE id=$1`, id)
	} else {
		_, err = tx.Exec(ctx, `UPDATE submissions.outbox_events
			SET publish_attempts=publish_attempts+1 WHERE id=$1`, id)
	}
	if err != nil {
		return true, errors.Join(publishErr, fmt.Errorf("record outbox attempt: %w", err))
	}
	if err := tx.Commit(ctx); err != nil {
		return true, errors.Join(publishErr, fmt.Errorf("commit outbox delivery: %w", err))
	}
	if publishErr != nil {
		return true, fmt.Errorf("publish outbox event: %w", publishErr)
	}
	return true, nil
}
