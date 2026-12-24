package miner

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rakijah/autolurk/internal/model"
	"github.com/rakijah/autolurk/internal/twitch"
)

func TestFailedStreamRequestIsNotRetried(t *testing.T) {
	var requests int
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	defer srv.Close()
	fail := func(status int) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			requests++
			w.WriteHeader(status)
		}
	}
	mux.HandleFunc("/down", fail(http.StatusServiceUnavailable))
	mux.HandleFunc("/gone", fail(http.StatusNotFound))
	mux.HandleFunc("/chunk", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("#EXTM3U\n" + srv.URL + "/down\n"))
	})
	closed := httptest.NewServer(nil)
	closed.Close()

	for name, tt := range map[string]struct {
		url      string
		requests int
	}{
		"server error":       {srv.URL + "/down", 1},
		"expired":            {srv.URL + "/gone", 1},
		"chunk server error": {srv.URL + "/chunk", 1},
		"no connection":      {closed.URL, 0},
	} {
		t.Run(name, func(t *testing.T) {
			m := newTestMiner(t)
			m.tw = twitch.NewClient(twitch.AndroidApp, twitch.NewLogin(), &twitch.SessionStore{}, func(string) {})
			defer m.tw.Close()
			ch := model.UserChannel(1, "one", "One")
			live(ch, 100)
			stream := ch.Stream
			stream.StreamURL = tt.url
			requests = 0
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			m.Do(func() {
				if ok, _ := m.sendWatch(ctx, ch); ok {
					t.Error("counted as watched")
				}
			})
			if ctx.Err() != nil {
				t.Error("still waiting for the stream server")
			}
			if requests != tt.requests {
				t.Errorf("%d failing requests, want %d", requests, tt.requests)
			}
			if stream.StreamURL != "" {
				t.Error("the failed URL is used again")
			}
		})
	}
}
