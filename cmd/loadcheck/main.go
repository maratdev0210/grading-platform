// Command loadcheck measures concurrent submission acceptance through the public API.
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
	"sort"
	"strings"
	"sync"
	"time"
)

const requests = 30
const deadline = 2 * time.Second
const source = "import sys\nvalues = list(map(int, sys.stdin.buffer.read().split()))\nprint(max(values[1:]))\n"

type outcome struct {
	duration time.Duration
	err      error
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "loadcheck:", err)
		os.Exit(1)
	}
}

func run() error {
	password := os.Getenv("STUDENT1_PASSWORD")
	if password == "" {
		return errors.New("STUDENT1_PASSWORD is required")
	}
	base := os.Getenv("LOAD_BASE_URL")
	if base == "" {
		base = "http://127.0.0.1:5173"
	}
	parsed, err := url.Parse(base)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || (parsed.Path != "" && parsed.Path != "/") || parsed.RawQuery != "" || parsed.Fragment != "" {
		return errors.New("LOAD_BASE_URL must be an HTTP(S) origin without a path")
	}
	base = strings.TrimRight(base, "/")
	jar, err := cookiejar.New(nil)
	if err != nil {
		return fmt.Errorf("create cookie jar: %w", err)
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConnsPerHost = requests
	client := &http.Client{Timeout: 10 * time.Second, Jar: jar, Transport: transport}
	defer transport.CloseIdleConnections()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := checkTask(ctx, client, base); err != nil {
		return err
	}
	if err := login(ctx, client, base, password); err != nil {
		return err
	}
	defer logout(client, base)

	start := make(chan struct{})
	results := make(chan outcome, requests)
	var workers, ready sync.WaitGroup
	for i := 0; i < requests; i++ {
		workers.Add(1)
		ready.Add(1)
		go func() {
			defer workers.Done()
			ready.Done()
			<-start
			begin := time.Now()
			err := submit(ctx, client, base)
			results <- outcome{duration: time.Since(begin), err: err}
		}()
	}
	ready.Wait()
	close(start)
	workers.Wait()
	close(results)

	var durations []time.Duration
	withinDeadline, failures := 0, 0
	var examples []string
	for result := range results {
		if result.err != nil {
			failures++
			if len(examples) < 3 {
				examples = append(examples, result.err.Error())
			}
			continue
		}
		durations = append(durations, result.duration)
		if result.duration <= deadline {
			withinDeadline++
		}
	}
	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	p95 := "n/a"
	if len(durations) > 0 {
		index := (95*len(durations)+99)/100 - 1
		p95 = durations[index].String()
	}
	fmt.Printf("Accepted: %d/%d; within %s: %d/%d (%.1f%%); p95 of accepted: %s\n", len(durations), requests, deadline, withinDeadline, requests, float64(withinDeadline)*100/requests, p95)
	for _, example := range examples {
		fmt.Fprintln(os.Stderr, "request error:", example)
	}
	if failures > 0 || withinDeadline < 29 {
		return fmt.Errorf("acceptance target missed: all requests must succeed and at least 29/%d must finish within %s", requests, deadline)
	}
	return nil
}

func checkTask(ctx context.Context, client *http.Client, base string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/tasks/maximum/versions/1", nil)
	if err != nil {
		return err
	}
	response, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("read task: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("read task: HTTP %d", response.StatusCode)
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
		return fmt.Errorf("task maximum/1 is not open for Python submissions")
	}
	return nil
}

func login(ctx context.Context, client *http.Client, base, password string) error {
	body, err := json.Marshal(map[string]string{"username": "student1", "password": password})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/session", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	response, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("login: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("login: HTTP %d", response.StatusCode)
	}
	return nil
}

func submit(ctx context.Context, client *http.Client, base string) error {
	key := make([]byte, 16)
	if _, err := rand.Read(key); err != nil {
		return fmt.Errorf("generate request key: %w", err)
	}
	body, err := json.Marshal(map[string]any{"taskId": "maximum", "taskVersion": 1, "language": "python", "source": source})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/submissions", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", hex.EncodeToString(key))
	response, err := client.Do(req)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusAccepted {
		message, _ := io.ReadAll(io.LimitReader(response.Body, 256))
		return fmt.Errorf("HTTP %d: %s", response.StatusCode, strings.TrimSpace(string(message)))
	}
	var accepted struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	if err := json.NewDecoder(response.Body).Decode(&accepted); err != nil {
		return fmt.Errorf("decode acceptance: %w", err)
	}
	if accepted.ID == "" || accepted.Status != "queued" || response.Header.Get("Location") != "/api/submissions/"+accepted.ID {
		return errors.New("invalid acceptance response")
	}
	return nil
}

func logout(client *http.Client, base string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, base+"/api/session", nil)
	if err != nil {
		return
	}
	if response, err := client.Do(req); err == nil {
		response.Body.Close()
	}
}
