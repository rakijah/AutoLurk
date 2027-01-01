// Package server serves the web interface and its API.
package server

import (
	"bytes"
	"context"
	"embed"
	"encoding/json/v2"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rakijah/autolurk/internal/alerts"
	"github.com/rakijah/autolurk/internal/miner"
	"github.com/rakijah/autolurk/internal/settings"
)

//go:embed all:wwwroot
var embedded embed.FS

const (
	maxBodySize       = 1 << 20
	keepAliveInterval = 15 * time.Second
	statusInterval    = time.Second
	pingTimeout       = 5 * time.Second

	maxReportedAccounts = 20
	maxReportedChannels = 10
	maxClientLength     = 64
)

// EmbeddedFiles returns the built web interface.
func EmbeddedFiles() fs.FS {
	sub, err := fs.Sub(embedded, "wwwroot/dist")
	if err != nil {
		panic(err)
	}
	return sub
}

// Server serves the web interface of the accounts.
type Server struct {
	accounts *Manager
	auth     *Auth
	files    fs.FS
	hosts    []string
	stopping <-chan struct{}
	// api holds the routes that need a login if a password is set.
	api *http.ServeMux
}

// New creates the handler. hosts are the allowed host names, see ParseHosts; stopping ends open event streams.
func New(accounts *Manager, auth *Auth, files fs.FS, hosts []string, stopping <-chan struct{}) http.Handler {
	s := &Server{accounts: accounts, auth: auth, files: files, hosts: hosts, stopping: stopping, api: http.NewServeMux()}
	s.apiRoutes()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.healthz)
	s.sessionRoutes(mux)
	mux.Handle("/api/", s.requireLogin(s.api))
	mux.HandleFunc("/", s.static)
	h := s.crossOriginFilter(mux)
	h = s.securityHeaders(h)
	return s.hostFilter(h)
}

func (s *Server) apiRoutes() {
	mux := s.api
	mux.HandleFunc("PUT /api/password", s.changePassword)
	mux.HandleFunc("GET /api/settings", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, s.accounts.Intervals())
	})
	mux.HandleFunc("PUT /api/settings", func(w http.ResponseWriter, r *http.Request) {
		intervals := settings.DefaultIntervals()
		if readJSON(w, r, &intervals) {
			noContentOr(w, s.accounts.SetIntervals(intervals))
		}
	})

	mux.HandleFunc("GET /api/accounts", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, http.StatusOK, s.accounts.List()) })
	mux.HandleFunc("POST /api/accounts", func(w http.ResponseWriter, _ *http.Request) {
		id, err := s.accounts.Add()
		if err != nil {
			writeError(w, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, accountIDDTO{ID: id})
	})
	mux.HandleFunc("PUT /api/accounts/order", func(w http.ResponseWriter, r *http.Request) {
		var req accountOrderRequest
		if !readJSON(w, r, &req) {
			return
		}
		noContentOr(w, s.accounts.Reorder(req.IDs))
	})
	mux.HandleFunc("DELETE /api/accounts/{account}", func(w http.ResponseWriter, r *http.Request) {
		noContentOr(w, s.accounts.Remove(r.PathValue("account")))
	})

	mux.HandleFunc("PUT /api/watching", s.reportWatching)

	s.account("GET /events", s.events)
	s.account("GET /campaigns", func(w http.ResponseWriter, _ *http.Request, a *Account) { writeJSON(w, http.StatusOK, a.campaigns()) })
	s.account("GET /history", func(w http.ResponseWriter, _ *http.Request, a *Account) { writeJSON(w, http.StatusOK, a.historyList()) })
	s.account("GET /log", func(w http.ResponseWriter, _ *http.Request, a *Account) { writeJSON(w, http.StatusOK, a.logList()) })
	s.account("GET /points", func(w http.ResponseWriter, _ *http.Request, a *Account) { writeJSON(w, http.StatusOK, a.earnedList()) })

	s.account("GET /settings", func(w http.ResponseWriter, _ *http.Request, a *Account) {
		writeJSON(w, http.StatusOK, a.settingsResponse())
	})
	s.account("PUT /settings", func(w http.ResponseWriter, r *http.Request, a *Account) {
		var u settingsUpdate
		if !readJSON(w, r, &u) {
			return
		}
		if !u.PriorityMode.Valid() {
			writeError(w, "Unknown priority mode")
			return
		}
		noContentOr(w, a.updateSettings(u))
	})

	s.account("GET /notifications", func(w http.ResponseWriter, _ *http.Request, a *Account) {
		writeJSON(w, http.StatusOK, a.alerts.Settings())
	})
	s.account("PUT /notifications", func(w http.ResponseWriter, r *http.Request, a *Account) {
		var u alertSettingsUpdate
		if !readJSON(w, r, &u) {
			return
		}
		topic := strings.TrimSpace(derefOr(u.URL))
		if topic != "" && !alerts.IsValidURL(topic) {
			writeError(w, "Enter the full topic URL, for example https://ntfy.sh/my-topic")
			return
		}
		var token *string
		if u.Token != nil {
			token = new(strings.TrimSpace(*u.Token))
		}
		a.alerts.Update(topic, token, u.Disabled)
		writeJSON(w, http.StatusOK, a.alerts.Settings())
	})
	s.account("POST /notifications/test", func(w http.ResponseWriter, r *http.Request, a *Account) {
		noContentOr(w, a.alerts.Send(r.Context(), alerts.Alert{Title: "AutoLurk", Message: "Test notification"}))
	})

	s.account("POST /login", func(w http.ResponseWriter, r *http.Request, a *Account) {
		var req loginRequest
		if !readJSON(w, r, &req) {
			return
		}
		noContentOr(w, a.logIn(derefOr(req.URL)))
	})
	s.account("POST /refresh", func(w http.ResponseWriter, _ *http.Request, a *Account) {
		a.refresh()
		w.WriteHeader(http.StatusNoContent)
	})
	s.account("POST /pause", func(w http.ResponseWriter, _ *http.Request, a *Account) {
		a.pause()
		w.WriteHeader(http.StatusNoContent)
	})
	s.account("POST /resume", func(w http.ResponseWriter, _ *http.Request, a *Account) {
		a.resume()
		w.WriteHeader(http.StatusNoContent)
	})

	s.account("PUT /pin", func(w http.ResponseWriter, r *http.Request, a *Account) {
		var req pinRequest
		if !readJSON(w, r, &req) {
			return
		}
		if !a.pin(derefOr(req.ID)) {
			writeError(w, "This campaign can't be mined right now")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	s.account("DELETE /pin", func(w http.ResponseWriter, _ *http.Request, a *Account) {
		a.unpin()
		w.WriteHeader(http.StatusNoContent)
	})
	ignore := func(campaign, ignored bool, notFound string) func(http.ResponseWriter, *http.Request, *Account) {
		return func(w http.ResponseWriter, r *http.Request, a *Account) {
			if !a.setIgnored(campaign, r.PathValue("id"), ignored) {
				writeError(w, notFound)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		}
	}
	s.account("PUT /campaigns/{id}/ignore", ignore(true, true, "Campaign not found"))
	s.account("DELETE /campaigns/{id}/ignore", ignore(true, false, "Campaign not found"))
	s.account("PUT /drops/{id}/ignore", ignore(false, true, "Drop not found"))
	s.account("DELETE /drops/{id}/ignore", ignore(false, false, "Drop not found"))

	s.account("GET /channels/lookup", func(w http.ResponseWriter, r *http.Request, a *Account) {
		channel, message := a.lookUpChannel(r.Context(), r.URL.Query().Get("name"))
		if channel == nil {
			writeError(w, message)
			return
		}
		writeJSON(w, http.StatusOK, channel)
	})
	s.account("GET /follows", func(w http.ResponseWriter, r *http.Request, a *Account) {
		channels, message := a.follows(r.Context())
		if channels == nil {
			writeError(w, message)
			return
		}
		writeJSON(w, http.StatusOK, channels)
	})
	s.account("GET /categories", func(w http.ResponseWriter, r *http.Request, a *Account) {
		categories, message := a.searchCategories(r.Context(), r.URL.Query().Get("query"))
		if categories == nil {
			writeError(w, message)
			return
		}
		writeJSON(w, http.StatusOK, categories)
	})
	s.account("GET /tags", func(w http.ResponseWriter, r *http.Request, a *Account) {
		tags, message := a.searchTags(r.Context(), r.URL.Query().Get("query"))
		if tags == nil {
			writeError(w, message)
			return
		}
		writeJSON(w, http.StatusOK, tags)
	})
	s.account("GET /collections", func(w http.ResponseWriter, r *http.Request, a *Account) {
		collections, message := a.collections(r.Context())
		if collections == nil {
			writeError(w, message)
			return
		}
		writeJSON(w, http.StatusOK, collections)
	})
	s.account("GET /collections/lookup", func(w http.ResponseWriter, r *http.Request, a *Account) {
		collection, message := a.lookUpCollection(r.Context(), r.URL.Query().Get("name"))
		if collection == nil {
			writeError(w, message)
			return
		}
		writeJSON(w, http.StatusOK, collection)
	})
	s.account("PUT /points-channels/{id}", func(w http.ResponseWriter, r *http.Request, a *Account) {
		id, ok := pathID(w, r)
		if ok {
			noContentOr(w, a.addPointsChannel(r.Context(), id))
		}
	})
	s.account("POST /channels/{id}/watch", func(w http.ResponseWriter, r *http.Request, a *Account) {
		id, ok := pathID(w, r)
		if !ok {
			return
		}
		if !a.watch(id) {
			writeError(w, "This channel can't be watched right now")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	s.account("POST /idle-badges/{id}/skip", func(w http.ResponseWriter, r *http.Request, a *Account) {
		if !a.skipIdleBadge(r.PathValue("id")) {
			writeError(w, "This badge isn't being watched anymore")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	s.account("POST /idle-timer/skip", func(w http.ResponseWriter, _ *http.Request, a *Account) {
		if !a.skipIdleTimer() {
			writeError(w, "The idle timer isn't running anymore")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

// account routes a pattern below /api/accounts/{account}, answering 404 for unknown accounts.
func (s *Server) account(pattern string, h func(http.ResponseWriter, *http.Request, *Account)) {
	method, route, _ := strings.Cut(pattern, " ")
	s.api.HandleFunc(method+" /api/accounts/{account}"+route, func(w http.ResponseWriter, r *http.Request) {
		a := s.accounts.Get(r.PathValue("account"))
		if a == nil {
			writeJSON(w, http.StatusNotFound, errorDTO{Message: "This account doesn't exist"})
			return
		}
		h(w, r, a)
	})
}

// reportWatching takes everything a browser plays, so a channel that is missing has ended.
func (s *Server) reportWatching(w http.ResponseWriter, r *http.Request) {
	var req watchingRequest
	if !readJSON(w, r, &req) {
		return
	}
	if req.Client == "" || len(req.Client) > maxClientLength || len(req.Watching) > maxReportedAccounts {
		writeError(w, "The request is invalid")
		return
	}
	watching := map[string][]miner.ReportedStream{}
	for _, entry := range req.Watching {
		account := strings.ToLower(entry.Account)
		if !loginRegex.MatchString(account) || len(entry.Channels) > maxReportedChannels {
			writeError(w, "The request is invalid")
			return
		}
		streams := watching[account]
		use := miner.StreamUse{NoDrops: entry.NoDrops, NoPoints: entry.NoPoints}
		for _, c := range entry.Channels {
			c = strings.ToLower(c)
			if !loginRegex.MatchString(c) {
				writeError(w, "The request is invalid")
				return
			}
			if i := slices.IndexFunc(streams, func(s miner.ReportedStream) bool { return s.Login == c }); i >= 0 {
				streams[i].NoDrops = streams[i].NoDrops && use.NoDrops
				streams[i].NoPoints = streams[i].NoPoints && use.NoPoints
			} else {
				streams = append(streams, miner.ReportedStream{Login: c, StreamUse: use})
			}
		}
		watching[account] = streams
	}
	writeJSON(w, http.StatusOK, watchingDTO{Accounts: s.accounts.ReportWatching(r.Context(), req.Client, watching)})
}

func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return 0, false
	}
	return id, true
}

func (s *Server) healthz(w http.ResponseWriter, _ *http.Request) {
	done := make(chan struct{})
	go func() {
		s.accounts.PingAll()
		close(done)
	}()
	select {
	case <-done:
		w.WriteHeader(http.StatusOK)
	case <-time.After(pingTimeout):
		w.WriteHeader(http.StatusServiceUnavailable)
	}
}

// events streams the account status whenever it changes, and at least every 15 seconds.
func (s *Server) events(w http.ResponseWriter, r *http.Request, a *Account) {
	rc := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	if err := rc.Flush(); err != nil {
		return
	}
	token := sessionToken(r)
	ticker := time.NewTicker(statusInterval)
	defer ticker.Stop()
	var previous []byte
	var serialized *statusDTO
	var sentAt time.Time
	data := previous
	for {
		if status := a.Status(); status != serialized {
			serialized = status
			encoded, err := json.Marshal(status)
			if err != nil {
				return
			}
			data = encoded
		}
		if !bytes.Equal(data, previous) || time.Since(sentAt) >= keepAliveInterval {
			previous = data
			sentAt = time.Now()
			if _, err := io.WriteString(w, "data: "+string(data)+"\n\n"); err != nil {
				return
			}
			if err := rc.Flush(); err != nil {
				return
			}
		}
		select {
		case <-r.Context().Done():
			return
		case <-s.stopping:
			return
		case <-ticker.C:
		}
		if !s.auth.allowed(token) {
			return
		}
	}
}

// static serves the web interface, with index.html for every page.
func (s *Server) static(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.NotFound(w, r)
		return
	}
	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if name == "" {
		name = "index.html"
	}
	if info, err := fs.Stat(s.files, name); err != nil || info.IsDir() {
		name = "index.html"
	}
	if strings.HasPrefix(name, "assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	if name == "index.html" {
		// ServeFileFS redirects requests for index.html to the directory.
		data, err := fs.ReadFile(s.files, name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
		return
	}
	http.ServeFileFS(w, r, s.files, name)
}

// crossOriginFilter rejects changes requested by other websites. The browser extension may use a few routes.
func (s *Server) crossOriginFilter(next http.Handler) http.Handler {
	extension := http.NewServeMux()
	for _, pattern := range []string{
		"POST /api/session/token",
		"PUT /api/watching",
		"POST /api/accounts/{account}/pause",
		"POST /api/accounts/{account}/resume",
	} {
		extension.Handle(pattern, next)
	}
	protected := http.NewCrossOriginProtection().Handler(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Websites can't send these origins.
		origin := r.Header.Get("Origin")
		if strings.HasPrefix(origin, "chrome-extension://") || strings.HasPrefix(origin, "moz-extension://") {
			if _, pattern := extension.Handler(r); pattern != "" {
				next.ServeHTTP(w, r)
				return
			}
		}
		protected.ServeHTTP(w, r)
	})
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy",
			"default-src 'self'; img-src 'self' https: data:; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

// ParseHosts reads a list of allowed hosts separated by commas or semicolons. Empty means any host.
func ParseHosts(value string) []string {
	var hosts []string
	for h := range strings.FieldsFuncSeq(value, func(r rune) bool { return r == ',' || r == ';' }) {
		if h = strings.ToLower(strings.TrimSpace(h)); h != "" {
			hosts = append(hosts, h)
		}
	}
	return hosts
}

// HostAllowed reports whether the Host header names an allowed host.
func HostAllowed(hosts []string, hostHeader string) bool {
	host := strings.ToLower(hostHeader)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	for _, allowed := range hosts {
		switch {
		case allowed == "*":
			return true
		case strings.HasPrefix(allowed, "*."):
			if strings.HasSuffix(host, allowed[1:]) {
				return true
			}
		case strings.TrimSuffix(strings.TrimPrefix(allowed, "["), "]") == host:
			return true
		}
	}
	return len(hosts) == 0
}

func (s *Server) hostFilter(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !HostAllowed(s.hosts, r.Host) {
			http.Error(w, "Invalid host name", http.StatusBadRequest)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

func writeError(w http.ResponseWriter, message string) {
	writeJSON(w, http.StatusBadRequest, errorDTO{Message: message})
}

// noContentOr answers 204, or 400 with the message if there is one.
func noContentOr(w http.ResponseWriter, message string) {
	if message != "" {
		writeError(w, message)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodySize))
	if err == nil {
		err = json.Unmarshal(data, v)
	}
	if err != nil {
		if _, tooLarge := errors.AsType[*http.MaxBytesError](err); tooLarge {
			writeJSON(w, http.StatusRequestEntityTooLarge, errorDTO{Message: "The request is too large"})
			return false
		}
		writeError(w, "The request is invalid")
		return false
	}
	return true
}

// Shutdown waits up to timeout for the server to finish.
func Shutdown(srv *http.Server, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return srv.Shutdown(ctx)
}
