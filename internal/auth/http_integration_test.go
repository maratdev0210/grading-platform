package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresHTTPLoginAndLogout(t *testing.T) {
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
	token, _, err := NewSessionToken()
	if err != nil {
		t.Fatal(err)
	}
	password := "integration-password"
	hash, err := HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	user, err := store.CreateUser(ctx, "http_test_"+token[:16], hash)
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
	handler, err := NewHandler(store, false)
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "/api/session", strings.NewReader(body))
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	login := request(http.MethodPost, `{"username":"`+user.Username+`","password":"`+password+`"}`, nil)
	if login.Code != http.StatusOK || len(login.Result().Cookies()) != 1 {
		t.Fatalf("login status=%d, body=%s", login.Code, login.Body.String())
	}
	cookie := login.Result().Cookies()[0]
	if current := request(http.MethodGet, "", cookie); current.Code != http.StatusOK {
		t.Fatalf("current session status=%d", current.Code)
	}
	if logout := request(http.MethodDelete, "", cookie); logout.Code != http.StatusNoContent {
		t.Fatalf("logout status=%d", logout.Code)
	}
	if current := request(http.MethodGet, "", cookie); current.Code != http.StatusUnauthorized {
		t.Fatalf("old cookie status=%d", current.Code)
	}
}
