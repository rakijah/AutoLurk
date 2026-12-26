package server

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/time/rate"

	"github.com/rakijah/autolurk/internal/store"
)

const (
	hashIterations    = 600_000
	minPasswordLength = 8
	maxPasswordBytes  = 1024

	sessionCookie      = "autolurk_session"
	sessionLifetime    = 30 * 24 * time.Hour
	sessionRenewal     = 24 * time.Hour
	maxSessions        = 100
	sessionTokenLength = 32
	// The server ends sessions itself; browsers keep a cookie at most 400 days.
	cookieLifetime = 400 * 24 * time.Hour

	failedLoginBurst    = 10
	failedLoginInterval = 5 * time.Second
)

var (
	errWrongPassword  = errors.New("The password is wrong")
	errTooManyLogins  = errors.New("Too many wrong passwords. Try again in a few seconds.")
	errNoPassword     = errors.New("No password is set")
	errPasswordLength = fmt.Errorf("The password needs at least %d characters", minPasswordLength)
	errPasswordSize   = errors.New("The password is too long")
	errPasswordSave   = errors.New("Saving the password failed")
)

type session struct {
	// Hash is the SHA-256 of the token.
	Hash []byte `json:"hash"`
	// LastUsed is only updated once per sessionRenewal.
	LastUsed time.Time `json:"lastUsed"`
}

type authFile struct {
	Salt       []byte    `json:"salt"`
	Iterations int       `json:"iterations"`
	Hash       []byte    `json:"hash"`
	Sessions   []session `json:"sessions"`
}

// Auth holds the optional master password and the sessions of logged in browsers.
type Auth struct {
	path string
	log  *slog.Logger
	now  func() time.Time

	// checking is held while a password is checked or changed, and is locked before mu.
	checking sync.Mutex
	failures *rate.Limiter

	mu sync.Mutex
	// file is nil without a password.
	file *authFile
}

// LoadAuth reads the password from the data directory. It fails on a damaged file, which must not open the server.
func LoadAuth(dataDir string, log *slog.Logger) (*Auth, error) {
	a := &Auth{
		path:     filepath.Join(dataDir, "auth.json"),
		log:      log,
		now:      time.Now,
		failures: rate.NewLimiter(rate.Every(failedLoginInterval), failedLoginBurst),
	}
	data, err := os.ReadFile(a.path)
	if errors.Is(err, fs.ErrNotExist) {
		return a, nil
	}
	if err != nil {
		return nil, fmt.Errorf("loading the password: %w", err)
	}
	var f authFile
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("loading the password: %s is invalid: %w", a.path, err)
	}
	if len(f.Salt) == 0 || f.Iterations <= 0 || len(f.Hash) != sha256.Size {
		return nil, fmt.Errorf("loading the password: %s is incomplete", a.path)
	}
	a.file = &f
	return a, nil
}

func (a *Auth) passwordSet() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.file != nil
}

// allowed reports whether the token belongs to a session, or no password is set.
func (a *Auth) allowed(token string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.file == nil {
		return true
	}
	if token == "" {
		return false
	}
	hash := sha256.Sum256([]byte(token))
	i := slices.IndexFunc(a.file.Sessions, func(s session) bool { return string(s.Hash) == string(hash[:]) })
	if i < 0 {
		return false
	}
	s := &a.file.Sessions[i]
	now := a.now()
	unused := now.Sub(s.LastUsed)
	if unused > sessionLifetime {
		return false
	}
	if unused >= sessionRenewal {
		s.LastUsed = now
		if err := store.WriteJSON(a.path, a.file); err != nil {
			a.log.Warn("Saving the sessions failed", "error", err)
		}
	}
	return true
}

// logIn returns the token of a new session.
func (a *Auth) logIn(password string) (string, error) {
	a.checking.Lock()
	defer a.checking.Unlock()
	if err := a.check(password); err != nil {
		return "", err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	token, s := newSession(now)
	next := *a.file
	next.Sessions = slices.DeleteFunc(slices.Clone(next.Sessions), func(s session) bool { return now.Sub(s.LastUsed) > sessionLifetime })
	if extra := len(next.Sessions) + 1 - maxSessions; extra > 0 {
		slices.SortStableFunc(next.Sessions, func(a, b session) int { return a.LastUsed.Compare(b.LastUsed) })
		next.Sessions = next.Sessions[extra:]
	}
	next.Sessions = append(next.Sessions, s)
	if err := store.WriteJSON(a.path, next); err != nil {
		a.log.Error("Saving the sessions failed", "error", err)
		return "", errors.New("Saving the login failed")
	}
	a.file = &next
	return token, nil
}

// logOut ends the session of the token.
func (a *Auth) logOut(token string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.file == nil || token == "" {
		return
	}
	hash := sha256.Sum256([]byte(token))
	before := len(a.file.Sessions)
	a.file.Sessions = slices.DeleteFunc(a.file.Sessions, func(s session) bool { return string(s.Hash) == string(hash[:]) })
	if len(a.file.Sessions) == before {
		return
	}
	if err := store.WriteJSON(a.path, a.file); err != nil {
		a.log.Error("Saving the sessions failed", "error", err)
	}
}

// setPassword replaces the password and ends all sessions. It returns the token of a new session.
// An empty password removes it.
func (a *Auth) setPassword(current, password string) (string, error) {
	switch {
	case password == "":
	case utf8.RuneCountInString(password) < minPasswordLength:
		return "", errPasswordLength
	case len(password) > maxPasswordBytes:
		return "", errPasswordSize
	}
	a.checking.Lock()
	defer a.checking.Unlock()
	if err := a.check(current); err != nil && !errors.Is(err, errNoPassword) {
		return "", err
	}
	if password == "" {
		a.mu.Lock()
		defer a.mu.Unlock()
		if err := os.Remove(a.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			a.log.Error("Removing the password failed", "error", err)
			return "", errors.New("Removing the password failed")
		}
		a.file = nil
		a.log.Info("Removed the password")
		return "", nil
	}
	salt := make([]byte, 16)
	_, _ = rand.Read(salt)
	hash, err := pbkdf2.Key(sha256.New, password, salt, hashIterations, sha256.Size)
	if err != nil {
		a.log.Error("Hashing the password failed", "error", err)
		return "", errPasswordSave
	}
	token, s := newSession(a.now())
	next := &authFile{Salt: salt, Iterations: hashIterations, Hash: hash, Sessions: []session{s}}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := store.WriteJSON(a.path, next); err != nil {
		a.log.Error("Saving the password failed", "error", err)
		return "", errPasswordSave
	}
	a.file = next
	a.log.Info("Changed the password")
	return token, nil
}

// check compares the password with the saved one; call it with checking held.
func (a *Auth) check(password string) error {
	a.mu.Lock()
	f := a.file
	a.mu.Unlock()
	if f == nil {
		return errNoPassword
	}
	if a.failures.TokensAt(a.now()) < 1 {
		return errTooManyLogins
	}
	if len(password) <= maxPasswordBytes {
		hash, err := pbkdf2.Key(sha256.New, password, f.Salt, f.Iterations, len(f.Hash))
		if err != nil {
			return fmt.Errorf("Checking the password failed: %w", err)
		}
		if subtle.ConstantTimeCompare(hash, f.Hash) == 1 {
			return nil
		}
	}
	a.failures.AllowN(a.now(), 1)
	a.log.Warn("Wrong password entered")
	return errWrongPassword
}

func newSession(now time.Time) (string, session) {
	b := make([]byte, sessionTokenLength)
	_, _ = rand.Read(b)
	token := base64.RawURLEncoding.EncodeToString(b)
	hash := sha256.Sum256([]byte(token))
	return token, session{Hash: hash[:], LastUsed: now}
}

// sessionToken reads the token from the cookie, or from the header sent by the browser extension.
func sessionToken(r *http.Request) string {
	if token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
		return token
	}
	if c, err := r.Cookie(sessionCookie); err == nil {
		return c.Value
	}
	return ""
}

// setSessionCookie saves the token in the browser. An empty token deletes the cookie.
func setSessionCookie(w http.ResponseWriter, r *http.Request, token string) {
	maxAge := int(cookieLifetime.Seconds())
	if token == "" {
		maxAge = -1
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https"),
		SameSite: http.SameSiteLaxMode,
	})
}

func writeAuthError(w http.ResponseWriter, err error) {
	status := http.StatusBadRequest
	if errors.Is(err, errTooManyLogins) {
		status = http.StatusTooManyRequests
	}
	writeJSON(w, status, errorDTO{Message: err.Error()})
}

// sessionRoutes adds the routes that work without a login.
func (s *Server) sessionRoutes(mux *http.ServeMux) {
	handle := func(pattern string, h http.HandlerFunc) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			h(w, r)
		})
	}
	logIn := func(w http.ResponseWriter, r *http.Request) (string, bool) {
		var req passwordRequest
		if !readJSON(w, r, &req) {
			return "", false
		}
		token, err := s.auth.logIn(req.Password)
		if err != nil {
			writeAuthError(w, err)
			return "", false
		}
		return token, true
	}
	handle("GET /api/session", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, sessionDTO{PasswordSet: s.auth.passwordSet(), LoggedIn: s.auth.allowed(sessionToken(r))})
	})
	handle("POST /api/session", func(w http.ResponseWriter, r *http.Request) {
		if token, ok := logIn(w, r); ok {
			setSessionCookie(w, r, token)
			w.WriteHeader(http.StatusNoContent)
		}
	})
	handle("POST /api/session/token", func(w http.ResponseWriter, r *http.Request) {
		if token, ok := logIn(w, r); ok {
			writeJSON(w, http.StatusOK, sessionTokenDTO{Token: token})
		}
	})
	handle("DELETE /api/session", func(w http.ResponseWriter, r *http.Request) {
		s.auth.logOut(sessionToken(r))
		setSessionCookie(w, r, "")
		w.WriteHeader(http.StatusNoContent)
	})
}

func (s *Server) changePassword(w http.ResponseWriter, r *http.Request) {
	var req passwordChangeRequest
	if !readJSON(w, r, &req) {
		return
	}
	token, err := s.auth.setPassword(req.Current, req.Password)
	if err != nil {
		writeAuthError(w, err)
		return
	}
	setSessionCookie(w, r, token)
	w.WriteHeader(http.StatusNoContent)
}

// requireLogin answers 401 without a session, if a password is set.
func (s *Server) requireLogin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.auth.allowed(sessionToken(r)) {
			writeJSON(w, http.StatusUnauthorized, errorDTO{Message: "This server needs a password"})
			return
		}
		next.ServeHTTP(w, r)
	})
}
