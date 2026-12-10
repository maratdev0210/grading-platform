package submissions

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/maratdev0210/grading-platform/internal/auth"
	"github.com/maratdev0210/grading-platform/internal/catalog"
)

type testSessions struct {
	digest [32]byte
}

func (s testSessions) UserBySession(_ context.Context, digest [32]byte) (auth.User, error) {
	if digest != s.digest {
		return auth.User{}, auth.ErrSessionNotFound
	}
	return auth.User{ID: "student-id", Username: "student1"}, nil
}

type testCatalog struct {
	task TaskStatus
	err  error
}

func (c *testCatalog) FindVersion(_ context.Context, _ string, _ int) (TaskStatus, error) {
	return c.task, c.err
}

type testStore struct {
	request CreateRequest
	key     string
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func (s *testStore) Create(_ context.Context, _ string, request CreateRequest, key string) (Accepted, error) {
	if s.key == key {
		if s.request != request {
			return Accepted{}, ErrIdempotencyConflict
		}
		return Accepted{ID: "submission-1", RunID: "run-1", Status: "queued"}, nil
	}
	s.key, s.request = key, request
	return Accepted{ID: "submission-1", RunID: "run-1", Status: "queued", Created: true}, nil
}

func TestCreateSubmissionHTTP(t *testing.T) {
	token, digest, err := auth.NewSessionToken()
	if err != nil {
		t.Fatal(err)
	}
	catalogStore := &testCatalog{task: TaskStatus{TaskID: "maximum", Version: 1, Language: "python", AcceptingSubmissions: true}}
	store := &testStore{}
	handler := NewHandler(testSessions{digest: digest}, store, catalogStore, false)
	send := func(body, key string, authenticated bool) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, "/api/submissions", strings.NewReader(body))
		if key != "" {
			r.Header.Set("Idempotency-Key", key)
		}
		if authenticated {
			r.AddCookie(&http.Cookie{Name: "grading_session_dev", Value: token})
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	body := `{"taskId":"maximum","taskVersion":1,"language":"python","source":"print(7)\n"}`
	if got := send(body, "key-1", false); got.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status=%d", got.Code)
	}
	if got := send(body, "", true); got.Code != http.StatusBadRequest {
		t.Fatalf("missing idempotency key status=%d", got.Code)
	}
	if got := send(`{"taskId":"maximum","taskVersion":1,"language":"javascript","source":"x"}`, "key-1", true); got.Code != http.StatusBadRequest {
		t.Fatalf("unsupported language status=%d", got.Code)
	}
	catalogStore.err = ErrTaskNotFound
	if got := send(body, "key-1", true); got.Code != http.StatusNotFound {
		t.Fatalf("missing task status=%d", got.Code)
	}
	catalogStore.err = errors.New("connection failed")
	if got := send(body, "key-1", true); got.Code != http.StatusServiceUnavailable {
		t.Fatalf("catalog failure status=%d", got.Code)
	}
	catalogStore.err = nil
	catalogStore.task.AcceptingSubmissions = false
	if got := send(body, "key-1", true); got.Code != http.StatusConflict {
		t.Fatalf("closed task status=%d", got.Code)
	}
	catalogStore.task.AcceptingSubmissions = true
	created := send(body, "key-1", true)
	if created.Code != http.StatusCreated {
		t.Fatalf("created status=%d body=%s", created.Code, created.Body.String())
	}
	var response map[string]any
	if err := json.Unmarshal(created.Body.Bytes(), &response); err != nil || response["id"] != "submission-1" || response["runId"] != "run-1" || response["status"] != "queued" {
		t.Fatalf("created response=%v, error=%v", response, err)
	}
	if got := send(body, "key-1", true); got.Code != http.StatusOK || got.Body.String() != created.Body.String() {
		t.Fatalf("repeat status=%d body=%s", got.Code, got.Body.String())
	}
	changed := `{"taskId":"maximum","taskVersion":1,"language":"python","source":"print(8)\n"}`
	if got := send(changed, "key-1", true); got.Code != http.StatusConflict {
		t.Fatalf("changed source status=%d", got.Code)
	}
}

func TestHTTPCatalogReadsPublicVersion(t *testing.T) {
	handler := catalog.NewHandler(catalog.StaticStore{Task: catalog.TaskVersion{
		TaskID: "maximum", Version: 1, Language: "python", AcceptingSubmissions: true,
	}})
	httpClient := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w.Result(), nil
	})}
	client, err := NewHTTPCatalog("http://catalog.test", httpClient)
	if err != nil {
		t.Fatal(err)
	}
	task, err := client.FindVersion(context.Background(), "maximum", 1)
	if err != nil || task.TaskID != "maximum" || !task.AcceptingSubmissions {
		t.Fatalf("public task=%+v, error=%v", task, err)
	}
	if _, err := client.FindVersion(context.Background(), "maximum", 2); !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("missing version error=%v", err)
	}
}
