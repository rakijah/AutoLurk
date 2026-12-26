package server

import (
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/rakijah/autolurk/internal/settings"
)

func writeTestFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestIntervalsOfFirstAccount(t *testing.T) {
	dir := t.TempDir()
	log := slog.New(slog.DiscardHandler)
	writeTestFiles(t, dir, map[string]string{
		"accounts.json":              `[{"id":"one"},{"id":"two"}]`,
		"accounts/one/settings.json": `{"searchIntervalMinutes":7,"campaignUpdateMinutes":5000,"mineBadges":false}`,
		"accounts/two/settings.json": `{"searchIntervalMinutes":9}`,
	})
	want := settings.Intervals{SearchIntervalMinutes: 7, CampaignUpdateMinutes: settings.MaxCampaignUpdate, StallTimeoutMinutes: settings.DefaultStallTimeout}
	for _, start := range []string{"first start", "restart"} {
		m, err := NewManager(dir, log)
		if err != nil {
			t.Fatal(err)
		}
		if m.Intervals() != want {
			t.Errorf("%s: %+v", start, m.Intervals())
		}
		for _, a := range m.list() {
			if a.miner.Intervals != want {
				t.Errorf("%s: account %s has %+v", start, a.ID, a.miner.Intervals)
			}
			// The account's file no longer has the intervals after this.
			a.saveSettings()
		}
	}
}

func TestIntervalDefaults(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"new installation": nil,
		"damaged file":     {"settings.json": "{"},
	} {
		dir := t.TempDir()
		writeTestFiles(t, dir, files)
		m, err := NewManager(dir, slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatal(err)
		}
		if m.Intervals() != settings.DefaultIntervals() {
			t.Errorf("%s: %+v", name, m.Intervals())
		}
		if _, err := os.Stat(filepath.Join(dir, "settings.json.bak")); (err == nil) != (files != nil) {
			t.Errorf("%s: backup: %v", name, err)
		}
	}
}

func TestIntervalRoutes(t *testing.T) {
	h, accounts := newTestServer(t)
	if rec := do(t, h, testRequest{"PUT", "/api/settings",
		`{"searchIntervalMinutes":0,"campaignUpdateMinutes":90,"stallTimeoutMinutes":10}`, nil}); rec.Code != http.StatusNoContent {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if _, err := accounts.Add(); err != nil {
		t.Fatal(err)
	}
	account := "/api/accounts/" + accounts.List()[0].ID + "/settings"
	if rec := do(t, h, testRequest{"PUT", account, `{"priorityMode":"endingSoonest","searchIntervalMinutes":30}`, nil}); rec.Code != http.StatusNoContent {
		t.Fatalf("account settings with an interval: status %d: %s", rec.Code, rec.Body)
	}
	const want = `{"searchIntervalMinutes":1,"campaignUpdateMinutes":90,"stallTimeoutMinutes":10}`
	if got := do(t, h, testRequest{"GET", "/api/settings", "", nil}).Body.String(); got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	for _, a := range accounts.list() {
		if a.miner.Intervals != accounts.Intervals() {
			t.Errorf("account %s has %+v", a.ID, a.miner.Intervals)
		}
	}
	extension := map[string]string{"Origin": "chrome-extension://abc", "Sec-Fetch-Site": "cross-site"}
	if rec := do(t, h, testRequest{"PUT", "/api/settings", want, extension}); rec.Code != http.StatusForbidden {
		t.Errorf("change by an extension: status %d", rec.Code)
	}
}
