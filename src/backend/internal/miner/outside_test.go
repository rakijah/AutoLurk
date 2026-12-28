package miner

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rakijah/autolurk/internal/model"
)

func reported(id int64) OutsideWatch {
	return OutsideWatch{ChannelID: id, Login: "ch" + idString(id), Name: "Ch" + idString(id), Kind: OutsidePoints}
}

// reportTest runs f with the lock held and the loop that notices ended streams.
func reportTest(t *testing.T, f func(m *Miner)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		m := newTestMiner(t)
		ctx, cancel := context.WithCancel(t.Context())
		m.ctx = ctx
		done := make(chan error, 1)
		go func() {
			m.lock()
			defer m.mu.Unlock()
			done <- m.watchLoop(ctx)
		}()
		synctest.Wait()
		f(m)
		cancel()
		if err := <-done; err == nil {
			t.Error("the watch loop didn't stop")
		}
		synctest.Wait()
	})
}

func wantOutside(t *testing.T, m *Miner, when string, ids ...int64) {
	t.Helper()
	synctest.Wait()
	m.View(func() {
		current := m.outside.current()
		ok := len(current) == len(ids) && len(m.outside.order) == len(ids)
		for _, id := range ids {
			ok = ok && m.outside.isWatched(id)
		}
		if !ok {
			t.Errorf("%s: watched outside %v, want %v", when, current, ids)
		}
	})
}

func (m *Miner) testReport(browser string, ids ...int64) {
	m.Do(func() {
		var watches []OutsideWatch
		for _, id := range ids {
			watches = append(watches, reported(id))
		}
		m.applyReport(browser, watches)
	})
}

func TestReportedChannelEnds(t *testing.T) {
	reportTest(t, func(m *Miner) {
		m.testReport("a", 1)
		wantOutside(t, m, "started", 1)
		m.Do(func() { m.outside.addPoints(reported(1)) })
		wantOutside(t, m, "also earning points", 1)
		m.testReport("a")
		time.Sleep(reportedEndDelay - time.Second)
		wantOutside(t, m, "before the delay", 1)
		time.Sleep(time.Second)
		wantOutside(t, m, "after the delay")

		m.Do(func() { m.outside.addPoints(reported(1)) })
		wantOutside(t, m, "late points")
		time.Sleep(latePoints)
		m.Do(func() { m.outside.addPoints(reported(1)) })
		wantOutside(t, m, "points from another device", 1)
	})
}

func TestReportedChannelReload(t *testing.T) {
	reportTest(t, func(m *Miner) {
		m.testReport("a", 1)
		m.testReport("a")
		time.Sleep(reportedEndDelay / 2)
		m.testReport("a", 1)
		time.Sleep(time.Minute)
		wantOutside(t, m, "after a reload", 1)
	})
}

func TestReportedChannelSwitch(t *testing.T) {
	reportTest(t, func(m *Miner) {
		m.testReport("a", 1)
		m.testReport("a", 2)
		time.Sleep(reportedEndDelay)
		wantOutside(t, m, "after a channel change", 2)
	})
}

func TestReportedByTwoBrowsers(t *testing.T) {
	reportTest(t, func(m *Miner) {
		m.testReport("a", 1)
		m.testReport("b", 1)
		m.testReport("a")
		time.Sleep(reportedEndDelay)
		wantOutside(t, m, "still open in one browser", 1)
		m.testReport("b")
		time.Sleep(reportedEndDelay)
		wantOutside(t, m, "closed in both")
	})
}

func TestSilentBrowser(t *testing.T) {
	reportTest(t, func(m *Miner) {
		m.testReport("a", 1, 2)
		time.Sleep(browserTimeout - time.Second)
		wantOutside(t, m, "before the timeout", 1, 2)
		m.Do(func() { m.outside.addPoints(reported(2)) })
		time.Sleep(watchInterval + time.Second)
		wantOutside(t, m, "only the points are left", 2)
		time.Sleep(outsidePointsTimeout)
		wantOutside(t, m, "no points either")
	})
}

func TestPausedDropContinues(t *testing.T) {
	reportTest(t, func(m *Miner) {
		m.testReport("a", 1)
		m.Do(func() {
			m.pausedOutside = true
			m.progressAt = time.Now().Add(-time.Hour)
		})
		m.testReport("a")
		time.Sleep(reportedEndDelay)
		synctest.Wait()
		m.View(func() {
			if m.pausedOutside || time.Since(m.progressAt) > time.Second {
				t.Errorf("paused = %v, no progress for %v", m.pausedOutside, time.Since(m.progressAt))
			}
		})
	})
}

func TestReportedPointsChannelIsSkipped(t *testing.T) {
	m := newTestMiner(t)
	first := newPointsChannel(model.UserChannel(1, "ch1", "Ch1"))
	second := newPointsChannel(model.UserChannel(2, "ch2", "Ch2"))
	live(first.Channel, 1)
	live(second.Channel, 2)
	m.Do(func() {
		m.points.channels = []*PointsChannel{first, second}
		m.switchChannel()
		wantSlots(t, m, nil, Watched{first.Channel, ReasonPoints}, Watched{second.Channel, ReasonPoints})
		m.applyReport("a", []OutsideWatch{reported(1)})
		if m.requested != ChannelSwitch && m.state != ChannelSwitch {
			t.Error("no switch requested")
		}
		m.switchChannel()
		wantSlots(t, m, nil, Watched{second.Channel, ReasonPoints})
	})
}

func TestIdleBadgeStopsForReport(t *testing.T) {
	idleTest(t, func(t *testing.T, m *Miner, _ *fakeIdle) {
		idleFor(t, m, idleDelay+time.Minute)
		wantIdleChannel(t, m, 1)
		m.applyReport("a", []OutsideWatch{reported(9)})
		m.switchChannel()
		m.stopWatching()
		wantIdleChannel(t, m, 0)
		if m.idle.badge != nil {
			t.Errorf("badge = %v", m.idle.badge)
		}
	})
}

func (m *Miner) testReportUse(browser string, id int64, use StreamUse) {
	m.Do(func() {
		w := reported(id)
		w.StreamUse = use
		m.applyReport(browser, []OutsideWatch{w})
	})
}

func wantUse(t *testing.T, m *Miner, when string, id int64, want StreamUse) {
	t.Helper()
	synctest.Wait()
	m.View(func() {
		if got := m.outside.watch(id).StreamUse; got != want || !m.outside.isWatched(id) {
			t.Errorf("%s: use = %+v, want %+v", when, got, want)
		}
	})
}

func TestReportedUseSlots(t *testing.T) {
	for name, tt := range map[string]struct {
		use        StreamUse
		outside    int64
		drop       bool
		points     []int64
		idleBadges bool
	}{
		"counts for all":           {StreamUse{}, 9, true, []int64{2}, false},
		"no drops":                 {StreamUse{NoDrops: true}, 9, true, []int64{2}, true},
		"no points":                {StreamUse{NoPoints: true}, 9, false, []int64{2, 3}, false},
		"no points on listed":      {StreamUse{NoPoints: true}, 2, false, []int64{2, 3}, false},
		"no drops on listed":       {StreamUse{NoDrops: true}, 2, true, []int64{3}, true},
		"no drops on drop channel": {StreamUse{NoDrops: true}, 1, true, []int64{2}, true},
	} {
		t.Run(name, func(t *testing.T) {
			m := newTestMiner(t)
			m.Settings.IdleBadges.Enabled = true
			m.Do(func() {
				addDropChannel(t, m, 1, 5, false)
				addPointsChannel(m, 2, false)
				addPointsChannel(m, 3, false)
				m.switchChannel()
				m.requested, m.state = 0, Idle
			})
			m.testReportUse("a", tt.outside, tt.use)
			m.Do(func() {
				if m.requested != ChannelSwitch && m.state != ChannelSwitch {
					t.Error("no switch requested")
				}
				m.switchChannel()
				if got := m.dropWatching() != nil; got != tt.drop {
					t.Errorf("drop mined = %v, want %v", got, tt.drop)
				}
				var ids []int64
				for _, w := range m.pointsSlots {
					ids = append(ids, w.Channel.ID)
				}
				if !slices.Equal(ids, tt.points) {
					t.Errorf("points slots = %v, want %v", ids, tt.points)
				}
				if got := m.idleAllowed(); got != tt.idleBadges {
					t.Errorf("idle badges allowed = %v, want %v", got, tt.idleBadges)
				}
			})
		})
	}
}

func TestDropContinuesAfterDropsOnlyStream(t *testing.T) {
	reportTest(t, func(m *Miner) {
		var drop *model.Channel
		m.Do(func() {
			drop = addDropChannel(t, m, 1, 5, false)
			m.channelsFetchedAt = time.Now()
		})
		m.testReportUse("a", 9, StreamUse{NoPoints: true})
		m.Do(func() {
			m.switchChannel()
			if m.dropChannel != nil {
				t.Errorf("drop channel = %v", m.dropChannel)
			}
			m.requested, m.state = 0, Idle
		})
		m.testReport("a")
		time.Sleep(reportedEndDelay)
		synctest.Wait()
		m.Do(func() {
			if m.requested != ChannelSwitch && m.state != ChannelSwitch {
				t.Error("no switch requested")
			}
			m.switchChannel()
			if m.dropWatching() != drop {
				t.Errorf("drop channel = %v, want %v", m.dropWatching(), drop)
			}
			m.stopWatching()
		})
	})
}

func TestPausedDropContinuesWithoutOutsideDrops(t *testing.T) {
	m := newTestMiner(t)
	m.testReport("a", 9)
	m.Do(func() {
		addDropChannel(t, m, 1, 5, false)
		m.channelsFetchedAt = time.Now()
		m.switchChannel()
		m.pausedOutside, m.progressAt = true, time.Now().Add(-time.Hour)
	})
	m.testReportUse("a", 9, StreamUse{NoDrops: true})
	m.Do(func() {
		if m.pausedOutside || m.isStalled(m.dropWatching()) {
			t.Error("the drop counts as stalled although the stream no longer takes its slot")
		}
	})
}

func TestDropsOnlyStreamPausesNoDrop(t *testing.T) {
	m := newTestMiner(t)
	m.testReport("a", 9)
	m.Do(func() {
		addDropChannel(t, m, 1, 5, false)
		addPointsChannel(m, 2, false)
		m.channelsFetchedAt = time.Now()
		m.switchChannel()
		m.pausedOutside = true
		if !m.DropPausedOutside() {
			t.Error("the paused drop isn't reported")
		}
	})
	m.testReportUse("a", 9, StreamUse{NoPoints: true})
	m.Do(func() {
		m.switchChannel()
		if m.dropChannel != nil || m.DropPausedOutside() {
			t.Errorf("drop channel = %v, a paused drop is reported without one", m.dropChannel)
		}
	})
}

func TestReportedUseOfTwoBrowsers(t *testing.T) {
	reportTest(t, func(m *Miner) {
		m.testReportUse("a", 1, StreamUse{NoDrops: true})
		m.testReportUse("b", 1, StreamUse{NoPoints: true})
		wantUse(t, m, "each counts for one", 1, StreamUse{})
		m.testReport("a")
		wantUse(t, m, "one closed", 1, StreamUse{NoPoints: true})
		m.testReportUse("b", 1, StreamUse{NoDrops: true})
		wantUse(t, m, "changed", 1, StreamUse{NoDrops: true})
		m.testReport("b")
		wantUse(t, m, "just closed", 1, StreamUse{NoDrops: true})
	})
}

func TestPointsOfStreamWithoutPoints(t *testing.T) {
	reportTest(t, func(m *Miner) {
		use := StreamUse{NoPoints: true}
		m.testReport("a", 1)
		m.Do(func() { m.outside.addPoints(reported(1)) })
		m.testReportUse("a", 1, use)
		wantUse(t, m, "after the change", 1, use)
		m.Do(func() { m.outside.addPoints(reported(1)) })
		wantUse(t, m, "late points", 1, use)
		time.Sleep(latePoints / 2)
		m.testReportUse("a", 1, use)
		time.Sleep(latePoints / 2)
		m.testReportUse("a", 1, use)
		m.Do(func() {
			if !m.outside.addPoints(reported(1)) {
				t.Error("points from another device not noticed")
			}
		})
		wantUse(t, m, "another device", 1, StreamUse{})
	})
}

func TestStalledDropNextToStreams(t *testing.T) {
	for name, tt := range map[string]struct {
		use    StreamUse
		paused bool
	}{
		"counts for all": {StreamUse{}, true},
		"no drops":       {StreamUse{NoDrops: true}, false},
	} {
		t.Run(name, func(t *testing.T) {
			reportTest(t, func(m *Miner) {
				m.testReportUse("a", 9, tt.use)
				m.Do(func() {
					addDropChannel(t, m, 1, 5, false)
					m.channelsFetchedAt = time.Now()
					m.switchChannel()
					m.pausedOutside = true
					if m.DropPausedOutside() != tt.paused {
						t.Errorf("paused = %v, want %v", !tt.paused, tt.paused)
					}
					m.stopWatching()
				})
			})
		})
	}
}
