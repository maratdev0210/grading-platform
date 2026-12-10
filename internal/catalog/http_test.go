package catalog

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestPublicTaskDoesNotExposeHiddenTests(t *testing.T) {
	file, err := os.Open("../../fixtures/tasks/max-v1.json")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	task, err := DecodeTaskVersion(file)
	if err != nil {
		t.Fatal(err)
	}

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/tasks/maximum/versions/1", nil)
	NewHandler(StaticStore{Task: task}).ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if strings.Contains(recorder.Body.String(), "-8 -3 -5") || strings.Contains(recorder.Body.String(), "-12") {
		t.Fatal("hidden test input leaked through the public endpoint")
	}
	var public PublicTask
	if err := json.Unmarshal(recorder.Body.Bytes(), &public); err != nil {
		t.Fatal(err)
	}
	if len(public.Examples) != 1 || public.Examples[0].ExpectedOutput != "7\n" {
		t.Fatalf("unexpected public examples: %+v", public.Examples)
	}
}

func TestUnknownTaskVersion(t *testing.T) {
	handler := NewHandler(StaticStore{Task: TaskVersion{TaskID: "maximum", Version: 1}})
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/tasks/maximum/versions/2", nil))
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", recorder.Code)
	}
}

func TestInternalPackageRequiresTokenAndKeepsStableDigest(t *testing.T) {
	file, err := os.Open("../../fixtures/tasks/max-v1.json")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	task, err := DecodeTaskVersion(file)
	if err != nil {
		t.Fatal(err)
	}
	const token = "0123456789abcdef0123456789abcdef"
	endpoint := "/internal/tasks/maximum/versions/1"
	request := func(handler http.Handler, authorization string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, endpoint, nil)
		if authorization != "" {
			r.Header.Set("Authorization", authorization)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	handler := NewHandlerWithInternalToken(StaticStore{Task: task}, token)
	if got := request(handler, ""); got.Code != http.StatusUnauthorized || strings.Contains(got.Body.String(), "-8 -3 -5") {
		t.Fatalf("unauthenticated internal response: status=%d body=%s", got.Code, got.Body.String())
	}
	if got := request(handler, "Bearer incorrect"); got.Code != http.StatusUnauthorized {
		t.Fatalf("wrong token status=%d", got.Code)
	}
	if got := request(NewHandler(StaticStore{Task: task}), "Bearer "+token); got.Code != http.StatusNotFound {
		t.Fatalf("disabled internal route status=%d", got.Code)
	}
	response := request(handler, "Bearer "+token)
	if response.Code != http.StatusOK || response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("internal response: status=%d body=%s", response.Code, response.Body.String())
	}
	var pkg HashedEvaluationPackage
	if err := json.Unmarshal(response.Body.Bytes(), &pkg); err != nil {
		t.Fatal(err)
	}
	if len(pkg.Tests) != 6 || pkg.Tests[1].Visible || pkg.Tests[1].Input != "3\n-8 -3 -5\n" || len(pkg.SHA256) != 64 {
		t.Fatalf("incomplete internal package: %+v", pkg)
	}
	task.AcceptingSubmissions = false
	changed := request(NewHandlerWithInternalToken(StaticStore{Task: task}, token), "Bearer "+token)
	var changedPackage HashedEvaluationPackage
	if err := json.Unmarshal(changed.Body.Bytes(), &changedPackage); err != nil {
		t.Fatal(err)
	}
	if changedPackage.SHA256 != pkg.SHA256 {
		t.Fatal("acceptance state changed immutable test package digest")
	}
}
