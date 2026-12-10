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
