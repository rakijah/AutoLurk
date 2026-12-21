package twitch

import (
	"context"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/rakijah/autolurk/internal/store"
)

// RedirectURI is where Twitch sends the browser after a login.
const RedirectURI = "https://www.twitch.tv/"

// LoginState is what the login page shows.
type LoginState struct {
	Status       string
	UserID       int64 // 0 while logged out
	Username     string
	ExpiresAt    time.Time
	AuthorizeURL string // set while a login is pending
}

func (s LoginState) LoggedIn() bool { return s.UserID != 0 }

func (s LoginState) Pending() bool { return s.AuthorizeURL != "" }

// Login is the login state of an account and the pending browser login. It is safe for concurrent use.
type Login struct {
	mu      sync.Mutex
	state   LoginState
	pending chan string
	nonce   string
	// OnUpdate is called after every change, without any lock of Login held.
	OnUpdate func()
}

func NewLogin() *Login { return &Login{state: LoginState{Status: "Logged out"}} }

func (l *Login) State() LoginState {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.state
}

func (l *Login) update(status string, userID int64, username string, expiresAt time.Time) {
	l.mu.Lock()
	l.state.Status = status
	l.state.UserID = userID
	l.state.Username = username
	l.state.ExpiresAt = expiresAt
	l.mu.Unlock()
	l.notify()
}

func (l *Login) notify() {
	if l.OnUpdate != nil {
		l.OnUpdate()
	}
}

// Complete finishes the pending login with the address Twitch redirected to.
func (l *Login) Complete(redirect *url.URL) bool {
	fragment, _ := url.ParseQuery(strings.TrimPrefix(redirect.Fragment, "#"))
	query := redirect.Query()
	errText := first(fragment.Get("error_description"), fragment.Get("error"), query.Get("error_description"), query.Get("error"))
	l.mu.Lock()
	defer l.notify()
	defer l.mu.Unlock()
	if errText != "" {
		l.state.Status = "Login failed: " + errText
		return false
	}
	token := fragment.Get("access_token")
	if token == "" || fragment.Get("state") != l.nonce {
		l.state.Status = "Login failed: invalid response"
		return false
	}
	if l.pending == nil {
		return false
	}
	select {
	case l.pending <- token:
		l.pending = nil
		return true
	default:
		return false
	}
}

func first(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// request shows the authorize link and waits until the login completes.
func (l *Login) request(ctx context.Context, authorizeURL, nonce, status string) (string, error) {
	pending := make(chan string, 1)
	l.mu.Lock()
	l.nonce = nonce
	l.pending = pending
	l.state = LoginState{Status: status, AuthorizeURL: authorizeURL}
	l.mu.Unlock()
	l.notify()
	defer func() {
		l.mu.Lock()
		l.state.AuthorizeURL = ""
		if l.pending == pending {
			l.pending = nil
		}
		l.nonce = ""
		l.mu.Unlock()
	}()
	select {
	case token := <-pending:
		return token, nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// Session is the stored login of an account.
type Session struct {
	DeviceID    string `json:"deviceId,omitzero"`
	AccessToken string `json:"accessToken,omitzero"`
}

// SessionStore keeps the session in one file.
type SessionStore struct{ Path string }

func (s *SessionStore) Load() Session {
	session, _ := store.LoadJSON(s.Path, func() Session { return Session{} })
	return session
}

func (s *SessionStore) Save(session Session) error { return store.WriteJSON(s.Path, session) }
