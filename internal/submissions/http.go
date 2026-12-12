package submissions

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"

	"github.com/maratdev0210/grading-platform/internal/auth"
)

type Store interface {
	Create(context.Context, string, CreateRequest, string) (Accepted, error)
	Lookup(context.Context, string, CreateRequest, string) (Accepted, bool, error)
	List(context.Context, string, int, int) ([]Summary, error)
	Find(context.Context, string, string) (Detail, error)
}

var submissionIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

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
	mux.HandleFunc("GET /api/submissions", h.list)
	mux.HandleFunc("GET /api/submissions/{submissionID}", h.find)
	return mux
}

func (h *handler) user(w http.ResponseWriter, r *http.Request) (auth.User, bool) {
	user, err := auth.UserFromRequest(r, h.sessions, h.secureCookies)
	if errors.Is(err, auth.ErrSessionNotFound) {
		http.Error(w, "not authenticated", http.StatusUnauthorized)
		return auth.User{}, false
	}
	if err != nil {
		http.Error(w, "authentication unavailable", http.StatusServiceUnavailable)
		return auth.User{}, false
	}
	return user, true
}

func (h *handler) create(w http.ResponseWriter, r *http.Request) {
	user, ok := h.user(w, r)
	if !ok {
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
	previous, found, err := h.store.Lookup(r.Context(), user.ID, request, key)
	if errors.Is(err, ErrIdempotencyConflict) {
		w.Header().Set("X-Error-Code", "idempotency_conflict")
		http.Error(w, "idempotency key already used", http.StatusConflict)
		return
	}
	if err != nil {
		http.Error(w, "submission unavailable", http.StatusServiceUnavailable)
		return
	}
	if found {
		writeAccepted(w, previous)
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
	if !task.AcceptingSubmissions {
		w.Header().Set("X-Error-Code", "task_closed")
		http.Error(w, "task version is closed", http.StatusConflict)
		return
	}
	if task.Language != request.Language {
		w.Header().Set("X-Error-Code", "language_not_supported")
		http.Error(w, "task does not accept this language", http.StatusConflict)
		return
	}
	accepted, err := h.store.Create(r.Context(), user.ID, request, key)
	if errors.Is(err, ErrIdempotencyConflict) {
		w.Header().Set("X-Error-Code", "idempotency_conflict")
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
	writeAccepted(w, accepted)
}

func writeAccepted(w http.ResponseWriter, accepted Accepted) {
	status := http.StatusOK
	if accepted.Created {
		status = http.StatusAccepted
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Location", "/api/submissions/"+accepted.ID)
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(struct {
		ID     string `json:"id"`
		RunID  string `json:"runId"`
		Status string `json:"status"`
	}{ID: accepted.ID, RunID: accepted.RunID, Status: accepted.Status})
}

func (h *handler) list(w http.ResponseWriter, r *http.Request) {
	user, ok := h.user(w, r)
	if !ok {
		return
	}
	limit, offset := 20, 0
	query := r.URL.Query()
	for _, key := range []string{"limit", "offset"} {
		if len(query[key]) > 1 {
			http.Error(w, "invalid pagination", http.StatusBadRequest)
			return
		}
	}
	if raw := query.Get("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > 100 {
			http.Error(w, "invalid limit", http.StatusBadRequest)
			return
		}
		limit = parsed
	}
	if raw := query.Get("offset"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 0 {
			http.Error(w, "invalid offset", http.StatusBadRequest)
			return
		}
		offset = parsed
	}
	items, err := h.store.List(r.Context(), user.ID, limit, offset)
	if err != nil {
		http.Error(w, "submission history unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(struct {
		Items  []Summary `json:"items"`
		Limit  int       `json:"limit"`
		Offset int       `json:"offset"`
	}{Items: items, Limit: limit, Offset: offset})
}

func (h *handler) find(w http.ResponseWriter, r *http.Request) {
	user, ok := h.user(w, r)
	if !ok {
		return
	}
	id := r.PathValue("submissionID")
	if !submissionIDPattern.MatchString(id) {
		http.NotFound(w, r)
		return
	}
	detail, err := h.store.Find(r.Context(), user.ID, id)
	if errors.Is(err, ErrSubmissionNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "submission unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(detail)
}
