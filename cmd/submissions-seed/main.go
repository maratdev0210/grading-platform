package main

import (
	"context"
	"errors"
	"log"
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
	passwords := []struct {
		username string
		envName  string
	}{
		{username: "student1", envName: "STUDENT1_PASSWORD"},
		{username: "student2", envName: "STUDENT2_PASSWORD"},
	}
	hashes := make([]string, len(passwords))
	seenPasswords := make(map[string]bool, len(passwords))
	for i, account := range passwords {
		password := os.Getenv(account.envName)
		if password == "" {
			log.Fatalf("%s is required", account.envName)
		}
		if seenPasswords[password] {
			log.Fatal("student passwords must differ")
		}
		seenPasswords[password] = true
		var err error
		hashes[i], err = auth.HashPassword(password)
		if err != nil {
			log.Fatalf("invalid %s: %v", account.envName, err)
		}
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
	store := auth.NewPostgresStore(pool)
	for i, account := range passwords {
		_, err := store.CreateUser(ctx, account.username, hashes[i])
		if errors.Is(err, auth.ErrUserExists) {
			log.Printf("%s already exists; password left unchanged", account.username)
			continue
		}
		if err != nil {
			log.Fatal(err)
		}
		log.Printf("created %s", account.username)
	}
}
