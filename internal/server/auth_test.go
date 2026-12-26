package server

import (
	"context"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const testPassword = "correct horse"

func loadTestAuth(t *testing.T, dir string) *Auth {
	t.Helper()
	a, err := LoadAuth(dir, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func setTestPassword(t *testing.T, a *Auth, current, password string) string {
	t.Helper()
	token, err := a.setPassword(current, password)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

type testRequest struct {
	method, path, body string
	header             map[string]string
}

func do(t *testing.T, h http.Handler, tr testRequest) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), tr.method, tr.path, strings.NewReader(tr.body))
	req.Host = "localhost"
	for k, v := range tr.header {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestSessionsSurviveReload(t *testing.T) {
	dir := t.TempDir()
	a := loadTestAuth(t, dir)
	if !a.allowed("") {
		t.Error("a login is needed without a password")
	}
	first := setTestPassword(t, a, "", testPassword)
	second, err := a.logIn(testPassword)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "auth.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{testPassword, first, second} {
		if strings.Contains(string(data), secret) {
			t.Error("the file contains the password or a token")
		}
	}
	a = loadTestAuth(t, dir)
	if !a.allowed(first) || !a.allowed(second) || a.allowed("") || a.allowed("other") {
		t.Error("the sessions changed after a reload")
	}
	a.logOut(first)
	a = loadTestAuth(t, dir)
	if a.allowed(first) || !a.allowed(second) {
		t.Error("logging out must end only its own session")
	}
}

func TestSessionExpiry(t *testing.T) {
	a := loadTestAuth(t, t.TempDir())
	now := time.Now()
	a.now = func() time.Time { return now }
	used := setTestPassword(t, a, "", testPassword)
	unused, err := a.logIn(testPassword)
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(20 * 24 * time.Hour)
	if !a.allowed(used) {
		t.Fatal("the session ended early")
	}
	now = now.Add(20 * 24 * time.Hour)
	if !a.allowed(used) {
		t.Error("use did not renew the session")
	}
	if a.allowed(unused) {
		t.Error("an unused session did not end")
	}
	for range maxSessions + 5 {
		now = now.Add(time.Second)
		token, s := newSession(now)
		a.file.Sessions = append(a.file.Sessions, s)
		used = token
	}
	if _, err := a.logIn(testPassword); err != nil {
		t.Fatal(err)
	}
	if len(a.file.Sessions) != maxSessions || !a.allowed(used) {
		t.Errorf("%d sessions, want the newest %d", len(a.file.Sessions), maxSessions)
	}
}

func TestChangePassword(t *testing.T) {
	dir := t.TempDir()
	a := loadTestAuth(t, dir)
	if _, err := a.setPassword("", "short"); !errors.Is(err, errPasswordLength) {
		t.Errorf("short password: %v", err)
	}
	old := setTestPassword(t, a, "", testPassword)
	if _, err := a.setPassword("wrong", "another password"); !errors.Is(err, errWrongPassword) {
		t.Errorf("wrong current password: %v", err)
	}
	if _, err := a.setPassword("", ""); !errors.Is(err, errWrongPassword) {
		t.Errorf("removing without the current password: %v", err)
	}
	token := setTestPassword(t, a, testPassword, "another password")
	if a.allowed(old) || !a.allowed(token) {
		t.Error("a change must end the other sessions only")
	}
	if _, err := a.logIn(testPassword); !errors.Is(err, errWrongPassword) {
		t.Errorf("login with the old password: %v", err)
	}
	setTestPassword(t, a, "another password", "")
	if !a.allowed("") || !loadTestAuth(t, dir).allowed("") {
		t.Error("the password was not removed")
	}
}

func TestLoginLimit(t *testing.T) {
	a := loadTestAuth(t, t.TempDir())
	now := time.Now()
	a.now = func() time.Time { return now }
	token := setTestPassword(t, a, "", testPassword)
	for range failedLoginBurst {
		if _, err := a.logIn("wrong"); !errors.Is(err, errWrongPassword) {
			t.Fatal(err)
		}
	}
	if _, err := a.logIn(testPassword); !errors.Is(err, errTooManyLogins) {
		t.Errorf("after the limit: %v", err)
	}
	if !a.allowed(token) {
		t.Error("the limit must not affect sessions")
	}
	now = now.Add(failedLoginInterval)
	if _, err := a.logIn(testPassword); err != nil {
		t.Errorf("after waiting: %v", err)
	}
}

func TestDamagedPasswordStopsTheStart(t *testing.T) {
	for _, content := range []string{"", "null", "{}", "{", `{"salt":"AAAA","iterations":1,"hash":"AAAA"}`} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "auth.json"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadAuth(dir, slog.New(slog.DiscardHandler)); err == nil {
			t.Errorf("started with %q", content)
		}
	}
}

func TestLoginRequired(t *testing.T) {
	h, accounts, auth := newAuthTestServer(t)
	account := "/api/accounts/" + accounts.List()[0].ID
	token := setTestPassword(t, auth, "", testPassword)
	bearer := map[string]string{"Authorization": "Bearer " + token}
	cookie := map[string]string{"Cookie": sessionCookie + "=" + token}
	for _, tt := range []struct {
		method, path    string
		without, within int
	}{
		{"GET", "/", 200, 200},
		{"GET", "/healthz", 200, 200},
		{"GET", "/api/session", 200, 200},
		{"GET", "/api/accounts", 401, 200},
		{"GET", account + "/history", 401, 200},
		{"POST", account + "/pause", 401, 204},
		{"GET", "/api/nothing", 401, 404},
		{"PATCH", "/api/session", 401, 404},
		{"PUT", "/api/watching", 401, 400},
		{"PUT", "/api/password", 401, 400},
		{"GET", "/api/settings", 401, 200},
		{"PUT", "/api/settings", 401, 400},
	} {
		for name, c := range map[string]struct {
			header map[string]string
			want   int
		}{
			"no login":     {nil, tt.without},
			"wrong cookie": {map[string]string{"Cookie": sessionCookie + "=x"}, tt.without},
			"cookie":       {cookie, tt.within},
			"token":        {bearer, tt.within},
		} {
			if rec := do(t, h, testRequest{tt.method, tt.path, "", c.header}); rec.Code != c.want {
				t.Errorf("%s %s with %s: status %d, want %d", tt.method, tt.path, name, rec.Code, c.want)
			}
		}
	}
}

func TestLoginRoutes(t *testing.T) {
	h, _, _ := newAuthTestServer(t)
	session := func(header map[string]string) string {
		return do(t, h, testRequest{"GET", "/api/session", "", header}).Body.String()
	}
	if got := session(nil); got != `{"passwordSet":false,"loggedIn":true}` {
		t.Errorf("without a password: %s", got)
	}
	rec := do(t, h, testRequest{"PUT", "/api/password", `{"password":"` + testPassword + `"}`, nil})
	if rec.Code != http.StatusNoContent || len(rec.Result().Cookies()) != 1 {
		t.Fatalf("setting the password: status %d", rec.Code)
	}
	if got := session(nil); got != `{"passwordSet":true,"loggedIn":false}` {
		t.Errorf("with a password: %s", got)
	}
	if rec := do(t, h, testRequest{"POST", "/api/session", `{"password":"wrong"}`, nil}); rec.Code != http.StatusBadRequest ||
		len(rec.Result().Cookies()) != 0 {
		t.Errorf("wrong password: status %d", rec.Code)
	}

	const login = `{"password":"` + testPassword + `"}`
	rec = do(t, h, testRequest{"POST", "/api/session", login, map[string]string{"X-Forwarded-Proto": "https"}})
	cookies := rec.Result().Cookies()
	if rec.Code != http.StatusNoContent || len(cookies) != 1 {
		t.Fatalf("login: status %d", rec.Code)
	}
	if c := cookies[0]; !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode {
		t.Errorf("cookie: %+v", c)
	}
	header := map[string]string{"Cookie": sessionCookie + "=" + cookies[0].Value}
	if got := session(header); got != `{"passwordSet":true,"loggedIn":true}` {
		t.Errorf("logged in: %s", got)
	}
	do(t, h, testRequest{"DELETE", "/api/session", "", header})
	if got := session(header); got != `{"passwordSet":true,"loggedIn":false}` {
		t.Errorf("logged out: %s", got)
	}

	extension := map[string]string{"Origin": "chrome-extension://abc", "Sec-Fetch-Site": "cross-site"}
	rec = do(t, h, testRequest{"POST", "/api/session/token", login, extension})
	var answer sessionTokenDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil || answer.Token == "" || len(rec.Result().Cookies()) != 0 {
		t.Fatalf("token: status %d, %v", rec.Code, err)
	}
	extension["Authorization"] = "Bearer " + answer.Token
	if rec := do(t, h, testRequest{"GET", "/api/accounts", "", extension}); rec.Code != http.StatusOK {
		t.Errorf("accounts with the token: status %d", rec.Code)
	}
	if rec := do(t, h, testRequest{"PUT", "/api/password", `{}`, extension}); rec.Code != http.StatusForbidden {
		t.Errorf("password change by an extension: status %d", rec.Code)
	}
	website := map[string]string{"Origin": "https://example.com", "Sec-Fetch-Site": "cross-site"}
	if rec := do(t, h, testRequest{"POST", "/api/session/token", login, website}); rec.Code != http.StatusForbidden {
		t.Errorf("login by a website: status %d", rec.Code)
	}
}

func TestPasswordChangeEndsEvents(t *testing.T) {
	h, accounts, auth := newAuthTestServer(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		req := httptest.NewRequestWithContext(ctx, "GET", "/api/accounts/"+accounts.List()[0].ID+"/events", nil)
		req.Host = "localhost"
		h.ServeHTTP(httptest.NewRecorder(), req)
	}()
	select {
	case <-done:
		t.Fatal("the stream ended before the change")
	case <-time.After(2 * statusInterval):
	}
	setTestPassword(t, auth, "", testPassword)
	<-done
	if ctx.Err() != nil {
		t.Error("the stream stayed open")
	}
}
