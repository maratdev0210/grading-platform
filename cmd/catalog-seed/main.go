package main

import (
	"bytes"
	"context"
	"log"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/maratdev0210/grading-platform/internal/catalog"
)

func main() {
	dsn := os.Getenv("CATALOG_DATABASE_URL")
	if dsn == "" {
		log.Fatal("CATALOG_DATABASE_URL is required")
	}
	seedPath := os.Getenv("TASK_SEED_FILE")
	if seedPath == "" {
		seedPath = "fixtures/tasks/max-v1.json"
	}
	source, err := os.ReadFile(seedPath)
	if err != nil {
		log.Fatal(err)
	}
	task, err := catalog.DecodeTaskVersion(bytes.NewReader(source))
	if err != nil {
		log.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		log.Fatal(err)
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		log.Fatal(err)
	}
	if err := catalog.NewPostgresStore(pool).ImportVersion(ctx, source); err != nil {
		log.Fatal(err)
	}
	log.Printf("imported task %s version %d", task.TaskID, task.Version)
}
