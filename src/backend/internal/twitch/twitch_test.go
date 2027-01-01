package twitch

import (
	"bytes"
	"compress/gzip"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestInt(t *testing.T) {
	var v struct {
		A Int `json:"a"`
		B Int `json:"b"`
		C Int `json:"c"`
		D Int `json:"d"`
	}
	if err := json.Unmarshal([]byte(`{"a": 12, "b": "34", "c": "x", "d": null}`), &v); err != nil {
		t.Fatal(err)
	}
	if v.A != 12 || v.B != 34 || v.C != 0 || v.D != 0 {
		t.Errorf("got %+v", v)
	}
}

func TestPayload(t *testing.T) {
	op := GetStreamInfo.With(Vars{"channel": "someone"})
	body, err := payload([]Op{op, NotificationsDelete.With(Vars{"input": Vars{"id": "n"}})})
	if err != nil {
		t.Fatal(err)
	}
	var got []map[string]any
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if got[0]["operationName"] != "VideoPlayerStreamInfoOverlayChannel" {
		t.Errorf("name = %v", got[0]["operationName"])
	}
	pq := got[0]["extensions"].(map[string]any)["persistedQuery"].(map[string]any)
	if pq["version"] != float64(1) || pq["sha256Hash"] != "198492e0857f6aedead9665c81c5a06d67b25b58034649687124083ff288597d" {
		t.Errorf("persisted query = %v", pq)
	}
	if got[0]["variables"].(map[string]any)["channel"] != "someone" {
		t.Errorf("variables = %v", got[0]["variables"])
	}
	if GetStreamInfo.vars["channel"] == "someone" {
		t.Error("With changed the shared operation")
	}
}

func TestWithMergesNested(t *testing.T) {
	base := Op{Name: "x", vars: Vars{"input": Vars{"a": 1, "b": 2}, "c": 3}}
	op := base.With(Vars{"input": Vars{"b": 5}})
	input := op.vars["input"].(Vars)
	if input["a"] != 1 || input["b"] != 5 || op.vars["c"] != 3 {
		t.Errorf("vars = %v", op.vars)
	}
	if base.vars["input"].(Vars)["b"] != 2 {
		t.Error("With changed the base operation")
	}
}

func TestBackoff(t *testing.T) {
	steps := 0
	var last time.Duration
	for range 20 {
		last = Backoff(60, 2, &steps)
		if last <= 0 || last > 66*time.Second {
			t.Fatalf("delay = %v", last)
		}
	}
	if last < 54*time.Second {
		t.Errorf("delay did not reach the maximum: %v", last)
	}
}

func TestNullifyPath(t *testing.T) {
	data := []byte(`{"user": {"stream": {"id": "1"}, "items": [1, 2]}}`)
	out := string(nullifyPath(data, []any{"user", "stream"}))
	if !strings.Contains(out, `"stream":null`) {
		t.Errorf("got %s", out)
	}
	out = string(nullifyPath(data, []any{"user", "items", float64(1)}))
	if !strings.Contains(out, `[1,null]`) {
		t.Errorf("got %s", out)
	}
	if got := string(nullifyPath(data, []any{"missing", "x"})); got != string(data) {
		t.Errorf("got %s", got)
	}
}

func TestData(t *testing.T) {
	type user struct {
		Login string `json:"login"`
	}
	got, ok := Data[struct {
		User *user `json:"user"`
	}]([]byte(`{"data": {"user": {"login": "a"}}}`))
	if !ok || got.User == nil || got.User.Login != "a" {
		t.Errorf("got %+v, %v", got, ok)
	}
	if _, ok := Data[user]([]byte(`{"errors": []}`)); ok {
		t.Error("read data from a response without it")
	}
}

func TestClosedAuthKeepsNewLogin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &SessionStore{Path: filepath.Join(t.TempDir(), "session.json")}
		login := NewLogin()
		old := NewClient(AndroidApp, login, store, func(string) {})
		old.Auth.mu.Lock()
		close(old.Auth.loggedIn)
		old.Auth.startExpiryTimer(time.Now().Add(time.Hour))
		old.Auth.mu.Unlock()
		old.Close()

		if err := store.Save(Session{AccessToken: "new"}); err != nil {
			t.Fatal(err)
		}
		login.update("Logged in", 1, "a", time.Time{})
		time.Sleep(2 * time.Hour)
		synctest.Wait()
		old.Auth.Expire("Login expired")
		if store.Load().AccessToken != "new" || !login.State().LoggedIn() {
			t.Error("the closed run cleared the new login")
		}
	})
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestWebGzip(t *testing.T) {
	c := NewClient(AndroidApp, NewLogin(), &SessionStore{}, func(string) {})
	var file bytes.Buffer
	w := gzip.NewWriter(&file)
	if _, err := w.Write([]byte("sitemap")); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	for name, tt := range map[string]struct {
		body   string
		status int
		limit  int64
		want   string
	}{
		"file":      {file.String(), http.StatusOK, 7, "sitemap"},
		"too large": {file.String(), http.StatusOK, 6, ""},
		"not gzip":  {"<html>", http.StatusOK, 100, ""},
		"not found": {file.String(), http.StatusNotFound, 100, ""},
	} {
		c.anon.Transport = roundTrip(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: tt.status, Body: io.NopCloser(strings.NewReader(tt.body))}, nil
		})
		got, err := c.WebGzip(t.Context(), "https://www.twitch.tv/x.gz", tt.limit)
		if string(got) != tt.want || (err == nil) != (tt.want != "") {
			t.Errorf("%s: %q, %v", name, got, err)
		}
	}
}

func TestAnonymousGQLAnswers(t *testing.T) {
	for body, ok := range map[string]bool{
		`[{"data":{}},{"data":{}}]`:       true,
		`[{"data":{}}]`:                   false,
		`{"error":"service unavailable"}`: false,
		``:                                false,
		`[{`:                              false,
	} {
		c := NewClient(AndroidApp, NewLogin(), &SessionStore{}, func(string) {})
		c.anon.Transport = roundTrip(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
		})
		items, err := c.AnonymousGQL(t.Context(), GetStreamInfo, GetStreamInfo)
		if _, isGQL := errors.AsType[*GQLError](err); isGQL == ok || ok && len(items) != 2 {
			t.Errorf("%q: %d items, %v", body, len(items), err)
		}
		c.Close()
	}
}
