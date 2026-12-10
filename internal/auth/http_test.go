package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type memorySessions struct {
	user     User
	sessions map[[32]byte]bool
}

func (s *memorySessions) FindUser(_ context.Context, username string) (User, error) {
	if username != s.user.Username {
		return User{}, ErrUserNotFound
	}
	return s.user, nil
}
func (s *memorySessions) SaveSession(_ context.Context, _ string, digest [32]byte, _ time.Time) error {
	s.sessions[digest] = true
	return nil
}
func (s *memorySessions) UserBySession(_ context.Context, digest [32]byte) (User, error) {
	if !s.sessions[digest] {
		return User{}, ErrSessionNotFound
	}
	return s.user, nil
}
func (s *memorySessions) DeleteSession(_ context.Context, digest [32]byte) error {
	delete(s.sessions, digest)
	return nil
}

func TestSessionHTTPFlow(t *testing.T) {
	hash, err := HashPassword("correct-password")
	if err != nil {
		t.Fatal(err)
	}
	store := &memorySessions{user: User{ID: "u1", Username: "student1", PasswordHash: hash}, sessions: make(map[[32]byte]bool)}
	handler, err := NewHandler(store, true)
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "/api/session", strings.NewReader(body))
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}

	bad := request(http.MethodPost, `{"username":"student1","password":"wrong-password"}`, nil)
	if bad.Code != http.StatusUnauthorized || len(bad.Result().Cookies()) != 0 {
		t.Fatalf("bad login status=%d cookies=%d", bad.Code, len(bad.Result().Cookies()))
	}
	unknown := request(http.MethodPost, `{"username":"unknown","password":"wrong-password"}`, nil)
	if unknown.Code != bad.Code || unknown.Body.String() != bad.Body.String() {
		t.Fatal("login response revealed whether username exists")
	}
	login := request(http.MethodPost, `{"username":"student1","password":"correct-password"}`, nil)
	if login.Code != http.StatusOK {
		t.Fatalf("login status=%d, body=%s", login.Code, login.Body.String())
	}
	cookies := login.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != "__Host-grading_session" || !cookies[0].Secure || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("unsafe session cookie: %+v", cookies)
	}
	var response map[string]any
	if err := json.Unmarshal(login.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if _, exposed := response["passwordHash"]; exposed {
		t.Fatal("password hash exposed in login response")
	}
	current := request(http.MethodGet, "", cookies[0])
	if current.Code != http.StatusOK || !strings.Contains(current.Body.String(), "student1") {
		t.Fatalf("current session status=%d, body=%s", current.Code, current.Body.String())
	}
	logout := request(http.MethodDelete, "", cookies[0])
	if logout.Code != http.StatusNoContent || len(logout.Result().Cookies()) != 1 || logout.Result().Cookies()[0].MaxAge != -1 {
		t.Fatalf("logout did not clear cookie: %+v", logout.Result().Cookies())
	}
	if after := request(http.MethodGet, "", cookies[0]); after.Code != http.StatusUnauthorized {
		t.Fatalf("deleted session status=%d", after.Code)
	}
}

func TestInvalidSessionCookie(t *testing.T) {
	store := &memorySessions{sessions: make(map[[32]byte]bool)}
	handler, err := NewHandler(store, false)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/session", nil)
	r.AddCookie(&http.Cookie{Name: "grading_session_dev", Value: "invalid"})
	handler.ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("invalid cookie status=%d", w.Code)
	}
}
