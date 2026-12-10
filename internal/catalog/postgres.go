package catalog

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrVersionConflict = errors.New("task version already exists with different content")

type PostgresStore struct {
	pool *pgxpool.Pool
}

func NewPostgresStore(pool *pgxpool.Pool) *PostgresStore {
	return &PostgresStore{pool: pool}
}

// ImportVersion inserts the version, acceptance state, and ordered tests atomically.
// Repeating an import with identical source bytes leaves the existing version intact.
func (s *PostgresStore) ImportVersion(ctx context.Context, source []byte) error {
	if len(source) == 0 {
		return errors.New("task source is empty")
	}
	task, err := DecodeTaskVersion(bytes.NewReader(source))
	if err != nil {
		return err
	}
	sum := sha256.Sum256(source)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin task import: %w", err)
	}
	defer tx.Rollback(ctx)

	command, err := tx.Exec(ctx, `
		INSERT INTO catalog.task_versions
		(task_id, version, title, statement, language, compare_mode,
		 wall_time_ms, memory_mib, output_bytes, source_sha256)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
		ON CONFLICT (task_id, version) DO NOTHING`,
		task.TaskID, task.Version, task.Title, task.Statement, task.Language,
		task.CompareMode, task.Limits.WallTimeMS, task.Limits.MemoryMiB,
		task.Limits.OutputBytes, sum[:])
	if err != nil {
		return fmt.Errorf("insert task version: %w", err)
	}
	if command.RowsAffected() == 0 {
		var existing []byte
		if err := tx.QueryRow(ctx, `SELECT source_sha256 FROM catalog.task_versions
			WHERE task_id=$1 AND version=$2`, task.TaskID, task.Version).Scan(&existing); err != nil {
			return fmt.Errorf("read existing task version: %w", err)
		}
		if !bytes.Equal(existing, sum[:]) {
			return ErrVersionConflict
		}
		return tx.Commit(ctx)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO catalog.task_acceptance
		(task_id, version, accepting_submissions) VALUES ($1,$2,$3)`,
		task.TaskID, task.Version, task.AcceptingSubmissions); err != nil {
		return fmt.Errorf("insert task acceptance: %w", err)
	}
	for index, test := range task.Tests {
		if _, err := tx.Exec(ctx, `INSERT INTO catalog.task_tests
			(task_id, version, test_index, test_id, input, expected_output, required, visible)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, task.TaskID, task.Version,
			index, test.ID, test.Input, test.ExpectedOutput, test.Required, test.Visible); err != nil {
			return fmt.Errorf("insert test %q: %w", test.ID, err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit task import: %w", err)
	}
	return nil
}

func (s *PostgresStore) FindVersion(ctx context.Context, id string, version int) (TaskVersion, error) {
	task := TaskVersion{TaskID: id, Version: version}
	err := s.pool.QueryRow(ctx, `SELECT v.title, v.statement, v.language, v.compare_mode,
		a.accepting_submissions, v.wall_time_ms, v.memory_mib, v.output_bytes
		FROM catalog.task_versions AS v
		JOIN catalog.task_acceptance AS a USING (task_id, version)
		WHERE v.task_id=$1 AND v.version=$2`, id, version).Scan(
		&task.Title, &task.Statement, &task.Language, &task.CompareMode,
		&task.AcceptingSubmissions, &task.Limits.WallTimeMS,
		&task.Limits.MemoryMiB, &task.Limits.OutputBytes)
	if errors.Is(err, pgx.ErrNoRows) {
		return TaskVersion{}, ErrTaskNotFound
	}
	if err != nil {
		return TaskVersion{}, fmt.Errorf("read task version: %w", err)
	}
	rows, err := s.pool.Query(ctx, `SELECT test_id, input, expected_output, required, visible
		FROM catalog.task_tests WHERE task_id=$1 AND version=$2 ORDER BY test_index`, id, version)
	if err != nil {
		return TaskVersion{}, fmt.Errorf("read task tests: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var test TestCase
		if err := rows.Scan(&test.ID, &test.Input, &test.ExpectedOutput,
			&test.Required, &test.Visible); err != nil {
			return TaskVersion{}, fmt.Errorf("scan task test: %w", err)
		}
		task.Tests = append(task.Tests, test)
	}
	if err := rows.Err(); err != nil {
		return TaskVersion{}, fmt.Errorf("iterate task tests: %w", err)
	}
	return task, nil
}
