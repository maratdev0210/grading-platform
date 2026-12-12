package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/maratdev0210/grading-platform/internal/auth"
	"github.com/maratdev0210/grading-platform/internal/submissions"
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
	authStore := auth.NewPostgresStore(pool)
	sessionHandler, err := auth.NewHandler(authStore, secure)
	if err != nil {
		log.Fatal(err)
	}
	catalogURL := os.Getenv("CATALOG_URL")
	if catalogURL == "" {
		catalogURL = "http://127.0.0.1:8081"
	}
	catalog, err := submissions.NewHTTPCatalog(catalogURL, &http.Client{Timeout: 3 * time.Second})
	if err != nil {
		log.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		checkCtx, stop := context.WithTimeout(r.Context(), time.Second)
		defer stop()
		if err := pool.Ping(checkCtx); err != nil {
			http.Error(w, "database unavailable", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	mux.Handle("/api/session", sessionHandler)
	submissionHandler := submissions.NewHandler(authStore, submissions.NewPostgresStore(pool), catalog, secure)
	mux.Handle("/api/submissions", submissionHandler)
	mux.Handle("/api/submissions/", submissionHandler)
	addr := os.Getenv("SUBMISSIONS_ADDR")
	if addr == "" {
		addr = ":8082"
	}
	server := &http.Server{
		Addr: addr, Handler: mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
	}
	log.Printf("submissions service listening on %s", addr)
	log.Fatal(server.ListenAndServe())
}
