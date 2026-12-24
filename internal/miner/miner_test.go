package miner

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rakijah/autolurk/internal/model"
	"github.com/rakijah/autolurk/internal/settings"
	"github.com/rakijah/autolurk/internal/twitch"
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

func TestStreakAfterInterruption(t *testing.T) {
	ch := model.UserChannel(1, "one", "One")
	p := newPointsChannel(ch)
	live(ch, 100)
	p.updateStreak()
	p.addWatched(5 * time.Minute)

	// The same broadcast is live again, whatever the time in between.
	ch.Stream = nil
	p.updateStreak()
	p.offlineAt = time.Now().Add(-time.Hour)
	live(ch, 100)
	p.updateStreak()
	if p.Streak != StreakPending || p.streakWatched != 5*time.Minute {
		t.Errorf("streak = %v after watching %v, want pending after 5m", p.Streak, p.streakWatched)
	}

	p.setStreaksDisabled(true)
	p.setStreaksDisabled(false)
	if p.Streak != StreakPending {
		t.Errorf("streak = %v after enabling streaks again, want pending", p.Streak)
	}

	p.onStreakEarned()
	ch.Stream = nil
	p.updateStreak()
	live(ch, 100)
	p.updateStreak()
	if p.Streak != StreakEarned {
		t.Errorf("streak = %v, want it to stay earned", p.Streak)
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
	ctx := t.Context()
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

func TestStreakAchieved(t *testing.T) {
	stream := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	miner := stream.Add(time.Hour)
	at := func(d time.Duration) *string { return new(stream.Add(d).Format(time.RFC3339)) }
	tests := []struct {
		name           string
		achievedAt     *string
		live           bool
		earned, report bool
	}{
		{"offline", at(2 * time.Hour), false, false, false},
		{"never", nil, true, false, false},
		{"previous stream", at(-time.Minute), true, false, false},
		{"before the miner started", at(30 * time.Minute), true, true, false},
		{"while running", at(2 * time.Hour), true, true, true},
	}
	for _, tt := range tests {
		earned, report := streakAchieved(tt.achievedAt, tt.live, stream, miner)
		if earned != tt.earned || report != tt.report {
			t.Errorf("%s: got %v, %v, want %v, %v", tt.name, earned, report, tt.earned, tt.report)
		}
	}
}

func TestStreakReportedOncePerStream(t *testing.T) {
	m := newTestMiner(t)
	kept := 0
	m.hooks.StreakKept = func(*model.Channel) { kept++ }
	ch := model.UserChannel(1, "one", "One")
	keep := func() {
		p := newPointsChannel(ch)
		p.updateStreak()
		p.onStreakEarned()
		m.points.onStreakTransition(p, StreakPending)
	}

	live(ch, 100)
	keep()
	// Mining restarted: the channel list is built again for the same stream.
	keep()
	if kept != 1 {
		t.Fatalf("kept %d times in one stream, want 1", kept)
	}
	live(ch, 200)
	keep()
	if kept != 2 {
		t.Errorf("kept %d times after a new stream, want 2", kept)
	}
}

func TestUncountedPick(t *testing.T) {
	progress := func(status string, minutes int, window bool) *model.RewardProgress {
		p := &model.RewardProgress{Status: &status, CurrentMinutesWatched: twitch.Int(minutes)}
		if window {
			p.CurrentWindow = &model.ProgressWindow{StartedAt: "2026-12-21T18:34:05Z"}
		}
		return p
	}
	tests := []struct {
		name string
		auto bool
		p    *model.RewardProgress
		want bool
	}{
		{"not chosen", false, progress("IN_PROGRESS", 0, false), true},
		{"counting", false, progress("IN_PROGRESS", 1, true), false},
		{"progresses by itself", true, progress("IN_PROGRESS", 0, false), false},
		{"claimed", false, progress("CLAIMED", 20, true), false},
		{"no progress", false, nil, false},
	}
	for _, tt := range tests {
		if got := uncountedPick(tt.auto, tt.p); got != tt.want {
			t.Errorf("%s: got %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestUncountedRewardSetAside(t *testing.T) {
	m := newTestMiner(t)
	d := &model.Drop{ID: "g1", Name: "Prinplup", Campaign: &model.Campaign{Name: "Holiday"}}
	apply := func(uncounted, watched bool) {
		d.RewardStatus = model.RewardInProgress
		m.checkUncounted(d, uncounted, watched)
	}

	apply(true, false)
	if _, ok := m.uncountedSince[d.ID]; ok {
		t.Fatal("counted the time while the reward wasn't watched")
	}
	apply(true, true)
	if d.RewardStatus != model.RewardInProgress {
		t.Fatal("set aside at once")
	}
	m.uncountedSince[d.ID] = time.Now().Add(-uncountedLimit)
	apply(true, true)
	if d.RewardStatus != model.RewardLocked {
		t.Fatalf("status = %v after the limit, want locked", d.RewardStatus)
	}
	// It stays aside on later updates, until Twitch counts it.
	apply(true, false)
	if d.RewardStatus != model.RewardLocked {
		t.Error("no longer set aside on the next update")
	}
	apply(false, true)
	if d.RewardStatus != model.RewardInProgress || len(m.setAside) != 0 {
		t.Error("still set aside once Twitch counts it")
	}

	// After the campaign update interval it's tried again.
	m.setAside[d.ID] = time.Now().Add(-time.Second)
	apply(true, true)
	if d.RewardStatus != model.RewardInProgress {
		t.Error("still set aside after it expired")
	}
}

func TestOutsideWatchingExpiresWhileIdle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newTestMiner(t)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() {
			m.lock()
			defer m.mu.Unlock()
			done <- m.watchLoop(ctx)
		}()
		// The channels are opened while the loop already waits for something to watch.
		synctest.Wait()
		m.Do(func() { m.outside.addPoints(OutsideWatch{ChannelID: 1, Name: "First"}) })
		time.Sleep(outsidePointsTimeout / 2)
		m.Do(func() { m.outside.addPoints(OutsideWatch{ChannelID: 2, Name: "Second"}) })
		time.Sleep(outsidePointsTimeout/2 + watchInterval)
		m.View(func() {
			if m.outside.isWatched(1) || !m.outside.isWatched(2) {
				t.Errorf("watched outside: %v, want only the second channel", m.outside.current())
			}
		})
		time.Sleep(outsidePointsTimeout / 2)
		m.View(func() {
			if m.outside.pointsCount() > 0 {
				t.Errorf("still watched outside: %v", m.outside.current())
			}
		})
		cancel()
		if err := <-done; err == nil {
			t.Error("the watch loop didn't stop")
		}
	})
}

func TestRewardClaimReportedOnce(t *testing.T) {
	m := newTestMiner(t)
	var claimed []string
	m.SetHooks(Hooks{DropClaimed: func(d *model.Drop) { claimed = append(claimed, d.ID) }})
	c := &model.Campaign{Name: "Holiday", Game: model.Game{Name: "Just Chatting"}}
	seen := &model.Drop{ID: "seen", Campaign: c}
	before := &model.Drop{ID: "before", Campaign: c, IsClaimed: true}

	m.noteRewardClaim(seen)
	m.noteRewardClaim(before)
	seen.IsClaimed = true
	m.noteRewardClaim(seen)
	m.noteRewardClaim(seen)
	if !slices.Equal(claimed, []string{"seen"}) {
		t.Errorf("claimed = %v", claimed)
	}
}

func TestBadgeCheckAfterRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newTestMiner(t)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		ch := model.UserChannel(1, "one", "One")
		live(ch, 100)
		m.points.channels = []*PointsChannel{newPointsChannel(ch)}
		m.Do(func() {
			m.ctx = ctx
			m.CheckLiveBadges([]int64{1})
		})
		synctest.Wait()
		m.View(func() {
			if len(m.badgeChecks) != 0 {
				t.Error("the badge check is still pending")
			}
		})
	})
}

func TestRequestedStepIsKept(t *testing.T) {
	tests := []struct {
		name      string
		requested []State
		next      State
		want      State
	}{
		{"none", nil, ChannelSwitch, ChannelSwitch},
		{"during another step", []State{InventoryFetch}, ChannelSwitch, InventoryFetch},
		{"before a lower request", []State{InventoryFetch, ChannelSwitch}, ChannelSwitch, InventoryFetch},
		{"covered by the next step", []State{ChannelSwitch}, GamesUpdate, GamesUpdate},
	}
	for _, tt := range tests {
		m := newTestMiner(t)
		for _, s := range tt.requested {
			m.changeState(s)
		}
		m.next(tt.next)
		m.applyRequests()
		if m.state != tt.want {
			t.Errorf("%s: state = %v, want %v", tt.name, m.state, tt.want)
		}
		m.next(Idle)
		m.applyRequests()
		if m.state != Idle {
			t.Errorf("%s: the request was applied twice", tt.name)
		}
	}
}

func TestRefreshSkipsOneLoginRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newTestMiner(t)
		m.lock()
		defer m.mu.Unlock()
		started := time.Now()
		attempts := 0
		err := m.logIn(t.Context(), func(context.Context) error {
			attempts++
			if attempts == 1 {
				m.Do(m.RefreshInventory)
			}
			if attempts < 4 {
				return errors.New("no connection")
			}
			return nil
		})
		// The second and third retry wait about 3 and 9 seconds.
		if waited := time.Since(started); err != nil || waited < 10*time.Second {
			t.Errorf("waited %v in %d attempts, %v", waited, attempts, err)
		}
	})
}

func TestApplyStreamsMarksOffline(t *testing.T) {
	m := newTestMiner(t)
	var channels []*model.Channel
	var responses []jsontext.Value
	for _, tt := range []struct{ name, response string }{
		{"ended", `{"data":{"user":{"id":"1","stream":null}}}`},
		{"unknown", `{"data":{"user":null}}`},
		{"renamed", `{"data":{"user":{"id":"99","stream":{"id":"7"}}}}`},
		{"on", `{"data":{"user":{"id":"4","stream":{"id":"7"}}}}`},
		{"no data", `{"errors":[{"message":"service timeout"}]}`},
		{"failed user", `{"data":{"user":null},"errors":[{"message":"service timeout"}]}`},
		{"failed stream", `{"data":{"user":{"id":"7","stream":null}},"errors":[{"message":"service timeout"}]}`},
	} {
		ch := model.UserChannel(int64(len(channels)+1), tt.name, "")
		live(ch, 1)
		channels = append(channels, ch)
		responses = append(responses, jsontext.Value(tt.response))
	}
	m.applyStreams(channels, streamUsers(channels, responses), nil)
	for i, ch := range channels {
		if want := i >= 3; ch.Online() != want {
			t.Errorf("%s: online = %v, want %v", ch.Login, ch.Online(), want)
		}
	}
}

func badgeCampaign(t *testing.T, id string) model.OwnedCampaign {
	t.Helper()
	var c model.OwnedCampaign
	data := `{"id":"` + id + `","brandName":"CREATOR_LED_BADGE_CAMPAIGN","status":"ACTIVE",
		"startAt":"2026-01-01T00:00:00Z","endAt":"2999-01-01T00:00:00Z","rewardGroups":[{"id":"group-` + id + `",
		"progressCriteria":{"requirementType":"WATCH","requirements":{"minutesWatched":30}},"rewards":[{"id":"r"}]}]}`
	if err := json.Unmarshal([]byte(data), &c); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestWatchBadgeBeforeSubBadge(t *testing.T) {
	const sub = `{"id":"sub-group","progressCriteria":{"requirementType":"SUB","requirements":{"minutesWatched":null}},"rewards":[{"id":"s"}]}`
	const watch = `{"id":"watch-group","progressCriteria":{"requirementType":"WATCH","requirements":{"minutesWatched":30}},"rewards":[{"id":"w"}]}`
	campaign := func(id, groups string) string {
		return `{"id":"` + id + `","brandName":"CREATOR_LED_BADGE_CAMPAIGN","status":"ACTIVE",
			"startAt":"2026-01-01T00:00:00Z","endAt":"2999-01-01T00:00:00Z","rewardGroups":[` + groups + `]}`
	}
	tests := []struct {
		name, campaigns string
		watch           bool
	}{
		{"sub first", campaign("sub", sub) + "," + campaign("watch", watch), true},
		{"watch first", campaign("watch", watch) + "," + campaign("sub", sub), true},
		{"one campaign", campaign("watch", sub+","+watch), true},
		{"sub only", campaign("sub", sub), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newTestMiner(t)
			user := model.UserData{ID: 5, Login: "five"}
			var owned ownedCampaignsResponse
			data := `{"channelOwnedDropCampaigns":[{"channel":{"id":"5"},"campaigns":[` + tt.campaigns + `]}]}`
			if err := json.Unmarshal([]byte(data), &owned); err != nil {
				t.Fatal(err)
			}
			if got := m.newBadges(user, owned.Owned[0].Campaigns); (len(got) == 1 && got[0].ID == "watch") != tt.watch || len(got) > 1 {
				t.Errorf("new badges = %v", got)
			}
			badges, err := m.ownedBadges(owned, map[int64]model.UserData{5: user})
			if err != nil {
				t.Fatal(err)
			}
			if tt.watch {
				if len(badges) != 1 || badges[0].ID != "watch" || len(badges[0].Drops) != 1 || badges[0].Drops[0].ID != "watch-group" {
					t.Errorf("badges = %v, want only the watch badge", badges)
				}
			} else if len(badges) != 0 {
				t.Errorf("badges = %v, want none", badges)
			}
			if _, ok := m.SubBadges()[5]; !ok {
				t.Error("the badge for subscribers wasn't noted")
			}
			if m.Settings.HasSeenBadge("sub") || m.Settings.HasSeenBadge("watch") != tt.watch {
				t.Errorf("seen badges = %v", m.Settings.SeenBadges)
			}
		})
	}
}

func TestBadgeIsAddedOnce(t *testing.T) {
	m := newTestMiner(t)
	user := model.UserData{ID: 5, Login: "five", DisplayName: "Five"}
	first := []model.OwnedCampaign{badgeCampaign(t, "a")}
	badges := m.newBadges(user, first)
	if !m.takeBadges(user, badges, channelProgressResponse{}) || !m.isBadgeChannel(5) {
		t.Fatal("the channel wasn't added")
	}
	if m.takeBadges(user, badges, channelProgressResponse{}) || len(m.Settings.BadgeChannels) != 1 {
		t.Error("the channel was added twice")
	}

	m.Settings.BadgeChannels = nil
	if got := m.newBadges(user, first); len(got) != 0 {
		t.Errorf("a removed channel has new badges: %v", got)
	}
	if got := m.newBadges(user, append(first, badgeCampaign(t, "b"))); len(got) != 1 || got[0].ID != "b" {
		t.Errorf("new badges = %v, want only b", got)
	}
	m.Settings.ForgetSeenBadges(5)
	if got := m.newBadges(user, first); len(got) != 1 {
		t.Error("a forgotten badge isn't new")
	}
}

func TestEarnedBadgeIsNotAdded(t *testing.T) {
	m := newTestMiner(t)
	user := model.UserData{ID: 5, Login: "five"}
	campaigns := []model.OwnedCampaign{badgeCampaign(t, "a")}
	var progress channelProgressResponse
	data := `{"channelDropCampaignsProgress":[{"id":"a","rewardGroups":[{"id":"group-a","self":{"status":"CLAIMED"}}]}]}`
	if err := json.Unmarshal([]byte(data), &progress); err != nil {
		t.Fatal(err)
	}
	if m.takeBadges(user, m.newBadges(user, campaigns), progress) || m.isBadgeChannel(5) {
		t.Error("the channel of an earned badge was added")
	}
	if len(m.newBadges(user, campaigns)) != 0 {
		t.Error("the earned badge is checked again")
	}
}

func TestEndedBadgeChannelsAreRemoved(t *testing.T) {
	m := newTestMiner(t)
	now := time.Now()
	past, future := now.Add(-time.Hour), now.Add(time.Hour)
	for id := range int64(5) {
		m.Settings.BadgeChannels = append(m.Settings.BadgeChannels, settings.ChannelEntry{ID: id, Login: "channel"})
	}
	m.Settings.SeenBadges = []settings.SeenBadge{
		{CampaignID: "ended", ChannelID: 0, EndsAt: past},
		{CampaignID: "running", ChannelID: 1, EndsAt: future},
		{CampaignID: "older", ChannelID: 2, EndsAt: past},
		{CampaignID: "newer", ChannelID: 2, EndsAt: future},
		{CampaignID: "unknown end", ChannelID: 3},
	}
	m.removeEndedBadgeChannels(now)
	var left []int64
	for _, c := range m.Settings.BadgeChannels {
		left = append(left, c.ID)
	}
	if !slices.Equal(left, []int64{1, 2, 3, 4}) {
		t.Errorf("channels left = %v, want all but 0", left)
	}
	if m.Settings.HasSeenBadge("ended") || !m.Settings.HasSeenBadge("running") {
		t.Errorf("seen badges = %v", m.Settings.SeenBadges)
	}
}

func TestSideNavFollowed(t *testing.T) {
	var d sideNavData
	data := `{"sideNav":{"sections":{"edges":[
		{"node":{"id":"provider-side-nav-recommended-streams-1","content":{"edges":[{"node":{"broadcaster":{"id":"9","login":"other"}}}]}}},
		{"node":{"id":"provider-side-nav-followed-channels-1","content":{"edges":[
			{"node":{"broadcaster":{"id":"1","login":"live"}}},{"node":null},{"node":{"id":"2","login":"offline"}}]}}}]}}}`
	if err := json.Unmarshal([]byte(data), &d); err != nil {
		t.Fatal(err)
	}
	users, ok := d.followed()
	if !ok || len(users) != 2 || users[0].Login != "live" || users[0].ID != 1 || users[1].Login != "offline" {
		t.Errorf("followed = %v, %v", users, ok)
	}
	if _, ok := (sideNavData{}).followed(); ok {
		t.Error("followed channels without a section")
	}
}

func TestSideNavCategories(t *testing.T) {
	var d sideNavData
	data := `{"sideNav":{"sections":{"edges":[
		{"node":{"id":"channels","content":{"edges":[{"node":{"__typename":"User","id":"2","login":"offline","name":"offline"}}]}}},
		{"node":{"id":"categories","content":{"edges":[
			{"node":{"__typename":"Game","id":"1","name":"Art"}},{"node":null},
			{"node":{"__typename":"Game","id":"3","name":"Retro"}},{"node":{"__typename":"Game","id":"1","name":"Art"}}]}}}]}}}`
	if err := json.Unmarshal([]byte(data), &d); err != nil {
		t.Fatal(err)
	}
	if got := d.categories(); !slices.Equal(got, []string{"Art", "Retro"}) {
		t.Errorf("categories = %v", got)
	}
	if got := (sideNavData{}).categories(); len(got) != 0 {
		t.Errorf("categories without a sidebar = %v", got)
	}
}

func TestMergeUsers(t *testing.T) {
	first := []model.UserData{{ID: 3}, {ID: 1}}
	var got []int64
	for _, u := range mergeUsers(first, []model.UserData{{ID: 1}, {ID: 2}, {ID: 3}}) {
		got = append(got, int64(u.ID))
	}
	if !slices.Equal(got, []int64{3, 1, 2}) {
		t.Errorf("got %v, want the first order and then the missing user", got)
	}
}
