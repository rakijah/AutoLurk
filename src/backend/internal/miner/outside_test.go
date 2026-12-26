package miner

import (
	"context"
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
		ok := len(current) == len(ids) && m.outside.openCount() == len(ids)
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
		if m.watching != first.Channel || m.second != second.Channel {
			t.Fatalf("watching %v and %v", m.watching, m.second)
		}
		m.applyReport("a", []OutsideWatch{reported(1)})
		if m.requested != ChannelSwitch && m.state != ChannelSwitch {
			t.Error("no switch requested")
		}
		m.switchChannel()
		if m.watching != second.Channel || m.second != nil {
			t.Errorf("watching %v and %v, want only the second channel", m.watching, m.second)
		}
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
