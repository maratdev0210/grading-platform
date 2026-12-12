package worker

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/maratdev0210/grading-platform/internal/catalog"
	"github.com/maratdev0210/grading-platform/internal/runner"
)

type testTransport func(*http.Request) (*http.Response, error)

func (t testTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return t(request)
}

func TestHTTPPackageSourceRejectsChangedPackage(t *testing.T) {
	task := catalog.TaskVersion{
		TaskID: "maximum", Version: 1, Language: "python", CompareMode: "tokens",
		Limits: catalog.Limits{WallTimeMS: 1000, MemoryMiB: 128, OutputBytes: 4096},
		Tests:  []catalog.TestCase{{ID: "sample", Input: "1\n7\n", ExpectedOutput: "7\n", Required: true}},
	}
	const token = "0123456789abcdef0123456789abcdef"
	handler := catalog.NewHandlerWithInternalToken(catalog.StaticStore{Task: task}, token)
	client := &http.Client{Transport: testTransport(func(request *http.Request) (*http.Response, error) {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, request)
		return w.Result(), nil
	})}
	source, err := NewHTTPPackageSource("http://catalog.test", token, client)
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := source.Fetch(context.Background(), "maximum", 1)
	if err != nil || len(pkg.Tests) != 1 || pkg.Tests[0].ExpectedOutput != "7\n" {
		t.Fatalf("valid package: %+v, %v", pkg, err)
	}
	corruptClient := &http.Client{Transport: testTransport(func(request *http.Request) (*http.Response, error) {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, request)
		response := w.Result()
		body := strings.Replace(w.Body.String(), `"expectedOutput":"7\n"`, `"expectedOutput":"8\n"`, 1)
		response.Body = ioNopCloser{strings.NewReader(body)}
		return response, nil
	})}
	corrupt, err := NewHTTPPackageSource("http://catalog.test", token, corruptClient)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := corrupt.Fetch(context.Background(), "maximum", 1); !errors.Is(err, ErrPackageInvalid) {
		t.Fatalf("changed package accepted: %v", err)
	}
}

type ioNopCloser struct{ *strings.Reader }

func (ioNopCloser) Close() error { return nil }

type testRunStore struct {
	claim    ClaimedRun
	result   FinalResult
	released bool
	failed   bool
}

func (s *testRunStore) ClaimRun(context.Context, string, time.Duration) (ClaimedRun, error) {
	return s.claim, nil
}

func (s *testRunStore) RenewLease(context.Context, string, string, time.Duration) error {
	return nil
}

func (s *testRunStore) ReleaseRun(context.Context, string, string) error {
	s.released = true
	return nil
}

func (s *testRunStore) FailRun(context.Context, string, string) error {
	s.failed = true
	return nil
}

func (s *testRunStore) FinishRun(_ context.Context, _, _ string, result FinalResult) error {
	s.result = result
	return nil
}

type testPackageSource struct {
	pkg catalog.HashedEvaluationPackage
	err error
}

func (s testPackageSource) Fetch(context.Context, string, int) (catalog.HashedEvaluationPackage, error) {
	return s.pkg, s.err
}

func TestEvaluatorFinishesInvalidPackageAsTechnicalError(t *testing.T) {
	store := &testRunStore{claim: ClaimedRun{
		ID: "run-1", LeaseToken: "lease-1", TaskID: "maximum", TaskVersion: 1,
		Language: "python", Source: "print(7)",
	}}
	evaluator := NewEvaluator(store, testPackageSource{err: ErrPackageInvalid}, &testRunner{})
	if err := evaluator.Evaluate(context.Background(), "run-1"); err != nil {
		t.Fatal(err)
	}
	if !store.failed || store.released || store.result.Verdict != "" {
		t.Fatalf("invalid package was not finalized as infrastructure failure: %+v", store)
	}
}

type testRunner struct {
	outcomes []string
	next     int
	fail     bool
}

func (r *testRunner) RunTest(context.Context, string, string, string, catalog.Limits) (runner.Result, error) {
	if r.fail {
		return runner.Result{}, errors.New("Docker unavailable")
	}
	outcome := r.outcomes[r.next]
	r.next++
	return runner.Result{Outcome: outcome, DurationMS: 10}, nil
}

func (*testRunner) ImageDigest() string { return runner.PythonImage }

func TestEvaluatorUsesRequiredTestsAndReleasesFailures(t *testing.T) {
	task := catalog.TaskVersion{
		TaskID: "maximum", Version: 1, Language: "python", CompareMode: "tokens",
		Limits: catalog.Limits{WallTimeMS: 1000, MemoryMiB: 128, OutputBytes: 4096},
		Tests: []catalog.TestCase{
			{ID: "optional", Required: false},
			{ID: "required", Required: true},
		},
	}
	pkg, err := catalog.NewEvaluationPackage(task)
	if err != nil {
		t.Fatal(err)
	}
	store := &testRunStore{claim: ClaimedRun{
		ID: "run-1", LeaseToken: "lease-1", TaskID: "maximum", TaskVersion: 1,
		Language: "python", Source: "print(7)",
	}}
	testRunner := &testRunner{outcomes: []string{runner.WrongAnswer, runner.Passed}}
	evaluator := NewEvaluator(store, testPackageSource{pkg: pkg}, testRunner)
	if err := evaluator.Evaluate(context.Background(), "run-1"); err != nil {
		t.Fatal(err)
	}
	if store.result.Verdict != "accepted" || !store.result.Score || len(store.result.Tests) != 2 || store.released {
		t.Fatalf("optional failure changed verdict: %+v", store.result)
	}
	store.released = false
	testRunner.fail = true
	if err := evaluator.Evaluate(context.Background(), "run-1"); err == nil || !store.released {
		t.Fatalf("runner failure was not released: %v", err)
	}
}
