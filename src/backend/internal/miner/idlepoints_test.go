package miner

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"maps"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rakijah/autolurk/internal/model"
	"github.com/rakijah/autolurk/internal/settings"
	"github.com/rakijah/autolurk/internal/twitch"
)

type fakeIdlePoints struct {
	*fakeIdle
	followed, recommended []int64
	points                map[int64]int
	games                 map[int64]string
	searches              int
}

func (f *fakeIdlePoints) sideNav(context.Context) (sideNavData, error) {
	f.searches++
	section := func(id string, ids []int64) any {
		edges := []any{}
		for _, u := range idleUsers(ids...) {
			edges = append(edges, map[string]any{"node": map[string]any{
				"broadcaster": u, "game": map[string]any{"id": "1", "name": f.games[int64(u.ID)]},
			}})
		}
		return map[string]any{"node": map[string]any{"id": id, "content": map[string]any{"edges": edges}}}
	}
	var out sideNavData
	f.convert(map[string]any{"sideNav": map[string]any{"sections": map[string]any{"edges": []any{
		section(recommendedSection, f.recommended), section(followedSection, f.followed),
	}}}}, &out)
	return out, f.failing["sidebar"]
}

func (f *fakeIdlePoints) balances(_ context.Context, logins []string) (map[int64]int, error) {
	out := map[int64]int{}
	for id, points := range f.points {
		if slices.Contains(logins, idleUsers(id)[0].Login) {
			out[id] = points
		}
	}
	return out, f.failing["balances"]
}

// idlePointsTest runs f with a miner that has nothing to do. Channels 1 to 9 have channel points enabled.
func idlePointsTest(t *testing.T, f func(t *testing.T, m *Miner, src *fakeIdlePoints)) {
	synctest.Test(t, func(t *testing.T) {
		m := newTestMiner(t)
		src := &fakeIdlePoints{fakeIdle: newFakeIdle(t), points: map[int64]int{}, games: map[int64]string{}}
		src.blocked = map[string]bool{}
		for id := range int64(9) {
			src.points[id+1] = 0
		}
		m.idlePoints.source = src
		m.lastUpdated = time.Now()
		m.Settings.IdlePoints = true
		m.Do(func() { f(t, m, src) })
	})
}

// idlePointsFor lets time pass with the checks of the idle loop. The watched channels earn points, except stalled ones.
func idlePointsFor(t *testing.T, m *Miner, d time.Duration, stalled ...int64) {
	t.Helper()
	for end := time.Now().Add(d); time.Now().Before(end); {
		time.Sleep(idleCheckInterval)
		for _, w := range m.pointsSlots {
			if !slices.Contains(stalled, w.Channel.ID) {
				m.points.balances[w.Channel.ID]++
			}
		}
		if err := m.checkIdlePoints(t.Context()); err != nil {
			t.Fatal(err)
		}
		applySwitch(m)
	}
}

func applySwitch(m *Miner) {
	if m.requested == ChannelSwitch {
		m.requested, m.state = Idle, ChannelSwitch
		m.switchChannel()
		if m.state == Idle {
			m.stopWatching()
		}
	}
}

func wantPoints(t *testing.T, m *Miner, ids ...int64) {
	t.Helper()
	var got []int64
	for _, w := range m.pointsSlots {
		if w.Reason != ReasonPoints {
			t.Errorf("channel %d is watched for %s", w.Channel.ID, w.Reason)
		}
		got = append(got, w.Channel.ID)
	}
	if !slices.Equal(got, ids) {
		t.Fatalf("points slots = %v, want %v", got, ids)
	}
}

func TestIdlePointsOrder(t *testing.T) {
	for name, c := range map[string]struct {
		followed, recommended []int64
		points                map[int64]int
		want                  []int64
	}{
		"followed by points":     {[]int64{1, 2, 3}, []int64{4}, map[int64]int{2: 50, 3: 90, 4: 500}, []int64{3, 2}},
		"recommended by points":  {nil, []int64{4, 5, 6}, map[int64]int{6: 10}, []int64{6, 4}},
		"recommended fill up":    {[]int64{1}, []int64{4, 5}, map[int64]int{5: 10}, []int64{1, 5}},
		"in both sections":       {[]int64{1}, []int64{1, 4}, nil, []int64{1, 4}},
		"only one channel":       {nil, []int64{4}, nil, []int64{4}},
		"without channel points": {[]int64{20}, []int64{4, 21}, nil, []int64{4}},
	} {
		t.Run(name, func(t *testing.T) {
			idlePointsTest(t, func(t *testing.T, m *Miner, src *fakeIdlePoints) {
				src.followed, src.recommended = c.followed, c.recommended
				maps.Copy(src.points, c.points)
				idlePointsFor(t, m, idleDelay-time.Minute)
				wantPoints(t, m)
				idlePointsFor(t, m, 2*time.Minute)
				wantPoints(t, m, c.want...)
				if m.status != "Earning channel points" {
					t.Errorf("status = %q", m.status)
				}
			})
		})
	}
}

func TestIdlePointsLeftOut(t *testing.T) {
	for name, block := range map[string]func(m *Miner, src *fakeIdlePoints){
		"listed": func(m *Miner, _ *fakeIdlePoints) {
			m.Settings.PointsChannels = []settings.PointsChannelOptions{{ID: 1}}
		},
		"blacklisted": func(m *Miner, src *fakeIdlePoints) {
			m.Settings.Exclude, src.games[1] = []string{"Slots"}, "slots"
		},
		"blocked":         func(_ *Miner, src *fakeIdlePoints) { src.blocked["channel1"] = true },
		"no points":       func(_ *Miner, src *fakeIdlePoints) { delete(src.points, 1) },
		"skipped earlier": func(m *Miner, _ *fakeIdlePoints) { m.idlePoints.skipped[1] = time.Now().Add(time.Hour) },
	} {
		t.Run(name, func(t *testing.T) {
			idlePointsTest(t, func(t *testing.T, m *Miner, src *fakeIdlePoints) {
				src.followed = []int64{1, 2}
				block(m, src)
				idlePointsFor(t, m, 7*time.Minute)
				wantPoints(t, m, 2)
			})
		})
	}
}

func TestIdlePointsFollowedReplacesRecommended(t *testing.T) {
	idlePointsTest(t, func(t *testing.T, m *Miner, src *fakeIdlePoints) {
		src.recommended = []int64{4, 5}
		idlePointsFor(t, m, 7*time.Minute)
		wantPoints(t, m, 4, 5)
		src.followed = []int64{1}
		idlePointsFor(t, m, 20*time.Minute)
		wantPoints(t, m, 4, 5)
		idlePointsFor(t, m, 15*time.Minute)
		wantPoints(t, m, 1, 4)
		src.followed = []int64{1, 2, 3}
		idlePointsFor(t, m, 31*time.Minute)
		wantPoints(t, m, 1, 2)
		searches := src.searches
		idlePointsFor(t, m, time.Hour)
		if src.searches != searches {
			t.Error("searched on with followed channels in both slots")
		}
	})
}

func TestIdlePointsYieldToListed(t *testing.T) {
	idlePointsTest(t, func(t *testing.T, m *Miner, src *fakeIdlePoints) {
		src.followed, src.recommended = []int64{1}, []int64{4}
		listed := addPointsChannel(m, 8, false)
		stream := listed.Channel.Stream
		m.switchChannel()
		idlePointsFor(t, m, 7*time.Minute)
		wantPoints(t, m, 8, 1)
		listed.Channel.Stream = nil
		m.requestSwitch()
		idlePointsFor(t, m, 2*time.Minute)
		wantPoints(t, m, 1, 4)
		listed.Channel.Stream = stream
		m.requestSwitch()
		applySwitch(m)
		wantPoints(t, m, 8, 1)
		if len(m.idlePoints.channels) != 1 {
			t.Errorf("%d idle channels are kept, want 1", len(m.idlePoints.channels))
		}
	})
}

func TestIdlePointsYieldToOutside(t *testing.T) {
	idlePointsTest(t, func(t *testing.T, m *Miner, src *fakeIdlePoints) {
		src.followed = []int64{1, 2}
		idlePointsFor(t, m, 7*time.Minute)
		wantPoints(t, m, 1, 2)
		m.applyReport("browser", []OutsideWatch{reported(1)})
		applySwitch(m)
		wantPoints(t, m, 2)
		m.applyReport("browser", []OutsideWatch{reported(7), reported(8)})
		applySwitch(m)
		wantPoints(t, m)
	})
}

func TestIdlePointsNextToDrop(t *testing.T) {
	idlePointsTest(t, func(t *testing.T, m *Miner, src *fakeIdlePoints) {
		src.followed = []int64{1, 2}
		drop := addDropChannel(t, m, 7, 5, false)
		m.channelsFetchedAt = time.Now().Add(time.Hour)
		m.switchChannel()
		idlePointsFor(t, m, 7*time.Minute)
		wantPoints(t, m, 1, 2)
		if m.dropChannel != drop {
			t.Errorf("drop channel = %v", m.dropChannel)
		}
	})
}

func TestIdlePointsStreamEnds(t *testing.T) {
	idlePointsTest(t, func(t *testing.T, m *Miner, src *fakeIdlePoints) {
		src.followed = []int64{1, 2, 3}
		idlePointsFor(t, m, 7*time.Minute)
		wantPoints(t, m, 1, 2)
		src.followed = []int64{2, 3}
		if got := m.trackedChannels(1); len(got) != 1 {
			t.Fatalf("tracked channels = %v", got)
		}
		m.setOffline(m.idlePointsChannel(1))
		idlePointsFor(t, m, time.Minute)
		wantPoints(t, m, 2, 3)
	})
}

func TestIdlePointsStop(t *testing.T) {
	for name, stop := range map[string]func(m *Miner){
		"turned off": func(m *Miner) { m.Settings.IdlePoints = false; m.ApplyIdlePoints() },
		"paused":     (*Miner).Pause,
	} {
		t.Run(name, func(t *testing.T) {
			idlePointsTest(t, func(t *testing.T, m *Miner, src *fakeIdlePoints) {
				src.followed = []int64{1}
				idlePointsFor(t, m, 7*time.Minute)
				wantPoints(t, m, 1)
				stop(m)
				applySwitch(m)
				idlePointsFor(t, m, time.Hour)
				wantPoints(t, m)
				if m.isWatching() || len(m.idlePoints.channels) > 0 {
					t.Error("still watching")
				}
			})
		})
	}
}

func TestIdlePointsWaitAfterPause(t *testing.T) {
	idlePointsTest(t, func(t *testing.T, m *Miner, src *fakeIdlePoints) {
		src.followed = []int64{1}
		idlePointsFor(t, m, 7*time.Minute)
		m.Pause()
		m.Resume()
		if !m.IdlePointsTimerRunning() {
			t.Error("no wait after a pause")
		}
	})
}

func TestIdlePointsStall(t *testing.T) {
	idlePointsTest(t, func(t *testing.T, m *Miner, src *fakeIdlePoints) {
		src.followed = []int64{1, 2, 3}
		idlePointsFor(t, m, 7*time.Minute)
		idlePointsFor(t, m, 15*time.Minute, 1)
		wantPoints(t, m, 1, 2)
		idlePointsFor(t, m, 10*time.Minute, 1)
		wantPoints(t, m, 2, 3)
	})
}

func TestIdlePointsRetry(t *testing.T) {
	for _, step := range []string{"sidebar", "balances", "channel1"} {
		t.Run(step, func(t *testing.T) {
			idlePointsTest(t, func(t *testing.T, m *Miner, src *fakeIdlePoints) {
				src.followed = []int64{1}
				src.failing[step] = &twitch.GQLError{Message: "x"}
				m.idlePoints.waitingSince = time.Now().Add(-idleDelay)
				if err := m.checkIdlePoints(t.Context()); err == nil {
					t.Fatal("the failure isn't reported")
				}
				delete(src.failing, step)
				idlePointsFor(t, m, idleRetryInterval-time.Minute)
				wantPoints(t, m)
				idlePointsFor(t, m, 2*time.Minute)
				wantPoints(t, m, 1)
			})
		})
	}
}

func TestIdlePointsSearchInterval(t *testing.T) {
	idlePointsTest(t, func(t *testing.T, m *Miner, src *fakeIdlePoints) {
		printed := 0
		m.hooks.Output = func(string) { printed++ }
		idlePointsFor(t, m, 7*time.Minute+2*idleSearchInterval)
		if src.searches != 3 || printed != 1 {
			t.Errorf("searched %d times and printed %d messages, want 3 and 1", src.searches, printed)
		}
	})
}

func TestSkipIdlePointsTimer(t *testing.T) {
	idlePointsTest(t, func(t *testing.T, m *Miner, src *fakeIdlePoints) {
		src.followed = []int64{1}
		runIdle(t, m)
		settle(m)
		if !m.IdlePointsTimerRunning() || m.IdleTimerRunning() || !m.SkipIdleTimer() {
			t.Fatal("only the points timer should run")
		}
		settle(m)
		wantPoints(t, m, 1)
		if m.IdlePointsTimerRunning() || m.SkipIdleTimer() {
			t.Error("the timer still runs")
		}
	})
}

func TestIdlePointsEarned(t *testing.T) {
	idlePointsTest(t, func(t *testing.T, m *Miner, src *fakeIdlePoints) {
		src.followed = []int64{1}
		idlePointsFor(t, m, 7*time.Minute)
		var earned []PointsEarned
		m.hooks.PointsEarned = func(e PointsEarned) { earned = append(earned, e) }
		if m.points.earning(1) == nil || m.points.earning(2) != nil {
			t.Error("bonuses should only be claimed on the watched channel")
		}
		send := func(reason string) {
			message := `{"type":"points-earned","data":{"channel_id":"1","point_gain":{"reason_code":"` + reason +
				`","total_points":10},"balance":{"balance":70}}}`
			if err := m.processPoints(t.Context(), 0, jsontext.Value(message)); err != nil {
				t.Fatal(err)
			}
		}
		send(WatchReasonCode)
		// The raid bonus arrives after the stream ended.
		m.points.raids[1] = m.idlePointsChannel(1)
		m.stopWatching()
		send(RaidReason)
		if len(earned) != 2 || earned[0].ChannelID != 1 || earned[1].Reason != RaidReason || m.points.balances[1] != 70 {
			t.Errorf("earned = %v", earned)
		}
	})
}

func TestEnabledBalance(t *testing.T) {
	for data, want := range map[string]bool{
		`{"community":{"channel":{"id":"5","communityPointsSettings":{"isEnabled":true},"self":{"communityPoints":{"balance":30}}}}}`:  true,
		`{"community":{"channel":{"id":"5","communityPointsSettings":{"isEnabled":false},"self":{"communityPoints":{"balance":30}}}}}`: false,
		`{"community":{"channel":{"id":"5","communityPointsSettings":{"isEnabled":true},"self":{"communityPoints":null}}}}`:            false,
		`{"community":null}`: false,
	} {
		var d pointsContextData
		if err := json.Unmarshal([]byte(data), &d); err != nil {
			t.Fatal(err)
		}
		if id, balance, ok := d.enabledBalance(); ok != want || ok && (id != 5 || balance != 30) {
			t.Errorf("%s: %d, %d, %v", data, id, balance, ok)
		}
	}
}

func TestSideNavStreams(t *testing.T) {
	var d sideNavData
	data := `{"sideNav":{"sections":{"edges":[
		{"node":{"id":"provider-side-nav-recommended-streams-1","content":{"edges":[
			{"node":{"game":{"id":"3","name":"Art"},"broadcaster":{"id":"9","login":"other"}}}]}}},
		{"node":{"id":"provider-side-nav-followed-channels-1","content":{"edges":[
			{"node":{"game":null,"broadcaster":{"id":"1","login":"live"}}},{"node":null},{"node":{"id":"2","login":"offline"}}]}}}]}}}`
	if err := json.Unmarshal([]byte(data), &d); err != nil {
		t.Fatal(err)
	}
	if got := d.recommended(); !slices.Equal(got, []sideNavStream{{model.UserData{ID: 9, Login: "other"}, "Art"}}) {
		t.Errorf("recommended = %v", got)
	}
	if got := d.liveFollowed(); !slices.Equal(got, []sideNavStream{{model.UserData{ID: 1, Login: "live"}, ""}}) {
		t.Errorf("live followed = %v", got)
	}
}
