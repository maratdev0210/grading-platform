package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/maratdev0210/grading-platform/internal/catalog"
)

func main() {
	var store catalog.Store
	if dsn := os.Getenv("CATALOG_DATABASE_URL"); dsn != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		pool, err := pgxpool.New(ctx, dsn)
		if err != nil {
			log.Fatal(err)
		}
		defer pool.Close()
		if err := pool.Ping(ctx); err != nil {
			log.Fatal(err)
		}
		store = catalog.NewPostgresStore(pool)
	} else {
		if os.Getenv("CATALOG_ALLOW_STATIC_SEED") != "1" {
			log.Fatal("CATALOG_DATABASE_URL is required; set CATALOG_ALLOW_STATIC_SEED=1 only for local seed mode")
		}
		seedPath := os.Getenv("TASK_SEED_FILE")
		if seedPath == "" {
			seedPath = "fixtures/tasks/max-v1.json"
		}
		file, err := os.Open(seedPath)
		if err != nil {
			log.Fatal(err)
		}
		task, err := catalog.DecodeTaskVersion(file)
		_ = file.Close()
		if err != nil {
			log.Fatal(err)
		}
		store = catalog.StaticStore{Task: task}
		log.Print("CATALOG_DATABASE_URL is unset; serving seed file without persistence")
	}

	addr := os.Getenv("CATALOG_ADDR")
	if addr == "" {
		addr = ":8081"
	}
	log.Printf("catalog listening on %s", addr)
	internalToken := os.Getenv("CATALOG_INTERNAL_TOKEN")
	if internalToken != "" && len(internalToken) < 32 {
		log.Fatal("CATALOG_INTERNAL_TOKEN must contain at least 32 bytes")
	}
	log.Fatal(http.ListenAndServe(addr, catalog.NewHandlerWithInternalToken(store, internalToken)))
}
