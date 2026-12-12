package submissions

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/maratdev0210/grading-platform/internal/auth"
)

func TestPostgresCreateIsAtomicAndIdempotent(t *testing.T) {
	dsn := os.Getenv("SUBMISSIONS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set SUBMISSIONS_TEST_DATABASE_URL for the local PostgreSQL integration test")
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
	user, err := auth.NewPostgresStore(pool).CreateUser(ctx, "test_submission_"+token[:16], "test-hash")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanupCtx, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		for _, query := range []string{
			`DELETE FROM submissions.outbox_events WHERE run_id IN
				(SELECT r.id FROM submissions.evaluation_runs r JOIN submissions.submissions s ON s.id=r.submission_id WHERE s.owner_id=$1)`,
			`DELETE FROM submissions.evaluation_runs WHERE submission_id IN
				(SELECT id FROM submissions.submissions WHERE owner_id=$1)`,
			`DELETE FROM submissions.submissions WHERE owner_id=$1`,
			`DELETE FROM submissions.users WHERE id=$1`,
		} {
			if _, err := pool.Exec(cleanupCtx, query, user.ID); err != nil {
				t.Errorf("clean up submission test: %v", err)
			}
		}
	})

	store := NewPostgresStore(pool)
	request := CreateRequest{TaskID: "maximum", TaskVersion: 1, Language: "python", Source: "print(max(map(int, input().split())))\n"}
	first, err := store.Create(ctx, user.ID, request, "key-1")
	if err != nil || !first.Created || first.ID == "" || first.RunID == "" || first.Status != "queued" {
		t.Fatalf("first create: %+v, %v", first, err)
	}
	var runCount, eventCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM submissions.evaluation_runs WHERE submission_id=$1`, first.ID).Scan(&runCount); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM submissions.outbox_events WHERE run_id=$1`, first.RunID).Scan(&eventCount); err != nil {
		t.Fatal(err)
	}
	if runCount != 1 || eventCount != 1 {
		t.Fatalf("expected one run and event, got %d and %d", runCount, eventCount)
	}

	repeated, err := store.Create(ctx, user.ID, request, "key-1")
	if err != nil || repeated.Created || repeated.ID != first.ID || repeated.RunID != first.RunID {
		t.Fatalf("repeated create: %+v, %v", repeated, err)
	}
	lookedUp, found, err := store.Lookup(ctx, user.ID, request, "key-1")
	if err != nil || !found || lookedUp.ID != first.ID || lookedUp.RunID != first.RunID {
		t.Fatalf("look up accepted request: %+v, found=%v, error=%v", lookedUp, found, err)
	}
	if _, found, err := store.Lookup(ctx, user.ID, request, "unused-key"); err != nil || found {
		t.Fatalf("look up unused key: found=%v, error=%v", found, err)
	}
	var wait sync.WaitGroup
	results := make(chan Accepted, 8)
	errorsSeen := make(chan error, 8)
	for range 8 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			result, err := store.Create(ctx, user.ID, request, "key-1")
			results <- result
			errorsSeen <- err
		}()
	}
	wait.Wait()
	close(results)
	close(errorsSeen)
	for err := range errorsSeen {
		if err != nil {
			t.Fatalf("concurrent create: %v", err)
		}
	}
	for result := range results {
		if result.Created || result.ID != first.ID || result.RunID != first.RunID {
			t.Fatalf("concurrent create returned different run: %+v", result)
		}
	}
	changed := request
	changed.Source = "print(42)\n"
	if _, _, err := store.Lookup(ctx, user.ID, changed, "key-1"); !errors.Is(err, ErrIdempotencyConflict) {
		t.Fatalf("expected lookup conflict, got %v", err)
	}
	if _, err := store.Create(ctx, user.ID, changed, "key-1"); !errors.Is(err, ErrIdempotencyConflict) {
		t.Fatalf("expected idempotency conflict, got %v", err)
	}
	second, err := store.Create(ctx, user.ID, changed, "key-2")
	if err != nil || !second.Created || second.ID == first.ID {
		t.Fatalf("second create: %+v, %v", second, err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM submissions.evaluation_runs WHERE submission_id=$1`, first.ID).Scan(&runCount); err != nil {
		t.Fatal(err)
	}
	if runCount != 1 {
		t.Fatalf("concurrent retries created %d runs", runCount)
	}
	if _, err := pool.Exec(ctx, `UPDATE submissions.submissions SET status='running' WHERE id=$1`, first.ID); err != nil {
		t.Fatal(err)
	}
	updated, err := store.Create(ctx, user.ID, request, "key-1")
	if err != nil || updated.Created || updated.Status != "running" {
		t.Fatalf("repeated create after status update: %+v, %v", updated, err)
	}
	other, err := auth.NewPostgresStore(pool).CreateUser(ctx, "test_other_"+token[:16], "test-hash")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanupCtx, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if _, err := pool.Exec(cleanupCtx, `DELETE FROM submissions.users WHERE id=$1`, other.ID); err != nil {
			t.Errorf("delete other test user: %v", err)
		}
	})
	page, err := store.List(ctx, user.ID, 1, 0)
	if err != nil || len(page) != 1 || page[0].ID != second.ID {
		t.Fatalf("first history page: %+v, %v", page, err)
	}
	page, err = store.List(ctx, user.ID, 1, 1)
	if err != nil || len(page) != 1 || page[0].ID != first.ID {
		t.Fatalf("second history page: %+v, %v", page, err)
	}
	page, err = store.List(ctx, other.ID, 20, 0)
	if err != nil || len(page) != 0 {
		t.Fatalf("other user history: %+v, %v", page, err)
	}
	if _, err := store.Find(ctx, other.ID, first.ID); !errors.Is(err, ErrSubmissionNotFound) {
		t.Fatalf("other user accessed submission: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE submissions.evaluation_runs SET status='completed', verdict='accepted', score=true WHERE id=$1`, first.RunID); err != nil {
		t.Fatal(err)
	}
	detail, err := store.Find(ctx, user.ID, first.ID)
	if err != nil || detail.Source != request.Source || detail.RunID != first.RunID ||
		detail.Verdict == nil || *detail.Verdict != "accepted" || detail.Score == nil || !*detail.Score {
		t.Fatalf("owner submission detail: %+v, %v", detail, err)
	}
}
