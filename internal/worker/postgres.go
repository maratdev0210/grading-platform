package worker

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrRunNotFound = errors.New("evaluation run not found")
	ErrRunBusy     = errors.New("evaluation run is held by another worker")
	ErrRunFinished = errors.New("evaluation run already finished")
	ErrLeaseLost   = errors.New("evaluation run lease lost")
)

type ClaimedRun struct {
	ID           string
	SubmissionID string
	LeaseToken   string
	TaskID       string
	TaskVersion  int
	Language     string
	Source       string
	Attempt      int
}

type TestResult struct {
	Index         int
	ID            string
	Outcome       string
	DurationMS    int
	MemoryPeakKiB *int64
}

type FinalResult struct {
	Verdict       string
	Score         bool
	PackageSHA256 string
	ImageDigest   string
	Tests         []TestResult
}

type PostgresStore struct {
	pool *pgxpool.Pool
}

func NewPostgresStore(pool *pgxpool.Pool) *PostgresStore {
	return &PostgresStore{pool: pool}
}

func (s *PostgresStore) ClaimRun(ctx context.Context, runID string, lease time.Duration) (ClaimedRun, error) {
	seconds, err := leaseSeconds(lease)
	if err != nil {
		return ClaimedRun{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ClaimedRun{}, fmt.Errorf("begin run claim: %w", err)
	}
	defer tx.Rollback(ctx)
	var run ClaimedRun
	err = tx.QueryRow(ctx, `UPDATE submissions.evaluation_runs
		SET status='running', lease_token=gen_random_uuid(),
			lease_until=now()+make_interval(secs => $2),
			started_at=COALESCE(started_at, now())
		WHERE id=$1 AND (status='queued' OR
			(status='running' AND (lease_until IS NULL OR lease_until < now())))
		RETURNING id::text, submission_id::text, lease_token::text, attempt`,
		runID, seconds).Scan(&run.ID, &run.SubmissionID, &run.LeaseToken, &run.Attempt)
	if errors.Is(err, pgx.ErrNoRows) {
		var status string
		if err := tx.QueryRow(ctx, `SELECT status FROM submissions.evaluation_runs WHERE id=$1`, runID).Scan(&status); errors.Is(err, pgx.ErrNoRows) {
			return ClaimedRun{}, ErrRunNotFound
		} else if err != nil {
			return ClaimedRun{}, fmt.Errorf("check run status: %w", err)
		}
		if status == "running" {
			return ClaimedRun{}, ErrRunBusy
		}
		return ClaimedRun{}, ErrRunFinished
	}
	if err != nil {
		return ClaimedRun{}, fmt.Errorf("claim evaluation run: %w", err)
	}
	if err := tx.QueryRow(ctx, `UPDATE submissions.submissions SET status='running', updated_at=now()
		WHERE id=$1 RETURNING task_id, task_version, language, source`, run.SubmissionID).Scan(
		&run.TaskID, &run.TaskVersion, &run.Language, &run.Source); err != nil {
		return ClaimedRun{}, fmt.Errorf("read claimed submission: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return ClaimedRun{}, fmt.Errorf("commit run claim: %w", err)
	}
	return run, nil
}

func (s *PostgresStore) RenewLease(ctx context.Context, runID, token string, lease time.Duration) error {
	seconds, err := leaseSeconds(lease)
	if err != nil {
		return err
	}
	command, err := s.pool.Exec(ctx, `UPDATE submissions.evaluation_runs
		SET lease_until=now()+make_interval(secs => $3)
		WHERE id=$1 AND lease_token=$2 AND status='running' AND lease_until > now()`, runID, token, seconds)
	if err != nil {
		return fmt.Errorf("renew run lease: %w", err)
	}
	if command.RowsAffected() == 0 {
		return ErrLeaseLost
	}
	return nil
}

func (s *PostgresStore) ReleaseRun(ctx context.Context, runID, token string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin run release: %w", err)
	}
	defer tx.Rollback(ctx)
	var submissionID string
	err = tx.QueryRow(ctx, `UPDATE submissions.evaluation_runs
		SET status='queued', lease_token=NULL, lease_until=NULL
		WHERE id=$1 AND lease_token=$2 AND status='running'
		RETURNING submission_id::text`, runID, token).Scan(&submissionID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrLeaseLost
	}
	if err != nil {
		return fmt.Errorf("release run lease: %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE submissions.submissions
		SET status='queued', updated_at=now() WHERE id=$1`, submissionID); err != nil {
		return fmt.Errorf("release submission: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit run release: %w", err)
	}
	return nil
}

// FailRun records an infrastructure failure without assigning a score to the code.
func (s *PostgresStore) FailRun(ctx context.Context, runID, token string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin technical failure: %w", err)
	}
	defer tx.Rollback(ctx)
	var submissionID string
	err = tx.QueryRow(ctx, `UPDATE submissions.evaluation_runs
		SET status='technical_error', verdict='technical_error', score=NULL,
			finished_at=now(), lease_token=NULL, lease_until=NULL
		WHERE id=$1 AND lease_token=$2 AND status='running' AND lease_until > now()
		RETURNING submission_id::text`, runID, token).Scan(&submissionID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrLeaseLost
	}
	if err != nil {
		return fmt.Errorf("record technical failure: %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE submissions.submissions
		SET status='technical_error', updated_at=now() WHERE id=$1`, submissionID); err != nil {
		return fmt.Errorf("update failed submission: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit technical failure: %w", err)
	}
	return nil
}

func (s *PostgresStore) FinishRun(ctx context.Context, runID, token string, result FinalResult) error {
	packageHash, err := hex.DecodeString(result.PackageSHA256)
	if err != nil || len(packageHash) != 32 || strings.TrimSpace(result.ImageDigest) == "" || !validVerdict(result.Verdict) {
		return errors.New("invalid final result")
	}
	for index, test := range result.Tests {
		if test.Index != index || strings.TrimSpace(test.ID) == "" || test.DurationMS < 0 || !validOutcome(test.Outcome) ||
			(test.MemoryPeakKiB != nil && *test.MemoryPeakKiB < 0) {
			return errors.New("invalid test result")
		}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin run completion: %w", err)
	}
	defer tx.Rollback(ctx)
	var submissionID string
	err = tx.QueryRow(ctx, `SELECT submission_id::text FROM submissions.evaluation_runs
		WHERE id=$1 AND lease_token=$2 AND status='running' AND lease_until > now()
		FOR UPDATE`, runID, token).Scan(&submissionID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrLeaseLost
	}
	if err != nil {
		return fmt.Errorf("lock claimed run: %w", err)
	}
	for _, test := range result.Tests {
		if _, err := tx.Exec(ctx, `INSERT INTO submissions.test_results
			(run_id, test_index, test_id, outcome, duration_ms, memory_peak_kib)
			VALUES ($1,$2,$3,$4,$5,$6)`, runID, test.Index, test.ID, test.Outcome,
			test.DurationMS, test.MemoryPeakKiB); err != nil {
			return fmt.Errorf("store test result: %w", err)
		}
	}
	status := "completed"
	var score any = result.Score
	if result.Verdict == "technical_error" {
		status = "technical_error"
		score = nil
	}
	if _, err := tx.Exec(ctx, `UPDATE submissions.evaluation_runs
		SET status=$3, verdict=$4, score=$5, test_package_sha256=$6,
			image_digest=$7, finished_at=now(), lease_token=NULL, lease_until=NULL
		WHERE id=$1 AND lease_token=$2`, runID, token, status, result.Verdict,
		score, packageHash, result.ImageDigest); err != nil {
		return fmt.Errorf("finish evaluation run: %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE submissions.submissions
		SET status=$2, updated_at=now() WHERE id=$1`, submissionID, status); err != nil {
		return fmt.Errorf("finish submission: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit evaluation result: %w", err)
	}
	return nil
}

func leaseSeconds(lease time.Duration) (int, error) {
	if lease < time.Second || lease > time.Hour || lease%time.Second != 0 {
		return 0, errors.New("lease must be whole seconds between 1 second and 1 hour")
	}
	return int(lease / time.Second), nil
}

func validVerdict(verdict string) bool {
	switch verdict {
	case "accepted", "wrong_answer", "runtime_error", "time_limit", "memory_limit", "output_limit", "technical_error":
		return true
	default:
		return false
	}
}

func validOutcome(outcome string) bool {
	switch outcome {
	case "passed", "wrong_answer", "runtime_error", "time_limit", "memory_limit", "output_limit", "not_run":
		return true
	default:
		return false
	}
}
