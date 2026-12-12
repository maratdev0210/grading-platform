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

func (s *testStore) Lookup(_ context.Context, _ string, request CreateRequest, key string) (Accepted, bool, error) {
	if s.key != key {
		return Accepted{}, false, nil
	}
	if s.request != request {
		return Accepted{}, false, ErrIdempotencyConflict
	}
	return Accepted{ID: "submission-1", RunID: "run-1", Status: "queued"}, true, nil
}

func (s *testStore) List(_ context.Context, ownerID string, limit, offset int) ([]Summary, error) {
	if ownerID != "student-id" || limit != 2 || offset != 1 {
		return nil, errors.New("unexpected list arguments")
	}
	return []Summary{{ID: "record-1", TaskID: "maximum", Status: "completed"}}, nil
}

func (s *testStore) Find(_ context.Context, ownerID, id string) (Detail, error) {
	if ownerID != "student-id" || id != "00000000-0000-0000-0000-000000000001" {
		return Detail{}, ErrSubmissionNotFound
	}
	return Detail{Summary: Summary{ID: id, TaskID: "maximum", Status: "completed"}, Source: "print(7)", RunID: "run-1", TestSummary: &TestSummary{Passed: 5, Total: 6}}, nil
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
	if got := send(body, "key-1", true); got.Code != http.StatusConflict || got.Header().Get("X-Error-Code") != "task_closed" {
		t.Fatalf("closed task status=%d code=%q", got.Code, got.Header().Get("X-Error-Code"))
	}
	catalogStore.task.AcceptingSubmissions = true
	created := send(body, "key-1", true)
	if created.Code != http.StatusAccepted {
		t.Fatalf("created status=%d body=%s", created.Code, created.Body.String())
	}
	if location := created.Header().Get("Location"); location != "/api/submissions/submission-1" {
		t.Fatalf("created location=%q", location)
	}
	var response map[string]any
	if err := json.Unmarshal(created.Body.Bytes(), &response); err != nil || response["id"] != "submission-1" || response["runId"] != "run-1" || response["status"] != "queued" {
		t.Fatalf("created response=%v, error=%v", response, err)
	}
	if got := send(body, "key-1", true); got.Code != http.StatusOK || got.Body.String() != created.Body.String() || got.Header().Get("Location") != created.Header().Get("Location") {
		t.Fatalf("repeat status=%d body=%s", got.Code, got.Body.String())
	}
	catalogStore.task.AcceptingSubmissions = false
	if got := send(body, "key-1", true); got.Code != http.StatusOK || got.Body.String() != created.Body.String() {
		t.Fatalf("repeat after closure status=%d body=%s", got.Code, got.Body.String())
	}
	if got := send(body, "key-2", true); got.Code != http.StatusConflict || got.Header().Get("X-Error-Code") != "task_closed" {
		t.Fatalf("new request after closure status=%d code=%q", got.Code, got.Header().Get("X-Error-Code"))
	}
	changed := `{"taskId":"maximum","taskVersion":1,"language":"python","source":"print(8)\n"}`
	if got := send(changed, "key-1", true); got.Code != http.StatusConflict || got.Header().Get("X-Error-Code") != "idempotency_conflict" {
		t.Fatalf("changed source status=%d code=%q", got.Code, got.Header().Get("X-Error-Code"))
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

func TestReadSubmissionHTTP(t *testing.T) {
	token, digest, err := auth.NewSessionToken()
	if err != nil {
		t.Fatal(err)
	}
	handler := NewHandler(testSessions{digest: digest}, &testStore{}, &testCatalog{}, false)
	send := func(path string, authenticated bool) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, path, nil)
		if authenticated {
			r.AddCookie(&http.Cookie{Name: "grading_session_dev", Value: token})
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	if got := send("/api/submissions?limit=2&offset=1", false); got.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated list status=%d", got.Code)
	}
	if got := send("/api/submissions?limit=101", true); got.Code != http.StatusBadRequest {
		t.Fatalf("invalid limit status=%d", got.Code)
	}
	list := send("/api/submissions?limit=2&offset=1", true)
	if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), `"record-1"`) || strings.Contains(list.Body.String(), "source") {
		t.Fatalf("list status=%d body=%s", list.Code, list.Body.String())
	}
	if got := send("/api/submissions/invalid", true); got.Code != http.StatusNotFound {
		t.Fatalf("invalid id status=%d", got.Code)
	}
	if got := send("/api/submissions/00000000-0000-0000-0000-000000000002", true); got.Code != http.StatusNotFound {
		t.Fatalf("other id status=%d", got.Code)
	}
	detail := send("/api/submissions/00000000-0000-0000-0000-000000000001", true)
	if detail.Code != http.StatusOK || !strings.Contains(detail.Body.String(), `"source":"print(7)"`) || !strings.Contains(detail.Body.String(), `"testSummary":{"passed":5,"total":6}`) || strings.Contains(detail.Body.String(), "testResults") || strings.Contains(detail.Body.String(), "negative") {
		t.Fatalf("detail status=%d body=%s", detail.Code, detail.Body.String())
	}
}
