// Package alerts sends an account's alerts to an ntfy topic.
package alerts

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rakijah/autolurk/internal/store"
)

type Type string

const (
	Login       Type = "login"
	Error       Type = "error"
	Stale       Type = "stale"
	Outside     Type = "outside"
	ClaimReward Type = "claimReward"
	LinkAccount Type = "linkAccount"
	Claimed     Type = "claimed"
)

var types = []Type{Login, Error, Stale, Outside, ClaimReward, LinkAccount, Claimed}

const (
	maxSent          = 500
	maxPendingClaims = 50
	requestTimeout   = 15 * time.Second
)

type data struct {
	URL      string   `json:"url"`
	Token    string   `json:"token"`
	Disabled []Type   `json:"disabled"`
	HadLogin bool     `json:"hadLogin"`
	Sent     []string `json:"sent"`
}

type Alert struct {
	Title   string
	Message string
	Click   string
	Urgent  bool
}

// Condition is an alert that is due while its condition holds. Key identifies it, so that it is sent only once.
// A Permanent alert is never sent again; others can be sent again after the condition has cleared.
type Condition struct {
	Key       string
	Permanent bool
	Type      Type
	Alert     Alert
}

// Settings is what the notifications page shows.
type Settings struct {
	URL      string `json:"url"`
	HasToken bool   `json:"hasToken"`
	Disabled []Type `json:"disabled"`
}

// Alerts are the alerts of one account. It is safe for concurrent use.
type Alerts struct {
	path  string
	label func() string
	http  *http.Client
	log   *slog.Logger

	mu     sync.Mutex
	data   data
	claims []Alert
}

// New loads the alert settings. label prefixes alert titles, to tell accounts apart.
func New(path string, label func() string, log *slog.Logger) *Alerts {
	d, err := store.LoadJSON(path, func() data { return data{} })
	if err != nil {
		log.Warn("Loading the notification settings failed", "error", err)
	}
	return &Alerts{path: path, label: label, http: &http.Client{Timeout: requestTimeout}, log: log, data: d}
}

func (a *Alerts) Settings() Settings {
	a.mu.Lock()
	defer a.mu.Unlock()
	return Settings{URL: a.data.URL, HasToken: a.data.Token != "", Disabled: slices.Clone(a.data.Disabled)}
}

func (a *Alerts) HadLogin() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.data.HadLogin
}

func (a *Alerts) SetHadLogin(v bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.data.HadLogin != v {
		a.data.HadLogin = v
		a.save()
	}
}

// IsValidURL reports whether url is an http(s) URL with a topic.
func IsValidURL(rawURL string) bool {
	u, err := url.Parse(rawURL)
	return err == nil && u.IsAbs() && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" &&
		strings.Trim(u.Path, "/") != ""
}

// Update sets the topic. A nil token keeps the saved one, unless the topic moves to another server.
func (a *Alerts) Update(topicURL string, token *string, disabled []Type) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if token == nil && topicURL != a.data.URL && !sameServer(topicURL, a.data.URL) {
		a.data.Token = ""
	}
	a.data.URL = topicURL
	if token != nil {
		a.data.Token = *token
	}
	var kept []Type
	for _, t := range types {
		if slices.Contains(disabled, t) {
			kept = append(kept, t)
		}
	}
	a.data.Disabled = kept
	if slices.Contains(kept, Claimed) {
		a.claims = nil
	}
	a.save()
}

// QueueClaim queues a claim alert, sent at the next Process.
func (a *Alerts) QueueClaim(alert Alert) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.data.URL == "" || slices.Contains(a.data.Disabled, Claimed) {
		return
	}
	if len(a.claims) >= maxPendingClaims {
		a.claims = a.claims[1:]
	}
	a.claims = append(a.claims, alert)
}

func sentKey(c Condition) string {
	if c.Permanent {
		return "once:" + c.Key
	}
	return c.Key
}

// Process sends the due alerts that weren't sent yet, then the queued claims.
func (a *Alerts) Process(ctx context.Context, conditions []Condition) {
	a.mu.Lock()
	active := map[string]bool{}
	for _, c := range conditions {
		active[c.Key] = true
	}
	before := len(a.data.Sent)
	a.data.Sent = slices.DeleteFunc(a.data.Sent, func(key string) bool { return !strings.Contains(key, ":") && !active[key] })
	if len(a.data.Sent) != before {
		a.save()
	}
	if a.data.URL == "" {
		a.mu.Unlock()
		return
	}
	var unsent []Condition
	for _, c := range conditions {
		if !slices.Contains(a.data.Disabled, c.Type) && !slices.Contains(a.data.Sent, sentKey(c)) {
			unsent = append(unsent, c)
		}
	}
	a.mu.Unlock()
	for _, c := range unsent {
		if a.Send(ctx, c.Alert) != "" {
			return
		}
		a.mu.Lock()
		a.data.Sent = append(a.data.Sent, sentKey(c))
		if len(a.data.Sent) > maxSent {
			a.data.Sent = a.data.Sent[1:]
		}
		a.save()
		a.mu.Unlock()
	}
	for {
		a.mu.Lock()
		if len(a.claims) == 0 {
			a.mu.Unlock()
			return
		}
		claim := a.claims[0]
		a.mu.Unlock()
		if a.Send(ctx, claim) != "" {
			return
		}
		a.mu.Lock()
		if len(a.claims) > 0 && a.claims[0] == claim {
			a.claims = a.claims[1:]
		}
		a.mu.Unlock()
	}
}

type message struct {
	Topic    string `json:"topic"`
	Title    string `json:"title"`
	Message  string `json:"message"`
	Priority int    `json:"priority"`
	Click    string `json:"click,omitzero"`
}

// Send sends an alert and returns an error message, or "" if it was sent.
func (a *Alerts) Send(ctx context.Context, alert Alert) string {
	a.mu.Lock()
	topicURL, token := a.data.URL, a.data.Token
	a.mu.Unlock()
	if !IsValidURL(topicURL) {
		return "No ntfy topic URL is set"
	}
	u, _ := url.Parse(strings.TrimRight(topicURL, "/"))
	segments := strings.Split(u.Path, "/")
	title := alert.Title
	if prefix := a.label(); prefix != "" {
		title = prefix + ": " + title
	}
	priority := 3
	if alert.Urgent {
		priority = 4
	}
	body, err := json.Marshal(message{
		Topic: segments[len(segments)-1], Title: title, Message: alert.Message, Priority: priority, Click: alert.Click,
	})
	if err != nil {
		return err.Error()
	}
	server := u.ResolveReference(&url.URL{Path: "."})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server.String(), bytes.NewReader(body))
	if err != nil {
		return err.Error()
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := a.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err().Error()
		}
		a.log.Warn("ntfy is not reachable", "error", err)
		return "ntfy is not reachable: " + err.Error()
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return ""
	}
	a.log.Warn("ntfy rejected the alert", "status", resp.StatusCode)
	return fmt.Sprintf("ntfy answered %d %s", resp.StatusCode, http.StatusText(resp.StatusCode))
}

func sameServer(a, b string) bool {
	first, err1 := url.Parse(a)
	second, err2 := url.Parse(b)
	return err1 == nil && err2 == nil && first.IsAbs() && second.IsAbs() &&
		first.Scheme == second.Scheme && strings.EqualFold(first.Host, second.Host)
}

// save writes the settings; call it with the lock held.
func (a *Alerts) save() {
	if err := store.WriteJSON(a.path, a.data); err != nil {
		a.log.Error("Saving the notification settings failed", "error", err)
	}
}
