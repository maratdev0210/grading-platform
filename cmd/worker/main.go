package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/maratdev0210/grading-platform/internal/runner"
	"github.com/maratdev0210/grading-platform/internal/worker"
)

func main() {
	databaseURL := os.Getenv("SUBMISSIONS_DATABASE_URL")
	rabbitURL := os.Getenv("RABBITMQ_URL")
	catalogURL := os.Getenv("CATALOG_URL")
	token := os.Getenv("CATALOG_INTERNAL_TOKEN")
	if databaseURL == "" || rabbitURL == "" || catalogURL == "" || token == "" {
		log.Fatal("SUBMISSIONS_DATABASE_URL, RABBITMQ_URL, CATALOG_URL and CATALOG_INTERNAL_TOKEN are required")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		log.Fatal(err)
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		log.Fatal(err)
	}
	packages, err := worker.NewHTTPPackageSource(catalogURL, token, &http.Client{Timeout: 5 * time.Second})
	if err != nil {
		log.Fatal(err)
	}
	evaluator := worker.NewEvaluator(worker.NewPostgresStore(pool), packages, runner.NewDockerRunner())
	for ctx.Err() == nil {
		if err := worker.Consume(ctx, rabbitURL, evaluator); err != nil {
			log.Printf("worker connection failed: %v", err)
		}
		if !pause(ctx, 2*time.Second) {
			return
		}
	}
}

func pause(ctx context.Context, duration time.Duration) bool {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
