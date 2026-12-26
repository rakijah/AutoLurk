package pubsub

import (
	"encoding/json/jsontext"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/coder/websocket"
)

type loggedOut struct{ c chan struct{} }

func (l loggedOut) LoggedIn() <-chan struct{} { return l.c }
func (loggedOut) AccessToken() string         { return "" }
func (loggedOut) Expire(string)               {}

func TestStartRightAfterDisconnect(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := NewPool(loggedOut{make(chan struct{})}, "", t.Logf)
		if err := p.AddTopics(NewTopic(UserDrops, 1, func(int64, jsontext.Value) {})); err != nil {
			t.Fatal(err)
		}
		start := func() {
			p.mu.Lock()
			p.running = true
			p.sockets[0].startLocked()
			p.mu.Unlock()
		}
		start()
		synctest.Wait()
		p.Disconnect()
		start()
		synctest.Wait()
		// The websocket waits for the login.
		if got := p.Statuses()[0].Status; got != "Initializing..." {
			t.Errorf("status = %q after a quick restart", got)
		}
		p.Stop(false)
		if got := p.Statuses()[0].Status; got != "Disconnected" {
			t.Errorf("status = %q after stopping", got)
		}
	})
}

func TestWaitsAfterEarlyDisconnect(t *testing.T) {
	var connections atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if conn, err := websocket.Accept(w, r, nil); err == nil {
			connections.Add(1)
			_ = conn.CloseNow()
		}
	}))
	defer srv.Close()
	loggedIn := make(chan struct{})
	close(loggedIn)
	p := NewPool(loggedOut{loggedIn}, "", func(string, ...any) {})
	p.url = srv.URL
	if err := p.AddTopics(NewTopic(UserDrops, 1, func(int64, jsontext.Value) {})); err != nil {
		t.Fatal(err)
	}
	if err := p.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer p.Stop(false)
	time.Sleep(500 * time.Millisecond)
	if n := connections.Load(); n != 1 {
		t.Errorf("%d connections in half a second, want 1", n)
	}
}
