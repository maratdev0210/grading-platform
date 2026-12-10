package catalog

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
)

var ErrTaskNotFound = errors.New("task version not found")

type Store interface {
	FindVersion(context.Context, string, int) (TaskVersion, error)
}

// StaticStore lets the first catalog service serve a validated seed file.
// A PostgreSQL store will replace it without changing the public handler.
type StaticStore struct {
	Task TaskVersion
}

func (s StaticStore) FindVersion(_ context.Context, id string, version int) (TaskVersion, error) {
	if s.Task.TaskID != id || s.Task.Version != version {
		return TaskVersion{}, ErrTaskNotFound
	}
	return s.Task, nil
}

type PublicTask struct {
	TaskID               string    `json:"taskId"`
	Version              int       `json:"version"`
	Title                string    `json:"title"`
	Statement            string    `json:"statement"`
	Language             string    `json:"language"`
	AcceptingSubmissions bool      `json:"acceptingSubmissions"`
	Examples             []Example `json:"examples"`
}

type Example struct {
	Input          string `json:"input"`
	ExpectedOutput string `json:"expectedOutput"`
}

func NewHandler(store Store) http.Handler {
	return NewHandlerWithInternalToken(store, "")
}

func NewHandlerWithInternalToken(store Store, internalToken string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("GET /api/tasks/{taskID}/versions/{version}", func(w http.ResponseWriter, r *http.Request) {
		task, ok := readRequestedTask(w, r, store)
		if !ok {
			return
		}
		public := PublicTask{
			TaskID: task.TaskID, Version: task.Version, Title: task.Title,
			Statement: task.Statement, Language: task.Language,
			AcceptingSubmissions: task.AcceptingSubmissions,
			Examples:             make([]Example, 0),
		}
		for _, test := range task.Tests {
			if test.Visible {
				public.Examples = append(public.Examples, Example{Input: test.Input, ExpectedOutput: test.ExpectedOutput})
			}
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(public)
	})
	if internalToken != "" {
		mux.HandleFunc("GET /internal/tasks/{taskID}/versions/{version}", func(w http.ResponseWriter, r *http.Request) {
			values := r.Header.Values("Authorization")
			if len(values) != 1 || !strings.HasPrefix(values[0], "Bearer ") ||
				subtle.ConstantTimeCompare([]byte(strings.TrimPrefix(values[0], "Bearer ")), []byte(internalToken)) != 1 {
				w.Header().Set("WWW-Authenticate", "Bearer")
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			task, ok := readRequestedTask(w, r, store)
			if !ok {
				return
			}
			pkg, err := NewEvaluationPackage(task)
			if err != nil {
				http.Error(w, "catalog unavailable", http.StatusInternalServerError)
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			_ = json.NewEncoder(w).Encode(pkg)
		})
	}
	return mux
}

func readRequestedTask(w http.ResponseWriter, r *http.Request, store Store) (TaskVersion, bool) {
	version, err := strconv.Atoi(r.PathValue("version"))
	if err != nil || version < 1 {
		http.Error(w, "invalid version", http.StatusBadRequest)
		return TaskVersion{}, false
	}
	task, err := store.FindVersion(r.Context(), r.PathValue("taskID"), version)
	if errors.Is(err, ErrTaskNotFound) {
		http.NotFound(w, r)
		return TaskVersion{}, false
	}
	if err != nil {
		http.Error(w, "catalog unavailable", http.StatusInternalServerError)
		return TaskVersion{}, false
	}
	return task, true
}
