package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/maratdev0210/grading-platform/internal/outbox"
)

func main() {
	databaseURL := os.Getenv("SUBMISSIONS_DATABASE_URL")
	rabbitURL := os.Getenv("RABBITMQ_URL")
	if databaseURL == "" || rabbitURL == "" {
		log.Fatal("SUBMISSIONS_DATABASE_URL and RABBITMQ_URL are required")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		log.Fatal(err)
	}
	defer pool.Close()
	store := outbox.NewPostgresStore(pool)
	for ctx.Err() == nil {
		publisher, err := outbox.NewRabbitPublisher(rabbitURL)
		if err != nil {
			log.Printf("RabbitMQ unavailable: %v", err)
			pause(ctx, 2*time.Second)
			continue
		}
		log.Print("outbox publisher connected to RabbitMQ")
		for ctx.Err() == nil {
			attemptCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			delivered, err := store.DeliverOne(attemptCtx, publisher)
			cancel()
			if err != nil {
				log.Printf("outbox delivery failed: %v", err)
				break
			}
			if !delivered {
				pause(ctx, 500*time.Millisecond)
			}
		}
		if err := publisher.Close(); err != nil {
			log.Printf("close RabbitMQ connection: %v", err)
		}
		pause(ctx, 2*time.Second)
	}
}

func pause(ctx context.Context, duration time.Duration) {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}
