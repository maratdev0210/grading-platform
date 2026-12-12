package worker

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/maratdev0210/grading-platform/internal/auth"
	"github.com/maratdev0210/grading-platform/internal/runner"
	"github.com/maratdev0210/grading-platform/internal/submissions"
)

func TestPostgresRunLeaseAndCompletion(t *testing.T) {
	dsn := os.Getenv("WORKER_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set WORKER_TEST_DATABASE_URL after applying 0003_worker_leases.sql")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := pool.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	token, _, err := auth.NewSessionToken()
	if err != nil {
		t.Fatal(err)
	}
	user, err := auth.NewPostgresStore(pool).CreateUser(ctx, "test_worker_"+token[:16], "test-hash")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanupCtx, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		for _, query := range []string{
			`DELETE FROM submissions.outbox_events WHERE run_id IN
				(SELECT r.id FROM submissions.evaluation_runs r JOIN submissions.submissions s ON s.id=r.submission_id WHERE s.owner_id=$1)`,
			`DELETE FROM submissions.test_results WHERE run_id IN
				(SELECT r.id FROM submissions.evaluation_runs r JOIN submissions.submissions s ON s.id=r.submission_id WHERE s.owner_id=$1)`,
			`DELETE FROM submissions.evaluation_runs WHERE submission_id IN
				(SELECT id FROM submissions.submissions WHERE owner_id=$1)`,
			`DELETE FROM submissions.submissions WHERE owner_id=$1`,
			`DELETE FROM submissions.users WHERE id=$1`,
		} {
			if _, err := pool.Exec(cleanupCtx, query, user.ID); err != nil {
				t.Errorf("clean up worker test: %v", err)
			}
		}
	})
	submissionStore := submissions.NewPostgresStore(pool)
	request := submissions.CreateRequest{TaskID: "maximum", TaskVersion: 1, Language: "python", Source: "print(7)\n"}
	accepted, err := submissionStore.Create(ctx, user.ID, request, "worker-key-1")
	if err != nil {
		t.Fatal(err)
	}
	store := NewPostgresStore(pool)
	claim, err := store.ClaimRun(ctx, accepted.RunID, 30*time.Second)
	if err != nil || claim.SubmissionID != accepted.ID || claim.TaskID != "maximum" || claim.Source != request.Source || claim.LeaseToken == "" {
		t.Fatalf("claim run: %+v, %v", claim, err)
	}
	if _, err := store.ClaimRun(ctx, accepted.RunID, 30*time.Second); !errors.Is(err, ErrRunBusy) {
		t.Fatalf("second worker claimed active run: %v", err)
	}
	if err := store.RenewLease(ctx, accepted.RunID, "00000000-0000-0000-0000-000000000001", 30*time.Second); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("wrong token renewed lease: %v", err)
	}
	if err := store.RenewLease(ctx, accepted.RunID, claim.LeaseToken, 30*time.Second); err != nil {
		t.Fatal(err)
	}
	result := FinalResult{
		Verdict: "accepted", Score: true, PackageSHA256: strings.Repeat("a", 64), ImageDigest: runner.PythonImage,
		Tests: []TestResult{{Index: 0, ID: "sample", Outcome: "passed", DurationMS: 15},
			{Index: 1, ID: "negative", Outcome: "passed", DurationMS: 17}},
	}
	if err := store.FinishRun(ctx, accepted.RunID, claim.LeaseToken, result); err != nil {
		t.Fatal(err)
	}
	if err := store.FinishRun(ctx, accepted.RunID, claim.LeaseToken, result); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("duplicate completion was accepted: %v", err)
	}
	if _, err := store.ClaimRun(ctx, accepted.RunID, 30*time.Second); !errors.Is(err, ErrRunFinished) {
		t.Fatalf("finished run was claimed: %v", err)
	}
	detail, err := submissionStore.Find(ctx, user.ID, accepted.ID)
	if err != nil || detail.Status != "completed" || detail.Verdict == nil || *detail.Verdict != "accepted" || detail.Score == nil || !*detail.Score || detail.TestSummary == nil || detail.TestSummary.Passed != 2 || detail.TestSummary.Total != 2 {
		t.Fatalf("completed submission: %+v, %v", detail, err)
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM submissions.test_results WHERE run_id=$1`, accepted.RunID).Scan(&count); err != nil || count != 2 {
		t.Fatalf("stored test results=%d, error=%v", count, err)
	}

	failed, err := submissionStore.Create(ctx, user.ID, request, "worker-key-failed")
	if err != nil {
		t.Fatal(err)
	}
	failedClaim, err := store.ClaimRun(ctx, failed.RunID, 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.FailRun(ctx, failed.RunID, failedClaim.LeaseToken); err != nil {
		t.Fatal(err)
	}
	failedDetail, err := submissionStore.Find(ctx, user.ID, failed.ID)
	if err != nil || failedDetail.Status != "technical_error" || failedDetail.Verdict == nil || *failedDetail.Verdict != "technical_error" || failedDetail.Score != nil || failedDetail.TestSummary != nil {
		t.Fatalf("technical failure must have no score: %+v, %v", failedDetail, err)
	}
	if _, err := store.ClaimRun(ctx, failed.RunID, 30*time.Second); !errors.Is(err, ErrRunFinished) {
		t.Fatalf("technical failure was claimed again: %v", err)
	}
	if err := store.FailRun(ctx, failed.RunID, failedClaim.LeaseToken); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("duplicate technical failure was accepted: %v", err)
	}

	second, err := submissionStore.Create(ctx, user.ID, request, "worker-key-2")
	if err != nil {
		t.Fatal(err)
	}
	oldClaim, err := store.ClaimRun(ctx, second.RunID, 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE submissions.evaluation_runs SET lease_until=now()-interval '1 second' WHERE id=$1`, second.RunID); err != nil {
		t.Fatal(err)
	}
	newClaim, err := store.ClaimRun(ctx, second.RunID, 30*time.Second)
	if err != nil || newClaim.LeaseToken == oldClaim.LeaseToken {
		t.Fatalf("expired lease was not reclaimed: %+v, %v", newClaim, err)
	}
	if err := store.FinishRun(ctx, second.RunID, oldClaim.LeaseToken, result); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("stale worker completed reclaimed run: %v", err)
	}
	if err := store.ReleaseRun(ctx, second.RunID, newClaim.LeaseToken); err != nil {
		t.Fatal(err)
	}
	var wait sync.WaitGroup
	claims := make(chan error, 2)
	for range 2 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			_, err := store.ClaimRun(ctx, second.RunID, 30*time.Second)
			claims <- err
		}()
	}
	wait.Wait()
	close(claims)
	claimed, busy := 0, 0
	for err := range claims {
		switch {
		case err == nil:
			claimed++
		case errors.Is(err, ErrRunBusy):
			busy++
		default:
			t.Fatalf("concurrent claim error: %v", err)
		}
	}
	if claimed != 1 || busy != 1 {
		t.Fatalf("concurrent claims: claimed=%d busy=%d", claimed, busy)
	}
}
