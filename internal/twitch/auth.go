package twitch

import (
	"context"
	"crypto/rand"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	validateURL  = "https://id.twitch.tv/oauth2/validate"
	authorizeURL = "https://id.twitch.tv/oauth2/authorize"
	revokeURL    = "https://id.twitch.tv/oauth2/revoke"
	expiryMargin = 5 * time.Minute
	maxTimer     = 20 * 24 * time.Hour
)

const (
	hexLower = "0123456789abcdef"
	ascii    = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
)

// Nonce returns length random characters from chars.
func Nonce(chars string, length int) string {
	var b strings.Builder
	for range length {
		n, _ := rand.Int(rand.Reader, big.NewInt(int64(len(chars))))
		b.WriteByte(chars[n.Int64()])
	}
	return b.String()
}

// Auth holds the login of an account and logs in when needed. It is safe for concurrent use.
type Auth struct {
	client  *Client
	login   *Login
	session *SessionStore
	print   func(string)

	validating sync.Mutex

	mu            sync.Mutex
	loggedIn      chan struct{} // closed while logged in
	userID        int64
	deviceID      string
	sessionID     string
	accessToken   string
	expiresAt     time.Time
	stopTimer     context.CancelFunc
	expiredReason string
	closed        bool

	// OnExpired is called after the login expired.
	OnExpired func()
}

func newAuth(client *Client, login *Login, session *SessionStore, print func(string)) *Auth {
	return &Auth{client: client, login: login, session: session, print: print, loggedIn: make(chan struct{})}
}

func (a *Auth) isLoggedIn() bool {
	select {
	case <-a.loggedIn:
		return true
	default:
		return false
	}
}

// LoggedIn returns a channel that is closed while the account is logged in.
func (a *Auth) LoggedIn() <-chan struct{} {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.loggedIn
}

// WaitLoggedIn waits until the account is logged in.
func (a *Auth) WaitLoggedIn(ctx context.Context) error {
	select {
	case <-a.LoggedIn():
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (a *Auth) UserID() int64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.userID
}

func (a *Auth) AccessToken() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.accessToken
}

// Validate logs in unless the account is logged in, which may wait for a browser login.
func (a *Auth) Validate(ctx context.Context) error {
	a.mu.Lock()
	expired := a.isLoggedIn() && !a.expiresAt.IsZero() && !time.Now().Before(a.expiresAt.Add(-expiryMargin))
	a.mu.Unlock()
	if expired {
		a.Expire("Login expired")
	}
	a.mu.Lock()
	loggedIn := a.isLoggedIn()
	a.mu.Unlock()
	if loggedIn {
		return nil
	}
	a.validating.Lock()
	defer a.validating.Unlock()
	a.mu.Lock()
	loggedIn = a.isLoggedIn()
	a.mu.Unlock()
	if loggedIn {
		return nil
	}
	return a.validate(ctx)
}

func (a *Auth) applyHeaders(req *http.Request, gql bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	h := req.Header
	h.Set("Accept", "*/*")
	h.Set("Accept-Language", "en-US")
	h.Set("Pragma", "no-cache")
	h.Set("Cache-Control", "no-cache")
	h.Set("Client-Id", a.client.Info.ID)
	if a.sessionID != "" {
		h.Set("Client-Session-Id", a.sessionID)
	}
	if a.deviceID != "" {
		h.Set("X-Device-Id", a.deviceID)
	}
	if gql {
		h.Set("Origin", a.client.Info.URL)
		h.Set("Referer", a.client.Info.URL)
		h.Set("Authorization", "OAuth "+a.accessToken)
	}
}

// Expire forgets the access token, so that the next request asks for a new login.
func (a *Auth) Expire(reason string) {
	a.mu.Lock()
	if a.closed || !a.isLoggedIn() {
		a.mu.Unlock()
		return
	}
	a.invalidateLocked()
	a.expiredReason = reason
	a.mu.Unlock()
	a.print(reason + ", please log in again.")
	session := a.session.Load()
	session.AccessToken = ""
	if err := a.session.Save(session); err != nil {
		a.print("Saving the login failed: " + err.Error())
	}
	a.login.update(reason, 0, "", time.Time{})
	if a.OnExpired != nil {
		a.OnExpired()
	}
}

// close keeps this Auth from changing the login, which the next run may have renewed.
func (a *Auth) close() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.closed = true
	a.stopTimerLocked()
}

func (a *Auth) stopTimerLocked() {
	if a.stopTimer != nil {
		a.stopTimer()
		a.stopTimer = nil
	}
}

func (a *Auth) invalidateLocked() {
	a.stopTimerLocked()
	a.accessToken = ""
	a.userID = 0
	a.expiresAt = time.Time{}
	if a.isLoggedIn() {
		a.loggedIn = make(chan struct{})
	}
}

// Revoke logs out and deletes the stored session.
func (a *Auth) Revoke(ctx context.Context) error {
	token := a.AccessToken()
	var err error
	if token != "" {
		err = a.revokeToken(ctx, a.client.Info.ID, token)
	}
	a.mu.Lock()
	a.invalidateLocked()
	a.mu.Unlock()
	if removeErr := os.Remove(a.session.Path); removeErr != nil && !errors.Is(removeErr, fs.ErrNotExist) {
		err = errors.Join(err, removeErr)
	}
	a.login.update("Logged out", 0, "", time.Time{})
	return err
}

func (a *Auth) revokeToken(ctx context.Context, clientID, token string) error {
	form := url.Values{"client_id": {clientID}, "token": {token}}.Encode()
	resp, err := a.client.Send(ctx, func() (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, revokeURL, strings.NewReader(form))
		if err == nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		return req, err
	}, time.Time{})
	if err != nil {
		return err
	}
	if resp.Status != http.StatusOK {
		a.print(fmt.Sprintf("Failed to invalidate the auth token: %d", resp.Status))
	}
	return nil
}

type validation struct {
	ClientID  string `json:"client_id"`
	Login     string `json:"login"`
	UserID    Int    `json:"user_id"`
	ExpiresIn int64  `json:"expires_in"`
}

var errLoginFailed = errors.New("login verification failure")

func (a *Auth) validate(ctx context.Context) error {
	a.mu.Lock()
	if a.sessionID == "" {
		a.sessionID = Nonce(hexLower, 16)
	}
	deviceID := a.deviceID
	a.mu.Unlock()
	session := a.session.Load()
	if deviceID == "" {
		deviceID = session.DeviceID
	}
	if deviceID == "" {
		var err error
		if deviceID, err = a.fetchDeviceID(ctx); err != nil {
			return err
		}
	}
	a.mu.Lock()
	a.deviceID = deviceID
	a.mu.Unlock()
	if u, err := url.Parse(a.client.Info.URL); err == nil {
		a.client.jar.SetCookies(u, []*http.Cookie{{Name: "unique_id", Value: deviceID, Path: "/", Domain: ".twitch.tv"}})
	}
	session.DeviceID = deviceID

	a.login.update("Logging in...", 0, "", time.Time{})
	var validated *validation
	for clientMismatch := 0; clientMismatch < 2 && validated == nil; clientMismatch++ {
		for range 2 {
			if session.AccessToken == "" {
				token, err := a.browserLogin(ctx)
				if err != nil {
					return err
				}
				session.AccessToken = token
			}
			token := session.AccessToken
			resp, err := a.client.Send(ctx, func() (*http.Request, error) {
				req, err := http.NewRequestWithContext(ctx, http.MethodGet, validateURL, nil)
				if err == nil {
					req.Header.Set("Authorization", "OAuth "+token)
				}
				return req, err
			}, time.Time{})
			if err != nil {
				return err
			}
			if resp.Status == http.StatusUnauthorized {
				session.AccessToken = ""
				continue
			}
			if resp.Status == http.StatusOK {
				var v validation
				if err := json.Unmarshal(resp.Body, &v); err == nil {
					validated = &v
				}
				break
			}
		}
		if validated == nil {
			return errLoginFailed
		}
		if validated.ClientID != a.client.Info.ID {
			if err := a.revokeToken(ctx, validated.ClientID, session.AccessToken); err != nil {
				return err
			}
			session.AccessToken = ""
			validated = nil
		}
	}
	if validated == nil {
		return errLoginFailed
	}

	var expiresAt time.Time
	if validated.ExpiresIn > 0 {
		expiresAt = time.Now().Add(time.Duration(validated.ExpiresIn) * time.Second)
	}
	if err := a.session.Save(session); err != nil {
		a.print("Saving the login failed: " + err.Error())
	}
	a.mu.Lock()
	a.accessToken = session.AccessToken
	a.userID = int64(validated.UserID)
	a.expiresAt = expiresAt
	a.expiredReason = ""
	a.mu.Unlock()
	a.login.update("Logged in", int64(validated.UserID), validated.Login, expiresAt)
	a.mu.Lock()
	close(a.loggedIn)
	if !expiresAt.IsZero() && !a.closed {
		a.startExpiryTimer(expiresAt)
	}
	a.mu.Unlock()
	return nil
}

func (a *Auth) startExpiryTimer(expiresAt time.Time) {
	ctx, cancel := context.WithCancel(context.Background())
	a.stopTimer = cancel
	go func() {
		for {
			remaining := time.Until(expiresAt.Add(-expiryMargin))
			if remaining <= 0 {
				break
			}
			if sleep(ctx, min(remaining, maxTimer)) != nil {
				return
			}
		}
		a.Expire("Login expired")
	}()
}

func (a *Auth) fetchDeviceID(ctx context.Context) (string, error) {
	_, err := a.client.Send(ctx, func() (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.client.Info.URL, nil)
		if err == nil {
			a.applyHeaders(req, false)
		}
		return req, err
	}, time.Time{})
	if err != nil {
		return "", err
	}
	if u, err := url.Parse(a.client.Info.URL); err == nil {
		for _, c := range a.client.jar.Cookies(u) {
			if c.Name == "unique_id" && c.Value != "" {
				return c.Value, nil
			}
		}
	}
	return Nonce(hexLower, 32), nil
}

func (a *Auth) browserLogin(ctx context.Context) (string, error) {
	nonce := Nonce(ascii, 32)
	query := url.Values{
		"client_id":     {a.client.Info.ID},
		"redirect_uri":  {RedirectURI},
		"response_type": {"token"},
		"state":         {nonce},
	}
	a.print("Log in to Twitch to continue.")
	a.mu.Lock()
	status := a.expiredReason
	a.mu.Unlock()
	if status == "" {
		status = "Login required"
	}
	token, err := a.login.request(ctx, authorizeURL+"?"+query.Encode(), nonce, status)
	if err != nil {
		return "", err
	}
	a.login.update("Logging in...", 0, "", time.Time{})
	return token, nil
}
