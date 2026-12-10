package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/maratdev0210/grading-platform/internal/auth"
)

func main() {
	dsn := os.Getenv("SUBMISSIONS_DATABASE_URL")
	if dsn == "" {
		log.Fatal("SUBMISSIONS_DATABASE_URL is required")
	}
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
	secure := os.Getenv("SUBMISSIONS_INSECURE_COOKIE") != "1"
	handler, err := auth.NewHandler(auth.NewPostgresStore(pool), secure)
	if err != nil {
		log.Fatal(err)
	}
	addr := os.Getenv("SUBMISSIONS_ADDR")
	if addr == "" {
		addr = ":8082"
	}
	server := &http.Server{
		Addr: addr, Handler: handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
	}
	log.Printf("submissions service listening on %s", addr)
	log.Fatal(server.ListenAndServe())
}
