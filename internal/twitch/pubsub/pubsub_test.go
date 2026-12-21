package pubsub

import (
	"encoding/json/jsontext"
	"testing"
	"testing/synctest"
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
