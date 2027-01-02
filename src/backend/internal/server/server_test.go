package server

import (
	"encoding/json/v2"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/rakijah/autolurk/internal/settings"
)

func TestHostAllowed(t *testing.T) {
	hosts := ParseHosts(" Lurk.example.com ; *.home.arpa,localhost,[::1]")
	tests := []struct {
		host string
		want bool
	}{
		{"lurk.example.com", true},
		{"LURK.example.com:8080", true},
		{"nas.home.arpa", true},
		{"home.arpa", false},
		{"localhost:5173", true},
		{"[::1]:8080", true},
		{"evil.example", false},
	}
	for _, tt := range tests {
		if got := HostAllowed(hosts, tt.host); got != tt.want {
			t.Errorf("HostAllowed(%q) = %v, want %v", tt.host, got, tt.want)
		}
	}
	if !HostAllowed(ParseHosts("*"), "anything") || !HostAllowed(nil, "anything") {
		t.Error("a wildcard or an empty list must allow any host")
	}
}

func TestChannelLogin(t *testing.T) {
	tests := map[string]string{
		"SomeStreamer":                          "somestreamer",
		"@some_streamer":                        "some_streamer",
		"https://www.twitch.tv/Streamer/videos": "streamer",
		"https://m.twitch.tv/streamer":          "streamer",
		"https://example.com/streamer":          "",
		"two words":                             "",
		strings.Repeat("a", 26):                 "",
	}
	for input, want := range tests {
		if got := channelLogin(input); got != want {
			t.Errorf("channelLogin(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestLogFileRewrite(t *testing.T) {
	f := &logFile{path: t.TempDir() + "/log.jsonl", max: 3}
	var kept []logEntry
	for i := range 10 {
		e := logEntry{Time: time.Unix(int64(i), 0).UTC(), Message: fmt.Sprint(i)}
		kept = append(kept, e)
		if len(kept) > f.max {
			kept = kept[1:]
		}
		if err := f.append(e, kept); err != nil {
			t.Fatal(err)
		}
		if f.lines > 2*f.max {
			t.Fatalf("the file has %d lines, want at most %d", f.lines, 2*f.max)
		}
	}
	loaded, err := (&logFile{path: f.path, max: 3}).load()
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded) != 3 || loaded[2].Message != "9" {
		t.Fatalf("loaded %+v, want the last 3 entries", loaded)
	}
}

func TestPointsChannelOptionsDefaults(t *testing.T) {
	var u settingsUpdate
	if err := json.Unmarshal([]byte(`{"pointsChannels":[{"id":5,"login":"a","streak":false}]}`), &u); err != nil {
		t.Fatal(err)
	}
	if u.PointsChannels == nil || len(*u.PointsChannels) != 1 {
		t.Fatalf("pointsChannels = %v", u.PointsChannels)
	}
	c := (*u.PointsChannels)[0]
	if c.ID != 5 || c.Login != "a" || !c.Points || c.Streak || !c.Badge {
		t.Errorf("got %+v, want id 5 with points and badge on and streak off", c)
	}
	if u.BadgeChannels != nil {
		t.Error("a missing list must stay nil")
	}
}

func TestFollowedBadgesSetting(t *testing.T) {
	a, err := newAccount("a", t.TempDir(), nil, func() string { return "" }, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	channel := settings.ChannelEntry{ID: 5, Login: "five"}
	a.miner.Do(func() { a.miner.Settings.BadgeChannels = []settings.ChannelEntry{channel} })
	var u settingsUpdate
	if err := json.Unmarshal([]byte(`{"priorityMode":"endingSoonest","followedBadges":true}`), &u); err != nil {
		t.Fatal(err)
	}
	if message := a.updateSettings(u); message != "" {
		t.Fatal(message)
	}
	got := a.settingsResponse().Settings
	if !got.FollowedBadges || len(got.BadgeChannels) != 1 {
		t.Errorf("got %+v, want the setting on and the channel kept", got)
	}
}

func TestCollectionSlug(t *testing.T) {
	for input, want := range map[string]string{
		" vtuber ": "vtuber",
		"https://www.twitch.tv/directory/collection/VTuber?sort=x": "vtuber",
		"https://twitch.tv/directory/collection/horror-games/":     "horror-games",
		"https://www.twitch.tv/directory/category/art":             "",
		"https://example.com/directory/collection/vtuber":          "",
		"Horror Games": "",
		"":             "",
	} {
		if got := collectionSlug(input); got != want {
			t.Errorf("collectionSlug(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestIdleBadgesSetting(t *testing.T) {
	a, err := newAccount("a", t.TempDir(), nil, func() string { return "" }, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{
		`{"priorityMode":"endingSoonest","idleBadges":{"enabled":true,"languages":["de","xx"],"tags":["#Cozy"],
			"matchAllTags":true,"excludedTags":["#Loud"],"categories":["Art"],"recommendedCategories":true,
			"collections":[{"slug":"vtuber","name":"VTubers"}],"recommendedCollections":true}}`,
		`{"priorityMode":"endingSoonest"}`,
	} {
		var u settingsUpdate
		if err := json.Unmarshal([]byte(body), &u); err != nil {
			t.Fatal(err)
		}
		if message := a.updateSettings(u); message != "" {
			t.Fatal(message)
		}
		got := a.settingsResponse().Settings.IdleBadges
		if !got.Enabled || !got.MatchAllTags || !got.RecommendedCategories || !slices.Equal(got.Languages, []string{"DE"}) ||
			!slices.Equal(got.Tags, []string{"Cozy"}) || !slices.Equal(got.ExcludedTags, []string{"Loud"}) ||
			!slices.Equal(got.Categories, []string{"Art"}) || !got.RecommendedCollections ||
			!slices.Equal(got.Collections, []settings.Collection{{Slug: "vtuber", Name: "VTubers"}}) {
			t.Errorf("after %s: %+v", body, got)
		}
	}
}

func TestIdlePointsSetting(t *testing.T) {
	a, err := newAccount("a", t.TempDir(), nil, func() string { return "" }, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	for _, enabled := range []bool{true, false} {
		u := settingsUpdate{PriorityMode: settings.EndingSoonest, IdlePoints: enabled}
		if message := a.updateSettings(u); message != "" {
			t.Fatal(message)
		}
		stored, err := settings.Load(a.paths.settings())
		if err != nil || stored.IdlePoints != enabled || a.settingsResponse().Settings.IdlePoints != enabled {
			t.Errorf("idle points = %v, %v, want %v", stored.IdlePoints, err, enabled)
		}
	}
}

func TestSubBadgeState(t *testing.T) {
	a, err := newAccount("a", t.TempDir(), nil, func() string { return "" }, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	a.miner.Do(func() {
		m := a.miner
		m.CheckedBadgeChannels()[5] = true
		m.SubBadges()[5] = time.Now().Add(-time.Hour)
		if got := badgeChannelOf(5, m).State; got != "noBadge" {
			t.Errorf("ended badge for subscribers: %s", got)
		}
		m.SubBadges()[5] = time.Now().Add(time.Hour)
		if got := badgeChannelOf(5, m); got.State != "subOnly" || got.EndsAt == nil {
			t.Errorf("badge for subscribers: %+v", got)
		}
		m.Settings.AddSeenBadge(settings.SeenBadge{CampaignID: "watch", ChannelID: 5, EndsAt: time.Now().Add(time.Hour)})
		if got := badgeChannelOf(5, m).State; got != "offline" {
			t.Errorf("with a known watch badge: %s", got)
		}
	})
}

func newTestServer(t *testing.T) (http.Handler, *Manager) {
	t.Helper()
	h, accounts, _ := newAuthTestServer(t)
	return h, accounts
}

func newAuthTestServer(t *testing.T) (http.Handler, *Manager, *Auth) {
	t.Helper()
	dir := t.TempDir()
	log := slog.New(slog.DiscardHandler)
	auth, err := LoadAuth(dir, log)
	if err != nil {
		t.Fatal(err)
	}
	accounts, err := NewManager(dir, log)
	if err != nil {
		t.Fatal(err)
	}
	files := fstest.MapFS{
		"index.html":    {Data: []byte("<!doctype html>")},
		"assets/app.js": {Data: []byte("console.log(1)")},
	}
	return New(accounts, auth, files, ParseHosts("localhost"), make(chan struct{})), accounts, auth
}

func TestRoutes(t *testing.T) {
	h, accounts := newTestServer(t)
	id := accounts.List()[0].ID
	tests := []struct {
		method, path, host string
		status             int
		body, cache        string
	}{
		{"GET", "/", "localhost", 200, "<!doctype html>", "no-cache"},
		{"GET", "/index.html", "localhost", 200, "<!doctype html>", "no-cache"},
		{"GET", "/some/page", "localhost", 200, "<!doctype html>", "no-cache"},
		{"GET", "/assets/app.js", "localhost", 200, "console.log(1)", "public, max-age=31536000, immutable"},
		{"GET", "/", "evil.example", 400, "", ""},
		{"GET", "/api/nothing", "localhost", 404, "", ""},
		{"GET", "/api/accounts/nobody/log", "localhost", 404, `{"message":"This account doesn't exist"}`, ""},
		{"GET", "/api/accounts/" + id + "/history", "localhost", 200, "[]", ""},
		{"GET", "/api/accounts/" + id + "/notifications", "localhost", 200, `{"url":"","hasToken":false,"disabled":[]}`, ""},
		{"GET", "/api/accounts/" + id + "/follows", "localhost", 400, `{"message":"Log in to Twitch first"}`, ""},
		{"POST", "/api/accounts/" + id + "/idle-badges/x/skip", "localhost", 400, `{"message":"This badge isn't being watched anymore"}`, ""},
		{"POST", "/api/accounts/" + id + "/idle-timer/skip", "localhost", 400, `{"message":"The idle timer isn't running anymore"}`, ""},
		{"DELETE", "/api/accounts/" + id, "localhost", 400, `{"message":"The last account can't be removed"}`, ""},
	}
	for _, tt := range tests {
		req := httptest.NewRequestWithContext(t.Context(), tt.method, tt.path, nil)
		req.Host = tt.host
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		body, _ := io.ReadAll(rec.Body)
		if rec.Code != tt.status {
			t.Errorf("%s %s: status %d, want %d", tt.method, tt.path, rec.Code, tt.status)
		}
		if tt.body != "" && string(body) != tt.body {
			t.Errorf("%s %s: body %q, want %q", tt.method, tt.path, body, tt.body)
		}
		if tt.cache != "" && rec.Header().Get("Cache-Control") != tt.cache {
			t.Errorf("%s %s: Cache-Control %q, want %q", tt.method, tt.path, rec.Header().Get("Cache-Control"), tt.cache)
		}
	}
}

func TestAccountListPaused(t *testing.T) {
	h, accounts := newTestServer(t)
	if _, err := accounts.Add(); err != nil {
		t.Fatal(err)
	}
	id := accounts.List()[1].ID
	request := func(method, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(t.Context(), method, path, nil)
		req.Host = "localhost"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	for _, tt := range []struct {
		action string
		paused bool
	}{{"pause", true}, {"resume", false}} {
		if rec := request("POST", "/api/accounts/"+id+"/"+tt.action); rec.Code != http.StatusNoContent {
			t.Fatalf("%s: status %d", tt.action, rec.Code)
		}
		var list []map[string]any
		if err := json.Unmarshal(request("GET", "/api/accounts").Body.Bytes(), &list); err != nil {
			t.Fatal(err)
		}
		if list[0]["paused"] != false || list[1]["paused"] != tt.paused {
			t.Errorf("%s: paused %v, %v", tt.action, list[0]["paused"], list[1]["paused"])
		}
		for _, key := range []string{"watching", "outside"} {
			if v, ok := list[1][key].([]any); !ok || len(v) != 0 {
				t.Errorf("%s: %s is %v, want []", tt.action, key, list[1][key])
			}
		}
	}
}

func TestCrossOriginRejected(t *testing.T) {
	h, accounts := newTestServer(t)
	req := httptest.NewRequestWithContext(t.Context(), "POST", "/api/accounts/"+accounts.List()[0].ID+"/refresh", nil)
	req.Host = "localhost"
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("status %d, want 403", rec.Code)
	}
}

func TestUnreadableFilesStopTheStart(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	for _, name := range []string{"accounts.json", "settings.json"} {
		dir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dir, name), 0o700); err != nil {
			t.Fatal(err)
		}
		if _, err := NewManager(dir, log); err == nil {
			t.Errorf("started without %s", name)
		}
	}
	for _, name := range []string{"settings.json", "history.json", "points.json", "notifications.json"} {
		dir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dir, name), 0o700); err != nil {
			t.Fatal(err)
		}
		if _, err := newAccount("a", dir, nil, func() string { return "" }, log); err == nil {
			t.Errorf("started without %s", name)
		}
	}
}

func TestMaxUpdateAge(t *testing.T) {
	for interval, want := range map[time.Duration]time.Duration{
		10 * time.Minute: 2 * time.Hour,
		time.Hour:        2 * time.Hour,
		6 * time.Hour:    7 * time.Hour,
	} {
		if got := maxUpdateAge(interval); got != want {
			t.Errorf("maxUpdateAge(%v) = %v, want %v", interval, got, want)
		}
	}
}

func TestExtensionOrigins(t *testing.T) {
	h, accounts := newTestServer(t)
	account := "/api/accounts/" + accounts.List()[0].ID
	const report = `{"client":"c","watching":[]}`
	for _, tt := range []struct {
		method, path, body, origin string
		status                     int
	}{
		{"PUT", "/api/watching", report, "chrome-extension://abc", http.StatusOK},
		{"PUT", "/api/watching", report, "moz-extension://abc", http.StatusOK},
		{"PUT", "/api/watching", report, "https://example.com", http.StatusForbidden},
		{"PUT", "/api/watching", report, "https://chrome-extension", http.StatusForbidden},
		{"POST", account + "/pause", "", "chrome-extension://abc", http.StatusNoContent},
		{"POST", account + "/resume", "", "moz-extension://abc", http.StatusNoContent},
		{"POST", account + "/pause", "", "https://example.com", http.StatusForbidden},
		{"POST", account + "/refresh", "", "chrome-extension://abc", http.StatusForbidden},
		{"DELETE", account, "", "chrome-extension://abc", http.StatusForbidden},
		{"POST", "/api/accounts", "", "moz-extension://abc", http.StatusForbidden},
		{"POST", "/api/watching/../accounts", "", "moz-extension://abc", http.StatusForbidden},
	} {
		req := httptest.NewRequestWithContext(t.Context(), tt.method, tt.path, strings.NewReader(tt.body))
		req.Host = "localhost"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", tt.origin)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != tt.status {
			t.Errorf("%s %s from %s: status %d, want %d", tt.method, tt.path, tt.origin, rec.Code, tt.status)
		}
	}
}

func TestReportWatching(t *testing.T) {
	h, accounts := newTestServer(t)
	a := accounts.list()[0]
	a.miner.Do(func() { a.username = "SomeUser" })
	entry := func(account string, channels int) string {
		names := make([]string, channels)
		for i := range names {
			names[i] = fmt.Sprintf(`"channel%d"`, i)
		}
		return fmt.Sprintf(`{"account":%q,"channels":[%s]}`, account, strings.Join(names, ","))
	}
	for name, tt := range map[string]struct {
		body   string
		status int
		want   string
	}{
		"matched":           {`{"client":"c","watching":[` + entry("someuser", 1) + `]}`, http.StatusOK, `{"accounts":["someuser"]}`},
		"toggles":           {`{"client":"c","watching":[{"account":"someuser","channels":["a"],"noDrops":true},{"account":"someuser","channels":["a"],"noPoints":true}]}`, http.StatusOK, `{"accounts":["someuser"]}`},
		"unknown account":   {`{"client":"c","watching":[` + entry("other", 1) + `]}`, http.StatusOK, `{"accounts":[]}`},
		"no client":         {`{"watching":[]}`, http.StatusBadRequest, ""},
		"long client":       {`{"client":"` + strings.Repeat("c", 65) + `"}`, http.StatusBadRequest, ""},
		"bad account":       {`{"client":"c","watching":[` + entry("not a name", 1) + `]}`, http.StatusBadRequest, ""},
		"bad channel":       {`{"client":"c","watching":[{"account":"a","channels":["x/y"]}]}`, http.StatusBadRequest, ""},
		"too many channels": {`{"client":"c","watching":[` + entry("someuser", 11) + `]}`, http.StatusBadRequest, ""},
		"too many accounts": {`{"client":"c","watching":[` + strings.Repeat(entry("a", 0)+",", 20) + entry("a", 0) + `]}`, http.StatusBadRequest, ""},
	} {
		req := httptest.NewRequestWithContext(t.Context(), "PUT", "/api/watching", strings.NewReader(tt.body))
		req.Host = "localhost"
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != tt.status || (tt.want != "" && strings.TrimSpace(rec.Body.String()) != tt.want) {
			t.Errorf("%s: status %d, body %s", name, rec.Code, rec.Body)
		}
	}
}
