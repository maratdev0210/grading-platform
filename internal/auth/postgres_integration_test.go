package auth

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresSessionLifecycle(t *testing.T) {
	dsn := os.Getenv("SUBMISSIONS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set SUBMISSIONS_TEST_DATABASE_URL for the local PostgreSQL integration test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := pool.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	store := NewPostgresStore(pool)
	token, digest, err := NewSessionToken()
	if err != nil {
		t.Fatal(err)
	}
	user, err := store.CreateUser(ctx, "test_"+token[:16], "test-hash")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanupCtx, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if _, err := pool.Exec(cleanupCtx, `DELETE FROM submissions.users WHERE id=$1`, user.ID); err != nil {
			t.Errorf("delete test user: %v", err)
		}
	})

	found, err := store.FindUser(ctx, user.Username)
	if err != nil || found.ID != user.ID {
		t.Fatalf("find user: %+v, %v", found, err)
	}
	if err := store.SaveSession(ctx, user.ID, digest, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	derived, err := SessionTokenHash(token)
	if err != nil || derived != digest {
		t.Fatal("session token digest mismatch")
	}
	found, err = store.UserBySession(ctx, derived)
	if err != nil || found.ID != user.ID {
		t.Fatalf("find session owner: %+v, %v", found, err)
	}
	if err := store.DeleteSession(ctx, digest); err != nil {
		t.Fatal(err)
	}
	if _, err := store.UserBySession(ctx, digest); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("deleted session still works: %v", err)
	}
}
