package worker

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/maratdev0210/grading-platform/internal/auth"
	"github.com/maratdev0210/grading-platform/internal/catalog"
	"github.com/maratdev0210/grading-platform/internal/outbox"
	"github.com/maratdev0210/grading-platform/internal/runner"
	"github.com/maratdev0210/grading-platform/internal/submissions"
	amqp "github.com/rabbitmq/amqp091-go"
)

func TestWorkerEndToEnd(t *testing.T) {
	dsn := os.Getenv("WORKER_E2E_DATABASE_URL")
	rabbitURL := os.Getenv("WORKER_E2E_RABBITMQ_URL")
	if dsn == "" || rabbitURL == "" || os.Getenv("RUNNER_TEST_DOCKER") != "1" {
		t.Skip("set WORKER_E2E_DATABASE_URL, WORKER_E2E_RABBITMQ_URL and RUNNER_TEST_DOCKER=1")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := pool.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	var pending int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM submissions.outbox_events WHERE published_at IS NULL`).Scan(&pending); err != nil {
		t.Fatal(err)
	}
	if pending != 0 {
		t.Skip("local database has unrelated pending outbox events")
	}
	connection, err := amqp.Dial(rabbitURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = connection.Close() })
	channel, err := connection.Channel()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = channel.Close() })
	queue, err := channel.QueueDeclare(outbox.EvaluationQueue, true, false, false, false,
		amqp.Table{"x-queue-type": "quorum"})
	if err != nil {
		t.Fatal(err)
	}
	if queue.Messages != 0 || queue.Consumers != 0 {
		t.Skip("evaluation queue is in use; avoid consuming unrelated messages")
	}
	file, err := os.Open("../../fixtures/tasks/max-v1.json")
	if err != nil {
		t.Fatal(err)
	}
	task, err := catalog.DecodeTaskVersion(file)
	_ = file.Close()
	if err != nil {
		t.Fatal(err)
	}
	const token = "0123456789abcdef0123456789abcdef"
	server := httptest.NewServer(catalog.NewHandlerWithInternalToken(catalog.StaticStore{Task: task}, token))
	defer server.Close()
	packages, err := NewHTTPPackageSource(server.URL, token, &http.Client{Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	studentToken, _, err := auth.NewSessionToken()
	if err != nil {
		t.Fatal(err)
	}
	user, err := auth.NewPostgresStore(pool).CreateUser(ctx, "test_e2e_"+studentToken[:16], "test-hash")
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
				t.Errorf("clean up worker end-to-end test: %v", err)
			}
		}
	})
	source := "n=int(input())\nprint(max(map(int,input().split())))\n"
	accepted, err := submissions.NewPostgresStore(pool).Create(ctx, user.ID,
		submissions.CreateRequest{TaskID: "maximum", TaskVersion: 1, Language: "python", Source: source}, "e2e-key")
	if err != nil {
		t.Fatal(err)
	}
	publisher, err := outbox.NewRabbitPublisher(rabbitURL)
	if err != nil {
		t.Fatal(err)
	}
	defer publisher.Close()
	consumerCtx, stopConsumer := context.WithCancel(ctx)
	defer stopConsumer()
	done := make(chan error, 1)
	evaluator := NewEvaluator(NewPostgresStore(pool), packages, runner.NewDockerRunner())
	go func() { done <- Consume(consumerCtx, rabbitURL, evaluator) }()
	delivered, err := outbox.NewPostgresStore(pool).DeliverOne(ctx, publisher)
	if err != nil || !delivered {
		t.Fatalf("publish evaluation event: delivered=%v error=%v", delivered, err)
	}
	var status, verdict, imageDigest string
	var resultCount int
	for ctx.Err() == nil {
		err := pool.QueryRow(ctx, `SELECT r.status, COALESCE(r.verdict,''), COALESCE(r.image_digest,''),
			(SELECT count(*) FROM submissions.test_results WHERE run_id=r.id)
			FROM submissions.evaluation_runs r WHERE r.id=$1`, accepted.RunID).Scan(
			&status, &verdict, &imageDigest, &resultCount)
		if err != nil {
			t.Fatal(err)
		}
		if status == "completed" || status == "technical_error" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	stopConsumer()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("worker consumer: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("worker consumer did not stop")
	}
	if status != "completed" || verdict != "accepted" || resultCount != len(task.Tests) || imageDigest != runner.PythonImage {
		t.Fatalf("worker result: status=%q verdict=%q tests=%d image=%q", status, verdict, resultCount, imageDigest)
	}
	queue, err = channel.QueueInspect(outbox.EvaluationQueue)
	if err != nil || queue.Messages != 0 {
		t.Fatalf("event remained in queue: messages=%d error=%v", queue.Messages, err)
	}
}
