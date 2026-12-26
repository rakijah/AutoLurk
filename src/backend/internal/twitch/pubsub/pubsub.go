// Package pubsub keeps the PubSub websockets of one account and delivers topic messages.
package pubsub

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/rakijah/autolurk/internal/twitch"
)

const (
	TopicsLimit   = 50
	MaxWebsockets = 8
	pubsubURL     = "wss://pubsub-edge.twitch.tv/v1"
	pingInterval  = 3 * time.Minute
	pingTimeout   = 10 * time.Second
	readLimit     = 1 << 20
	// A connection that ends sooner counts as a failed one.
	stableAfter = 30 * time.Second
)

const (
	UserDrops           = "user-drop-events"
	UserNotifications   = "onsite-notifications"
	UserPoints          = "community-points-user-v1"
	ChannelStreamState  = "video-playback-by-id"
	ChannelStreamUpdate = "broadcast-settings-update"
	ChannelRaid         = "raid"
)

// TopicID formats a topic name with the channel or user it is about.
func TopicID(name string, target int64) string { return name + "." + strconv.FormatInt(target, 10) }

// Topic is a subscription. Handle is called on its own goroutine for each message.
type Topic struct {
	ID     string
	Handle func(message jsontext.Value)
}

// NewTopic creates a topic whose handler gets the target ID.
func NewTopic(name string, target int64, handle func(target int64, message jsontext.Value)) Topic {
	return Topic{ID: TopicID(name, target), Handle: func(m jsontext.Value) { handle(target, m) }}
}

// Auth is the login the websockets use.
type Auth interface {
	LoggedIn() <-chan struct{}
	AccessToken() string
	Expire(reason string)
}

// Status describes one websocket.
type Status struct {
	Number int
	Status string
	Topics int
}

// Pool spreads topics over up to MaxWebsockets websockets. It is safe for concurrent use.
type Pool struct {
	url       string
	auth      Auth
	userAgent string
	logf      func(format string, args ...any)

	mu      sync.Mutex
	sockets []*socket
	running bool
}

func NewPool(auth Auth, userAgent string, logf func(format string, args ...any)) *Pool {
	return &Pool{url: pubsubURL, auth: auth, userAgent: userAgent, logf: logf}
}

// Statuses describes the websockets in order.
func (p *Pool) Statuses() []Status {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]Status, len(p.sockets))
	for i, s := range p.sockets {
		out[i] = Status{Number: s.index + 1, Status: s.status, Topics: len(s.topics)}
	}
	return out
}

// Start connects all websockets and waits until they are connected.
func (p *Pool) Start(ctx context.Context) error {
	p.mu.Lock()
	p.running = true
	waits := make([]<-chan struct{}, len(p.sockets))
	for i, s := range p.sockets {
		s.startLocked()
		waits[i] = s.connected
	}
	p.mu.Unlock()
	for _, c := range waits {
		select {
		case <-c:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// Disconnect disconnects all websockets without waiting. Start connects them again.
func (p *Pool) Disconnect() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.running = false
	for _, s := range p.sockets {
		s.cancelLocked()
	}
}

// Stop disconnects all websockets. With clear, their topics are dropped too.
func (p *Pool) Stop(clear bool) {
	p.mu.Lock()
	p.running = false
	sockets := append([]*socket(nil), p.sockets...)
	if clear {
		p.sockets = nil
	}
	p.mu.Unlock()
	var wg sync.WaitGroup
	for _, s := range sockets {
		wg.Go(s.stop)
	}
	wg.Wait()
}

// AddTopics subscribes to topics that aren't subscribed yet.
func (p *Pool) AddTopics(topics ...Topic) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.addLocked(topics)
}

func (p *Pool) addLocked(topics []Topic) error {
	pending := make([]Topic, 0, len(topics))
	seen := map[string]bool{}
	for _, t := range topics {
		if seen[t.ID] {
			continue
		}
		seen[t.ID] = true
		if !p.hasLocked(t.ID) {
			pending = append(pending, t)
		}
	}
	for index := 0; index < MaxWebsockets && len(pending) > 0; index++ {
		var s *socket
		if index < len(p.sockets) {
			s = p.sockets[index]
		} else {
			s = newSocket(p, index)
			if p.running {
				s.startLocked()
			}
			p.sockets = append(p.sockets, s)
		}
		pending = s.addLocked(pending)
	}
	if len(pending) > 0 {
		return errors.New("maximum topics limit has been reached")
	}
	return nil
}

func (p *Pool) hasLocked(id string) bool {
	for _, s := range p.sockets {
		if _, ok := s.topics[id]; ok {
			return true
		}
	}
	return false
}

// RemoveTopics unsubscribes from topics and closes websockets that are no longer needed.
func (p *Pool) RemoveTopics(ids ...string) error {
	if len(ids) == 0 {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	pending := map[string]bool{}
	for _, id := range ids {
		pending[id] = true
	}
	for _, s := range p.sockets {
		s.removeLocked(pending)
	}
	var recycled []Topic
	for len(p.sockets) > 0 && p.countLocked() <= (len(p.sockets)-1)*TopicsLimit {
		s := p.sockets[len(p.sockets)-1]
		p.sockets = p.sockets[:len(p.sockets)-1]
		for _, t := range s.topics {
			recycled = append(recycled, t)
		}
		go s.stop()
	}
	if len(recycled) > 0 {
		return p.addLocked(recycled)
	}
	return nil
}

func (p *Pool) countLocked() int {
	n := 0
	for _, s := range p.sockets {
		n += len(s.topics)
	}
	return n
}

func (p *Pool) topic(id string) (Topic, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, s := range p.sockets {
		if t, ok := s.topics[id]; ok {
			return t, true
		}
	}
	return Topic{}, false
}

// socket is one websocket. Fields other than the ones owned by run are guarded by Pool.mu.
type socket struct {
	pool      *Pool
	index     int
	status    string
	topics    map[string]Topic
	connected chan struct{}
	isUp      bool
	changed   bool
	wake      chan struct{}
	cancel    context.CancelFunc
	done      chan struct{}

	// Owned by run.
	submitted map[string]bool
	nextPing  time.Time
	maxPong   time.Time
	reconnect bool
}

func newSocket(p *Pool, index int) *socket {
	return &socket{
		pool:      p,
		index:     index,
		status:    "Disconnected",
		topics:    map[string]Topic{},
		connected: make(chan struct{}),
		wake:      make(chan struct{}, 1),
		submitted: map[string]bool{},
	}
}

func (s *socket) addLocked(pending []Topic) []Topic {
	added := false
	for len(pending) > 0 && len(s.topics) < TopicsLimit {
		s.topics[pending[0].ID] = pending[0]
		pending = pending[1:]
		added = true
	}
	if added {
		s.changedLocked()
	}
	return pending
}

func (s *socket) removeLocked(pending map[string]bool) {
	removed := false
	for id := range pending {
		if _, ok := s.topics[id]; ok {
			delete(s.topics, id)
			delete(pending, id)
			removed = true
		}
	}
	if removed {
		s.changedLocked()
	}
}

func (s *socket) changedLocked() {
	s.changed = true
	s.signal()
}

func (s *socket) signal() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *socket) startLocked() {
	if s.cancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	previous, done := s.done, make(chan struct{})
	s.cancel, s.done = cancel, done
	go func() {
		defer close(done)
		if previous != nil {
			<-previous
		}
		s.run(ctx)
		s.pool.mu.Lock()
		if s.done == done {
			s.status = "Disconnected"
		}
		s.pool.mu.Unlock()
	}()
}

func (s *socket) cancelLocked() {
	if s.cancel == nil {
		return
	}
	if s.isUp {
		s.status = "Disconnecting..."
	}
	s.cancel()
	s.cancel = nil
}

func (s *socket) stop() {
	s.pool.mu.Lock()
	s.cancelLocked()
	done := s.done
	s.pool.mu.Unlock()
	if done == nil {
		return
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
	}
}

func (s *socket) setStatus(status string) {
	s.pool.mu.Lock()
	s.status = status
	s.pool.mu.Unlock()
}

func waitLoggedIn(ctx context.Context, auth Auth) error {
	select {
	case <-auth.LoggedIn():
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *socket) run(ctx context.Context) {
	s.setStatus("Initializing...")
	if waitLoggedIn(ctx, s.pool.auth) != nil {
		return
	}
	s.setStatus("Connecting...")
	delay := backoff{max: 3 * 60}
	for ctx.Err() == nil {
		if waitLoggedIn(ctx, s.pool.auth) != nil {
			return
		}
		dialCtx, cancel := context.WithTimeout(ctx, twitch.RequestTimeout)
		conn, resp, err := websocket.Dial(dialCtx, s.pool.url, &websocket.DialOptions{
			HTTPHeader: http.Header{"User-Agent": {s.pool.userAgent}},
		})
		cancel()
		if resp != nil && resp.Body != nil {
			resp.Body.Close()
		}
		if err != nil {
			if sleep(ctx, delay.next()) != nil {
				return
			}
			continue
		}
		connectedAt := time.Now()
		s.handle(ctx, conn)
		if ctx.Err() != nil {
			return
		}
		s.setStatus("Reconnecting...")
		if time.Since(connectedAt) >= stableAfter {
			delay.steps = 0
		} else if sleep(ctx, delay.next()) != nil {
			return
		}
	}
}

type message struct {
	Type  string `json:"type"`
	Error string `json:"error"`
	Data  struct {
		Topic   string `json:"topic"`
		Message string `json:"message"`
	} `json:"data"`
}

func (s *socket) handle(ctx context.Context, conn *websocket.Conn) {
	conn.SetReadLimit(readLimit)
	s.nextPing = time.Now()
	s.pool.mu.Lock()
	s.reconnect = false
	s.isUp = true
	close(s.connected)
	s.status = "Connected"
	s.pool.mu.Unlock()

	readCtx, stopRead := context.WithCancel(ctx)
	messages := make(chan message, 64)
	readErr := make(chan error, 1)
	go func() {
		for {
			typ, data, err := conn.Read(readCtx)
			if err != nil {
				readErr <- err
				return
			}
			if typ != websocket.MessageText {
				continue
			}
			var m message
			if json.Unmarshal(data, &m) != nil {
				continue
			}
			select {
			case messages <- m:
			case <-readCtx.Done():
				return
			}
		}
	}()

	err := s.loop(ctx, conn, messages, readErr)
	if err != nil && ctx.Err() == nil {
		s.pool.logf("Websocket[%d] disconnected: %v", s.index, err)
	}
	s.pool.mu.Lock()
	s.isUp = false
	s.connected = make(chan struct{})
	s.changed = true
	s.pool.mu.Unlock()
	clear(s.submitted)
	if ctx.Err() != nil {
		closeCtx, cancel := context.WithTimeout(context.Background(), time.Second)
		go func() {
			<-closeCtx.Done()
			_ = conn.CloseNow()
		}()
		_ = conn.Close(websocket.StatusNormalClosure, "")
		cancel()
	}
	stopRead()
	_ = conn.CloseNow()
}

func (s *socket) loop(ctx context.Context, conn *websocket.Conn, messages <-chan message, readErr <-chan error) error {
	for !s.reconnect {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := s.ping(ctx, conn); err != nil {
			return err
		}
		if err := s.syncTopics(ctx, conn); err != nil {
			return err
		}
		due := time.Until(minTime(s.nextPing, s.maxPong))
		if due <= 0 {
			continue
		}
		timer := time.NewTimer(due)
		select {
		case m := <-messages:
			s.receive(m)
		drain:
			for {
				select {
				case m := <-messages:
					s.receive(m)
				default:
					break drain
				}
			}
		case err := <-readErr:
			timer.Stop()
			return fmt.Errorf("websocket closed: %w", err)
		case <-s.wake:
		case <-timer.C:
		case <-ctx.Done():
		}
		timer.Stop()
	}
	return nil
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func (s *socket) ping(ctx context.Context, conn *websocket.Conn) error {
	now := time.Now()
	if !now.Before(s.nextPing) {
		s.nextPing = now.Add(pingInterval)
		s.maxPong = now.Add(pingTimeout)
		return send(ctx, conn, map[string]any{"type": "PING"})
	}
	if !now.Before(s.maxPong) {
		s.reconnect = true
	}
	return nil
}

func (s *socket) syncTopics(ctx context.Context, conn *websocket.Conn) error {
	s.pool.mu.Lock()
	if !s.changed {
		s.pool.mu.Unlock()
		return nil
	}
	s.changed = false
	var removed, added []string
	for id := range s.submitted {
		if _, ok := s.topics[id]; !ok {
			removed = append(removed, id)
		}
	}
	for id := range s.topics {
		if !s.submitted[id] {
			added = append(added, id)
		}
	}
	s.pool.mu.Unlock()
	token := s.pool.auth.AccessToken()
	for chunk := range chunks(removed, 20) {
		if err := send(ctx, conn, topicsMessage("UNLISTEN", chunk, token)); err != nil {
			return err
		}
	}
	for _, id := range removed {
		delete(s.submitted, id)
	}
	for chunk := range chunks(added, 20) {
		if err := send(ctx, conn, topicsMessage("LISTEN", chunk, token)); err != nil {
			return err
		}
	}
	for _, id := range added {
		s.submitted[id] = true
	}
	return nil
}

func chunks(items []string, size int) func(func([]string) bool) {
	return func(yield func([]string) bool) {
		for i := 0; i < len(items); i += size {
			if !yield(items[i:min(i+size, len(items))]) {
				return
			}
		}
	}
}

func topicsMessage(typ string, topics []string, token string) map[string]any {
	return map[string]any{
		"type": typ,
		"data": map[string]any{"topics": topics, "auth_token": token},
	}
}

func (s *socket) receive(m message) {
	switch m.Type {
	case "MESSAGE":
		topic, ok := s.pool.topic(m.Data.Topic)
		if !ok {
			return
		}
		payload := jsontext.Value(m.Data.Message)
		if !payload.IsValid() || len(payload) == 0 || payload[0] != '{' {
			return
		}
		go topic.Handle(payload)
	case "PONG":
		s.maxPong = s.nextPing
	case "RECONNECT":
		s.reconnect = true
	case "RESPONSE":
		if m.Error == "ERR_BADAUTH" {
			s.pool.auth.Expire("Login rejected by Twitch")
			s.reconnect = true
		}
	}
}

func send(ctx context.Context, conn *websocket.Conn, m map[string]any) error {
	if m["type"] != "PING" {
		m["nonce"] = twitch.Nonce("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789", 30)
	}
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return conn.Write(ctx, websocket.MessageText, data)
}

type backoff struct {
	max   float64
	steps int
}

func (b *backoff) next() time.Duration {
	return twitch.Backoff(b.max, 2, &b.steps)
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
