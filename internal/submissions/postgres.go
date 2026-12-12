package submissions

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const languageProfile = "python-mvp-v1"

var (
	ErrInvalidSubmission   = errors.New("invalid submission")
	ErrIdempotencyConflict = errors.New("idempotency key used for different content")
)

type CreateRequest struct {
	TaskID      string `json:"taskId"`
	TaskVersion int    `json:"taskVersion"`
	Language    string `json:"language"`
	Source      string `json:"source"`
}

type Accepted struct {
	ID      string
	RunID   string
	Status  string
	Created bool
}

type PostgresStore struct {
	pool *pgxpool.Pool
}

func NewPostgresStore(pool *pgxpool.Pool) *PostgresStore {
	return &PostgresStore{pool: pool}
}

// Lookup returns an already accepted request before the current task state is checked.
func (s *PostgresStore) Lookup(ctx context.Context, ownerID string, request CreateRequest, key string) (Accepted, bool, error) {
	if err := ValidateCreateRequest(ownerID, request, key); err != nil {
		return Accepted{}, false, err
	}
	digest, err := hashRequest(request)
	if err != nil {
		return Accepted{}, false, err
	}
	var accepted Accepted
	var previous []byte
	err = s.pool.QueryRow(ctx, `SELECT s.id::text, r.id::text, s.status, s.request_hash
		FROM submissions.submissions AS s
		JOIN submissions.evaluation_runs AS r ON r.submission_id=s.id AND r.attempt=1
		WHERE s.owner_id=$1 AND s.idempotency_key=$2`, ownerID, key).Scan(
		&accepted.ID, &accepted.RunID, &accepted.Status, &previous)
	if errors.Is(err, pgx.ErrNoRows) {
		return Accepted{}, false, nil
	}
	if err != nil {
		return Accepted{}, false, fmt.Errorf("look up submission key: %w", err)
	}
	if !bytes.Equal(previous, digest[:]) {
		return Accepted{}, false, ErrIdempotencyConflict
	}
	return accepted, true, nil
}

func hashRequest(request CreateRequest) ([32]byte, error) {
	encoded, err := json.Marshal(request)
	if err != nil {
		return [32]byte{}, fmt.Errorf("encode submission request: %w", err)
	}
	return sha256.Sum256(encoded), nil
}

func (s *PostgresStore) Create(ctx context.Context, ownerID string, request CreateRequest, key string) (Accepted, error) {
	if err := ValidateCreateRequest(ownerID, request, key); err != nil {
		return Accepted{}, err
	}
	digest, err := hashRequest(request)
	if err != nil {
		return Accepted{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Accepted{}, fmt.Errorf("begin submission: %w", err)
	}
	defer tx.Rollback(ctx)

	var accepted Accepted
	err = tx.QueryRow(ctx, `INSERT INTO submissions.submissions
		(owner_id, task_id, task_version, language, source, idempotency_key, request_hash)
		VALUES ($1,$2,$3,$4,$5,$6,$7)
		ON CONFLICT (owner_id, idempotency_key) DO NOTHING RETURNING id::text`,
		ownerID, request.TaskID, request.TaskVersion, request.Language,
		request.Source, key, digest[:]).Scan(&accepted.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		var previous []byte
		err = tx.QueryRow(ctx, `SELECT s.id::text, r.id::text, s.status, s.request_hash
			FROM submissions.submissions AS s
			JOIN submissions.evaluation_runs AS r ON r.submission_id=s.id AND r.attempt=1
			WHERE s.owner_id=$1 AND s.idempotency_key=$2`, ownerID, key).Scan(
			&accepted.ID, &accepted.RunID, &accepted.Status, &previous)
		if err != nil {
			return Accepted{}, fmt.Errorf("find previous submission: %w", err)
		}
		if !bytes.Equal(previous, digest[:]) {
			return Accepted{}, ErrIdempotencyConflict
		}
		if err := tx.Commit(ctx); err != nil {
			return Accepted{}, fmt.Errorf("commit repeated submission: %w", err)
		}
		return accepted, nil
	}
	if err != nil {
		return Accepted{}, fmt.Errorf("insert submission: %w", err)
	}
	accepted.Created = true
	accepted.Status = "queued"
	if err := tx.QueryRow(ctx, `INSERT INTO submissions.evaluation_runs
		(submission_id, language_profile) VALUES ($1,$2) RETURNING id::text`,
		accepted.ID, languageProfile).Scan(&accepted.RunID); err != nil {
		return Accepted{}, fmt.Errorf("insert evaluation run: %w", err)
	}
	payload, err := json.Marshal(struct {
		SchemaVersion int    `json:"schemaVersion"`
		RunID         string `json:"runId"`
	}{SchemaVersion: 1, RunID: accepted.RunID})
	if err != nil {
		return Accepted{}, fmt.Errorf("encode outbox event: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO submissions.outbox_events (run_id, payload)
		VALUES ($1,$2::jsonb)`, accepted.RunID, string(payload)); err != nil {
		return Accepted{}, fmt.Errorf("insert outbox event: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return Accepted{}, fmt.Errorf("commit submission: %w", err)
	}
	return accepted, nil
}

func ValidateCreateRequest(ownerID string, request CreateRequest, key string) error {
	if strings.TrimSpace(ownerID) == "" || strings.TrimSpace(request.TaskID) == "" || request.TaskVersion < 1 ||
		request.Language != "python" || len(request.Source) == 0 || len(request.Source) > 65536 ||
		!utf8.ValidString(request.Source) || len(key) < 1 || len(key) > 200 || strings.TrimSpace(key) == "" {
		return ErrInvalidSubmission
	}
	return nil
}
