package catalog

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresInternalAndPublicTaskViews(t *testing.T) {
	dsn := os.Getenv("CATALOG_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set CATALOG_TEST_DATABASE_URL after importing fixtures/tasks/max-v1.json")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := pool.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	const token = "0123456789abcdef0123456789abcdef"
	handler := NewHandlerWithInternalToken(NewPostgresStore(pool), token)
	internalRequest := httptest.NewRequest(http.MethodGet, "/internal/tasks/maximum/versions/1", nil)
	internalRequest.Header.Set("Authorization", "Bearer "+token)
	internal := httptest.NewRecorder()
	handler.ServeHTTP(internal, internalRequest)
	if internal.Code != http.StatusOK {
		t.Fatalf("internal status=%d body=%s", internal.Code, internal.Body.String())
	}
	var pkg HashedEvaluationPackage
	if err := json.Unmarshal(internal.Body.Bytes(), &pkg); err != nil {
		t.Fatal(err)
	}
	if len(pkg.Tests) != 6 || pkg.Tests[1].Visible || pkg.Tests[1].ExpectedOutput != "-3\n" {
		t.Fatalf("internal package missing hidden tests: %+v", pkg.Tests)
	}
	public := httptest.NewRecorder()
	handler.ServeHTTP(public, httptest.NewRequest(http.MethodGet, "/api/tasks/maximum/versions/1", nil))
	if public.Code != http.StatusOK {
		t.Fatalf("public status=%d body=%s", public.Code, public.Body.String())
	}
	var task PublicTask
	if err := json.Unmarshal(public.Body.Bytes(), &task); err != nil {
		t.Fatal(err)
	}
	if len(task.Examples) != 1 || task.Examples[0].ExpectedOutput != "7\n" {
		t.Fatalf("public examples=%+v", task.Examples)
	}
}
