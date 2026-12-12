// Command smoke checks the public submission flow against a running local app.
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"strings"
	"time"
)

const correctSource = "import sys\nvalues = list(map(int, sys.stdin.buffer.read().split()))\nprint(max(values[1:]))\n"
const incorrectSource = "import sys\nvalues = list(map(int, sys.stdin.buffer.read().split()))\nbest = 0\nfor value in values[1:]:\n    best = max(best, value)\nprint(best)\n"

type smokeClient struct {
	base   string
	client *http.Client
}

type submission struct {
	ID      string `json:"id"`
	Status  string `json:"status"`
	Verdict string `json:"verdict"`
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "smoke:", err)
		os.Exit(1)
	}
}

func run() error {
	password := os.Getenv("STUDENT1_PASSWORD")
	if password == "" {
		return errors.New("STUDENT1_PASSWORD is required")
	}
	base := os.Getenv("SMOKE_BASE_URL")
	if base == "" {
		base = "http://127.0.0.1:5173"
	}
	parsed, err := url.Parse(base)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || (parsed.Path != "" && parsed.Path != "/") || parsed.RawQuery != "" || parsed.Fragment != "" {
		return errors.New("SMOKE_BASE_URL must be an HTTP(S) origin without a path")
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		return fmt.Errorf("create cookie jar: %w", err)
	}
	s := smokeClient{base: strings.TrimRight(base, "/"), client: &http.Client{Timeout: 10 * time.Second, Jar: jar}}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if err := s.checkTask(ctx); err != nil {
		return err
	}
	if err := s.login(ctx, password); err != nil {
		return err
	}
	defer s.logout()
	checks := []struct {
		name, source, verdict string
	}{
		{"correct solution", correctSource, "accepted"},
		{"wrong solution on negative numbers", incorrectSource, "wrong_answer"},
	}
	for _, check := range checks {
		id, err := s.submit(ctx, check.source)
		if err != nil {
			return fmt.Errorf("%s: %w", check.name, err)
		}
		if err := s.waitForVerdict(ctx, id, check.verdict); err != nil {
			return fmt.Errorf("%s: %w", check.name, err)
		}
		fmt.Printf("%s: %s (%s)\n", check.name, check.verdict, id)
	}
	return nil
}

func (s smokeClient) request(ctx context.Context, method, path, contentType string, body any) (*http.Response, error) {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, s.base+path, reader)
	if err != nil {
		return nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	return s.client.Do(req)
}

func checkResponse(response *http.Response, want int) error {
	if response.StatusCode == want {
		return nil
	}
	message, _ := io.ReadAll(io.LimitReader(response.Body, 512))
	return fmt.Errorf("%s %s returned HTTP %d (want %d): %s", response.Request.Method, response.Request.URL.Path, response.StatusCode, want, strings.TrimSpace(string(message)))
}

func (s smokeClient) checkTask(ctx context.Context) error {
	response, err := s.request(ctx, http.MethodGet, "/api/tasks/maximum/versions/1", "", nil)
	if err != nil {
		return fmt.Errorf("read task: %w", err)
	}
	defer response.Body.Close()
	if err := checkResponse(response, http.StatusOK); err != nil {
		return err
	}
	var task struct {
		TaskID               string `json:"taskId"`
		Version              int    `json:"version"`
		Language             string `json:"language"`
		AcceptingSubmissions bool   `json:"acceptingSubmissions"`
	}
	if err := json.NewDecoder(response.Body).Decode(&task); err != nil {
		return fmt.Errorf("decode task: %w", err)
	}
	if task.TaskID != "maximum" || task.Version != 1 || task.Language != "python" || !task.AcceptingSubmissions {
		return fmt.Errorf("unexpected or closed task: %+v", task)
	}
	return nil
}

func (s smokeClient) login(ctx context.Context, password string) error {
	response, err := s.request(ctx, http.MethodPost, "/api/session", "application/json", map[string]string{"username": "student1", "password": password})
	if err != nil {
		return fmt.Errorf("login: %w", err)
	}
	defer response.Body.Close()
	if err := checkResponse(response, http.StatusOK); err != nil {
		return err
	}
	return nil
}

func (s smokeClient) submit(ctx context.Context, source string) (string, error) {
	keyBytes := make([]byte, 16)
	if _, err := rand.Read(keyBytes); err != nil {
		return "", fmt.Errorf("generate request key: %w", err)
	}
	body := map[string]any{"taskId": "maximum", "taskVersion": 1, "language": "python", "source": source}
	data, err := json.Marshal(body)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.base+"/api/submissions", bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", hex.EncodeToString(keyBytes))
	response, err := s.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("submit: %w", err)
	}
	defer response.Body.Close()
	if err := checkResponse(response, http.StatusAccepted); err != nil {
		return "", err
	}
	var accepted submission
	if err := json.NewDecoder(response.Body).Decode(&accepted); err != nil {
		return "", fmt.Errorf("decode submission: %w", err)
	}
	if accepted.ID == "" || accepted.Status != "queued" || response.Header.Get("Location") != "/api/submissions/"+accepted.ID {
		return "", fmt.Errorf("invalid accepted response for submission %q", accepted.ID)
	}
	return accepted.ID, nil
}

func (s smokeClient) waitForVerdict(ctx context.Context, id, want string) error {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		response, err := s.request(ctx, http.MethodGet, "/api/submissions/"+url.PathEscape(id), "", nil)
		if err != nil {
			return fmt.Errorf("read submission: %w", err)
		}
		if err := checkResponse(response, http.StatusOK); err != nil {
			response.Body.Close()
			return err
		}
		var result submission
		err = json.NewDecoder(response.Body).Decode(&result)
		response.Body.Close()
		if err != nil {
			return fmt.Errorf("decode result: %w", err)
		}
		if result.ID != id {
			return fmt.Errorf("received another submission: %q", result.ID)
		}
		if result.Status == "completed" || result.Status == "technical_error" {
			if result.Verdict != want {
				return fmt.Errorf("submission %s: verdict %q (want %q)", id, result.Verdict, want)
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("submission %s did not finish in time: %w", id, ctx.Err())
		case <-ticker.C:
		}
	}
}

func (s smokeClient) logout() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if response, err := s.request(ctx, http.MethodDelete, "/api/session", "", nil); err == nil {
		response.Body.Close()
	}
}
