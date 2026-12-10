package submissions

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/maratdev0210/grading-platform/internal/auth"
)

type Store interface {
	Create(context.Context, string, CreateRequest, string) (Accepted, error)
}

type handler struct {
	sessions      auth.SessionLookup
	store         Store
	catalog       Catalog
	secureCookies bool
}

func NewHandler(sessions auth.SessionLookup, store Store, catalog Catalog, secureCookies bool) http.Handler {
	h := &handler{sessions: sessions, store: store, catalog: catalog, secureCookies: secureCookies}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/submissions", h.create)
	return mux
}

func (h *handler) create(w http.ResponseWriter, r *http.Request) {
	user, err := auth.UserFromRequest(r, h.sessions, h.secureCookies)
	if errors.Is(err, auth.ErrSessionNotFound) {
		http.Error(w, "not authenticated", http.StatusUnauthorized)
		return
	}
	if err != nil {
		http.Error(w, "authentication unavailable", http.StatusServiceUnavailable)
		return
	}
	key := r.Header.Get("Idempotency-Key")
	if len(r.Header.Values("Idempotency-Key")) != 1 || key == "" {
		http.Error(w, "one Idempotency-Key header is required", http.StatusBadRequest)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 70<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var request CreateRequest
	if err := decoder.Decode(&request); err != nil {
		http.Error(w, "invalid submission request", http.StatusBadRequest)
		return
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		http.Error(w, "invalid submission request", http.StatusBadRequest)
		return
	}
	if err := ValidateCreateRequest(user.ID, request, key); err != nil {
		http.Error(w, "invalid submission request", http.StatusBadRequest)
		return
	}
	task, err := h.catalog.FindVersion(r.Context(), request.TaskID, request.TaskVersion)
	if errors.Is(err, ErrTaskNotFound) {
		http.Error(w, "task version not found", http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(w, "catalog unavailable", http.StatusServiceUnavailable)
		return
	}
	if !task.AcceptingSubmissions || task.Language != request.Language {
		http.Error(w, "task does not accept this language", http.StatusConflict)
		return
	}
	accepted, err := h.store.Create(r.Context(), user.ID, request, key)
	if errors.Is(err, ErrIdempotencyConflict) {
		http.Error(w, "idempotency key already used", http.StatusConflict)
		return
	}
	if errors.Is(err, ErrInvalidSubmission) {
		http.Error(w, "invalid submission request", http.StatusBadRequest)
		return
	}
	if err != nil {
		http.Error(w, "submission unavailable", http.StatusServiceUnavailable)
		return
	}
	status := http.StatusOK
	if accepted.Created {
		status = http.StatusCreated
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(struct {
		ID     string `json:"id"`
		RunID  string `json:"runId"`
		Status string `json:"status"`
	}{ID: accepted.ID, RunID: accepted.RunID, Status: accepted.Status})
}
