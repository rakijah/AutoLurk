package miner

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/rakijah/autolurk/internal/model"
	"github.com/rakijah/autolurk/internal/settings"
)

func live(ch *model.Channel, broadcast int64) {
	ch.Stream = &model.LiveStream{BroadcastID: broadcast}
}

func TestStreakStateMachine(t *testing.T) {
	ch := model.UserChannel(1, "one", "One")
	p := newPointsChannel(ch)

	live(ch, 100)
	p.updateStreak()
	if p.Streak != StreakPending || !p.streakPending() {
		t.Fatalf("streak = %v", p.Streak)
	}
	if p.addWatched(10 * time.Minute) {
		t.Error("gave up too early")
	}
	if !p.addWatched(5*time.Minute) || p.Streak != StreakNotGiven {
		t.Errorf("streak = %v, want notGiven after the unchecked limit", p.Streak)
	}

	// A short break continues the stream.
	ch.Stream = nil
	p.updateStreak()
	live(ch, 101)
	p.updateStreak()
	if p.Streak != StreakNotGiven {
		t.Errorf("streak = %v after a short break", p.Streak)
	}

	// A long break starts a new streak.
	ch.Stream = nil
	p.updateStreak()
	p.offlineAt = time.Now().Add(-time.Hour)
	live(ch, 102)
	p.updateStreak()
	if p.Streak != StreakPending {
		t.Errorf("streak = %v after a long break", p.Streak)
	}
	p.applyStreak(4, false)
	p.onStreakEarned()
	if p.Streak != StreakEarned || *p.StreakCount != 5 {
		t.Errorf("streak = %v, count = %v", p.Streak, *p.StreakCount)
	}

	ch.Stream = nil
	p.updateStreak()
	if p.Streak != StreakEarned {
		t.Errorf("streak = %v after going offline", p.Streak)
	}
	live(ch, 103)
	p.offlineAt = time.Now().Add(-time.Hour)
	p.updateStreak()
	ch.Stream = nil
	p.updateStreak()
	if p.Streak != StreakMissed {
		t.Errorf("streak = %v, want missed", p.Streak)
	}

	p.setStreaksDisabled(true)
	if p.Streak != StreakDisabled {
		t.Errorf("streak = %v, want disabled", p.Streak)
	}
}

func TestCheckedStreakLimit(t *testing.T) {
	ch := model.UserChannel(1, "one", "")
	p := newPointsChannel(ch)
	live(ch, 1)
	p.updateStreak()
	p.applyStreak(2, false)
	if p.addWatched(20 * time.Minute) {
		t.Error("gave up before the checked limit")
	}
	if !p.addWatched(10 * time.Minute) {
		t.Error("didn't give up at the checked limit")
	}
}

func TestOutsideWatching(t *testing.T) {
	o := newOutsideWatching()
	if !o.addPoints(OutsideWatch{ChannelID: 1, Name: "a"}) || o.addPoints(OutsideWatch{ChannelID: 1, Name: "a"}) {
		t.Error("addPoints")
	}
	o.addPoints(OutsideWatch{ChannelID: 2, Name: "b"})
	p := o.points[1]
	p.seen = time.Now().Add(-outsidePointsTimeout)
	o.points[1] = p
	expired := o.expire()
	if len(expired) != 1 || expired[0].ChannelID != 1 || len(o.order) != 1 || o.isWatched(1) {
		t.Errorf("expired = %v, order = %v", expired, o.order)
	}
	if !o.setDrop(&OutsideWatch{ChannelID: 3}) || o.setDrop(&OutsideWatch{ChannelID: 3}) || !o.setDrop(nil) {
		t.Error("setDrop")
	}
	o.minerWatched(5)
	if !o.minerWatchedRecently(5) || o.minerWatchedRecently(6) {
		t.Error("minerWatchedRecently")
	}
}

func TestCampaignCache(t *testing.T) {
	cache := NewCampaignCache(filepath.Join(t.TempDir(), "cache"))
	isConnected := true
	details := model.CampaignData{
		ID: "c1", Name: "N", Status: "ACTIVE",
		Self:           &model.CampaignSelf{IsAccountConnected: &isConnected},
		TimeBasedDrops: []model.DropData{{ID: "d1", Self: &model.DropSelf{IsClaimed: true}}},
	}
	cache.update([]string{"c1"}, map[string]fetchedDetails{"c1": {fingerprint: "f1", details: details}})
	snap := cache.read()
	got, ok := snap.get("c1", "f1", false)
	if !ok || got.Name != "N" || got.Self != nil || got.TimeBasedDrops[0].Self != nil {
		t.Errorf("got %+v, %v", got, ok)
	}
	if _, ok := snap.get("c1", "f2", true); ok {
		t.Error("a changed listing used the cache")
	}
	snap["c1"].FetchedAt = time.Now().Add(-25 * time.Hour)
	if _, ok := snap.get("c1", "f1", false); ok {
		t.Error("stale details used")
	}
	if _, ok := snap.get("c1", "f1", true); !ok {
		t.Error("stale details not allowed")
	}
}

func TestParseError(t *testing.T) {
	for text, want := range map[string]struct {
		message string
		ok      bool
	}{
		"#EXTM3U\nhttps://x":                  {"", false},
		`[{"error": "Can not find channel"}]`: {"Can not find channel", true},
		` {"error": {"code": 1}}`:             {`{"code":1}`, true},
		`{"other": 1}`:                        {"", true},
		`{broken`:                             {"", false},
	} {
		message, ok := parseError([]byte(text))
		if message != want.message || ok != want.ok {
			t.Errorf("parseError(%q) = %q, %v", text, message, ok)
		}
	}
}

func TestEvent(t *testing.T) {
	var e event
	c := e.channel()
	e.set()
	e.set()
	select {
	case <-c:
	default:
		t.Fatal("not set")
	}
	e.reset()
	select {
	case <-e.channel():
		t.Fatal("set after reset")
	default:
	}
}

func TestChunks(t *testing.T) {
	parts := chunks([]int{1, 2, 3, 4, 5}, 2)
	if len(parts) != 3 || len(parts[2]) != 1 {
		t.Errorf("chunks = %v", parts)
	}
}

func newTestMiner(t *testing.T) *Miner {
	t.Helper()
	dir := t.TempDir()
	return New(settings.Default(), filepath.Join(dir, "session.json"), NewCampaignCache(dir), slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func TestUnlockedReturnsCancellation(t *testing.T) {
	m := newTestMiner(t)
	ctx, cancel := context.WithCancel(context.Background())
	m.lock()
	defer m.mu.Unlock()
	err := m.unlocked(ctx, func() error {
		cancel()
		return nil
	})
	if err == nil {
		t.Error("the end of the run went unnoticed")
	}
}

func TestConcurrentAccess(t *testing.T) {
	m := newTestMiner(t)
	var output []string
	m.SetHooks(Hooks{Output: func(message string) { output = append(output, message) }})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 50 {
				m.Do(func() { m.Pause(); m.Resume() })
				m.View(func() { _ = m.Status(); _ = m.Watched() })
			}
		})
	}
	wg.Go(func() {
		m.lock()
		defer m.mu.Unlock()
		for range 50 {
			_ = m.sleep(ctx, time.Microsecond)
			m.status = "busy"
		}
	})
	wg.Wait()
	m.View(func() {
		if len(output) != 400 || m.Work() < 250 {
			t.Errorf("output = %d, work = %d", len(output), m.Work())
		}
	})
}

func TestSetAvatar(t *testing.T) {
	m := newTestMiner(t)
	m.setAvatar("a", "https://img/x-150x150.png-300x300.png")
	if got := m.Avatar("a"); got != "https://img/x-70x70.png-300x300.png" {
		t.Errorf("avatar = %q", got)
	}
}
