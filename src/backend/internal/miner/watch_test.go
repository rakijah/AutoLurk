package miner

import (
	"context"
	"encoding/json/jsontext"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rakijah/autolurk/internal/model"
	"github.com/rakijah/autolurk/internal/settings"
	"github.com/rakijah/autolurk/internal/twitch"
)

func wantSlots(t *testing.T, m *Miner, drop *model.Channel, points ...Watched) {
	t.Helper()
	if m.dropChannel != drop {
		t.Errorf("drop channel = %v, want %v", m.dropChannel, drop)
	}
	if !slices.Equal(m.pointsSlots, points) {
		t.Errorf("points slots = %v, want %v", m.pointsSlots, points)
	}
}

// addPointsChannel lists a live channel for points. Its streak is only pending if wanted.
func addPointsChannel(m *Miner, id int64, streak bool) *PointsChannel {
	name := string(rune('a' + id))
	p := newPointsChannel(model.UserChannel(id, name, name))
	live(p.Channel, id*100)
	p.updateStreak()
	if !streak {
		p.Streak = StreakEarned
	}
	m.points.channels = append(m.points.channels, p)
	return p
}

// addDropChannel lists a live channel with a drop that can be earned.
func addDropChannel(t *testing.T, m *Miner, id, gameID int64, reward bool) *model.Channel {
	t.Helper()
	c := testCampaign(t, m, string(rune('A'+id)), gameID, reward)
	name := string(rune('a' + id))
	ch := model.UserChannel(id, name, name)
	live(ch, id*100)
	ch.Stream.Game = &c.Game
	ch.Stream.DropsEnabled = true
	m.channels[id] = ch
	m.channelList = append(m.channelList, ch)
	m.channelsFetchedAt = time.Now()
	m.Settings.PriorityMode = settings.EndingSoonest
	m.updateWantedGames()
	return ch
}

func TestPointsSlots(t *testing.T) {
	const drop, reward = "drop", "reward"
	type listed struct {
		id     int64
		streak bool
	}
	for name, tt := range map[string]struct {
		drop    string // on channel 1
		listed  []listed
		outside []int64
		want    []int64
		reasons []WatchReason
	}{
		"streaks before points":    {drop, []listed{{2, false}, {3, true}, {4, true}}, nil, []int64{3, 4}, []WatchReason{ReasonStreak, ReasonStreak}},
		"list order":               {drop, []listed{{2, false}, {3, false}, {4, false}}, nil, []int64{2, 3}, []WatchReason{ReasonPoints, ReasonPoints}},
		"streak and points":        {drop, []listed{{2, false}, {3, true}}, nil, []int64{3, 2}, []WatchReason{ReasonStreak, ReasonPoints}},
		"pending streak only once": {"", []listed{{2, true}}, nil, []int64{2}, []WatchReason{ReasonStreak}},
		"unlisted drop channel":    {drop, []listed{{2, false}}, nil, []int64{2}, []WatchReason{ReasonPoints}},
		"drop alone":               {drop, nil, nil, nil, nil},
		"listed drop channel":      {drop, []listed{{2, false}, {1, true}, {3, false}}, nil, []int64{1, 2}, []WatchReason{ReasonStreak, ReasonPoints}},
		"points before the reward": {reward, []listed{{2, false}, {3, false}}, nil, []int64{2, 3}, []WatchReason{ReasonPoints, ReasonPoints}},
		"unlisted reward channel":  {reward, []listed{{2, true}}, nil, []int64{2}, []WatchReason{ReasonStreak}},
		"one outside stream":       {drop, []listed{{2, false}, {3, false}}, []int64{9}, []int64{2}, []WatchReason{ReasonPoints}},
		"listed channel outside":   {drop, []listed{{2, true}, {3, false}}, []int64{2}, []int64{3}, []WatchReason{ReasonPoints}},
		"drop channel outside":     {reward, []listed{{2, false}}, []int64{1}, []int64{2}, []WatchReason{ReasonPoints}},
		"two outside streams":      {reward, []listed{{2, true}}, []int64{8, 9}, nil, nil},
		"three outside streams":    {drop, []listed{{2, true}}, []int64{7, 8, 9}, nil, nil},
	} {
		t.Run(name, func(t *testing.T) {
			m := newTestMiner(t)
			m.Do(func() {
				var ch *model.Channel
				if tt.drop != "" {
					ch = addDropChannel(t, m, 1, 5, tt.drop == reward)
				}
				for _, l := range tt.listed {
					addPointsChannel(m, l.id, l.streak)
				}
				for _, id := range tt.outside {
					m.outside.addPoints(OutsideWatch{ChannelID: id})
				}
				m.switchChannel()
				if m.dropWatching() != ch {
					t.Errorf("drop channel = %v, want %v", m.dropWatching(), ch)
				}
				var ids []int64
				var reasons []WatchReason
				for _, w := range m.pointsSlots {
					ids, reasons = append(ids, w.Channel.ID), append(reasons, w.Reason)
					if p := m.points.get(w.Channel.ID); p != nil && w.Channel != p.Channel {
						t.Errorf("the slot of %d doesn't have the listed channel", w.Channel.ID)
					}
				}
				if !slices.Equal(ids, tt.want) || !slices.Equal(reasons, tt.reasons) {
					t.Errorf("points slots = %v %v, want %v %v", ids, reasons, tt.want, tt.reasons)
				}
			})
		})
	}
}

func TestStreakKeepsDrop(t *testing.T) {
	m := newTestMiner(t)
	m.Do(func() {
		drop := addDropChannel(t, m, 1, 5, false)
		p := addPointsChannel(m, 2, false)
		m.switchChannel()
		wantSlots(t, m, drop, Watched{p.Channel, ReasonPoints})
		at := time.Now().Add(-time.Minute)
		m.progressAt, m.progressDropID = at, "A-drop"

		for _, streak := range []StreakState{StreakPending, StreakEarned} {
			p.Streak = streak
			m.switchChannel()
			if m.dropWatching() != drop || !m.progressAt.Equal(at) || m.progressDropID != "A-drop" {
				t.Errorf("streak %s: watching %v, progress %s at %v", streak, m.Watched(), m.progressDropID, m.progressAt)
			}
		}
	})
}

func TestStreakDoesNotWaitForLookup(t *testing.T) {
	m := newTestMiner(t)
	m.Do(func() {
		addDropChannel(t, m, 1, 5, false)
		p := addPointsChannel(m, 2, true)
		m.channelsFetchedAt = time.Time{}
		m.switchChannel()
		wantSlots(t, m, nil, Watched{p.Channel, ReasonStreak})
		if m.state != ChannelsFetch {
			t.Errorf("state = %v, want a lookup of the channels", m.state)
		}
	})
}

// signals counts the signals of a miner per channel login.
type signals struct{ video, minute map[string]int }

// signalTest runs the watch loop and records the signals. The given requests are refused.
func signalTest(t *testing.T, refuse map[string]bool, f func(m *Miner, sent *signals)) {
	sent := &signals{map[string]int{}, map[string]int{}}
	m := newTestMiner(t)
	srv := httptest.NewUnstartedServer(nil)
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		login := r.URL.Path[1:]
		m.Do(func() { sent.video[login]++ })
		if refuse[login] {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	})
	srv.Start()
	defer srv.Close()
	m.tw = twitch.NewClient(twitch.AndroidApp, twitch.NewLogin(), &twitch.SessionStore{}, func(string) {})
	defer m.tw.Close()
	m.reportMinute = func(_ *twitch.Client, _ context.Context, _ int64, login string, _ int64) (bool, error) {
		m.Do(func() { sent.minute[login]++ })
		return !refuse[login], nil
	}
	m.lastPointsRefresh = time.Now()
	m.lastRewardPoll = time.Now()
	m.Do(func() {
		f(m, sent)
		for _, ch := range m.channelList {
			ch.Stream.StreamURL = srv.URL + "/" + ch.Login
		}
		for _, p := range m.points.channels {
			p.Channel.Stream.StreamURL = srv.URL + "/" + p.Channel.Login
		}
		m.switchChannel()
	})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		m.lock()
		defer m.mu.Unlock()
		done <- m.watchLoop(ctx)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for finished := false; !finished && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		m.View(func() { finished = sent.video["b"] > 0 })
	}
	cancel()
	if err := <-done; err == nil {
		t.Error("the watch loop didn't stop")
	}
}

func TestSignalsPerSlot(t *testing.T) {
	var sent *signals
	signalTest(t, nil, func(m *Miner, s *signals) {
		sent = s
		addDropChannel(t, m, 1, 5, false)
		addPointsChannel(m, 2, true)
		addPointsChannel(m, 3, false)
	})
	if len(sent.video) != 1 || sent.video["b"] != 1 {
		t.Errorf("videos = %v, want only the drop channel", sent.video)
	}
	if len(sent.minute) != 2 || sent.minute["c"] != 1 || sent.minute["d"] != 1 {
		t.Errorf("minutes = %v, want only the points channels", sent.minute)
	}
}

func TestBothSignalsOnOneChannel(t *testing.T) {
	var sent *signals
	signalTest(t, nil, func(m *Miner, s *signals) {
		sent = s
		addDropChannel(t, m, 1, 5, false)
		addPointsChannel(m, 1, false)
	})
	if sent.video["b"] != 1 || sent.minute["b"] != 1 {
		t.Errorf("signals = %v, want both once", sent)
	}
}

func TestUnlistedDropChannelSendsVideoOnly(t *testing.T) {
	var sent *signals
	signalTest(t, nil, func(m *Miner, s *signals) {
		sent = s
		addDropChannel(t, m, 1, 5, false)
	})
	if sent.video["b"] != 1 || len(sent.minute) != 0 {
		t.Errorf("signals = %v, want one video only", sent)
	}
}

func TestRefusedMinuteDoesNotCountForStreak(t *testing.T) {
	var refused, accepted *PointsChannel
	var sent *signals
	signalTest(t, map[string]bool{"c": true}, func(m *Miner, s *signals) {
		sent = s
		addDropChannel(t, m, 1, 5, false)
		refused, accepted = addPointsChannel(m, 2, true), addPointsChannel(m, 3, true)
	})
	if sent.minute["d"] != 1 || sent.video["b"] != 1 {
		t.Errorf("a refused minute held up the other channels: %v", sent)
	}
	if refused.streakWatched != 0 || accepted.streakWatched != watchInterval {
		t.Errorf("streak time = %v and %v", refused.streakWatched, accepted.streakWatched)
	}
}

func TestEndedSlotKeepsTheOthers(t *testing.T) {
	for name, tt := range map[string]struct {
		end        func(m *Miner, drop, points *model.Channel)
		drop       bool
		points     bool
		wantReason string
	}{
		"stalled drop":   {func(m *Miner, _, _ *model.Channel) { m.progressAt = time.Now().Add(-time.Hour) }, false, true, "stall"},
		"offline drop":   {func(_ *Miner, drop, _ *model.Channel) { drop.Stream = nil }, false, true, ""},
		"offline points": {func(_ *Miner, _, points *model.Channel) { points.Stream = nil }, true, false, ""},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := newTestMiner(t)
				m.reportMinute = func(*twitch.Client, context.Context, int64, string, int64) (bool, error) { return true, nil }
				tw := twitch.NewClient(twitch.AndroidApp, twitch.NewLogin(), &twitch.SessionStore{}, func(string) {})
				defer tw.Close()
				closed := httptest.NewServer(nil)
				closed.Close()
				var drop, points *model.Channel
				m.Do(func() {
					m.tw = tw
					drop = addDropChannel(t, m, 1, 5, false)
					points = addPointsChannel(m, 2, false).Channel
					drop.Stream.StreamURL = closed.URL
					m.lastPointsRefresh = time.Now().Add(time.Hour)
					m.switchChannel()
					// The progress checks aren't part of this test.
					m.progress.minuteEndsAt = time.Now().Add(time.Hour)
					tt.end(m, drop, points)
				})
				ctx, cancel := context.WithCancel(t.Context())
				done := make(chan error, 1)
				go func() {
					m.lock()
					defer m.mu.Unlock()
					done <- m.watchLoop(ctx)
				}()
				// The next round would ask Twitch for a new stream address.
				time.Sleep(watchInterval - time.Second)
				m.View(func() {
					if (m.dropWatching() == drop) != tt.drop {
						t.Errorf("drop channel = %v", m.dropWatching())
					}
					if _, ok := m.PointsSlot(points.ID); ok != tt.points {
						t.Errorf("points slots = %v", m.pointsSlots)
					}
					if tt.wantReason == "stall" && m.stalled[drop.ID].IsZero() {
						t.Error("the drop channel isn't skipped")
					}
				})
				cancel()
				if err := <-done; err == nil {
					t.Error("the watch loop didn't stop")
				}
			})
		})
	}
}

// Without a minute-watched event, points on the drop channel can only come from another player.
func TestPointsOnVideoOnlyChannel(t *testing.T) {
	m := newTestMiner(t)
	m.Do(func() {
		drop := addDropChannel(t, m, 1, 5, false)
		first, second := addPointsChannel(m, 2, false), addPointsChannel(m, 3, false)
		addPointsChannel(m, 1, false)
		m.avatars[drop.Login] = "x"
		m.switchChannel()
		wantSlots(t, m, drop, Watched{first.Channel, ReasonPoints}, Watched{second.Channel, ReasonPoints})
		for _, id := range []string{"1", "2"} {
			message := `{"type":"points-earned","data":{"channel_id":"` + id + `","point_gain":{"reason_code":"WATCH","total_points":10}}}`
			if err := m.processPoints(t.Context(), 0, jsontext.Value(message)); err != nil {
				t.Fatal(err)
			}
		}
		if !m.outside.isWatched(drop.ID) || m.outside.isWatched(first.Channel.ID) {
			t.Errorf("outside = %v, want only the drop channel", m.outside.current())
		}
		m.switchChannel()
		wantSlots(t, m, drop, Watched{first.Channel, ReasonPoints})
	})
}
