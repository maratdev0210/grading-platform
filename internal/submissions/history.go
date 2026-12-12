package submissions

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

var ErrSubmissionNotFound = errors.New("submission not found")

type Summary struct {
	ID          string    `json:"id"`
	TaskID      string    `json:"taskId"`
	TaskVersion int       `json:"taskVersion"`
	Language    string    `json:"language"`
	Status      string    `json:"status"`
	Verdict     *string   `json:"verdict"`
	Score       *bool     `json:"score"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

type Detail struct {
	Summary
	Source      string       `json:"source"`
	RunID       string       `json:"runId"`
	RunStatus   string       `json:"runStatus"`
	Attempt     int          `json:"attempt"`
	TestSummary *TestSummary `json:"testSummary,omitempty"`
}

type TestSummary struct {
	Passed int `json:"passed"`
	Total  int `json:"total"`
}

type rowScanner interface {
	Scan(...any) error
}

func scanSummary(row rowScanner) (Summary, error) {
	var result Summary
	var verdict sql.NullString
	var score sql.NullBool
	err := row.Scan(&result.ID, &result.TaskID, &result.TaskVersion, &result.Language,
		&result.Status, &verdict, &score, &result.CreatedAt, &result.UpdatedAt)
	if err != nil {
		return Summary{}, err
	}
	if verdict.Valid {
		result.Verdict = &verdict.String
	}
	if score.Valid {
		result.Score = &score.Bool
	}
	return result, nil
}

func (s *PostgresStore) List(ctx context.Context, ownerID string, limit, offset int) ([]Summary, error) {
	rows, err := s.pool.Query(ctx, `SELECT s.id::text, s.task_id, s.task_version, s.language,
		s.status, r.verdict, r.score, s.created_at, s.updated_at
		FROM submissions.submissions AS s
		JOIN LATERAL (
			SELECT verdict, score FROM submissions.evaluation_runs
			WHERE submission_id=s.id ORDER BY attempt DESC LIMIT 1
		) AS r ON true
		WHERE s.owner_id=$1
		ORDER BY s.created_at DESC, s.id DESC LIMIT $2 OFFSET $3`, ownerID, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("list submissions: %w", err)
	}
	defer rows.Close()
	result := make([]Summary, 0, limit)
	for rows.Next() {
		item, err := scanSummary(rows)
		if err != nil {
			return nil, fmt.Errorf("read submission summary: %w", err)
		}
		result = append(result, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read submission history: %w", err)
	}
	return result, nil
}

func (s *PostgresStore) Find(ctx context.Context, ownerID, submissionID string) (Detail, error) {
	var detail Detail
	var verdict sql.NullString
	var score sql.NullBool
	var passed, total int
	err := s.pool.QueryRow(ctx, `SELECT s.id::text, s.task_id, s.task_version, s.language,
		s.status, r.verdict, r.score, s.created_at, s.updated_at,
		s.source, r.id::text, r.status, r.attempt, tests.passed, tests.total
		FROM submissions.submissions AS s
		JOIN LATERAL (
			SELECT id, status, verdict, score, attempt FROM submissions.evaluation_runs
			WHERE submission_id=s.id ORDER BY attempt DESC LIMIT 1
		) AS r ON true
		LEFT JOIN LATERAL (
			SELECT count(*) FILTER (WHERE outcome='passed')::int AS passed,
				count(*)::int AS total
			FROM submissions.test_results WHERE run_id=r.id
		) AS tests ON true
		WHERE s.owner_id=$1 AND s.id=$2`, ownerID, submissionID).Scan(
		&detail.ID, &detail.TaskID, &detail.TaskVersion, &detail.Language,
		&detail.Status, &verdict, &score, &detail.CreatedAt, &detail.UpdatedAt,
		&detail.Source, &detail.RunID, &detail.RunStatus, &detail.Attempt, &passed, &total)
	if errors.Is(err, pgx.ErrNoRows) {
		return Detail{}, ErrSubmissionNotFound
	}
	if err != nil {
		return Detail{}, fmt.Errorf("find submission: %w", err)
	}
	if verdict.Valid {
		detail.Verdict = &verdict.String
	}
	if score.Valid {
		detail.Score = &score.Bool
	}
	if detail.Status == "completed" {
		detail.TestSummary = &TestSummary{Passed: passed, Total: total}
	}
	return detail, nil
}
