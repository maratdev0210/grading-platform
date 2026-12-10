package auth

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

const sessionLifetime = 12 * time.Hour

type SessionStore interface {
	FindUser(context.Context, string) (User, error)
	SaveSession(context.Context, string, [32]byte, time.Time) error
	UserBySession(context.Context, [32]byte) (User, error)
	DeleteSession(context.Context, [32]byte) error
}

type SessionLookup interface {
	UserBySession(context.Context, [32]byte) (User, error)
}

func UserFromRequest(r *http.Request, store SessionLookup, secureCookies bool) (User, error) {
	cookie, err := r.Cookie(sessionCookieName(secureCookies))
	if err != nil {
		return User{}, ErrSessionNotFound
	}
	digest, err := SessionTokenHash(cookie.Value)
	if err != nil {
		return User{}, ErrSessionNotFound
	}
	return store.UserBySession(r.Context(), digest)
}

func sessionCookieName(secure bool) string {
	if secure {
		return "__Host-grading_session"
	}
	return "grading_session_dev"
}

type sessionHandler struct {
	store      SessionStore
	secure     bool
	dummyHash  string
	cookieName string
}

func NewHandler(store SessionStore, secureCookies bool) (http.Handler, error) {
	dummy, err := HashPassword("dummy-password-for-unknown-user")
	if err != nil {
		return nil, err
	}
	name := sessionCookieName(secureCookies)
	h := &sessionHandler{store: store, secure: secureCookies, dummyHash: dummy, cookieName: name}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/session", h.login)
	mux.HandleFunc("GET /api/session", h.current)
	mux.HandleFunc("DELETE /api/session", h.logout)
	return mux, nil
}

func (h *sessionHandler) login(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var credentials struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decoder.Decode(&credentials); err != nil {
		http.Error(w, "invalid login request", http.StatusBadRequest)
		return
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		http.Error(w, "invalid login request", http.StatusBadRequest)
		return
	}
	credentials.Username = strings.TrimSpace(credentials.Username)
	if credentials.Username == "" || len(credentials.Password) > 1024 {
		http.Error(w, "invalid login request", http.StatusBadRequest)
		return
	}
	user, err := h.store.FindUser(r.Context(), credentials.Username)
	if errors.Is(err, ErrUserNotFound) {
		_ = VerifyPassword(credentials.Password, h.dummyHash)
		http.Error(w, "invalid credentials", http.StatusUnauthorized)
		return
	}
	if err != nil {
		http.Error(w, "authentication unavailable", http.StatusInternalServerError)
		return
	}
	if !VerifyPassword(credentials.Password, user.PasswordHash) {
		http.Error(w, "invalid credentials", http.StatusUnauthorized)
		return
	}
	token, digest, err := NewSessionToken()
	if err != nil {
		http.Error(w, "authentication unavailable", http.StatusInternalServerError)
		return
	}
	expires := time.Now().Add(sessionLifetime)
	if err := h.store.SaveSession(r.Context(), user.ID, digest, expires); err != nil {
		http.Error(w, "authentication unavailable", http.StatusInternalServerError)
		return
	}
	h.setCookie(w, token, expires, int(sessionLifetime.Seconds()))
	writeUser(w, user)
}

func (h *sessionHandler) current(w http.ResponseWriter, r *http.Request) {
	digest, ok := h.requestDigest(r)
	if !ok {
		http.Error(w, "not authenticated", http.StatusUnauthorized)
		return
	}
	user, err := h.store.UserBySession(r.Context(), digest)
	if errors.Is(err, ErrSessionNotFound) {
		http.Error(w, "not authenticated", http.StatusUnauthorized)
		return
	}
	if err != nil {
		http.Error(w, "authentication unavailable", http.StatusInternalServerError)
		return
	}
	writeUser(w, user)
}

func (h *sessionHandler) logout(w http.ResponseWriter, r *http.Request) {
	if digest, ok := h.requestDigest(r); ok {
		if err := h.store.DeleteSession(r.Context(), digest); err != nil {
			http.Error(w, "authentication unavailable", http.StatusInternalServerError)
			return
		}
	}
	h.setCookie(w, "", time.Unix(0, 0), -1)
	w.WriteHeader(http.StatusNoContent)
}

func (h *sessionHandler) requestDigest(r *http.Request) ([32]byte, bool) {
	cookie, err := r.Cookie(h.cookieName)
	if err != nil {
		return [32]byte{}, false
	}
	digest, err := SessionTokenHash(cookie.Value)
	return digest, err == nil
}

func (h *sessionHandler) setCookie(w http.ResponseWriter, value string, expires time.Time, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: h.cookieName, Value: value, Path: "/", Expires: expires,
		MaxAge: maxAge, Secure: h.secure, HttpOnly: true, SameSite: http.SameSiteStrictMode,
	})
}

func writeUser(w http.ResponseWriter, user User) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(struct {
		ID       string `json:"id"`
		Username string `json:"username"`
	}{ID: user.ID, Username: user.Username})
}
